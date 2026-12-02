//go:build !windows

package bridge

import (
	"os"
	"path/filepath"
	"runtime"
)

// chromiumBases are the profile folders of the Chromium-family browsers
// that read per-user native messaging manifests (Chrome, Chromium,
// Brave, Edge, Vivaldi). Snap and Flatpak browsers can't start native
// hosts at all.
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

// Register writes the host manifest for exe into every installed
// browser's folder and returns where it wrote. With no browser found
// it writes nothing and returns no error.
func Register(exe string) ([]string, error) {
	m := NewManifest(exe)
	var wrote []string
	for _, d := range browserDirs(chromiumBases()) {
		p, err := WriteManifest(d, m)
		if err != nil {
			return wrote, err
		}
		wrote = append(wrote, p)
	}
	return wrote, nil
}

// Unregister removes the host manifest from every browser's folder.
func Unregister() ([]string, error) {
	var dirs []string
	for _, b := range chromiumBases() {
		dirs = append(dirs, filepath.Join(b, "NativeMessagingHosts"))
	}
	return removeManifests(dirs)
}
