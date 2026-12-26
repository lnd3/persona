package main

// The local web UI and tray (A019 stage 3): plain `persona` (hearth's
// shortcut), `persona --tray` (hearth's start at login and restart
// after an update), `persona ui`, `persona open`, `persona quit`.
// Follows notevault's internal/cli/serve.go.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/lnd3/persona/internal/bridge"
	"github.com/lnd3/persona/internal/tray"
	"github.com/lnd3/persona/internal/watch"
	"github.com/lnd3/persona/internal/webui"
)

const uiUsage = `
Local app:
  persona                            open the app in your browser (starting it if needed)
  persona --tray                     start in the tray without opening the browser
  persona ui [--no-tray] [--no-browser] [--addr 127.0.0.1:PORT] [--watch-every 1h]
                                     run the app in the foreground
  persona open                       open the running app in your browser again
  persona quit                       stop the running app

The app listens on this computer only (default 127.0.0.1:8097). While it
runs it checks for revocation claims about your keys every hour and
notifies you if someone else made one.
`

// defaultUIAddr is fixed so the page has a stable home. 8089 is
// cindertunnel's UI and 8095 notevault's.
const defaultUIAddr = "127.0.0.1:8097"

// devUIAddr is a development build's, so it runs beside an installed app.
const devUIAddr = "127.0.0.1:8098"

func (a *app) uiAddr() string {
	if a.dev {
		return devUIAddr
	}
	return defaultUIAddr
}

type inUse struct{ addr string }

func (e inUse) Error() string {
	return fmt.Sprintf("another program is using %s, so persona can't start there. If it's an older persona, quit it (persona quit, or end persona in the task manager) and start again; or pick another address with --addr", e.addr)
}

// uiDir is the directory the running app announces itself in: the
// keystore's.
func (a *app) uiDir(c *common) (string, error) {
	if c.as != "" {
		return "", errors.New("the app shows every key and lets you pick which to act as; leave out --as")
	}
	s, err := a.store(c)
	if err != nil {
		return "", err
	}
	return filepath.Dir(s.Path), nil
}

func (a *app) openUI(c *common) error {
	dir, err := a.uiDir(c)
	if err != nil {
		return err
	}
	url, err := webui.LaunchLink(dir)
	if err != nil {
		return err
	}
	if browse(url) == nil {
		fmt.Fprintln(a.stdout, "Opened persona in your browser.")
		return nil
	}
	fmt.Fprintf(a.stdout, "Open this link (it works once):\n\n  %s\n", url)
	return nil
}

// launch is plain `persona` and `persona --tray`.
func (a *app) launch(tray bool) error {
	var c common
	dir, err := a.uiDir(&c)
	if err != nil {
		return err
	}
	if tray {
		if webui.Ping(dir) == nil {
			fmt.Fprintln(a.stdout, "persona is already running.")
			return nil
		}
		return a.runUI(&c, a.uiAddr(), false, true, time.Hour)
	}
	if err := a.openUI(&c); !errors.Is(err, webui.ErrNotRunning) {
		return err
	}
	fmt.Fprintln(a.stdout, "Starting persona (`persona help` lists the commands).")
	return a.runUI(&c, a.uiAddr(), true, true, time.Hour)
}

func (a *app) cmdUI(args []string) error {
	var c common
	fs := a.flags("ui", &c)
	addr := fs.String("addr", a.uiAddr(), "loopback address to listen on")
	noTray := fs.Bool("no-tray", false, "don't show a tray icon")
	noBrowser := fs.Bool("no-browser", false, "don't open the browser; print the link")
	every := fs.Duration("watch-every", time.Hour, "how often to check for revocation claims")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *every < time.Minute {
		return errors.New("--watch-every must be at least 1m")
	}
	return a.runUI(&c, *addr, !*noBrowser, !*noTray, *every)
}

func (a *app) cmdOpen(args []string) error {
	var c common
	if err := parse(a.flags("open", &c), args); err != nil {
		return err
	}
	return a.openUI(&c)
}

func (a *app) cmdQuit(args []string) error {
	var c common
	if err := parse(a.flags("quit", &c), args); err != nil {
		return err
	}
	dir, err := a.uiDir(&c)
	if err != nil {
		return err
	}
	err = webui.Quit(dir)
	if errors.Is(err, webui.ErrNotRunning) {
		fmt.Fprintln(a.stdout, "persona wasn't running.")
		return nil
	}
	if err == nil {
		fmt.Fprintln(a.stdout, "persona stopped.")
	}
	return err
}

// logToFile sends the log to persona.log next to the keystore as well,
// since a start from a shortcut or at login has no console. Rotated by
// renaming at 1 MiB; nothing is deleted.
func logToFile(dir string) func() {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return func() {}
	}
	path := filepath.Join(dir, "persona.log")
	if st, err := os.Stat(path); err == nil && st.Size() > 1<<20 {
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return func() {}
	}
	log.SetOutput(io.MultiWriter(os.Stderr, f))
	return func() { log.SetOutput(os.Stderr); f.Close() }
}

