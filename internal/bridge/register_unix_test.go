//go:build linux

package bridge

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRegisterLinux(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", cfg)
	os.MkdirAll(filepath.Join(cfg, "chromium"), 0o755)
	os.MkdirAll(filepath.Join(cfg, "BraveSoftware", "Brave-Browser"), 0o755)
	wrote, err := Register("/usr/bin/persona")
	if err != nil || len(wrote) != 2 {
		t.Fatalf("register: %v %v", wrote, err)
	}
	if _, err := os.Stat(filepath.Join(cfg, "google-chrome")); !os.IsNotExist(err) {
		t.Fatal("made a folder for a browser that isn't installed")
	}
	removed, err := Unregister()
	if err != nil || len(removed) != 2 {
		t.Fatalf("unregister: %v %v", removed, err)
	}
	if removed, _ := Unregister(); len(removed) != 0 {
		t.Fatal("second unregister removed something")
	}
}
