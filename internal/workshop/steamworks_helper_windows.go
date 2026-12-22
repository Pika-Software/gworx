//go:build windows

package workshop

import (
	"os/exec"
	"syscall"
)

func helperSysProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
