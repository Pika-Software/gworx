package workshop

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// SteamworksHelperCmd is the hidden CLI command that talks to Steam.
const SteamworksHelperCmd = "steamworks-helper"

type helperRequest struct {
	Op          string         `json:"op"`
	LibPath     string         `json:"lib_path,omitempty"`
	StagingDir  string         `json:"staging_dir,omitempty"`
	ID          uint64         `json:"id,omitempty"`
	IDs         []uint64       `json:"ids,omitempty"`
	Upload      *UploadRequest `json:"upload,omitempty"`
	CancelOnEOF bool           `json:"cancel_on_eof,omitempty"`
}

type helperEvent struct {
	Log      string            `json:"log,omitempty"`
	Progress *float64          `json:"progress,omitempty"`
	Error    string            `json:"error,omitempty"`
	Done     bool              `json:"done,omitempty"`
	Path     string            `json:"path,omitempty"`
	ItemID   uint64            `json:"item_id,omitempty"`
	Items    []Item            `json:"items,omitempty"`
	URLs     map[string]string `json:"urls,omitempty"`
	User     string            `json:"user,omitempty"`
	Library  string            `json:"library,omitempty"`
}

// RunSteamworksHelper serves one Steamworks request on stdin/stdout and then
// exits, so Steam drops the Garry's Mod "running" state with this process.
func RunSteamworksHelper(in io.Reader, out io.Writer) error {
	var req helperRequest
	if err := json.NewDecoder(in).Decode(&req); err != nil {
		return fmt.Errorf("steamworks helper: %w", err)
	}

	enc := json.NewEncoder(out)
	write := func(ev helperEvent) {
		_ = enc.Encode(ev)
	}
	log := func(msg string) { write(helperEvent{Log: msg}) }
	progress := func(f float64) { write(helperEvent{Progress: &f}) }

	s := NewSteamworks(req.LibPath, req.StagingDir)
	s.inProcess = true

	ctx := context.Background()
	if req.CancelOnEOF {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		go func() {
			// The parent closes the pipe when the operation is cancelled or it exits.
			_, _ = io.Copy(io.Discard, in)
			cancel()
		}()
	}

	var ev helperEvent
	var err error
	switch req.Op {
	case "download":
		ev.Path, err = s.Download(ctx, req.ID, log, progress)
	case "upload":
		if req.Upload == nil {
			err = errors.New("upload request is missing")
			break
		}
		ev.ItemID, err = s.Upload(ctx, *req.Upload, log, progress)
	case "delete":
		err = s.Delete(ctx, req.ID, log)
	case "list":
		ev.Items, err = s.ListPublished(ctx, log)
	case "previews":
		var urls map[uint64]string
		urls, err = s.PreviewURLs(ctx, req.IDs)
		if err == nil {
			ev.URLs = make(map[string]string, len(urls))
			for id, u := range urls {
				ev.URLs[strconv.FormatUint(id, 10)] = u
			}
		}
	default:
		err = fmt.Errorf("unknown steamworks helper op %q", req.Op)
	}

	ev.User = s.CurrentUser()
	ev.Library = s.Library()
	s.Close()
	ev.Done = true
	if err != nil {
		ev.Error = err.Error()
	}
	write(ev)
	// Operation errors travel in the JSON event so the parent can report them
	// once. A non-nil return is reserved for protocol failures.
	return nil
}

func (s *Steamworks) remoteDownload(ctx context.Context, id uint64, log Logger, progress Progress) (string, error) {
	ev, err := s.remote(ctx, helperRequest{Op: "download", ID: id}, log, progress)
	if err != nil {
		return "", err
	}
	return ev.Path, nil
}

func (s *Steamworks) remoteUpload(ctx context.Context, req UploadRequest, log Logger, progress Progress) (uint64, error) {
	ev, err := s.remote(ctx, helperRequest{Op: "upload", Upload: &req}, log, progress)
	if err != nil {
		return 0, err
	}
	return ev.ItemID, nil
}

