package server

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestServerUsesHostLibraryPath(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip()
	}
	dir := t.TempDir()
	script := "#!/bin/sh\necho \"libs=[${LD_LIBRARY_PATH-}]\"\n"
	if err := os.WriteFile(filepath.Join(dir, "srcds_run"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LD_LIBRARY_PATH", "/nix/store/libc/lib")
	t.Setenv("GWORX_HOST_LD_LIBRARY_PATH", "")

	m, err := Open(t.TempDir(), func() Settings { return Settings{} })
	if err != nil {
		t.Fatal(err)
	}
	in, err := m.Create(NewInstance("x", dir))
	if err != nil {
		t.Fatal(err)
	}
	r := m.Runner(in.ID)
	if err := r.start(in, "", ""); err != nil {
		t.Fatal(err)
	}
	r.Wait()
	if lines := r.Lines(); !slices.Contains(lines, "libs=[]") {
		t.Fatalf("server console = %q", lines)
	}
}
