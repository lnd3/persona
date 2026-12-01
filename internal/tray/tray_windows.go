package tray

import (
	"syscall"
	"unsafe"
)

func available() bool { return true }

var (
	user32         = syscall.NewLazyDLL("user32.dll")
	procMessageBox = user32.NewProc("MessageBoxW")
)

const (
	mbOK          = 0x0
	mbIconWarning = 0x30
)

func alert(title, msg string) {
	t, err1 := syscall.UTF16PtrFromString(title)
	m, err2 := syscall.UTF16PtrFromString(msg)
	if err1 != nil || err2 != nil {
		return
	}
	procMessageBox.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), mbOK|mbIconWarning)
}

// notify shows a message box, from its own goroutine since it waits
// for OK: a claim that could hand the identity to someone else is worth
// interrupting for.
func notify(title, msg string) bool {
	go alert(title, msg)
	return true
}
