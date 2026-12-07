package desktop

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/KevinGong2013/apkgo/v4/pkg/apk"
	"github.com/KevinGong2013/apkgo/v4/pkg/apkgo"
	"github.com/KevinGong2013/apkgo/v4/pkg/config"
	"github.com/KevinGong2013/apkgo/v4/pkg/listing"
	"github.com/KevinGong2013/apkgo/v4/pkg/progress"
	"github.com/KevinGong2013/apkgo/v4/pkg/store"
	"github.com/KevinGong2013/apkgo/v4/pkg/uploader"
)

const PublishWorkerArgument = "--apkgo-publish-worker"

// Only executable parameters cross stdin. Credentials never enter argv/env.
type publishRequest struct {
	Config             *config.Config
	APKFile, APKFile64 string
	Stores             []string
	Notes              string
	Listing            *listing.File
	ReleaseTime        time.Time
	DryRun             bool
	Timeout            time.Duration
}
type publishMessage struct {
	Type                      string
	Store, Phase, Hook, Error string
	Bytes, Total              int64
	Success                   bool
	Duration                  time.Duration
	Upload                    *store.UploadResult
	Result                    *apkgo.Result
}
type publishStream struct {
	mu      sync.Mutex
	encoder *json.Encoder
	err     error
}

func (s *publishStream) send(m publishMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err == nil {
		s.err = s.encoder.Encode(m)
	}
}

// Cancellation first reaches context, allowing after hooks and terminal results
// to flush. The parent forcibly kills stuck legacy authentication after 2s.
func RunPublishWorker(input io.Reader, output io.Writer) error {
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 4096), maxAuditMessageBytes+1)
	if !scanner.Scan() {
		return fmt.Errorf("发布输入无效")
	}
	raw := append([]byte(nil), scanner.Bytes()...)
	var req publishRequest
	strict := json.NewDecoder(bytes.NewReader(raw))
	strict.DisallowUnknownFields()
	if err := strict.Decode(&req); err != nil || req.Config == nil {
		return fmt.Errorf("发布输入无效")
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = apkgo.DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	go func() {
		var control struct{ Cancel bool }
		if scanner.Scan() && json.Unmarshal(scanner.Bytes(), &control) == nil && control.Cancel {
			cancel()
		}
	}()
	// Core and user scripts must not contaminate the framed protocol.
	os.Stdout = os.Stderr
	stream := &publishStream{encoder: json.NewEncoder(output)}
	ctx = context.WithValue(ctx, submittedResultKey{}, func(r *store.UploadResult) {
		stream.send(publishMessage{Type: string(uploader.EventStoreEnd), Store: r.Store, Upload: r})
	})
	pm := &publishProgress{stream: stream, reporters: map[string]*publishReporter{}}
	job := apkgo.Job{Config: req.Config, APKFile: req.APKFile, APKFile64: req.APKFile64, Stores: req.Stores, Notes: req.Notes, Listing: req.Listing, ReleaseTime: req.ReleaseTime, DryRun: req.DryRun, Timeout: timeout, Progress: pm, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	job.Events = func(e uploader.Event) {
		m := publishMessage{Type: string(e.Type), Store: e.Store, Hook: e.Hook, Upload: e.Result, Duration: e.Duration}
		if e.Err != nil {
			m.Error = "脚本执行失败（输出未记录）"
		}
		stream.send(m)
	}
	result, err := runLocalCore(ctx, job)
	m := publishMessage{Type: "result", Result: result}
	if err != nil {
		m.Error = err.Error()
	}
	stream.send(m)
	return stream.err
}

type publishProgress struct {
	stream    *publishStream
	mu        sync.Mutex
	reporters map[string]*publishReporter
}

func (*publishProgress) Start(*apk.Info, []string) {}
func (p *publishProgress) ReporterFor(name string) progress.Reporter {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.reporters[name] == nil {
		p.reporters[name] = &publishReporter{stream: p.stream, name: name}
	}
	return p.reporters[name]
}
func (p *publishProgress) MarkDone(name string, success bool, msg string, duration time.Duration) {
	p.stream.send(publishMessage{Type: "done", Store: name, Success: success, Error: msg, Duration: duration})
}
func (*publishProgress) Done(*apk.Info, []*store.UploadResult) {}
func (*publishProgress) Wait()                                 {}

type publishReporter struct {
	mu           sync.Mutex
	stream       *publishStream
	name, phase  string
	bytes, total int64
	last         time.Time
}

func (r *publishReporter) send(force bool) {
	if !force && time.Since(r.last) < 150*time.Millisecond {
		return
	}
	r.last = time.Now()
	r.stream.send(publishMessage{Type: "progress", Store: r.name, Phase: r.phase, Bytes: r.bytes, Total: r.total})
}
func (r *publishReporter) Phase(phase string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.phase = phase
	r.bytes = 0
	r.total = 0
	r.send(true)
}
func (r *publishReporter) Total(n int64) { r.mu.Lock(); defer r.mu.Unlock(); r.total = n; r.send(true) }
func (r *publishReporter) Add(n int64)   { r.mu.Lock(); defer r.mu.Unlock(); r.bytes += n; r.send(false) }

func publishProcess(ctx context.Context, job apkgo.Job) (*apkgo.Result, error) {
	// Bound authentication as well as upload even for callers without a deadline.
	timeout := job.Timeout
	if timeout <= 0 {
		timeout = apkgo.DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	executable, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("无法启动本地发布进程")
	}
	command := exec.CommandContext(ctx, executable, PublishWorkerArgument)
	configureAuditProcess(command)
	return runPublishProcess(ctx, command, job)
}

func runPublishProcess(ctx context.Context, command *exec.Cmd, job apkgo.Job) (*apkgo.Result, error) {
	req := publishRequest{Config: job.Config, APKFile: job.APKFile, APKFile64: job.APKFile64, Stores: job.Stores, Notes: job.Notes, Listing: job.Listing, ReleaseTime: job.ReleaseTime, DryRun: job.DryRun, Timeout: job.Timeout}
	data, err := json.Marshal(req)
	if err != nil || len(data) > maxAuditMessageBytes {
		return nil, fmt.Errorf("发布参数过大或无效")
	}
	// An open stdin carries a later cancellation message; no credential files.
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("无法创建本地发布通道")
	}
	defer reader.Close()
	defer writer.Close()
	go func() { _, _ = writer.Write(append(data, '\n')) }()
	stream := &publishOutput{job: job, reporters: map[string]publishMessage{}}
	command.Stdin, command.Stdout, command.Stderr = reader, stream, io.Discard
	command.WaitDelay = 2 * time.Second
	command.Cancel = func() error {
		// Non-blocking: a constructor may be stuck before reading control input.
		go func() { _, _ = writer.Write([]byte("{\"Cancel\":true}\n")); _ = writer.Close() }()
		return nil
	}
	err = command.Run()
	if ctx.Err() != nil {
		return stream.result, ctx.Err()
	}
	if err != nil {
		return stream.result, fmt.Errorf("本地发布进程执行失败，请检查凭证及网络")
	}
	if !stream.finished || len(stream.pending) > 0 {
		return nil, fmt.Errorf("发布进程返回无效结果")
	}
	if stream.errorText != "" {
		return stream.result, fmt.Errorf("%s", stream.errorText)
	}
	return stream.result, nil
}

