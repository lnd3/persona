//go:build windows

package bridge

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows/registry"
)

// On Windows v0.1.4 wrote a registry value under HKEY_CURRENT_USER
// naming the manifest file.

// registryKeys are the per-user keys v0.1.4 created (Chrome,
// Chromium, Edge, Brave, Vivaldi).
var registryKeys = []string{
	`Software\Google\Chrome\NativeMessagingHosts\` + Name,
	`Software\Chromium\NativeMessagingHosts\` + Name,
	`Software\Microsoft\Edge\NativeMessagingHosts\` + Name,
	`Software\BraveSoftware\Brave-Browser\NativeMessagingHosts\` + Name,
	`Software\Vivaldi\NativeMessagingHosts\` + Name,
}

// manifestDir is where v0.1.4 kept the manifest file.
func manifestDir() (string, error) {
	cfg, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cfg, "persona"), nil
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
