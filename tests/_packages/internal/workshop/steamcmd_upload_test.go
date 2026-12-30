//go:build !windows

package workshop

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSteamCMDUploadUpdateRequiresSuccess(t *testing.T) {
	for _, tc := range []struct {
		name, script string
		wantID       uint64
	}{
		{name: "silent nonzero exit", script: "exit 1"},
		{name: "silent zero exit", script: "exit 0"},
		{name: "item ID alone", script: "echo 'Updating workshop item ( PublishFileID 42)...'"},
		{name: "unrelated success", script: "echo 'Success.'"},
		{name: "commit success", script: "echo 'Committing update...Success.'; exit 1", wantID: 42},
		{name: "success on separate line", script: "echo 'Committing update...'; echo 'Success.'", wantID: 42},
		{name: "reported failure", script: "echo 'ERROR! Failed to update workshop item (Access Denied)'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			exe := filepath.Join(dir, "steamcmd")
			if err := os.WriteFile(exe, []byte("#!/bin/sh\n"+tc.script+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			gma := filepath.Join(dir, "item.gma")
			if err := os.WriteFile(gma, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			s := SteamCMD{Path: exe, InstallDir: dir, User: "test"}
			id, err := s.Upload(t.Context(), UploadRequest{ID: 42, GMAPath: gma}, nil, nil)
			if id != tc.wantID || (err == nil) != (tc.wantID != 0) {
				t.Fatalf("Upload() = %d, %v, want ID %d", id, err, tc.wantID)
			}
		})
	}
}
