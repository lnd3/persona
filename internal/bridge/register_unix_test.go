//go:build linux

package bridge

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUnregisterLinux(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", cfg)
	// What v0.1.4 left: a manifest in two browsers' folders, next to
	// another host's manifest that must stay.
	for _, b := range []string{"chromium", filepath.Join("BraveSoftware", "Brave-Browser")} {
		d := filepath.Join(cfg, b, "NativeMessagingHosts")
		os.MkdirAll(d, 0o755)
		os.WriteFile(filepath.Join(d, fileName), []byte("{}"), 0o644)
		os.WriteFile(filepath.Join(d, "other.host.json"), []byte("{}"), 0o644)
	}
	removed, err := Unregister()
	if err != nil || len(removed) != 2 {
		t.Fatalf("unregister: %v %v", removed, err)
	}
	if _, err := os.Stat(filepath.Join(cfg, "chromium", "NativeMessagingHosts", "other.host.json")); err != nil {
		t.Fatal("removed another host's manifest")
	}
	if _, err := os.Stat(filepath.Join(cfg, "google-chrome")); !os.IsNotExist(err) {
		t.Fatal("made a folder for a browser that isn't installed")
	}
	if removed, err := Unregister(); len(removed) != 0 || err != nil {
		t.Fatalf("second unregister: %v %v", removed, err)
	}
}
