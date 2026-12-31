//go:build !windows

package fsutil

import (
	"fmt"
	"os"
	"syscall"
)

func fileID(_ *os.File, info os.FileInfo) (string, error) {
	st := info.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%x:%x", st.Dev, st.Ino), nil
}
