package serverd

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestDaemonCreateList(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- Run(ctx) }()

	deadline := time.Now().Add(3 * time.Second)
	var c *Client
	for {
		var err error
		c, err = Connect()
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("connect: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}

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

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("daemon did not stop")
	}
}
