// Package bridge removes what persona v0.1.4 registered for the
// discontinued browser extension (A020): a native messaging host
// manifest, network.solemn.persona, in each Chromium-family browser's
// per-user folder (on Windows, registry keys under HKEY_CURRENT_USER
// naming a manifest file in persona's config folder).
//
// The app calls Unregister on every start, so anyone who ran v0.1.4 is
// left clean. It's cheap: a handful of file removals that usually find
// nothing. It can go once v0.1.4 is long gone.
package bridge

import (
	"errors"
	"os"
	"path/filepath"
)

// Name is the host v0.1.4 registered.
const Name = "network.solemn.persona"

// fileName is its manifest's file name.
const fileName = Name + ".json"

// removeManifests deletes the manifest from every folder in dirs.
func removeManifests(dirs []string) ([]string, error) {
	var removed []string
	var errs []error
	for _, d := range dirs {
		p := filepath.Join(d, fileName)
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
