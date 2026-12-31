package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Pika-Software/gworx/internal/gmaops"
	"github.com/Pika-Software/gworx/internal/serverd"
)

func TestMCPTools(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- serverd.Run(ctx) }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := serverd.Connect(); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("serverd did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}

	h, err := openHost("test")
	if err != nil {
		t.Fatal(err)
	}
	defer h.close()

	server := sdk.NewServer(&sdk.Implementation{Name: "gworx", Version: "test"}, nil)
	h.register(server)

	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "test"}, nil)
	t1, t2 := sdk.NewInMemoryTransports()
	ss, err := server.Connect(ctx, t1, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := client.Connect(ctx, t2, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"gworx_status", "gworx_config", "gworx_config_set",
		"workshop_lookup", "workshop_download", "workshop_history", "workshop_history_remove",
		"workshop_history_clear", "workshop_published", "workshop_published_refresh",
		"workshop_published_add", "workshop_forget", "workshop_upload", "workshop_delete",
		"gma_info", "gma_verify", "gma_read_file", "gma_scan", "gma_build", "gma_extract",
		"addon_json_read", "addon_json_write",
		"server_list", "server_get", "server_create", "server_update", "server_install",
		"server_start", "server_stop", "server_restart", "server_console", "server_send",
		"server_delete",
	}
	got := map[string]bool{}
	for _, tool := range tools.Tools {
		got[tool.Name] = true
	}
	for _, name := range want {
		if !got[name] {
			t.Errorf("missing tool %s", name)
		}
	}

	src := filepath.Join(root, "addon")
	if err := os.MkdirAll(filepath.Join(src, "lua", "autorun"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "lua", "autorun", "hello.lua"), []byte("print('mcp')"), 0o644); err != nil {
		t.Fatal(err)
	}

	call := func(name string, args any) map[string]any {
		t.Helper()
		res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if res.IsError {
			msg := ""
			if len(res.Content) > 0 {
				if text, ok := res.Content[0].(*sdk.TextContent); ok {
					msg = text.Text
				}
			}
			t.Fatalf("%s error: %s", name, msg)
		}
		raw, _ := json.Marshal(res.StructuredContent)
		if len(raw) == 0 || string(raw) == "null" {
			if len(res.Content) == 0 {
				t.Fatalf("%s: empty result", name)
			}
			text, ok := res.Content[0].(*sdk.TextContent)
			if !ok {
				t.Fatalf("%s: content %T", name, res.Content[0])
			}
			raw = []byte(text.Text)
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("%s decode %s: %v", name, raw, err)
		}
		return out
	}

	status := call("gworx_status", map[string]any{})
	if status["version"] != "test" {
		t.Fatalf("status = %#v", status)
	}

	call("addon_json_write", map[string]any{
		"folder": src, "title": "MCP Addon", "type": "tool", "tags": "fun",
	})
	read := call("addon_json_read", map[string]any{"folder": src})
	if read["title"] != "MCP Addon" {
		t.Fatalf("addon.json = %#v", read)
	}

	scan := call("gma_scan", map[string]any{"folder": src})
	included, _ := scan["included"].([]any)
	if len(included) != 1 {
		t.Fatalf("scan = %#v", scan)
	}

	built := call("gma_build", map[string]any{"folder": src, "title": "MCP Addon", "type": "tool", "tags": "fun"})
	gmaPath, _ := built["output"].(string)
	if gmaPath == "" {
		t.Fatalf("build = %#v", built)
	}

	info := call("gma_info", map[string]any{"path": gmaPath})
	if info["title"] != "MCP Addon" {
		t.Fatalf("info = %#v", info)
	}
	file := call("gma_read_file", map[string]any{"path": gmaPath, "file": "lua/autorun/hello.lua"})
	if file["text"] != "print('mcp')" {
		t.Fatalf("read = %#v", file)
	}
	verify := call("gma_verify", map[string]any{"path": gmaPath})
	if verify["ok"] != true {
		t.Fatalf("verify = %#v", verify)
	}

	dest := filepath.Join(root, "extracted")
	extracted := call("gma_extract", map[string]any{"path": gmaPath, "dest": dest})
	if extracted["files"].(float64) != 1 {
		t.Fatalf("extract = %#v", extracted)
	}

	created := call("server_create", map[string]any{"name": "Test Box", "port": 27055, "p2p": true, "developer": 2, "extra_args": "-console", "workshop_collection": "123"})
	id, _ := created["id"].(string)
	if id == "" {
		t.Fatalf("create = %#v", created)
	}
	listed := call("server_list", map[string]any{})
	servers, _ := listed["servers"].([]any)
	if len(servers) != 1 {
		t.Fatalf("list = %#v", listed)
	}
	updated := call("server_update", map[string]any{"id": id, "map": "gm_flatgrass", "gamemode": "sandbox"})
	if updated["map"] != "gm_flatgrass" {
		t.Fatalf("update = %#v", updated)
	}
	if updated["p2p"] != true || updated["developer"] != float64(2) {
		t.Fatalf("omitted settings lost: %#v", updated)
	}
	cleared := call("server_update", map[string]any{"id": id, "p2p": false, "developer": 0, "extra_args": "", "workshop_collection": ""})
	if cleared["p2p"] != nil || cleared["developer"] != float64(0) || cleared["extra_args"] != nil || cleared["workshop_collection"] != nil || cleared["map"] != "gm_flatgrass" {
		t.Fatalf("settings not cleared: %#v", cleared)
	}
	gotSrv := call("server_get", map[string]any{"id": id})
	if gotSrv["gamemode"] != "sandbox" {
		t.Fatalf("get = %#v", gotSrv)
	}

	call("gworx_config_set", map[string]any{"key": "auto_extract", "value": "false"})
	cfg := call("gworx_config", map[string]any{})
	inner, _ := cfg["config"].(map[string]any)
	if inner["auto_extract"] != false {
		t.Fatalf("config = %#v", cfg)
	}

	_ = gmaops.DefaultReadLimit
	cancel()
	select {
	case <-errCh:
	case <-time.After(3 * time.Second):
		t.Fatal("serverd did not stop")
	}
}
