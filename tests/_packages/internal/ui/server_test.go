//go:build !windows

package ui

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2/test"

	"github.com/Pika-Software/gworx/internal/config"
	"github.com/Pika-Software/gworx/internal/server"
	"github.com/Pika-Software/gworx/internal/serverd"
	"github.com/Pika-Software/gworx/internal/store"
)

func TestServerPageShowsDaemonServer(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", root)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.ServerWrapper = ""
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(config.Dir())
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serverd.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("daemon did not stop")
		}
	})
	var client *serverd.Client
	for deadline := time.Now().Add(3 * time.Second); ; {
		client, err = serverd.Connect()
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}

	fa := test.NewApp()
	defer fa.Quit()
	app := New(fa, fa.NewWindow("Server test"), cfg, st)
	p := newServerPage(app)
	app.servers = p

	dir := filepath.Join(root, "server")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\necho 'Server ready'\nwhile read -r line; do\n  [ \"$line\" = quit ] && exit 0\ndone\n"
	if err := os.WriteFile(filepath.Join(dir, "srcds_run"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	inst := server.NewInstance("Agent server", dir)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	inst.Port = listener.Addr().(*net.TCPAddr).Port
	listener.Close()

	var created serverd.Status
	if err := client.CallJSON(serverd.Request{Op: "create", Instance: &inst}, &created); err != nil {
		t.Fatal(err)
	}
	if err := client.CallJSON(serverd.Request{Op: "start", ID: created.ID}, nil); err != nil {
		t.Fatal(err)
	}
	if err := client.CallJSON(serverd.Request{Op: "send", ID: created.ID, Command: "status"}, nil); err != nil {
		t.Fatal(err)
	}

	servers, selected, err := readServers(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	p.apply(servers, selected)
	if p.view == nil || p.picker.Selected != "Agent server" || p.view.status.Text != "Running" {
		t.Fatalf("dedicated server picker shows %q, want Agent server running", p.picker.Selected)
	}
	if got := p.view.console.text(); !strings.Contains(got, "Server ready") {
		t.Fatalf("dedicated server console missing startup output: %q", got)
	}
	app.Shutdown()
	var status serverd.Status
	if err := client.CallJSON(serverd.Request{Op: "get", ID: created.ID}, &status); err != nil {
		t.Fatal(err)
	}
	if status.State != "Running" {
		t.Fatalf("after closing the GUI the daemon reports %q, want Running", status.State)
	}
}