// Decode incrementally so completed store results reach SQLite before cancel.
// Each frame is bounded; progress streams may last for the entire task timeout.
type publishOutput struct {
	job       apkgo.Job
	pending   []byte
	finished  bool
	result    *apkgo.Result
	errorText string
	reporters map[string]publishMessage
}

func (p *publishOutput) Write(data []byte) (int, error) {
	n := len(data)
	for len(data) > 0 {
		index := bytes.IndexByte(data, '\n')
		if index < 0 {
			if len(p.pending)+len(data) > maxAuditMessageBytes {
				return 0, fmt.Errorf("发布消息过大")
			}
			p.pending = append(p.pending, data...)
			break
		}
		if len(p.pending)+index > maxAuditMessageBytes {
			return 0, fmt.Errorf("发布消息过大")
		}
		line := append(p.pending, data[:index]...)
		p.pending = nil
		data = data[index+1:]
		var m publishMessage
		if json.Unmarshal(line, &m) != nil || p.finished {
			return 0, fmt.Errorf("发布消息无效")
		}
		switch m.Type {
		case "result":
			p.finished = true
			p.result = m.Result
			p.errorText = m.Error
		case "progress":
			if p.job.Progress != nil {
				r := p.job.Progress.ReporterFor(m.Store)
				old, seen := p.reporters[m.Store]
				if !seen || old.Phase != m.Phase || m.Bytes < old.Bytes {
					r.Phase(m.Phase)
					old = publishMessage{}
				}
				if old.Total != m.Total {
					r.Total(m.Total)
				}
				if m.Bytes != old.Bytes {
					r.Add(m.Bytes - old.Bytes)
				}
				p.reporters[m.Store] = m
			}
		case "done":
			if p.job.Progress != nil {
				p.job.Progress.MarkDone(m.Store, m.Success, m.Error, m.Duration)
			}
		case string(uploader.EventStoreStart), string(uploader.EventStoreEnd), string(uploader.EventHookRun):
			if p.job.Events != nil {
				e := uploader.Event{Type: uploader.EventType(m.Type), Store: m.Store, Hook: m.Hook, Result: m.Upload, Duration: m.Duration}
				if m.Error != "" {
					e.Err = errors.New(m.Error)
				}
				p.job.Events(e)
			}
		default:
			return 0, fmt.Errorf("发布消息无效")
		}
	}
	return n, nil
}
