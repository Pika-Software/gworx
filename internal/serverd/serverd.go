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
	"github.com/Pika-Software/gworx/internal/store"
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
}

// SocketPath is the daemon's Unix socket.
func SocketPath() string { return filepath.Join(config.Dir(), sockName) }

func logPath() string { return filepath.Join(config.Dir(), logName) }

// Run listens until ctx is cancelled or the process is signalled.
func Run(ctx context.Context) error {
	if err := os.MkdirAll(config.Dir(), 0o755); err != nil {
		return err
	}
	ln, err := listen(SocketPath())
	if err != nil {
		return err
	}
	defer ln.Close()
	defer os.Remove(SocketPath())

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
				d.svc.Servers.StopAll()
				return nil
			}
			return err
		}
		go d.serve(conn)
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
	mu  sync.Mutex
	cfg *config.Config
	svc *core.Service
}

func openDaemon() (*daemon, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	st, err := store.Open(config.Dir())
	if err != nil {
		return nil, err
	}
	return &daemon{cfg: cfg, svc: core.New(cfg, st, nopPrompt{})}, nil
}

func (d *daemon) close() {
	if d.svc != nil {
		d.svc.Close()
	}
}

func (d *daemon) serve(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Minute))

	var req Request
	if err := json.NewDecoder(conn).Decode(&req); err != nil {
		writeReply(conn, Reply{Error: err.Error()})
		return
	}
	data, err := d.handle(req)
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
	if err := d.svc.Store.Reload(); err != nil {
		return err
	}
	if d.svc.Servers == nil {
		return errors.New("server list is unavailable")
	}
	return d.svc.Servers.Reload()
}

func (d *daemon) handle(req Request) (any, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.reload(); err != nil {
		return nil, err
	}
	m := d.svc.Servers
	if m == nil {
		return nil, d.svc.ServersErr
	}

	switch req.Op {
	case "ping":
		return map[string]any{"ok": true}, nil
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
		if err := m.Install(context.Background(), req.ID, req.Validate, nil); err != nil {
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
	created, err := d.svc.Servers.Create(in)
	if err != nil {
		return Status{}, err
	}
	return d.status(created.ID, false, 0)
}

func (d *daemon) statuses(console bool, lines int) []Status {
	var out []Status
	for _, in := range d.svc.Servers.Instances() {
		st, err := d.status(in.ID, console, lines)
		if err != nil {
			continue
		}
		out = append(out, st)
	}
	return out
}

func (d *daemon) status(id string, console bool, lines int) (Status, error) {
	in, ok := d.svc.Servers.Get(id)
	if !ok {
		return Status{}, fmt.Errorf("unknown server %q", id)
	}
	r := d.svc.Servers.Runner(id)
	st := Status{
		Instance:  in,
		Installed: in.Installed(),
		State:     r.State().String(),
		PID:       r.PID(),
		Command:   in.CommandLine(d.cfg.SteamAccountToken, d.cfg.ServerWrapper),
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
	if c, err := Connect(); err == nil {
		return c, nil
	}
	if err := startProcess(); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(5 * time.Second)
	var last error
	for time.Now().Before(deadline) {
		c, err := Connect()
		if err == nil {
			return c, nil
		}
		last = err
		time.Sleep(50 * time.Millisecond)
	}
	if last == nil {
		last = errors.New("serverd did not start")
	}
	return nil, last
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
	conn, err := net.DialTimeout("unix", c.path, time.Second)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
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
	raw, err := c.Call(req)
	if err != nil {
		return err
	}
	if dest == nil || len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, dest)
}
