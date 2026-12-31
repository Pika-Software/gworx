package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/Pika-Software/gworx/internal/fsutil"
	"github.com/Pika-Software/gworx/internal/workshop"
)

// Settings are the global values needed to install and start servers.
type Settings struct {
	SteamCMD *workshop.SteamCMD
	Token    string // Steam Game Server Account Token
	Wrapper  string // launch wrapper, e.g. "steam-run"
}

// Manager stores instances and their runners.
type Manager struct {
	mu        sync.Mutex
	path      string
	instances []Instance
	runners   map[string]*Runner

	// Settings returns the current global settings.
	Settings func() Settings
}

// Open loads <dir>/servers.json.
func Open(dir string, settings func() Settings) (*Manager, error) {
	m := &Manager{path: filepath.Join(dir, "servers.json"), runners: map[string]*Runner{}, Settings: settings}
	raw, err := os.ReadFile(m.path)
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	} else if err != nil {
		return m, err
	}
	if err := json.Unmarshal(raw, &m.instances); err != nil {
		m.instances = nil
		return m, fsutil.SetAsideDamaged(m.path, err)
	}
	return m, nil
}

// Reload replaces the instance list with the current servers.json and keeps runners.
func (m *Manager) Reload() error {
	raw, err := os.ReadFile(m.path)
	var instances []Instance
	if errors.Is(err, os.ErrNotExist) {
		instances = nil
	} else if err != nil {
		return err
	} else if err := json.Unmarshal(raw, &instances); err != nil {
		return err
	}

	m.mu.Lock()
	m.instances = instances
	m.mu.Unlock()
	return nil
}

func (m *Manager) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(m.path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(m.instances, "", "\t")
	if err != nil {
		return err
	}
	tmp := m.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, m.path)
}

// Instances returns all instances in creation order.
func (m *Manager) Instances() []Instance {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.instances)
}

func (m *Manager) Get(id string) (Instance, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, in := range m.instances {
		if in.ID == id {
			return in, true
		}
	}
	return Instance{}, false
}

var idRe = regexp.MustCompile(`[^a-z0-9]+`)

// Resolve existing ancestors even when the new install directory is missing.
func resolveDir(dir string) (string, error) {
	resolved, err := filepath.EvalSymlinks(dir)
	if !errors.Is(err, os.ErrNotExist) || filepath.Dir(dir) == dir {
		return resolved, err
	}
	parent, err := resolveDir(filepath.Dir(dir))
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(dir)), nil
}

func containsDir(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && filepath.IsLocal(rel)
}

func (m *Manager) checkUniqueLocked(in Instance) error {
	dir, err := resolveDir(in.Dir)
	if err != nil {
		return err
	}
	for _, other := range m.instances {
		if other.ID == in.ID {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(other.Name), strings.TrimSpace(in.Name)) {
			return fmt.Errorf("a server named %q already exists", in.Name)
		}
		otherDir, err := resolveDir(other.Dir)
		if err != nil {
			return err
		}
		if containsDir(dir, otherDir) || containsDir(otherDir, dir) || containsDir(in.Dir, other.Dir) || containsDir(other.Dir, in.Dir) {
			return fmt.Errorf("server %q uses an overlapping folder %s", other.Name, other.Dir)
		}
	}
	return nil
}

// Create adds a new instance and returns it with its ID set.
func (m *Manager) Create(in Instance) (Instance, error) {
	if err := in.Validate(); err != nil {
		return in, err
	}
	abs, err := filepath.Abs(in.Dir)
	if err != nil {
		return in, err
	}
	in.Dir = abs
	in.ID = ""

	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.checkUniqueLocked(in); err != nil {
		return in, err
	}

	base := strings.Trim(idRe.ReplaceAllString(strings.ToLower(in.Name), "-"), "-")
	if base == "" {
		base = "server"
	}
	in.ID = base
	for n := 2; slices.ContainsFunc(m.instances, func(x Instance) bool { return x.ID == in.ID }); n++ {
		in.ID = fmt.Sprintf("%s-%d", base, n)
	}

	m.instances = append(m.instances, in)
	return in, m.saveLocked()
}

// Update replaces the stored instance with the same ID.
func (m *Manager) Update(in Instance) error {
	if err := in.Validate(); err != nil {
		return err
	}
	abs, err := filepath.Abs(in.Dir)
	if err != nil {
		return err
	}
	in.Dir = abs

	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.checkUniqueLocked(in); err != nil {
		return err
	}
	for i := range m.instances {
		if m.instances[i].ID == in.ID {
			m.instances[i] = in
			return m.saveLocked()
		}
	}
	return fmt.Errorf("unknown server %q", in.ID)
}

