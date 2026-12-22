//go:build !windows

package workshop

import "os/exec"

func helperSysProcAttr(cmd *exec.Cmd) {}
