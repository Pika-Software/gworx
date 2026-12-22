package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Pika-Software/gworx/internal/config"
	"github.com/Pika-Software/gworx/internal/core"
	"github.com/Pika-Software/gworx/internal/gmaops"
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

func splitList(s string) []string {
	var out []string
	for _, f := range strings.Split(s, ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

func parseVisibility(s string) (int, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "keep":
		return workshop.VisibilityKeep, nil
	case "public", "0":
		return workshop.VisibilityPublic, nil
	case "friends", "friendsonly", "friends-only", "1":
		return workshop.VisibilityFriendsOnly, nil
	case "private", "2":
		return workshop.VisibilityPrivate, nil
	case "unlisted", "3":
		return workshop.VisibilityUnlisted, nil
	}
	return 0, fmt.Errorf("unknown visibility %q (public, friends, private, unlisted)", s)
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

func (h *host) project(in projectInput) (*gmaops.Project, error) {
	if strings.TrimSpace(in.Folder) == "" {
		return nil, errors.New("folder is required")
	}
	abs, err := filepath.Abs(in.Folder)
	if err != nil {
		return nil, err
	}
	p, err := gmaops.LoadAddonJSON(abs)
	if errors.Is(err, os.ErrNotExist) {
		p = &gmaops.Project{SourceDir: abs}
	} else if err != nil {
		return nil, fmt.Errorf("addon.json: %w", err)
	}
	p.SourceDir = abs

	ignore := append([]string{}, h.cfg.DefaultIgnore...)
	for _, i := range append(p.Ignore, splitList(in.Ignore)...) {
		if !contains(ignore, i) {
			ignore = append(ignore, i)
		}
	}
	p.Ignore = ignore

	if in.Title != "" {
		p.Title = in.Title
	}
	if in.Description != "" {
		p.Description = in.Description
	}
	if in.Author != "" {
		p.Author = in.Author
	}
	if p.Author == "" {
		p.Author = h.svc.DefaultAuthor()
	}
	if in.Version > 0 {
		p.Version = int32(in.Version)
	}
	if p.Version < 1 {
		p.Version = 1
	}
	if in.Type != "" {
		p.Category = strings.ToLower(in.Type)
	}
	if in.Tags != "" {
		p.Tags = nil
		for _, t := range splitList(in.Tags) {
			p.Tags = append(p.Tags, strings.ToLower(t))
		}
	}
	if in.Require != "" {
		p.RequiredContent = nil
		for _, r := range splitList(in.Require) {
			id, err := parseID(r)
			if err != nil {
				return nil, err
			}
			p.RequiredContent = append(p.RequiredContent, strconv.FormatUint(id, 10))
		}
	}
	if p.Title == "" {
		p.Title = filepath.Base(abs)
	}
	if in.Output != "" {
		p.Output = in.Output
	}
	return p, p.Validate()
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func (h *host) servers() (*serverd.Client, error) {
	return serverd.ConnectOrStart()
}

var secretKeys = map[string]bool{"web_api_key": true, "steam_account_token": true}

func configMap(cfg *config.Config, mask bool) (map[string]any, error) {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	if mask {
		for k := range secretKeys {
			if s, _ := m[k].(string); s != "" {
				m[k] = "********"
			}
		}
	}
	return m, nil
}

func setConfigKey(cfg *config.Config, key, value string) error {
	m, err := configMap(cfg, false)
	if err != nil {
		return err
	}
	old, ok := m[key]
	if !ok {
		return fmt.Errorf("unknown key %q", key)
	}
	switch old.(type) {
	case bool:
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("%s expects true or false", key)
		}
		m[key] = b
	case []any, nil:
		if _, isList := old.([]any); isList || key == "default_ignore" {
			m[key] = splitList(value)
		} else {
			m[key] = value
		}
	default:
		m[key] = value
	}
	if key == "backend" && value != string(config.BackendSteamCMD) && value != string(config.BackendSteamworks) {
		return fmt.Errorf("backend must be %s or %s", config.BackendSteamCMD, config.BackendSteamworks)
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, cfg); err != nil {
		return err
	}
	return cfg.Save()
}
