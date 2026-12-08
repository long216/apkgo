package desktop

import (
	"github.com/KevinGong2013/apkgo/v4/pkg/apk"
	"github.com/KevinGong2013/apkgo/v4/pkg/progress"
	"github.com/KevinGong2013/apkgo/v4/pkg/store"
	"strings"
	"sync"
	"time"
)

type guiProgress struct {
	service    *Service
	id, region string
	channels   []Channel
	mu         sync.Mutex
	reporters  map[string]*guiReporter
}

func (g *guiProgress) Start(*apk.Info, []string) {}
func (g *guiProgress) ReporterFor(name string) progress.Reporter {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.reporters[name] == nil {
		g.reporters[name] = &guiReporter{g: g, name: name}
	}
	return g.reporters[name]
}
func (g *guiProgress) MarkDone(name string, success bool, msg string, duration time.Duration) {
	if strings.HasPrefix(msg, "before hook:") {
		msg = "商店发布前脚本执行失败，未执行上传（输出未记录）"
	}
	_ = g.service.mutate(g.id, func(j *Job) {
		for k := range j.Attempts {
			a := &j.Attempts[k]
			if a.Store == name {
				a.State = "failed"
				if success {
					a.State = "succeeded"
				}
				a.Error = redact(msg, g.channels)
				a.DurationMs = duration.Milliseconds()
			}
		}
	})
	g.service.notify("job.changed", g.id)
}
func (g *guiProgress) Done(*apk.Info, []*store.UploadResult) {}
func (g *guiProgress) Wait()                                 {}

type guiReporter struct {
	g            *guiProgress
	name, phase  string
	mu           sync.Mutex
	bytes, total int64
	last         time.Time
}

func (r *guiReporter) Phase(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.phase = redact(name, r.g.channels)
	r.bytes = 0
	r.total = 0
	r.send(true)
}
func (r *guiReporter) Total(n int64) { r.mu.Lock(); defer r.mu.Unlock(); r.total = n; r.send(true) }
func (r *guiReporter) Add(n int64)   { r.mu.Lock(); defer r.mu.Unlock(); r.bytes += n; r.send(false) }
func (r *guiReporter) send(force bool) {
	if !force && time.Since(r.last) < 150*time.Millisecond {
		return
	}
	r.last = time.Now()
	ev := ProgressEvent{r.g.id, r.g.region, r.name, r.phase, r.bytes, r.total}
	r.g.service.mu.Lock()
	j := r.g.service.jobLocked(r.g.id)
	for k := range j.Attempts {
		if j.Attempts[k].Store == r.name {
			j.Attempts[k].Phase = r.phase
			j.Attempts[k].Bytes = r.bytes
			j.Attempts[k].Total = r.total
		}
	}
	r.g.service.mu.Unlock()
	r.g.service.notify("job.progress", ev)
}
