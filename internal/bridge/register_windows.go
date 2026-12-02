//go:build windows

package bridge

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows/registry"
)

// On Windows the browser finds the manifest through a registry value
// under HKEY_CURRENT_USER (no admin rights needed) naming the file.

// registryKeys are the Chromium-family browsers' per-user native
// messaging keys (Chrome, Chromium, Edge, Brave, Vivaldi). Brave and
// Vivaldi also read Chrome's.
var registryKeys = []string{
	`Software\Google\Chrome\NativeMessagingHosts\` + Name,
	`Software\Chromium\NativeMessagingHosts\` + Name,
	`Software\Microsoft\Edge\NativeMessagingHosts\` + Name,
	`Software\BraveSoftware\Brave-Browser\NativeMessagingHosts\` + Name,
	`Software\Vivaldi\NativeMessagingHosts\` + Name,
}

// manifestDir is where the one manifest file lives: persona's own
// per-user folder, which hearth never touches.
func manifestDir() (string, error) {
	cfg, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cfg, "persona"), nil
}

// Register writes the host manifest for exe and points every
// browser's registry key at it.
func Register(exe string) ([]string, error) {
	dir, err := manifestDir()
	if err != nil {
		return nil, err
	}
	path, err := WriteManifest(dir, NewManifest(exe))
	if err != nil {
		return nil, err
	}
	wrote := []string{path}
	for _, k := range registryKeys {
		key, _, err := registry.CreateKey(registry.CURRENT_USER, k, registry.SET_VALUE)
		if err != nil {
			return wrote, err
		}
		err = key.SetStringValue("", path)
		key.Close()
		if err != nil {
			return wrote, err
		}
		wrote = append(wrote, `HKCU\`+k)
	}
	return wrote, nil
}

// Unregister removes the registry keys and the manifest file.
func Unregister() ([]string, error) {
	var removed []string
	var errs []error
	for _, k := range registryKeys {
		err := registry.DeleteKey(registry.CURRENT_USER, k)
		switch {
		case err == nil:
			removed = append(removed, `HKCU\`+k)
		case !errors.Is(err, registry.ErrNotExist):
			errs = append(errs, err)
		}
	}
	if dir, err := manifestDir(); err == nil {
		r, err := removeManifests([]string{dir})
		removed = append(removed, r...)
		errs = append(errs, err)
	}
	return removed, errors.Join(errs...)
}
