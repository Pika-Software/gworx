package workshop

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestNewSteamworksUsesHelperByDefault(t *testing.T) {
	t.Setenv(steamworksInProcessEnv, "")
	s := NewSteamworks("", t.TempDir())
	if s.inProcess {
		t.Fatal("parent Steamworks must not initialise the Steam API in-process")
	}
	if s.Initialized() {
		t.Fatal("parent Steamworks must not report the library as loaded")
	}
}

func TestNewSteamworksInProcessWhenHelperEnvSet(t *testing.T) {
	t.Setenv(steamworksInProcessEnv, "1")
	s := NewSteamworks("", t.TempDir())
	if !s.inProcess {
		t.Fatal("helper process must talk to Steam directly")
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

func TestHelperEnvMarksChildAndDropsSteamIdentity(t *testing.T) {
	t.Setenv("SteamAppId", "4000")
	t.Setenv("SteamGameId", "4000")
	t.Setenv(steamworksInProcessEnv, "")
	env := helperEnv()
	got := map[string]string{}
	for _, e := range env {
		k, v, ok := strings.Cut(e, "=")
		if ok {
			got[k] = v
		}
	}
	if got[steamworksInProcessEnv] != "1" {
		t.Fatalf("%s = %q, want 1", steamworksInProcessEnv, got[steamworksInProcessEnv])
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
