package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/KevinGong2013/apkgo/v4/pkg/store"
)

const AuditWorkerArgument = "--apkgo-audit-worker"
const maxAuditMessageBytes = 20 << 20

type auditWorkerRequest struct {
	Store  string            `json:"store"`
	Config map[string]string `json:"config"`
	Query  store.AuditQuery  `json:"query"`
}
type auditWorkerResponse struct {
	Result    store.AuditResult `json:"result"`
	Supported bool              `json:"supported"`
}

// RunAuditWorker runs before Wails initialization in the same executable.
// Credentials travel only over stdin, never arguments, environment, or logs.
// Process isolation bounds legacy authentication requests that do not accept ctx.
func RunAuditWorker(input io.Reader, output io.Writer) error {
	decoder := json.NewDecoder(io.LimitReader(input, maxAuditMessageBytes+1))
	decoder.DisallowUnknownFields()
	var request auditWorkerRequest
	if err := decoder.Decode(&request); err != nil || request.Store == "" {
		return fmt.Errorf("审核查询输入无效")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("审核查询输入无效")
	}
	// A second deadline is best effort; the parent also kills this process.
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	result, supported := store.QueryAudit(ctx, request.Store, request.Config, request.Query)
	return json.NewEncoder(output).Encode(auditWorkerResponse{Result: result, Supported: supported})
}

func (coreEngine) QueryAudit(ctx context.Context, name string, cfg map[string]string, q store.AuditQuery) (store.AuditResult, bool) {
	executable, err := os.Executable()
	if err != nil {
		return store.AuditResult{Store: name, Error: "无法启动本地审核查询进程"}, true
	}
	command := exec.CommandContext(ctx, executable, AuditWorkerArgument)
	configureAuditProcess(command)
	return runAuditProcess(ctx, command, auditWorkerRequest{Store: name, Config: cfg, Query: q})
}

type auditOutput struct{ bytes.Buffer }

func (b *auditOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > maxAuditMessageBytes {
		return 0, fmt.Errorf("审核查询输出过大")
	}
	return b.Buffer.Write(p)
}

func runAuditProcess(ctx context.Context, command *exec.Cmd, request auditWorkerRequest) (store.AuditResult, bool) {
	failure := func(message string) (store.AuditResult, bool) {
		return store.AuditResult{Store: request.Store, Error: message}, true
	}
	input, err := json.Marshal(request)
	if err != nil || len(input) > maxAuditMessageBytes {
		return failure("审核查询参数过大或无效")
	}
	var output auditOutput
	command.Stdin, command.Stdout, command.Stderr = bytes.NewReader(input), &output, io.Discard
	command.WaitDelay = 2 * time.Second
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return failure(ctx.Err().Error())
		}
		// Child stderr/panic output could include credentials; never publish it.
		return failure("本地审核查询进程执行失败，请稍后重试")
	}
	if ctx.Err() != nil {
		return failure(ctx.Err().Error())
	}
	var response auditWorkerResponse
	decoder := json.NewDecoder(&output)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&response); err != nil {
		return failure("审核查询进程返回无效结果")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return failure("审核查询进程返回无效结果")
	}
	response.Result.Store = request.Store
	return response.Result, response.Supported
}
