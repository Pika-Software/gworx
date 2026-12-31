package hostenv

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func libraryPaths(env []string) []string {
	var out []string
	for _, e := range env {
		if strings.HasPrefix(e, "LD_LIBRARY_PATH=") || strings.HasPrefix(e, savedLibraryPath+"=") {
			out = append(out, e)
		}
	}
	return out
}

func TestEnviron(t *testing.T) {
	t.Setenv("LD_LIBRARY_PATH", "/opt/user/lib")
	t.Setenv(savedLibraryPath, "")
	os.Unsetenv(savedLibraryPath)
	if got := libraryPaths(Environ()); !slices.Equal(got, []string{"LD_LIBRARY_PATH=/opt/user/lib"}) {
		t.Fatalf("without the launcher: %q", got)
	}

	t.Setenv("LD_LIBRARY_PATH", "/nix/store/libc/lib:/opt/user/lib")
	t.Setenv(savedLibraryPath, "/opt/user/lib")
	if got := libraryPaths(Environ()); !slices.Equal(got, []string{"LD_LIBRARY_PATH=/opt/user/lib"}) {
		t.Fatalf("with a user path: %q", got)
	}

	t.Setenv(savedLibraryPath, "")
	if got := libraryPaths(Environ()); len(got) != 0 {
		t.Fatalf("without a user path: %q", got)
	}
}
