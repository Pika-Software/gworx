package workshop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == SteamworksHelperCmd {
		var req helperRequest
		if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil || req.Op != "list" || !req.CancelOnEOF {
			os.Exit(1)
		}
		enc := json.NewEncoder(os.Stdout)
		if err := enc.Encode(helperEvent{Log: "query started"}); err != nil {
			os.Exit(1)
		}
		if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
			os.Exit(1)
		}
		if err := enc.Encode(helperEvent{Log: "shutdown completed"}); err != nil {
			os.Exit(1)
		}
		if err := enc.Encode(helperEvent{Done: true, Error: context.Canceled.Error()}); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestSteamworksCancellationWaitsForHelperCleanup(t *testing.T) {
	t.Setenv("GWORX_STEAMWORKS_INPROCESS", "1")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	s := NewSteamworks("", t.TempDir())
	var cleanedUp atomic.Bool
	_, err := s.ListPublished(ctx, func(line string) {
		switch line {
		case "query started":
			cancel()
		case "shutdown completed":
			cleanedUp.Store(true)
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ListPublished returned %v, want context.Canceled", err)
	}
	if !cleanedUp.Load() {
		t.Fatal("ListPublished returned before the helper completed shutdown")
	}
	if s.Initialized() {
		t.Fatal("parent Steamworks loaded the Steam API")
	}
}

func TestRunSteamworksHelperRejectsUnknownOp(t *testing.T) {
	req, err := json.Marshal(helperRequest{Op: "nope"})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := RunSteamworksHelper(bytes.NewReader(req), &out); err != nil {
		t.Fatal(err)
	}
	var ev helperEvent
	if decErr := json.NewDecoder(&out).Decode(&ev); decErr != nil {
		t.Fatal(decErr)
	}
	if !ev.Done || !strings.Contains(ev.Error, "unknown steamworks helper op") {
		t.Fatalf("event = %+v, want a done error", ev)
	}
}

func TestHelperEnvDropsSteamIdentity(t *testing.T) {
	t.Setenv("SteamAppId", "4000")
	t.Setenv("SteamGameId", "4000")
	env := helperEnv()
	got := map[string]string{}
	for _, e := range env {
		k, v, ok := strings.Cut(e, "=")
		if ok {
			got[k] = v
		}
	}
	if _, ok := got["SteamAppId"]; ok {
		t.Fatal("helper must not inherit SteamAppId")
	}
	if _, ok := got["SteamGameId"]; ok {
		t.Fatal("helper must not inherit SteamGameId")
	}
	if os.Getenv("SteamAppId") != "4000" {
		t.Fatal("parent environment was modified")
	}
}
