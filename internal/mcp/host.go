package mcp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Pika-Software/gworx/internal/config"
	"github.com/Pika-Software/gworx/internal/core"
	"github.com/Pika-Software/gworx/internal/serverd"
	"github.com/Pika-Software/gworx/internal/store"
	"github.com/Pika-Software/gworx/internal/workshop"
)

type host struct {
	version string
	cfg     *config.Config
	svc     *core.Service
}

func openHost(version string) (*host, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	st, err := store.Open(config.Dir())
	if err != nil {
		return nil, fmt.Errorf("library: %w", err)
	}
	return &host{version: version, cfg: cfg, svc: core.New(cfg, st, mcpPrompt{})}, nil
}

func (h *host) close() {
	if h.svc != nil {
		h.svc.Close()
	}
}

func (h *host) refresh() error {
	if err := h.cfg.Reload(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return h.svc.Store.Reload()
}

type mcpPrompt struct{}

func (mcpPrompt) Password(string) (string, bool) { return "", false }
func (mcpPrompt) GuardCode(string, string) (string, bool) {
	return "", false
}

type logBuf struct {
	mu    sync.Mutex
	lines []string
}

func (b *logBuf) add(s string) {
	b.mu.Lock()
	b.lines = append(b.lines, s)
	b.mu.Unlock()
}

func (b *logBuf) list() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.lines...)
}

func (h *host) reporter(ctx context.Context, req *sdk.CallToolRequest) (*logBuf, core.Reporter) {
	buf := &logBuf{}
	return buf, core.Reporter{
		Log: buf.add,
		Progress: func(f float64) {
			if req == nil || req.Session == nil || req.Params == nil {
				return
			}
			token := req.Params.GetProgressToken()
			if token == nil || f < 0 {
				return
			}
			_ = req.Session.NotifyProgress(ctx, &sdk.ProgressNotificationParams{
				ProgressToken: token,
				Progress:      f,
				Total:         1,
			})
		},
	}
}

func parseID(s string) (uint64, error) { return workshop.ParseID(s) }

func parseIDs(ids []string) ([]uint64, error) {
	if len(ids) == 0 {
		return nil, errors.New("at least one workshop id or url is required")
	}
	out := make([]uint64, 0, len(ids))
	for _, raw := range ids {
		id, err := parseID(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, nil
}

type projectInput struct {
	Folder      string `json:"folder,omitempty" jsonschema:"addon folder"`
	Title       string `json:"title,omitempty" jsonschema:"addon title; default addon.json or folder name"`
	Description string `json:"description,omitempty"`
	Author      string `json:"author,omitempty"`
	Type        string `json:"type,omitempty" jsonschema:"addon type such as tool, map, weapon"`
	Tags        string `json:"tags,omitempty" jsonschema:"comma separated tags"`
	Require     string `json:"require,omitempty" jsonschema:"comma separated required Workshop ids"`
	Ignore      string `json:"ignore,omitempty" jsonschema:"comma separated extra ignore wildcards"`
	Version     int    `json:"version,omitempty" jsonschema:"addon version"`
	Output      string `json:"output,omitempty" jsonschema:"output .gma path"`
}

func (in projectInput) options() core.ProjectOptions {
	return core.ProjectOptions{
		Folder: in.Folder, Title: in.Title, Description: in.Description,
		Author: in.Author, Type: in.Type, Tags: in.Tags,
		Require: in.Require, Ignore: in.Ignore, Version: in.Version,
		Output: in.Output,
	}
}

func (h *host) servers() (*serverd.Client, error) {
	return serverd.ConnectOrStart()
}
