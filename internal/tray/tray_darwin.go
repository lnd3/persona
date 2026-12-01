package tray

// The macOS menu-bar icon, through purego's Objective-C bridge rather
// than cgo (see tray.go). Ported from cindertunnel's tray_darwin.go,
// which, like this, has been cross-compiled but not run on a Mac.

import (
	"os/exec"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego/objc"
)

var (
	classNSApplication = objc.GetClass("NSApplication")
	classNSStatusBar   = objc.GetClass("NSStatusBar")
	classNSMenu        = objc.GetClass("NSMenu")
	classNSMenuItem    = objc.GetClass("NSMenuItem")
	classNSString      = objc.GetClass("NSString")
	classNSImage       = objc.GetClass("NSImage")
	classNSData        = objc.GetClass("NSData")
	classNSObject      = objc.GetClass("NSObject")

	selSharedApplication    = objc.RegisterName("sharedApplication")
	selSetActivationPolicy  = objc.RegisterName("setActivationPolicy:")
	selRun                  = objc.RegisterName("run")
	selTerminate            = objc.RegisterName("terminate:")
	selPerformOnMain        = objc.RegisterName("performSelectorOnMainThread:withObject:waitUntilDone:")
	selSystemStatusBar      = objc.RegisterName("systemStatusBar")
	selStatusItemWithLength = objc.RegisterName("statusItemWithLength:")
	selButton               = objc.RegisterName("button")
	selSetImage             = objc.RegisterName("setImage:")
	selSetToolTip           = objc.RegisterName("setToolTip:")
	selSetMenu              = objc.RegisterName("setMenu:")
	selAlloc                = objc.RegisterName("alloc")
	selInit                 = objc.RegisterName("init")
	selAddItemWithTitle     = objc.RegisterName("addItemWithTitle:action:keyEquivalent:")
	selAddItem              = objc.RegisterName("addItem:")
	selSeparatorItem        = objc.RegisterName("separatorItem")
	selSetTarget            = objc.RegisterName("setTarget:")
	selStringWithUTF8String = objc.RegisterName("stringWithUTF8String:")
	selDataWithBytesLength  = objc.RegisterName("dataWithBytes:length:")
	selInitWithData         = objc.RegisterName("initWithData:")
	selSetSize              = objc.RegisterName("setSize:")

	selOpen  = objc.RegisterName("personaOpen:")
	selCheck = objc.RegisterName("personaCheck:")
	selLock  = objc.RegisterName("personaLock:")
	selQuit  = objc.RegisterName("personaQuit:")
)

const (
	activationPolicyAccessory = 1  // no Dock icon: the menu-bar icon is the whole UI
	variableStatusItemLength  = -1 // size the item to its icon
)

type nsSize struct{ W, H float64 }

var (
	menu    Menu // set before NSApp run, read by the actions
	mu      sync.Mutex
	running bool
)

func nsString(s string) objc.ID {
	return objc.Send[objc.ID](objc.ID(classNSString), selStringWithUTF8String, s)
}

// Actions are Objective-C methods: - (void)action:(id)sender.
func openAction(self objc.ID, cmd objc.SEL, sender objc.ID)  { menu.Open() }
func checkAction(self objc.ID, cmd objc.SEL, sender objc.ID) { go menu.Check() }
func lockAction(self objc.ID, cmd objc.SEL, sender objc.ID)  { menu.Lock() }
func quitAction(self objc.ID, cmd objc.SEL, sender objc.ID)  { go menu.Quit() }

func available() bool { return true }

func run(m Menu) bool {
	menu = m
	target, err := objc.RegisterClass("PersonaTrayTarget", classNSObject, nil, nil, []objc.MethodDef{
		{Cmd: selOpen, Fn: openAction},
		{Cmd: selCheck, Fn: checkAction},
		{Cmd: selLock, Fn: lockAction},
		{Cmd: selQuit, Fn: quitAction},
	})
	if err != nil {
		return false
	}
	t := objc.ID(target).Send(selAlloc).Send(selInit)

	app := objc.ID(classNSApplication).Send(selSharedApplication)
	app.Send(selSetActivationPolicy, activationPolicyAccessory)

	bar := objc.ID(classNSStatusBar).Send(selSystemStatusBar)
	item := objc.Send[objc.ID](bar, selStatusItemWithLength, float64(variableStatusItemLength))
	button := item.Send(selButton)
	data := objc.Send[objc.ID](objc.ID(classNSData), selDataWithBytesLength, unsafe.Pointer(&iconPNG[0]), uintptr(len(iconPNG)))
	img := objc.Send[objc.ID](objc.ID(classNSImage).Send(selAlloc), selInitWithData, data)
	img.Send(selSetSize, nsSize{18, 18}) // menu-bar size, in points
	button.Send(selSetImage, img)
	button.Send(selSetToolTip, nsString(m.Tooltip))

	mn := objc.ID(classNSMenu).Send(selAlloc).Send(selInit)
	for _, it := range []struct {
		title string
		sel   objc.SEL
	}{{"Open persona", selOpen}, {"Check for revocation claims", selCheck}, {"Lock", selLock}, {"", 0}, {"Quit", selQuit}} {
		if it.sel == 0 {
			mn.Send(selAddItem, objc.ID(classNSMenuItem).Send(selSeparatorItem))
			continue
		}
		mi := objc.Send[objc.ID](mn, selAddItemWithTitle, nsString(it.title), it.sel, nsString(""))
		mi.Send(selSetTarget, t)
	}
	item.Send(selSetMenu, mn)

	mu.Lock()
	running = true
	mu.Unlock()
	app.Send(selRun) // returns only through terminate:, which exits
	return true
}

// stop ends the process through AppKit's terminate:, on the main
// thread. The caller has already shut the server down.
func stop() {
	mu.Lock()
	r := running
	mu.Unlock()
	if !r {
		return
	}
	app := objc.ID(classNSApplication).Send(selSharedApplication)
	app.Send(selPerformOnMain, selTerminate, objc.ID(0), false)
}

func alert(string, string) {}

func setTooltip(string) {}

// notify uses osascript, passing the text as arguments rather than
// splicing it into the script.
func notify(title, msg string) bool {
	return exec.Command("osascript", "-e", "on run argv", "-e",
		"display notification (item 2 of argv) with title (item 1 of argv)", "-e", "end run", title, msg).Run() == nil
}
