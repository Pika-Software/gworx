//go:build ignore

// Run from the repository root with go run ./tests/run.go.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			os.Exit(exit.ExitCode())
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	testRoot := filepath.Join(root, "tests", "_packages")
	overlay := struct{ Replace map[string]string }{Replace: make(map[string]string)}
	// Map suites into their original packages so they can access unexported code.
	if err := filepath.WalkDir(testRoot, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), "_test.go") {
			return nil
		}
		relative, err := filepath.Rel(testRoot, path)
		if err != nil {
			return err
		}
		overlay.Replace[filepath.Join(root, relative)] = path
		return nil
	}); err != nil {
		return err
	}
	if len(overlay.Replace) == 0 {
		return errors.New("no Go tests found in " + testRoot)
	}

	file, err := os.CreateTemp("", "gworx-test-overlay-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := errors.Join(json.NewEncoder(file).Encode(overlay), file.Close()); err != nil {
		return err
	}

	if len(args) == 0 {
		args = []string{"-tags=ci", "./..."}
	}
	cmd := exec.Command("go", append([]string{"test", "-overlay=" + file.Name()}, args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}
