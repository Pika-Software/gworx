//go:build !windows

package store

import (
	"os"
	"syscall"
)

func lockLibrary(file *os.File) error {
	for {
		err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX)
		if err != syscall.EINTR {
			return err
		}
	}
}
