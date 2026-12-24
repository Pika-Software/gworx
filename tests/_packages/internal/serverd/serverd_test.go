package serverd

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Pika-Software/gworx/internal/config"
)

func testDaemon(t *testing.T) *Client {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("APPDATA", filepath.Join(root, "config"))
	t.Setenv("USERPROFILE", root)

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-errCh:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("daemon did not stop")
		}
	})

	deadline := time.Now().Add(3 * time.Second)
	for {
		c, err := Connect()
		if err == nil {
			return c
		}
		if time.Now().After(deadline) {
			t.Fatalf("connect: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestDaemonCreateList(t *testing.T) {
	c := testDaemon(t)
	var created Status
	if err := c.CallJSON(Request{Op: "create", Name: "Alpha"}, &created); err != nil {
		t.Fatal(err)
	}
	if created.ID != "alpha" || created.State != "Stopped" {
		t.Fatalf("created = %+v", created)
	}

	var list []Status
	if err := c.CallJSON(Request{Op: "list"}, &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != "Alpha" {
		t.Fatalf("list = %+v", list)
	}
}

func TestDaemonCanReadAndCancelInstall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as SteamCMD")
	}
	c := testDaemon(t)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.SteamCMDPath = filepath.Join(config.Dir(), "fake-steamcmd")
	cfg.ServerWrapper = ""
	script := "#!/bin/sh\necho 'progress: 42.00'\nread -r line\n"
	if err := os.WriteFile(cfg.SteamCMDPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	if err := c.CallJSON(Request{Op: "create", Name: "Alpha"}, nil); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	installed := make(chan error, 1)
	go func() {
		installed <- c.CallJSONContext(ctx, Request{Op: "install", ID: "alpha"}, nil)
	}()
	for {
		var status Status
		if err := c.CallJSONContext(ctx, Request{Op: "get", ID: "alpha"}, &status); err != nil {
			t.Fatal(err)
		}
		if status.State == "Installing" && status.Progress != nil && *status.Progress == .42 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	var stopped Status
	if err := c.CallJSONContext(ctx, Request{Op: "stop", ID: "alpha"}, &stopped); err != nil {
		t.Fatal(err)
	}
	if stopped.State != "Stopped" {
		t.Fatalf("after cancelling, server state = %q", stopped.State)
	}
	select {
	case err := <-installed:
		if err == nil || err.Error() != context.Canceled.Error() {
			t.Fatalf("install error = %v, want %v", err, context.Canceled)
		}
	case <-ctx.Done():
		t.Fatal("install did not return after cancellation")
	}
}
