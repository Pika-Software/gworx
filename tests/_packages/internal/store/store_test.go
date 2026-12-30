package store

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Pika-Software/gworx/internal/gmaops"
	"github.com/Pika-Software/gworx/internal/workshop"
)

func TestDamagedLibraryIsSetAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "library.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}

	s, err := Open(dir)
	if err == nil || !strings.Contains(err.Error(), "moved to") {
		t.Fatalf("expected a set-aside error, got %v", err)
	}
	if err := s.AddDownload(Download{ID: 1}); err != nil {
		t.Fatal(err)
	}

	matches, _ := filepath.Glob(path + ".bad-*")
	if len(matches) != 1 {
		t.Fatalf("backup not found: %v", matches)
	}
	if raw, _ := os.ReadFile(matches[0]); string(raw) != "{not json" {
		t.Fatalf("backup content changed: %q", raw)
	}
}

func TestUpsertKeepsVisibility(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertPublished(Published{ID: 7, Title: "a", Visibility: workshop.VisibilityUnlisted}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertPublished(Published{ID: 7, Visibility: workshop.VisibilityKeep}); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.GetPublished(7); p.Visibility != workshop.VisibilityUnlisted {
		t.Fatalf("visibility = %d, want unlisted", p.Visibility)
	}
}

func TestWritesMergeAcrossOpenStores(t *testing.T) {
	dir := t.TempDir()
	first, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.AddDownload(Download{ID: 1}); err != nil {
		t.Fatal(err)
	}
	if err := second.UpsertPublished(Published{ID: 2}); err != nil {
		t.Fatal(err)
	}
	if err := first.AddDownload(Download{ID: 3}); err != nil {
		t.Fatal(err)
	}
	current, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(current.Downloads()) != 2 || len(current.Published()) != 1 {
		t.Fatalf("library lost entries: downloads=%v, published=%v", current.Downloads(), current.Published())
	}
}

func TestFailedWriteLeavesLibraryUnchanged(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	s.OnChange = func() {
		calls++
		_ = s.Downloads()
	}
	if err := s.AddDownload(Download{ID: 1}); err != nil {
		t.Fatal(err)
	}
	invalidDate := time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := s.AddDownload(Download{ID: 2, DownloadedAt: invalidDate}); err == nil {
		t.Fatal("expected write to fail")
	}
	if got := s.Downloads(); len(got) != 1 || got[0].ID != 1 || calls != 1 {
		t.Fatalf("failed write changed library: downloads=%v, callback calls=%d", got, calls)
	}
}

func TestRecordUploadReplacesProject(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RecordUpload(Published{ID: 7, Title: "title", Project: &gmaops.Project{}}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertPublished(Published{ID: 7, Description: "description"}); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.GetPublished(7); p.Project == nil {
		t.Fatal("metadata update cleared the upload project")
	}
	if err := s.RecordUpload(Published{ID: 7, GMAPath: "addon.gma"}); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.GetPublished(7); p.Project != nil || p.GMAPath != "addon.gma" || p.Description != "description" {
		t.Fatalf("finished GMA upload left unexpected metadata: %+v", p)
	}
}

func TestUpdateDescriptionPreservesCurrentDownload(t *testing.T) {
	dir := t.TempDir()
	first, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.AddDownload(Download{ID: 1, GMAPath: "addon.gma"}); err != nil {
		t.Fatal(err)
	}
	if err := second.UpdateDescription(1, "from workshop"); err != nil {
		t.Fatal(err)
	}
	if err := first.UpdateDescription(1, "stale description"); err != nil {
		t.Fatal(err)
	}
	if got := first.Downloads(); len(got) != 1 || got[0].Description != "from workshop" || got[0].GMAPath != "addon.gma" {
		t.Fatalf("description update replaced the current download: %v", got)
	}
	if err := first.RemoveDownload(1); err != nil {
		t.Fatal(err)
	}
	if err := second.UpdateDescription(1, "stale description"); err != nil {
		t.Fatal(err)
	}
	if got := second.Downloads(); len(got) != 0 {
		t.Fatalf("description update restored a removed download: %v", got)
	}
}

func TestConcurrentLibraryProcesses(t *testing.T) {
	const entriesPerProcess = 12
	const writerCount = 4
	if dir := os.Getenv("GWORX_STORE_TEST_DIRECTORY"); dir != "" {
		writer, err := strconv.Atoi(os.Getenv("GWORX_STORE_TEST_WRITER"))
		if err != nil {
			t.Fatal(err)
		}
		s, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		for entry := 0; entry < entriesPerProcess; entry++ {
			id := uint64(writer*entriesPerProcess + entry + 1)
			if err := s.AddDownload(Download{ID: id}); err != nil {
				t.Fatal(err)
			}
		}
		return
	}

	dir := t.TempDir()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for writer := 0; writer < writerCount; writer++ {
		t.Run(fmt.Sprint(writer), func(t *testing.T) {
			t.Parallel()
			cmd := exec.CommandContext(t.Context(), executable, "-test.run=^TestConcurrentLibraryProcesses$")
			cmd.Env = append(os.Environ(),
				"GWORX_STORE_TEST_DIRECTORY="+dir,
				"GWORX_STORE_TEST_WRITER="+strconv.Itoa(writer),
			)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("library writer: %v\n%s", err, output)
			}
		})
	}

	t.Cleanup(func() {
		s, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := len(s.Downloads()), entriesPerProcess*writerCount; got != want {
			t.Fatalf("got %d entries, want %d", got, want)
		}
	})
}

func TestGetDownloadReturnsExtractionManifest(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddDownload(Download{ID: 1, ExtractedFiles: []string{"lua/init.lua"}}); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	rec, ok := s.GetDownload(1)
	if !ok || len(rec.ExtractedFiles) != 1 || rec.ExtractedFiles[0] != "lua/init.lua" {
		t.Fatalf("unexpected extraction manifest: %v", rec.ExtractedFiles)
	}
	rec.ExtractedFiles[0] = "changed"
	if got, _ := s.GetDownload(1); got.ExtractedFiles[0] != "lua/init.lua" {
		t.Fatalf("editing returned manifest changed store: %v", got.ExtractedFiles)
	}
	if got := s.Downloads(); len(got) != 1 || got[0].ExtractedFiles != nil {
		t.Fatalf("download history includes manifest: %v", got)
	}
}
