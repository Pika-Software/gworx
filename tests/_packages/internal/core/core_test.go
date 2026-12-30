package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Pika-Software/gworx/internal/config"
	"github.com/Pika-Software/gworx/internal/gmaops"
	"github.com/Pika-Software/gworx/internal/store"
	"github.com/Pika-Software/gworx/internal/workshop"
)

func testService(t *testing.T) *Service {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := New(&config.Config{Settings: config.Settings{DataDir: dir}}, st, nil)
	t.Cleanup(s.Close)
	return s
}

func TestDownloadRemovalOnlyDeletesNewFiles(t *testing.T) {
	s := testService(t)
	src, dest := t.TempDir(), t.TempDir()
	for _, dir := range []string{src, dest} {
		if err := os.Mkdir(filepath.Join(dir, "lua"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(dir, name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "lua", name), []byte("print(1)"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(src, "new.lua")
	write(src, "existing.lua")
	write(dest, "existing.lua")
	write(dest, "other.lua")
	gma := filepath.Join(t.TempDir(), "1.gma")
	if _, err := gmaops.Build(&gmaops.Project{SourceDir: src, Title: "Test", Category: "tool", Tags: []string{"fun"}, Version: 1}, gma, nil); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		rec := store.Download{ID: 1, GMAPath: gma, ExtractedPath: dest}
		if _, err := s.extractDownload(gma, dest, &rec, Reporter{}); err != nil {
			t.Fatal(err)
		}
		if err := s.Store.AddDownload(rec); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RemoveDownload(1, true); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"existing.lua", "other.lua"} {
		if _, err := os.Stat(filepath.Join(dest, "lua", name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{gma, filepath.Join(dest, "lua", "new.lua")} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("still present %s", p)
		}
	}
}

func TestLegacyHistoryDeletion(t *testing.T) {
	s := testService(t)
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.Mkdir("out", 0755); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.AddDownload(store.Download{ID: 1, ExtractedPath: "out"}); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveDownload(1, true); err == nil {
		t.Fatal("accepted relative destination")
	}
	if _, ok := s.Store.GetDownload(1); !ok {
		t.Fatal("record lost after failure")
	}
	if err := s.RemoveDownload(1, false); err != nil {
		t.Fatal(err)
	}
	if err := removeFiles(store.Download{ExtractedPath: filepath.Join(dir, "out")}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("out"); err != nil {
		t.Fatal(err)
	}
}

func TestUnavailableWorkshopItemVisibility(t *testing.T) {
	s := testService(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Store.UpsertPublished(store.Published{ID: 1, Title: "Private", Visibility: workshop.VisibilityPrivate}); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[uint64]int{1: workshop.VisibilityPrivate, 2: workshop.VisibilityKeep} {
		if _, err := s.AddPublished(ctx, id); err != nil {
			t.Fatal(err)
		}
		if it, ok := s.Store.GetPublished(id); !ok || it.Visibility != want {
			t.Fatalf("id %d: %+v", id, it)
		}
	}
}

func TestReuseFinishedGMA(t *testing.T) {
	s := testService(t)
	if err := s.Store.RecordUpload(store.Published{ID: 1, Project: &gmaops.Project{SourceDir: "old"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.RecordUpload(store.Published{ID: 1, GMAPath: "new.gma"}); err != nil {
		t.Fatal(err)
	}
	opt, err := s.PrepareUpload(workshop.UploadRequest{ID: 1}, "", ProjectOptions{})
	if err != nil || opt.Build || opt.Request.GMAPath != "new.gma" {
		t.Fatalf("got %+v, %v", opt, err)
	}
}
