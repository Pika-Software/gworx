// Package fsutil holds small file helpers shared by several packages.
package fsutil

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// CopyFile copies src to dst through a unique temporary file, so dst
// is either complete or untouched. Copying a file onto itself is a no-op.
func CopyFile(src, dst string) error {
	if filepath.Clean(src) == filepath.Clean(dst) {
		return nil
	}

	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.CreateTemp(filepath.Dir(dst), ".gworx-copy-*")
	if err != nil {
		return err
	}

	tmp := out.Name()
	defer os.Remove(tmp)
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}

	return os.Rename(tmp, dst)
}

// Lock serializes writers to path across processes until the returned file is closed.
func Lock(path string) (*os.File, error) {
	// Keep the lock file in place so every process locks the same file.
	file, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(file); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

// SaveJSON replaces path using a private temporary file in the same directory.
func SaveJSON(path string, value any) error {
	raw, err := json.MarshalIndent(value, "", "\t")
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+"-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())

	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Identity records the underlying object. For regular files also detect edits
// in place. Directory timestamps change as children are added and removed.
func Identity(root *os.Root, name string) (string, error) {
	f, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	id, err := fileID(f, info)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return id, nil
	}
	return fmt.Sprintf("%s:%x:%x", id, info.Size(), info.ModTime().UnixNano()), nil
}
