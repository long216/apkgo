package desktop

import (
	"os/exec"
	"syscall"
)

func configureAuditProcess(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