// Delete removes an instance (it must be stopped). With files, its folder is deleted too.
func (m *Manager) Delete(id string, files bool) error {
	if st := m.Runner(id).State(); st != Stopped {
		return fmt.Errorf("stop the server first (it is %s)", strings.ToLower(st.String()))
	}

	in, ok := m.Get(id)
	if !ok {
		return fmt.Errorf("unknown server %q", id)
	}
	if files {
		if err := checkServerDir(in); err != nil {
			return err
		}
	}

	m.mu.Lock()
	if files {
		if err := m.checkUniqueLocked(in); err != nil {
			m.mu.Unlock()
			return err
		}
	}
	dir := in.Dir
	m.instances = slices.DeleteFunc(m.instances, func(x Instance) bool { return x.ID == id })
	delete(m.runners, id)
	err := m.saveLocked()
	m.mu.Unlock()

	if err == nil && files && dir != "" {
		err = os.RemoveAll(dir)
	}
	return err
}

// checkServerDir refuses to delete folders that don't look like a dedicated
// server install (e.g. an existing folder picked as the location by mistake).
func checkServerDir(in Instance) error {
	dir := filepath.Clean(in.Dir)
	if home, err := os.UserHomeDir(); err == nil && dir == filepath.Clean(home) {
		return fmt.Errorf("refusing to delete your home folder %s", dir)
	}
	if filepath.Dir(dir) == dir {
		return fmt.Errorf("refusing to delete %s", dir)
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) || (err == nil && len(entries) == 0) {
		return nil
	} else if err != nil {
		return err
	}
	if in.Installed() {
		return nil
	}
	if st, err := os.Stat(filepath.Join(dir, "garrysmod")); err == nil && st.IsDir() {
		return nil
	}
	return fmt.Errorf("refusing to delete %s: it doesn't look like a Garry's Mod server folder (no srcds or garrysmod/ inside); remove the server without deleting files, then delete the folder yourself", dir)
}

// Runner returns the runner of an instance, creating it on first use.
func (m *Manager) Runner(id string) *Runner {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runners[id]
	if !ok {
		r = &Runner{}
		m.runners[id] = r
	}
	return r
}

// Start launches an instance after checking that no running instance uses its port.
func (m *Manager) Start(id string) error {
	in, ok := m.Get(id)
	if !ok {
		return fmt.Errorf("unknown server %q", id)
	}
	for _, other := range m.Instances() {
		if other.ID != id && other.Port == in.Port && m.Runner(other.ID).State() != Stopped {
			return fmt.Errorf("port %d is already used by running server %q", in.Port, other.Name)
		}
	}
	if _, err := in.launcher(); err != nil {
		return err
	}
	if err := portFree(in.Port); err != nil {
		return err
	}
	s := m.Settings()
	return m.Runner(id).start(in, s.Token, s.Wrapper)
}

func portFree(port int) error {
	addr := net.JoinHostPort("", strconv.Itoa(port))
	tcp, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("port %d is already in use", port)
	}
	tcp.Close()
	udp, err := net.ListenPacket("udp", addr)
	if err != nil {
		return fmt.Errorf("port %d is already in use", port)
	}
	udp.Close()
	return nil
}

// Restart stops (if needed) and starts the instance again.
func (m *Manager) Restart(id string) error {
	r := m.Runner(id)
	if err := r.Stop(); err != nil {
		return err
	}
	r.Wait()
	return m.Start(id)
}

// BeginInstall reserves the runner and returns the install operation. The caller
// must run the returned function, which releases the reservation on completion.
func (m *Manager) BeginInstall(ctx context.Context, id string, validate bool) (func() error, error) {
	in, ok := m.Get(id)
	if !ok {
		return nil, fmt.Errorf("unknown server %q", id)
	}
	r := m.Runner(id)

	r.mu.Lock()
	if r.state != Stopped {
		st := r.state
		r.mu.Unlock()
		return nil, fmt.Errorf("stop the server first (it is %s)", strings.ToLower(st.String()))
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	r.state = Installing
	r.installCancel = cancel
	r.installProgress = -1
	r.exited = done
	r.mu.Unlock()
	steamcmd := m.Settings().SteamCMD

	return func() error {
		defer func() {
			cancel()
			r.mu.Lock()
			r.installCancel = nil
			r.state = Stopped
			close(done)
			r.mu.Unlock()
		}()
		if err := os.MkdirAll(in.Dir, 0o755); err != nil {
			return err
		}

		branch := in.Branch
		if branch == "" {
			branch = "public"
		}
		r.Print(fmt.Sprintf("* Installing Garry's Mod Dedicated Server (%s branch) into %s", branch, in.Dir))
		err := steamcmd.AppUpdate(ctx, in.Dir, AppID, branch, validate, r.Print, func(fraction float64) {
			r.mu.Lock()
			r.installProgress = fraction
			r.mu.Unlock()
		})
		if ctx.Err() != nil {
			r.Print("* Install cancelled")
			return ctx.Err()
		}
		if err != nil {
			r.Print("* Install failed: " + err.Error())
			return err
		}
		r.Print("* Server files are up to date")
		return nil
	}, nil
}

// StopAll stops every running instance in parallel.
func (m *Manager) StopAll() {
	var wg sync.WaitGroup
	for _, in := range m.Instances() {
		r := m.Runner(in.ID)
		if r.State() == Stopped {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.Stop()
			r.Wait()
		}()
	}
	wg.Wait()
}
