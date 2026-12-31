package config

import (
	"path/filepath"
	"testing"
)

func TestConcurrentSettingChanges(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	load := func() *Config {
		c := defaults()
		c.path = path
		if err := c.Reload(); err != nil {
			t.Fatal(err)
		}
		return c
	}
	first := defaults()
	first.path = path
	if err := first.Save(); err != nil {
		t.Fatal(err)
	}
	second := load()
	first.DefaultIgnore[0] = "changed"
	second.AutoExtract = false
	done := make(chan error, 2)
	go func() { done <- first.Save() }()
	go func() { done <- second.Save() }()
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	got := load()
	if got.AutoExtract || got.DefaultIgnore[0] != "changed" {
		t.Fatalf("lost changes: %+v", got.Settings)
	}
}
