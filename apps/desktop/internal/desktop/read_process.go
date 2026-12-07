package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/KevinGong2013/apkgo/v4/pkg/apkgo"
	"io"
	"os"
	"os/exec"
	"time"
)

const ReadWorkerArgument = "--apkgo-read-worker"

type readRequest struct {
	Diagnose *apkgo.DiagnoseJob `json:"diagnose,omitempty"`
	Listing  *apkgo.ListingJob  `json:"listing,omitempty"`
}
type readResponse struct {
	Diagnose *apkgo.DiagnoseResult `json:"diagnose,omitempty"`
	Listing  *apkgo.ListingReport  `json:"listing,omitempty"`
	Error    string                `json:"error,omitempty"`
}

func RunReadWorker(input io.Reader, output io.Writer) error {
	var req readRequest
	dec := json.NewDecoder(io.LimitReader(input, maxAuditMessageBytes+1))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || (req.Diagnose == nil) == (req.Listing == nil) {
		return fmt.Errorf("查询输入无效")
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		return fmt.Errorf("查询输入无效")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	var resp readResponse
	var err error
	if req.Listing != nil {
		resp.Listing, err = apkgo.FetchListing(ctx, *req.Listing)
	} else {
		resp.Diagnose, err = apkgo.Diagnose(ctx, *req.Diagnose)
	}
	if err != nil {
		resp.Error = "本地查询失败，请检查凭证、包名及网络"
	}
	return json.NewEncoder(output).Encode(resp)
}
func runReadProcess(ctx context.Context, req readRequest) (readResponse, error) {
	executable, err := os.Executable()
	if err != nil {
		return readResponse{}, err
	}
	cmd := exec.CommandContext(ctx, executable, ReadWorkerArgument)
	configureAuditProcess(cmd)
	return readProcess(ctx, cmd, req)
}
func readProcess(ctx context.Context, cmd *exec.Cmd, req readRequest) (readResponse, error) {
	data, err := json.Marshal(req)
	if err != nil || len(data) > maxAuditMessageBytes {
		return readResponse{}, fmt.Errorf("查询参数过大或无效")
	}
	var out auditOutput
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(data), &out, io.Discard
	cmd.WaitDelay = 2 * time.Second
	if cmd.Run() != nil {
		if ctx.Err() != nil {
			return readResponse{}, ctx.Err()
		}
		return readResponse{}, fmt.Errorf("本地查询进程执行失败")
	}
	if ctx.Err() != nil {
		return readResponse{}, ctx.Err()
	}
	var response readResponse
	dec := json.NewDecoder(&out)
	dec.DisallowUnknownFields()
	var extra any
	if dec.Decode(&response) != nil || dec.Decode(&extra) != io.EOF {
		return response, fmt.Errorf("查询进程返回无效结果")
	}
	if response.Error != "" {
		return response, fmt.Errorf("%s", response.Error)
	}
	return response, nil
}

type listingEngine interface {
	FetchListing(context.Context, apkgo.ListingJob) (*apkgo.ListingReport, error)
}

func (coreEngine) FetchListing(ctx context.Context, job apkgo.ListingJob) (*apkgo.ListingReport, error) {
	result, err := runReadProcess(ctx, readRequest{Listing: &job})
	return result.Listing, err
}
