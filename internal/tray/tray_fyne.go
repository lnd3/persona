//go:build windows || linux

package tray

import (
	"log"
	"runtime"
	"sync"

	"fyne.io/systray"
)

var (
	mu      sync.Mutex
	running bool
)

func run(m Menu) bool {
	if !available() {
		return false
	}
	mu.Lock()
	running = true
	mu.Unlock()
	systray.Run(func() {
		if runtime.GOOS == "windows" {
			systray.SetIcon(iconICO)
		} else {
			systray.SetIcon(iconPNG)
		}
		systray.SetTitle("persona")
		log.Printf("tray: icon set up")
		systray.SetTooltip(m.Tooltip)
		open := systray.AddMenuItem("Open persona", "Open persona in your browser")
		check := systray.AddMenuItem("Check for revocation claims", "Look for claims about your keys now")
		lock := systray.AddMenuItem("Lock", "Lock the key now")
		systray.AddSeparator()
		quit := systray.AddMenuItem("Quit", "Stop persona")
		// A left click opens the page too, where the platform supports it.
		systray.SetOnTapped(func() { m.Open() })
		go func() {
			for {
				select {
				case <-open.ClickedCh:
					m.Open()
				case <-check.ClickedCh:
					go m.Check()
				case <-lock.ClickedCh:
					m.Lock()
				case <-quit.ClickedCh:
					m.Quit()
					return
				}
			}
		}()
	}, func() {})
	return true
}

func stop() {
	mu.Lock()
	r := running
	running = false
	mu.Unlock()
	if r {
		systray.Quit()
	}
}

func setTooltip(t string) {
	mu.Lock()
	r := running
	mu.Unlock()
	if r {
		systray.SetTooltip(t)
	}
}
