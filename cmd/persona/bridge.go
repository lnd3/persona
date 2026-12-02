package main

// The browser extension bridge (A020): the browser starts persona as a
// native messaging host, and `persona bridge register|unregister`
// manage the host manifest. The app registers it on every start, so its
// path follows hearth updates.

import (
	"errors"
	"fmt"
	"log"
	"os"

	"github.com/lnd3/persona/internal/bridge"
	"github.com/lnd3/persona/internal/webui"
)

const bridgeUsage = `
Browser extension (one key for the app and the persona signer extension):
  persona bridge register            let the persona signer extension sign with this app's
                                     key (the app does this itself whenever it starts)
  persona bridge unregister          stop that; the extension uses its own keys again
The extension asks you to approve every request, the app must be
unlocked, and the app never signs key revocations or successor claims
for a web page.
`

// nativeHost serves the extension until the browser closes the pipe.
// stdout carries the protocol, so nothing else may be printed there.
func (a *app) nativeHost(origin string) error {
	if !bridge.Allowed(origin) {
		return fmt.Errorf("bridge: %s may not use persona", origin)
	}
	var c common
	dir, err := a.uiDir(&c)
	if err != nil {
		return err
	}
	return bridge.Serve(a.stdin, a.stdout, webui.OwnerApp{Dir: dir})
}

// registerBridge writes the host manifest for this executable. A
// failure is logged, not fatal: the app works without the extension.
// PERSONA_NO_BRIDGE=1 skips it (tests, or someone who doesn't want it).
func registerBridge() {
	if os.Getenv("PERSONA_NO_BRIDGE") == "1" {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		log.Printf("bridge: %v", err)
		return
	}
	wrote, err := bridge.Register(exe)
	if err != nil {
		log.Printf("bridge: registering the extension host: %v", err)
	}
	if len(wrote) > 0 {
		log.Printf("bridge: extension host registered (%d places)", len(wrote))
	}
}

func (a *app) cmdBridge(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: persona bridge register|unregister")
	}
	switch args[0] {
	case "register":
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		wrote, err := bridge.Register(exe)
		for _, w := range wrote {
			fmt.Fprintln(a.stdout, "registered:", w)
		}
		if err != nil {
			return err
		}
		if len(wrote) == 0 {
			fmt.Fprintln(a.stdout, "No supported browser found (Chrome, Chromium, Brave, Edge or Vivaldi); nothing registered.")
		}
		return nil
	case "unregister":
		removed, err := bridge.Unregister()
		for _, r := range removed {
			fmt.Fprintln(a.stdout, "removed:", r)
		}
		if err == nil && len(removed) == 0 {
			fmt.Fprintln(a.stdout, "Nothing was registered.")
		}
		return err
	default:
		return fmt.Errorf("unknown bridge command %q (register or unregister)", args[0])
	}
}
