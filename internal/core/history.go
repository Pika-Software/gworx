package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Pika-Software/gworx/internal/fsutil"
	"github.com/Pika-Software/gworx/internal/store"
)

func (s *Service) extractDownload(src, dest string, rec *store.Download, r Reporter) (int, error) {
	if err := os.MkdirAll(dest, 0755); err != nil {
		return 0, err
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	rec.RootID, err = fsutil.Identity(root, ".")
	if err != nil {
		return 0, err
	}
	// Reuse ownership only for unchanged files in the original directory.
	owned := make(map[string]string)
	if old, ok := s.Store.GetDownload(rec.ID); ok && old.RootID == rec.RootID {
		for name, id := range old.FileIDs {
			if same, err := matchesFile(root, name, id); err == nil && same {
				owned[name] = id
			}
		}
	}
	n, err := extract(src, dest, true, r, func(name, id string, created bool) {
		if created || owned[name] != "" {
			owned[name] = id
		}
	})
	if len(owned) > 0 {
		rec.FileIDs = owned
	}
	return n, err
}

func (s *Service) RemoveDownload(id uint64, files bool) error {
	selected, ok := s.Store.GetDownload(id)
	if !ok {
		return nil
	}
	return s.RemoveSelectedDownload(selected, files)
}

// RemoveSelectedDownload preserves the selection made before a confirmation dialog.
func (s *Service) RemoveSelectedDownload(selected store.Download, files bool) error {
	if !files {
		return s.Store.RemoveDownloadWith(selected, nil)
	}
	lock, err := s.Store.LockDownloads()
	if err != nil {
		return err
	}
	defer lock.Close()
	return s.Store.RemoveDownloadWith(selected, removeFiles)
}

func matchesFile(root *os.Root, name, id string) (bool, error) {
	if !filepath.IsLocal(name) || name != filepath.Clean(name) || name == "." {
		return false, fmt.Errorf("invalid extracted path %q", name)
	}
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, nil
	}
	current, err := fsutil.Identity(root, name)
	return current == id, err
}

func removeExtracted(d store.Download) error {
	// Name-only manifests cannot distinguish a replacement from the original.
	if d.RootID == "" || len(d.FileIDs) == 0 {
		return nil
	}
	root, err := os.OpenRoot(d.ExtractedPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	current, err := fsutil.Identity(root, ".")
	if err != nil {
		return err
	}
	if current != d.RootID {
		return fmt.Errorf("extraction folder %q changed, remove the entry without deleting files", d.ExtractedPath)
	}
	for name, id := range d.FileIDs {
		same, err := matchesFile(root, name, id)
		if err != nil {
			return err
		}
		if same {
			if err := root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

func removeFiles(d store.Download) error {
	for _, path := range []string{d.GMAPath, d.ExtractedPath} {
		if path != "" && !filepath.IsAbs(path) {
			return fmt.Errorf("cannot safely delete relative path %q, remove the entry without deleting files", path)
		}
	}
	if err := removeExtracted(d); err != nil {
		return err
	}
	if d.GMAPath == "" {
		return nil
	}
	root, err := os.OpenRoot(filepath.Dir(d.GMAPath))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	name := filepath.Base(d.GMAPath)
	if d.GMAID != "" {
		same, err := matchesFile(root, name, d.GMAID)
		if err != nil || !same {
			return err
		}
	} else {
		// Legacy downloads have no identity, but never remove a directory.
		info, err := root.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
	}
	if err := root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