// alertText is the notification for a report with alerts.
func alertText(rep watch.Report) string {
	return fmt.Sprintf("%d revocation claim(s) about your key that you didn't make. "+
		"Open persona and contest within about two weeks, or someone else may take over your identity.", rep.Alerts())
}

// runUI serves until Ctrl-C, SIGTERM, `persona quit` or the tray's
// Quit. Only ever on a loopback address.
func (a *app) runUI(c *common, addr string, openBrowser, useTray bool, every time.Duration) error {
	if c.as != "" {
		return errors.New("the app shows every key and lets you pick which to act as; leave out --as")
	}
	store, err := a.store(c)
	if err != nil {
		return err
	}
	dir := filepath.Dir(store.Path)
	defer logToFile(dir)()
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return errors.New("the app only listens on a loopback address, like 127.0.0.1")
	}
	log.Printf("persona %s starting on %s (browser %v, tray %v)", version, addr, openBrowser, useTray)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Printf("can't listen on %s: %v", addr, err)
		if errors.Is(err, syscall.EADDRINUSE) || strings.Contains(err.Error(), "address already in use") ||
			strings.Contains(err.Error(), "Only one usage") {
			return inUse{addr}
		}
		return err
	}
	s, url, err := webui.New(webui.Config{Keystore: store, Relays: c.relayList(), Version: version, WatchEvery: every, Tunnel: a.getenv("PERSONA_CINDERTUNNEL"), Signer: a.getenv("PERSONA_SIGNER"),
		OnAlert: func(rep watch.Report) {
			msg := alertText(rep)
			log.Printf("ALERT: %s", msg)
			tray.SetTooltip("persona: ALERT, revocation claims you didn't make")
			if !tray.Notify("persona: claims about your key", msg) {
				log.Printf("no desktop notification available; the alert shows in the app")
			}
		},
		OnForeign: func(n int) {
			msg := fmt.Sprintf("%d grant(s) signed by one of your keys weren't made on this computer. If you didn't make them elsewhere, someone else may have your key: open persona.", n)
			log.Printf("ALERT: %s", msg)
			tray.SetTooltip("persona: ALERT, grants you didn't make")
			if !tray.Notify("persona: grants you didn't make", msg) {
				log.Printf("no desktop notification available; the alert shows in the app")
			}
		},
		OnRequest: func(device string) {
			log.Printf("%s asks for a grant", device)
			tray.Notify("persona: "+device+" asks for a grant", "Open persona to look at it. If you didn't just ask for it there, decline.")
		},
		OnSiteRequest: func(site, what string) {
			log.Printf("website request: %s %s", site, what)
			tray.Notify("persona: "+site, what+". Open persona to answer.")
		}}, ln.Addr().String())
	if err != nil {
		ln.Close()
		return err
	}
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	unpublish, err := s.PublishOwner()
	if err != nil {
		ln.Close()
		return err
	}
	// v0.1.4 registered a browser extension host (A020, discontinued);
	// take it out again. Nothing depends on this succeeding. Not from a
	// development build: that would reach into the browsers' folders,
	// outside its own.
	if !a.dev {
		a.unregisterOldHost()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	var once sync.Once
	// shutdown does everything before the tray goes: on macOS taking the
	// tray down ends the process.
	shutdown := func() {
		once.Do(func() {
			sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer scancel()
			s.Lock()
			cancel()
			_ = srv.Shutdown(sctx)
			unpublish()
			close(done)
			tray.Stop()
		})
	}
	s.OnQuit = shutdown
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)
	go func() {
		select {
		case <-stop:
			shutdown()
		case <-done:
		}
	}()
	go func() {
		tick := time.NewTicker(15 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
				s.LockIfIdle()
			case <-done:
				return
			}
		}
	}()
	go s.WatchLoop(ctx)
	go s.RunBunker(ctx)
	go s.RunShare(ctx)
	go s.RunSigner(ctx)
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()

	open := func() {
		if link, err := s.FreshLink(); err == nil {
			_ = browse(link)
		}
	}
	if openBrowser && browse(url) == nil {
		fmt.Fprintln(a.stdout, "persona is running on this computer only, and open in your browser.")
	} else {
		fmt.Fprintf(a.stdout, "persona is running on this computer only.\nOpen this link (it works once):\n\n  %s\n", url)
	}
	fmt.Fprintln(a.stdout, "\nStop with Ctrl-C or: persona quit. Open it again with: persona open")

	if useTray {
		menu := tray.Menu{Tooltip: "persona: click to open", Open: open, Lock: s.Lock, Quit: shutdown,
			Check: func() { s.Check(ctx); open() }}
		if !tray.Run(menu) {
			log.Printf("no tray on this machine")
		}
	}
	select {
	case <-done:
		log.Printf("persona stopped")
		return nil
	case err := <-served:
		if errors.Is(err, http.ErrServerClosed) {
			<-done
			log.Printf("persona stopped")
			return nil
		}
		shutdown()
		return err
	}
}

func (a *app) unregisterOldHost() {
	removed, err := bridge.Unregister()
	if err != nil {
		log.Printf("removing the old browser extension host: %v", err)
		return
	}
	for _, r := range removed {
		log.Printf("removed the old browser extension host: %s", r)
	}
}
