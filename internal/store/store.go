// Package store persists the download history and the list of published addons.
package store

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/Pika-Software/gworx/internal/fsutil"
	"github.com/Pika-Software/gworx/internal/gmaops"
)

// Download is a Workshop addon downloaded through GWorX.
type Download struct {
	ID             uint64            `json:"id"`
	Title          string            `json:"title"`
	Author         string            `json:"author,omitempty"`
	Description    string            `json:"description,omitempty"`
	GMAPath        string            `json:"gma_path"`
	GMAID          string            `json:"gma_id,omitempty"`
	RootID         string            `json:"root_id,omitempty"`
	FileIDs        map[string]string `json:"file_ids,omitempty"`
	ExtractedFiles []string          `json:"extracted_files,omitempty"`
	ExtractedPath  string            `json:"extracted_path,omitempty"`
	Size           int64             `json:"size"`
	DownloadedAt   time.Time         `json:"downloaded_at"`
}

// Published is a Workshop addon created by the user.
type Published struct {
	ID          uint64          `json:"id"`
	Title       string          `json:"title"`
	Description string          `json:"description,omitempty"`
	GMAPath     string          `json:"gma_path,omitempty"`
	PreviewPath string          `json:"preview_path,omitempty"`
	Visibility  int             `json:"visibility"`
	Project     *gmaops.Project `json:"project,omitempty"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

type data struct {
	Downloads []Download  `json:"downloads"`
	Published []Published `json:"published"`
}

type Store struct {
	mu   sync.Mutex
	path string
	d    data

	// OnChange is called after each successful write, with both locks released.
	OnChange func()
}

func Open(dir string) (*Store, error) {
	s := &Store{path: filepath.Join(dir, "library.json")}

	err := s.reload(true)
	return s, err
}

// Reload replaces the in-memory library with the current library.json.
func (s *Store) Reload() error {
	return s.reload(false)
}

func (s *Store) reload(recoverDamage bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	lock, err := s.lockFile()
	if errors.Is(err, os.ErrNotExist) {
		s.d = data{}
		return nil
	}
	if err != nil {
		return err
	}
	defer lock.Close()

	d, err := s.readData(recoverDamage)
	if err == nil {
		s.d = d
	}
	return err
}

// LockDownloads guards filesystem changes that precede a library transaction.
// Acquire it before calling Store methods, never inside a transaction.
func (s *Store) LockDownloads() (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(s.path), 0755); err != nil {
		return nil, err
	}
	return fsutil.Lock(s.path + ".downloads")
}

func (s *Store) lockFile() (*os.File, error) {
	return fsutil.Lock(s.path)
}

func (s *Store) readData(recoverDamage bool) (data, error) {
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return data{}, nil
	}
	if err != nil {
		return data{}, err
	}

	var d data
	if err := json.Unmarshal(raw, &d); err != nil {
		if recoverDamage {
			err = fsutil.SetAsideDamaged(s.path, err)
		}
		return data{}, err
	}
	return d, nil
}

func (s *Store) save(d data) error {
	return fsutil.SaveJSON(s.path, d)
}

func (s *Store) modify(fn func(d *data)) error {
	return s.modifyChecked(func(d *data) error { fn(d); return nil })
}

func (s *Store) modifyChecked(fn func(d *data) error) error {
	if err := s.writeTransaction(fn); err != nil {
		return err
	}
	if s.OnChange != nil {
		s.OnChange()
	}
	return nil
}

func (s *Store) writeTransaction(fn func(d *data) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	lock, err := s.lockFile()
	if err != nil {
		return err
	}
	defer lock.Close()

	d, err := s.readData(false)
	if err != nil {
		return err
	}
	if err := fn(&d); err != nil {
		return err
	}
	if err := s.save(d); err != nil {
		return err
	}
	s.d = d
	return nil
}

// Downloads returns the history, newest first, without extraction manifests.
func (s *Store) Downloads() []Download {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := slices.Clone(s.d.Downloads)
	for i := range out {
		out[i].ExtractedFiles = nil
		out[i].FileIDs = nil
		out[i].RootID = ""
		out[i].GMAID = ""
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].DownloadedAt.After(out[j].DownloadedAt) })
	return out
}

// GetDownload returns the download and its extraction manifest.
func (s *Store) GetDownload(id uint64) (Download, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, rec := range s.d.Downloads {
		if rec.ID == id {
			rec.ExtractedFiles = slices.Clone(rec.ExtractedFiles)
			rec.FileIDs = maps.Clone(rec.FileIDs)
			return rec, true
		}
	}
	return Download{}, false
}

// AddDownload inserts or replaces the history entry for the given item.
func (s *Store) AddDownload(rec Download) error {
	rec.ExtractedFiles = slices.Clone(rec.ExtractedFiles)
	rec.FileIDs = maps.Clone(rec.FileIDs)
	return s.modify(func(d *data) {
		d.Downloads = slices.DeleteFunc(d.Downloads, func(x Download) bool { return x.ID == rec.ID })
		d.Downloads = append(d.Downloads, rec)
	})
}

// UpdateDescription fills a missing description on an existing download.
func (s *Store) UpdateDescription(id uint64, description string) error {
	return s.modify(func(d *data) {
		for i := range d.Downloads {
			rec := &d.Downloads[i]
			if rec.ID == id && rec.Description == "" {
				rec.Description = description
				return
			}
		}
	})
}

func (s *Store) RemoveDownload(id uint64) error {
	selected, ok := s.GetDownload(id)
	if !ok {
		return nil
	}
	return s.RemoveDownloadWith(selected, nil)
}

// RemoveDownloadWith checks the selected record against disk before touching
// files. The callback runs under both locks and must not call Store methods.
func (s *Store) RemoveDownloadWith(selected Download, cleanup func(Download) error) error {
	return s.modifyChecked(func(d *data) error {
		for i, rec := range d.Downloads {
			if rec.ID != selected.ID {
				continue
			}
			if !rec.DownloadedAt.Equal(selected.DownloadedAt) || rec.GMAPath != selected.GMAPath ||
				rec.ExtractedPath != selected.ExtractedPath || rec.GMAID != selected.GMAID ||
				rec.RootID != selected.RootID || !maps.Equal(rec.FileIDs, selected.FileIDs) {
				return errors.New("download changed, refresh history before removing it")
			}
			if cleanup != nil {
				if err := cleanup(rec); err != nil {
					return err
				}
			}
			d.Downloads = slices.Delete(d.Downloads, i, i+1)
			break
		}
		return nil
	})
}

func (s *Store) ClearDownloads() error {
	return s.modify(func(d *data) { d.Downloads = nil })
}

// Published returns the list of created addons, most recently updated first.
func (s *Store) Published() []Published {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := slices.Clone(s.d.Published)
	sort.SliceStable(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out
}

func (s *Store) GetPublished(id uint64) (Published, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, p := range s.d.Published {
		if p.ID == id {
			return p, true
		}
	}
	return Published{}, false
}

// UpsertPublished stores rec; empty fields in rec (and a negative Visibility,
// meaning "unchanged") keep their previous values. A new record with a
// negative Visibility stores it as unknown.
func (s *Store) UpsertPublished(rec Published) error {
	return s.upsertPublished(rec, false)
}

// RecordUpload stores an upload and replaces the source project, including
// clearing it when the upload used a finished GMA.
func (s *Store) RecordUpload(rec Published) error {
	return s.upsertPublished(rec, true)
}

func (s *Store) upsertPublished(rec Published, replaceProject bool) error {
	return s.modify(func(d *data) {
		for i := range d.Published {
			old := &d.Published[i]
			if old.ID != rec.ID {
				continue
			}

			if rec.Title == "" {
				rec.Title = old.Title
			}
			if rec.Description == "" {
				rec.Description = old.Description
			}
			if rec.GMAPath == "" {
				rec.GMAPath = old.GMAPath
			}
			if rec.PreviewPath == "" {
				rec.PreviewPath = old.PreviewPath
			}
			if rec.Project == nil && !replaceProject {
				rec.Project = old.Project
			}
			if rec.Visibility < 0 {
				rec.Visibility = old.Visibility
			}
			if rec.UpdatedAt.IsZero() {
				rec.UpdatedAt = old.UpdatedAt
			}

			*old = rec
			return
		}

		d.Published = append(d.Published, rec)
	})
}

func (s *Store) RemovePublished(id uint64) error {
	return s.modify(func(d *data) {
		d.Published = slices.DeleteFunc(d.Published, func(x Published) bool { return x.ID == id })
	})
}
