package main

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
)

// browse opens url in the user's browser.
func browse(url string) error {
	var cands [][]string
	switch runtime.GOOS {
	case "windows":
		cands = [][]string{{"rundll32", "url.dll,FileProtocolHandler", url}}
	case "darwin":
		cands = [][]string{{"open", url}}
	default:
		if os.Getenv("WSL_DISTRO_NAME") != "" {
			cands = append(cands, []string{"wslview", url}, []string{"cmd.exe", "/c", "start", "", url})
		}
		cands = append(cands, []string{"xdg-open", url})
	}
	for _, c := range cands {
		if _, err := exec.LookPath(c[0]); err != nil {
			continue
		}
		if exec.Command(c[0], c[1:]...).Start() == nil {
			return nil
		}
	}
	return errors.New("no browser found")
}
