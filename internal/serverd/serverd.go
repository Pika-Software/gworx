// Package serverd keeps dedicated servers running independently of the GUI
// and of a short-lived MCP session.
package serverd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/Pika-Software/gworx/internal/config"
	"github.com/Pika-Software/gworx/internal/core"
	"github.com/Pika-Software/gworx/internal/server"
)

const (
	sockName = "serverd.sock"
	logName  = "serverd.log"
)

// Request is one daemon command.
type Request struct {
	Op       string           `json:"op"`
	ID       string           `json:"id,omitempty"`
	Instance *server.Instance `json:"instance,omitempty"`
	Validate bool             `json:"validate,omitempty"`
	Files    bool             `json:"files,omitempty"`
	Command  string           `json:"command,omitempty"`
	Lines    int              `json:"lines,omitempty"`
	Name     string           `json:"name,omitempty"`
	Dir      string           `json:"dir,omitempty"`
}

// Reply is the daemon response.
type Reply struct {
	OK    bool            `json:"ok"`
	Error string          `json:"error,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
}

// Status is one instance plus runtime state.
type Status struct {
	server.Instance
	Installed bool     `json:"installed"`
	State     string   `json:"state"`
	PID       int      `json:"pid,omitempty"`
	Command   string   `json:"command,omitempty"`
	Console   []string `json:"console,omitempty"`
	Progress  *float64 `json:"progress,omitempty"`
}

// SocketPath is the daemon's Unix socket.
func SocketPath() string { return filepath.Join(config.Dir(), sockName) }

func logPath() string { return filepath.Join(config.Dir(), logName) }

// Run listens until ctx is cancelled or the process is signalled.
func Run(ctx context.Context) error {
	if err := os.MkdirAll(config.Dir(), 0o755); err != nil {
		return err
	}
	lock, err := os.OpenFile(SocketPath()+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := lockDaemon(lock); err != nil {
		return fmt.Errorf("locking serverd: %w", err)
	}
	ln, err := listen(SocketPath())
	if err != nil {
		return err
	}
	defer ln.Close()

	d, err := openDaemon()
	if err != nil {
		return err
	}
	defer d.close()

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		ln.Close()
	}()

	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				d.mu.Lock()
				d.servers.StopAll()
				d.mu.Unlock()
				return nil
			}
			return err
		}
		go d.serve(ctx, conn)
	}
}

func listen(path string) (net.Listener, error) {
	if c, err := net.DialTimeout("unix", path, 200*time.Millisecond); err == nil {
		c.Close()
		return nil, errors.New("serverd is already running")
	}
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(path, 0o600)
	return ln, nil
}

type daemon struct {
	mu      sync.Mutex
	cfg     *config.Config
	svc     *core.Service
	servers *server.Manager
}

func openDaemon() (*daemon, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	svc := core.New(cfg, nil, nopPrompt{})
	servers, err := server.Open(config.Dir(), func() server.Settings {
		return server.Settings{SteamCMD: svc.SteamCMD(), Token: cfg.SteamAccountToken, Wrapper: cfg.ServerWrapper}
	})
	if err != nil {
		svc.Close()
		return nil, err
	}
	return &daemon{cfg: cfg, svc: svc, servers: servers}, nil
}

func (d *daemon) close() {
	if d.svc != nil {
		d.svc.Close()
	}
}

func (d *daemon) serve(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Minute))

	var req Request
	if err := json.NewDecoder(conn).Decode(&req); err != nil {
		writeReply(conn, Reply{Error: err.Error()})
		return
	}
	data, err := d.handle(ctx, req)
	if err != nil {
		writeReply(conn, Reply{Error: err.Error()})
		return
	}
	raw, err := json.Marshal(data)
	if err != nil {
		writeReply(conn, Reply{Error: err.Error()})
		return
	}
	writeReply(conn, Reply{OK: true, Data: raw})
}

func writeReply(w io.Writer, r Reply) {
	_ = json.NewEncoder(w).Encode(r)
}

func (d *daemon) reload() error {
	if err := d.cfg.Reload(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return d.servers.Reload()
}

func (d *daemon) handle(ctx context.Context, req Request) (any, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if req.Op == "ping" {
		return map[string]any{"ok": true}, nil
	}
	if err := d.reload(); err != nil {
		return nil, err
	}
	m := d.servers

	switch req.Op {
	case "list":
		return d.statuses(false, 0), nil
	case "get":
		st, err := d.status(req.ID, true, req.Lines)
		return st, err
	case "create":
		return d.create(req)
	case "update":
		if req.Instance == nil {
			return nil, errors.New("instance is required")
		}
		if err := m.Update(*req.Instance); err != nil {
			return nil, err
		}
		return d.status(req.Instance.ID, false, 0)
	case "delete":
		if err := m.Delete(req.ID, req.Files); err != nil {
			return nil, err
		}
		return map[string]any{"id": req.ID, "deleted": true, "files": req.Files}, nil
	case "install":
		install, err := m.BeginInstall(ctx, req.ID, req.Validate)
		if err != nil {
			return nil, err
		}
		// Let clients read console output and cancel while SteamCMD runs.
		d.mu.Unlock()
		err = install()
		d.mu.Lock()
		if err != nil {
			return nil, err
		}
		return d.status(req.ID, true, 50)
	case "start":
		if err := m.Start(req.ID); err != nil {
			return nil, err
		}
		return d.status(req.ID, true, 50)
	case "stop":
		if err := m.Runner(req.ID).Stop(); err != nil {
			return nil, err
		}
		m.Runner(req.ID).Wait()
		return d.status(req.ID, true, 50)
	case "restart":
		if err := m.Restart(req.ID); err != nil {
			return nil, err
		}
		return d.status(req.ID, true, 50)
	case "console":
		return d.status(req.ID, true, req.Lines)
	case "clear_console":
		if _, ok := m.Get(req.ID); !ok {
			return nil, fmt.Errorf("unknown server %q", req.ID)
		}
		m.Runner(req.ID).ClearConsole()
		return d.status(req.ID, false, 0)
	case "send":
		if req.Command == "" {
			return nil, errors.New("command is required")
		}
		if err := m.Runner(req.ID).Send(req.Command); err != nil {
			return nil, err
		}
		time.Sleep(200 * time.Millisecond)
		return d.status(req.ID, true, req.Lines)
	default:
		return nil, fmt.Errorf("unknown op %q", req.Op)
	}
}

func (d *daemon) create(req Request) (Status, error) {
	var in server.Instance
	switch {
	case req.Instance != nil:
		in = *req.Instance
	case req.Name != "":
		dir := req.Dir
		if dir == "" {
			dir = filepath.Join(d.cfg.Servers(), core.Slug(req.Name))
		}
		in = server.NewInstance(req.Name, dir)
	default:
		return Status{}, errors.New("name or instance is required")
	}
	if in.Name == "" {
		return Status{}, errors.New("name is required")
	}
	if in.Dir == "" {
		in.Dir = filepath.Join(d.cfg.Servers(), core.Slug(in.Name))
	}
	created, err := d.servers.Create(in)
	if err != nil {
		return Status{}, err
	}
	return d.status(created.ID, false, 0)
}

func (d *daemon) statuses(console bool, lines int) []Status {
	var out []Status
	for _, in := range d.servers.Instances() {
		st, err := d.status(in.ID, console, lines)
		if err != nil {
			continue
		}
		out = append(out, st)
	}
	return out
}

func (d *daemon) status(id string, console bool, lines int) (Status, error) {
	in, ok := d.servers.Get(id)
	if !ok {
		return Status{}, fmt.Errorf("unknown server %q", id)
	}
	r := d.servers.Runner(id)
	st := Status{
		Instance:  in,
		Installed: in.Installed(),
		State:     r.State().String(),
		PID:       r.PID(),
		Command:   in.CommandLine(d.cfg.SteamAccountToken, d.cfg.ServerWrapper),
	}
	if st.State == server.Installing.String() {
		progress := r.InstallProgress()
		st.Progress = &progress
	}
	if console {
		all := r.Lines()
		if lines <= 0 {
			lines = 100
		}
		if len(all) > lines {
			all = all[len(all)-lines:]
		}
		st.Console = all
	}
	return st, nil
}

type nopPrompt struct{}

func (nopPrompt) Password(string) (string, bool) { return "", false }
func (nopPrompt) GuardCode(string, string) (string, bool) {
	return "", false
}

// Client talks to a running daemon.
type Client struct {
	path string
}

// Connect dials an already running daemon.
func Connect() (*Client, error) {
	c := &Client{path: SocketPath()}
	if err := c.Ping(); err != nil {
		return nil, err
	}
	return c, nil
}

// ConnectOrStart dials the daemon, starting it if needed.
func ConnectOrStart() (*Client, error) {
	return ConnectOrStartContext(context.Background())
}

// ConnectOrStartContext allows callers to stop waiting for the daemon.
func ConnectOrStartContext(ctx context.Context) (*Client, error) {
	c := &Client{path: SocketPath()}
	if _, err := c.call(ctx, Request{Op: "ping"}); err == nil {
		return c, nil
	} else if ctx.Err() != nil {
		return nil, ctx.Err()
	} else {
		var opErr *net.OpError
		if !errors.As(err, &opErr) || opErr.Op != "dial" {
			return nil, err
		}
	}
	if err := startProcess(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	var last error
	for {
		_, err := c.call(ctx, Request{Op: "ping"})
		if err == nil {
			return c, nil
		}
		last = err
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("waiting for serverd: %w", last)
		case <-ticker.C:
		}
	}
}

func startProcess() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(config.Dir(), 0o755); err != nil {
		return err
	}
	logf, err := os.OpenFile(logPath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "serverd")
	cmd.Stdout = logf
	cmd.Stderr = logf
	detach(cmd)
	if err := cmd.Start(); err != nil {
		logf.Close()
		return err
	}
	go func() {
		_ = cmd.Wait()
		logf.Close()
	}()
	return nil
}

// Ping checks that the daemon answers.
func (c *Client) Ping() error {
	_, err := c.Call(Request{Op: "ping"})
	return err
}

// Call sends one request.
func (c *Client) Call(req Request) (json.RawMessage, error) {
	return c.call(context.Background(), req)
}

func (c *Client) call(ctx context.Context, req Request) (_ json.RawMessage, err error) {
	defer func() {
		if err != nil && ctx.Err() != nil {
			err = ctx.Err()
		}
	}()
	dialer := net.Dialer{Timeout: time.Second}
	conn, err := dialer.DialContext(ctx, "unix", c.path)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Minute))
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return nil, err
	}
	var reply Reply
	if err := json.NewDecoder(conn).Decode(&reply); err != nil {
		return nil, err
	}
	if !reply.OK {
		if reply.Error == "" {
			return nil, errors.New("serverd request failed")
		}
		return nil, errors.New(reply.Error)
	}
	return reply.Data, nil
}

// CallJSON decodes the daemon payload into dest.
func (c *Client) CallJSON(req Request, dest any) error {
	return c.CallJSONContext(context.Background(), req, dest)
}

// CallJSONContext decodes the response while ctx is active.
func (c *Client) CallJSONContext(ctx context.Context, req Request, dest any) error {
	raw, err := c.call(ctx, req)
	if err != nil {
		return err
	}
	if dest == nil || len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, dest)
}
