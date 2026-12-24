package workshop

import "testing"

func TestPresencePhrasesAreCompleteStatuses(t *testing.T) {
	phrases := []string{
		presenceIdle,
		presenceDownload,
		presenceUpload,
		presenceUpdate,
		presenceDelete,
		presenceList,
		presencePreviews,
	}
	seen := map[string]bool{}
	for _, p := range phrases {
		if p == "" {
			t.Fatal("presence phrase must not be empty")
		}
		if len(p) > 64 {
			t.Fatalf("presence phrase %q is too long for the friends list", p)
		}
		if seen[p] {
			t.Fatalf("duplicate presence phrase %q", p)
		}
		seen[p] = true
	}
	if presenceIdle != "In GWorX" {
		t.Fatalf("idle phrase = %q", presenceIdle)
	}
}

func TestSetPresenceStoresActivity(t *testing.T) {
	s := NewSteamworks("", t.TempDir())
	s.setPresence(presenceDownload)
	s.mu.Lock()
	got := s.presence
	s.mu.Unlock()
	if got != presenceDownload {
		t.Fatalf("presence = %q, want %q", got, presenceDownload)
	}
}
