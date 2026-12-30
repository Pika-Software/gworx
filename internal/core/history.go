package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/Pika-Software/gworx/internal/store"
)

// Preserve ownership on a repeat download to the same directory.
func (s *Service) extractDownload(src, dest string, rec *store.Download, r Reporter) (int, error) {
	owned := make(map[string]bool)
	if old, ok := s.Store.GetDownload(rec.ID); ok && old.ExtractedPath == dest {
		for _, name := range old.ExtractedFiles {
			owned[name] = true
		}
	}
	n, err := extract(src, dest, true, r, func(name string) { owned[name] = true })
	for name := range owned {
		rec.ExtractedFiles = append(rec.ExtractedFiles, name)
	}
	slices.Sort(rec.ExtractedFiles)
	return n, err
}

// RemoveDownload keeps the history record on failure so deletion is retryable.
func (s *Service) RemoveDownload(id uint64, files bool) error {
	if files {
		if d, ok := s.Store.GetDownload(id); ok {
			if err := removeFiles(d); err != nil {
				return err
			}
		}
	}
	return s.Store.RemoveDownload(id)
}

func removeFiles(d store.Download) error {
	for _, path := range []string{d.GMAPath, d.ExtractedPath} {
		if path != "" && !filepath.IsAbs(path) {
			return fmt.Errorf("cannot safely delete relative path %q, remove the entry without deleting files", path)
		}
	}
	if len(d.ExtractedFiles) > 0 {
		root, err := os.OpenRoot(d.ExtractedPath)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil {
			defer root.Close()
			for _, name := range d.ExtractedFiles {
				if !filepath.IsLocal(name) || name != filepath.Clean(name) || name == "." {
					return fmt.Errorf("invalid extracted path %q", name)
				}
				if err := root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}
		}
	}
	if d.GMAPath != "" {
		if err := os.Remove(d.GMAPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
