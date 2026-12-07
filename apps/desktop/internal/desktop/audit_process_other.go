//go:build !windows

package desktop

import "os/exec"

func configureAuditProcess(*exec.Cmd) {}
