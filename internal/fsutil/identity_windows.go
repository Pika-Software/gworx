package fsutil

import (
	"fmt"
	"os"
	"runtime"

	"golang.org/x/sys/windows"
)

func fileID(f *os.File, _ os.FileInfo) (string, error) {
	var info windows.ByHandleFileInformation
	err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info)
	runtime.KeepAlive(f)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x:%x:%x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow), nil
}
