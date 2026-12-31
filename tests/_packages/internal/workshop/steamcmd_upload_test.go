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

func TestAppUpdateUsesHostLibraryPath(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "steamcmd")
	script := "#!/bin/sh\n" +
		"[ -z \"${LD_LIBRARY_PATH-}\" ] || { echo 'ERROR! Nix libraries leaked'; exit 1; }\n" +
		"echo \"Success! App '4020' fully installed.\"\n"
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LD_LIBRARY_PATH", "/nix/store/libc/lib")
	t.Setenv("GWORX_HOST_LD_LIBRARY_PATH", "")

	s := SteamCMD{Path: exe}
	if err := s.AppUpdate(t.Context(), t.TempDir(), 4020, "dev", false, nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestSteamCMDCreateRequiresCommitAndID(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "steamcmd")
	gma := filepath.Join(dir, "item.gma")
	if err := os.WriteFile(gma, nil, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := SteamCMD{Path: exe, User: "test", InstallDir: dir}
	for _, tc := range []struct {
		script  string
		success bool
	}{
		{"echo 'PublishFileID 42'; exit 1", false},
		{"echo 'PublishFileID 42'", false},
		{"echo 'Committing update...Success.'", false},
		{"echo 'PublishFileID 42'; echo 'Committing update...Success.'", true},
	} {
		if err := os.WriteFile(exe, []byte("#!/bin/sh\n"+tc.script+"\n"), 0755); err != nil {
			t.Fatal(err)
		}
		id, err := cmd.Upload(t.Context(), UploadRequest{GMAPath: gma, Title: "Test"}, nil, nil)
		if (err == nil) != tc.success || (id == 42) != tc.success {
			t.Errorf("%s returned %d, %v", tc.script, id, err)
		}
	}
}
