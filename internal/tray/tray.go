// Package tray is persona's tray icon (menu-bar icon on macOS): one
// click to open the web UI, check for revocation claims, lock the key
// or quit, and a visible sign that persona is running. It lives in the
// same binary, not a second process. Ported from notevault's
// internal/tray (itself from cindertunnel's), 2026-12-01.
//
// Backends: fyne.io/systray on Windows and Linux, both pure Go (Linux
// talks StatusNotifierItem over D-Bus); on macOS, purego's Objective-C
// bridge, since every cgo tray needs Apple's SDK and persona builds
// with CGO_ENABLED=0. Elsewhere there's no tray.
//
// Run must be called from the main goroutine: the package locks it to
// the main OS thread, which macOS requires for anything AppKit.
package tray

import (
	_ "embed"
	"runtime"
)

//go:embed icon.png
var iconPNG []byte

//go:embed icon.ico
var iconICO []byte

// Menu is what the tray offers. Quit must end the program's work; the
// tray closes itself afterwards through Stop.
type Menu struct {
	Tooltip string
	Open    func()
	Check   func()
	Lock    func()
	Quit    func()
}

func init() { runtime.LockOSThread() }

// Run shows the icon and blocks until Stop. It returns false at once,
// showing nothing, when this machine has no tray to show it in.
func Run(m Menu) bool { return run(m) }

// Stop removes the icon and makes Run return. Safe to call when Run
// isn't running or returned false.
func Stop() { stop() }

// SetTooltip changes the icon's tooltip, e.g. to say there's an alert.
// Not on macOS, where the menu-bar item's tooltip is set once.
func SetTooltip(t string) { setTooltip(t) }

// Notify shows a desktop notification: a notification bubble on Linux
// and macOS, a message box on Windows. It returns false if it couldn't;
// the caller also shows the message in the web UI.
func Notify(title, msg string) bool { return notify(title, msg) }

// Alert shows msg where someone will see it when persona was started
// from a shortcut or at login, with no terminal: a message box on
// Windows. Elsewhere it does nothing; the caller prints msg as well.
func Alert(title, msg string) { alert(title, msg) }
