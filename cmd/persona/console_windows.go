package main

// Ported from notevault's cmd/notevault/console_windows.go (2026-12-01).

// The Windows build is windowless (-H=windowsgui, hearth steering
// 2026-11-29), so a start from the shortcut, at login or by hearth
// makes no console window, and there is no window to hide. (Hiding its
// own console at startup, as notevault once did, looks like malware to
// Microsoft Defender's machine-learning guesses.)
//
// A windowless program starts with no stdin, stdout or stderr.
// setupConsole gives them back:
//   - Started from a terminal (cmd or PowerShell, normally through
//     hearth's persona.cmd on the PATH, which waits for persona to
//     finish): attach to that terminal's console, so output shows there
//     and passphrases are read from it. Redirected handles (a pipe or a
//     file) are kept as they are.
//   - Otherwise (shortcut, login, hearth): stdout and stderr go to the
//     null device; the server logs to persona.log in the vault
//     folder, and a failed start shows a message box (internal/tray).
//
// Run directly as persona.exe from an interactive cmd (not through
// the .cmd), cmd doesn't wait: the prompt comes back at once and the
// output prints after it, as for any windowed program.
// A console build (go build without -H=windowsgui) already has a
// console, and setupConsole changes nothing.

import (
	"os"
	"syscall"
)

const attachParentProcess = ^uint32(0) // ATTACH_PARENT_PROCESS, (DWORD)-1

var (
	kernel32          = syscall.NewLazyDLL("kernel32.dll")
	procAttachConsole = kernel32.NewProc("AttachConsole")
	procGetConsoleWnd = kernel32.NewProc("GetConsoleWindow")
)

// redirected reports whether f is a pipe or a file someone gave us,
// which is kept as it is.
func redirected(f *os.File) bool {
	if f == nil {
		return false
	}
	t, err := syscall.GetFileType(syscall.Handle(f.Fd()))
	return err == nil && (t == syscall.FILE_TYPE_DISK || t == syscall.FILE_TYPE_PIPE)
}

func setupConsole() {
	if hwnd, _, _ := procGetConsoleWnd.Call(); hwnd != 0 {
		return // a console build, or a console we already have
	}
	if r, _, _ := procAttachConsole.Call(uintptr(attachParentProcess)); r != 0 {
		if out, err := os.OpenFile("CONOUT$", os.O_RDWR, 0); err == nil {
			if !redirected(os.Stdout) {
				os.Stdout = out
			}
			if !redirected(os.Stderr) {
				os.Stderr = out
			}
		}
		if !redirected(os.Stdin) {
			if in, err := os.OpenFile("CONIN$", os.O_RDWR, 0); err == nil {
				os.Stdin = in
			}
		}
		return
	}
	// No terminal. Writes to a missing handle fail, and the log's
	// MultiWriter (stderr, then persona.log) stops at the first
	// failure, so give them somewhere harmless to go.
	if null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0); err == nil {
		if !redirected(os.Stdout) {
			os.Stdout = null
		}
		if !redirected(os.Stderr) {
			os.Stderr = null
		}
		if !redirected(os.Stdin) {
			os.Stdin = null
		}
	}
}