func (s *Steamworks) remoteDelete(ctx context.Context, id uint64, log Logger) error {
	_, err := s.remote(ctx, helperRequest{Op: "delete", ID: id}, log, nil)
	return err
}

func (s *Steamworks) remoteListPublished(ctx context.Context, log Logger) ([]Item, error) {
	ev, err := s.remote(ctx, helperRequest{Op: "list"}, log, nil)
	if err != nil {
		return nil, err
	}
	return ev.Items, nil
}

func (s *Steamworks) remotePreviewURLs(ctx context.Context, ids []uint64) (map[uint64]string, error) {
	out := map[uint64]string{}
	if len(ids) == 0 {
		return out, nil
	}
	ev, err := s.remote(ctx, helperRequest{Op: "previews", IDs: ids}, nopLog, nil)
	if err != nil {
		return out, err
	}
	for id, u := range ev.URLs {
		n, convErr := strconv.ParseUint(id, 10, 64)
		if convErr != nil || u == "" {
			continue
		}
		out[n] = u
	}
	return out, nil
}

func (s *Steamworks) remote(ctx context.Context, req helperRequest, log Logger, progress Progress) (helperEvent, error) {
	if log == nil {
		log = nopLog
	}
	if progress == nil {
		progress = nopProgress
	}

	s.remoteMu.Lock()
	defer s.remoteMu.Unlock()

	s.mu.Lock()
	req.LibPath = s.libPath
	req.StagingDir = s.StagingDir
	s.mu.Unlock()
	req.CancelOnEOF = true

	exe, err := os.Executable()
	if err != nil {
		return helperEvent{}, err
	}
	cmd := exec.CommandContext(ctx, exe, SteamworksHelperCmd)
	cmd.Env = helperEnv()
	helperSysProcAttr(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return helperEvent{}, err
	}
	cmd.Cancel = stdin.Close
	cmd.WaitDelay = 2 * closeTimeout
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return helperEvent{}, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return helperEvent{}, err
	}
	if err := cmd.Start(); err != nil {
		return helperEvent{}, fmt.Errorf("starting steamworks helper: %w", err)
	}

	errCh := make(chan error, 1)
	go func() {
		err := json.NewEncoder(stdin).Encode(req)
		if err != nil {
			_ = stdin.Close()
		}
		errCh <- err
	}()
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line != "" {
				log(line)
			}
		}
	}()

	var result helperEvent
	var helperErr error
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var ev helperEvent
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			helperErr = fmt.Errorf("steamworks helper: %w", err)
			break
		}
		if ev.Log != "" {
			log(ev.Log)
		}
		if ev.Progress != nil {
			progress(*ev.Progress)
		}
		if ev.Done {
			result = ev
			if ev.Error != "" {
				helperErr = errors.New(ev.Error)
			}
			break
		}
	}
	_ = stdin.Close()
	if err := <-errCh; err != nil && helperErr == nil {
		helperErr = fmt.Errorf("steamworks helper: %w", err)
	}
	waitErr := cmd.Wait()
	if ctxErr := ctx.Err(); ctxErr != nil && (!result.Done || result.Error == context.Canceled.Error()) {
		helperErr = ctxErr
	} else if helperErr == nil && !result.Done {
		switch {
		case sc.Err() != nil:
			helperErr = fmt.Errorf("steamworks helper: %w", sc.Err())
		case waitErr != nil:
			helperErr = fmt.Errorf("steamworks helper: %w", waitErr)
		default:
			helperErr = errors.New("steamworks helper exited without a result")
		}
	}
	if result.User != "" || result.Library != "" {
		s.mu.Lock()
		if result.User != "" {
			s.persona = result.User
		}
		if result.Library != "" {
			s.loaded = result.Library
		}
		s.mu.Unlock()
	}
	return result, helperErr
}

func helperEnv() []string {
	env := os.Environ()
	out := make([]string, 0, len(env))
	for _, e := range env {
		name, _, _ := strings.Cut(e, "=")
		if strings.EqualFold(name, "SteamAppId") || strings.EqualFold(name, "SteamGameId") {
			continue
		}
		out = append(out, e)
	}
	return out
}
