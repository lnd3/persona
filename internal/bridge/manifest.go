package bridge

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// Manifest is the native messaging host manifest the browser reads.
type Manifest struct {
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	Path           string   `json:"path"`
	Type           string   `json:"type"`
	AllowedOrigins []string `json:"allowed_origins"`
}

// NewManifest describes the host at exe (an absolute path).
func NewManifest(exe string) Manifest {
	return Manifest{Name: Name, Description: "persona: sign with the key in the persona app", Path: exe,
		Type: "stdio", AllowedOrigins: Origins}
}

// FileName is the manifest's file name in a browser's folder.
const FileName = Name + ".json"

// WriteManifest writes m into dir (creating dir), replacing an older
// one, and returns the file's path.
func WriteManifest(dir string, m Manifest) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, FileName)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return path, nil
}

// browserDirs lists, for each browser the user has, the folder its
// per-user native messaging manifests go in. A browser counts as
// installed when its own profile folder (base) exists; nothing is
// created for browsers that aren't there.
func browserDirs(bases []string) []string {
	var out []string
	for _, base := range bases {
		if st, err := os.Stat(base); err == nil && st.IsDir() {
			out = append(out, filepath.Join(base, "NativeMessagingHosts"))
		}
	}
	return out
}

// removeManifests deletes the manifest from every folder in dirs.
func removeManifests(dirs []string) ([]string, error) {
	var removed []string
	var errs []error
	for _, d := range dirs {
		p := filepath.Join(d, FileName)
		err := os.Remove(p)
		switch {
		case err == nil:
			removed = append(removed, p)
		case !errors.Is(err, os.ErrNotExist):
			errs = append(errs, err)
		}
	}
	return removed, errors.Join(errs...)
}
