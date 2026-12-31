// Package hostenv builds the environment for host programs such as steamcmd
// and dedicated servers.
package hostenv

import (
	"os"
	"strings"
)

// savedLibraryPath is set by packaging/host-gl.sh to the LD_LIBRARY_PATH the
// user started GWorX with (possibly empty) before it adds the Nix libraries.
const savedLibraryPath = "GWORX_HOST_LD_LIBRARY_PATH"

// Environ is os.Environ with the user's own LD_LIBRARY_PATH. The Nix libc the
// launcher adds for GWorX does not match the host's dynamic loader, and host
// programs crash before main with it ("stack smashing detected").
func Environ() []string {
	env := os.Environ()
	saved, ok := os.LookupEnv(savedLibraryPath)
	if !ok {
		return env
	}

	out := make([]string, 0, len(env))
	for _, e := range env {
		name, _, _ := strings.Cut(e, "=")
		if name == "LD_LIBRARY_PATH" || name == savedLibraryPath {
			continue
		}
		out = append(out, e)
	}
	if saved != "" {
		out = append(out, "LD_LIBRARY_PATH="+saved)
	}
	return out
}
