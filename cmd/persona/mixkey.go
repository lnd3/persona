package main

// New keys come from the user's own randomness mixed with the OS's
// (superplan D019, through seedmix): random typing at the terminal here,
// mouse movement in the app.

import (
	"errors"
	"fmt"
	"os"
	"runtime"

	seedterm "github.com/lnd3/seedmix/term"

	"github.com/lnd3/persona/internal/identity"
)

// makeKey asks the user to type randomly and makes a key from it. It
// refuses without a terminal rather than fall back to OS randomness
// alone.
func (a *app) makeKey(purpose, why string) (identity.Persona, error) {
	if a.mix != nil {
		return a.mix(purpose, why)
	}
	tty, closeTTY, err := a.terminal()
	if err != nil {
		return identity.Persona{}, err
	}
	defer closeTTY()
	fmt.Fprintf(a.stderr, "Making %s from your own randomness mixed with the computer's.\n", why)
	fmt.Fprintln(a.stderr, "Type randomly (letters, digits, anything) until the bar is full, then press Enter.")
	in, err := seedterm.Collect(tty, a.stderr, why)
	if err != nil {
		return identity.Persona{}, err
	}
	return identity.FromInput(purpose, in)
}

func (a *app) terminal() (*os.File, func(), error) {
	if f, ok := a.stdin.(*os.File); ok && a.stdinIsTerminal {
		return f, func() {}, nil
	}
	open := a.openTTY
	if open == nil {
		open = func() (*os.File, error) {
			if runtime.GOOS == "windows" {
				return os.OpenFile("CONIN$", os.O_RDWR, 0)
			}
			return os.OpenFile("/dev/tty", os.O_RDWR, 0)
		}
	}
	f, err := open()
	if err != nil {
		return nil, nil, errors.New("making a key needs random typing at a terminal, and there isn't one: run this in a terminal, or make the key in the app (persona ui)")
	}
	return f, func() { f.Close() }, nil
}
