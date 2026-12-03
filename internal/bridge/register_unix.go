//go:build !windows

package bridge

import (
	"os"
	"path/filepath"
	"runtime"
)

// chromiumBases are the profile folders of the Chromium-family browsers
// where v0.1.4 wrote its manifest (Chrome, Chromium, Brave, Edge,
// Vivaldi).
func chromiumBases() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	if runtime.GOOS == "darwin" {
		as := filepath.Join(home, "Library", "Application Support")
		return []string{
			filepath.Join(as, "Google", "Chrome"),
			filepath.Join(as, "Google", "Chrome Beta"),
			filepath.Join(as, "Chromium"),
			filepath.Join(as, "BraveSoftware", "Brave-Browser"),
			filepath.Join(as, "Microsoft Edge"),
			filepath.Join(as, "Vivaldi"),
		}
	}
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if cfg == "" {
		cfg = filepath.Join(home, ".config")
	}
	return []string{
		filepath.Join(cfg, "google-chrome"),
		filepath.Join(cfg, "google-chrome-beta"),
		filepath.Join(cfg, "chromium"),
		filepath.Join(cfg, "BraveSoftware", "Brave-Browser"),
		filepath.Join(cfg, "microsoft-edge"),
		filepath.Join(cfg, "vivaldi"),
	}
}

// Unregister removes the v0.1.4 host manifest from every browser's
// folder and returns what it removed.
func Unregister() ([]string, error) {
	var dirs []string
	for _, b := range chromiumBases() {
		dirs = append(dirs, filepath.Join(b, "NativeMessagingHosts"))
	}
	return removeManifests(dirs)
}
