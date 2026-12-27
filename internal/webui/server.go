// Package webui is persona's local web UI (A019 stage 3): `persona ui`,
// and plain `persona` from hearth's shortcut. It shows your identity,
// your recent signed events, publishes events, and watches for
// revocation claims about your keys (D002) on a timer.
//
// The security model is notevault's (its internal/webui), since a web
// server on localhost can be reached by every process on the machine,
// and by websites through DNS rebinding and cross-site requests. Every
// request goes through one gate (Server.ServeHTTP):
//
//   - the Host header must be the server's own loopback address, which
//     stops DNS rebinding;
//   - a session cookie is needed, and the only way to get one is the
//     one-time launch link the app prints or opens, or a fresh one from
//     `persona open` (owner.go); the token in it dies on first use; the
//     cookie is HttpOnly and SameSite=Strict;
//   - requests that change anything are POSTs that must carry the
//     page's own Origin and an X-Persona header, which a cross-site form
//     or image can't send;
//   - every response has a strict Content-Security-Policy (no inline
//     script, nothing from elsewhere) and Cache-Control: no-store.
//
// The key unlocks with its passphrase, lives in this process's memory
// only while unlocked, and locks again after Idle without requests.
// Nothing here ever returns the private key. A key kept in a signer
// outside persona never comes here at all (signer.go).
package webui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/seedmix"

	persona "github.com/lnd3/persona"
	"github.com/lnd3/persona/internal/bunker"
	"github.com/lnd3/persona/internal/devices"
	"github.com/lnd3/persona/internal/grant"
	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/keyring"
	"github.com/lnd3/persona/internal/keystore"
	"github.com/lnd3/persona/internal/ots"
	"github.com/lnd3/persona/internal/relays"
	"github.com/lnd3/persona/internal/revocation"
	"github.com/lnd3/persona/internal/watch"
)

//go:embed static
var static embed.FS

const (
	cookieName   = "persona_session"
	headerName   = "X-Persona"
	maxBody      = 64 << 10
	minPassBytes = 8
	csp          = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; " +
		"form-action 'none'; frame-ancestors 'none'; base-uri 'none'"
)

// Config is what the server works on.
type Config struct {
	Keystore   keystore.FileStore
	Relays     []string
	Version    string
	Idle       time.Duration // lock after this long without a request
	WatchEvery time.Duration // how often to check for revocation claims
	Timeout    time.Duration // network timeout for one relay operation
	// Source is where revocation claims are read (relays by default;
	// tests swap it).
	Source watch.Source
	// OnAlert is called when a check finds alerts it hadn't reported
	// before in this run: the tray notifies and changes its tooltip.
	OnAlert func(watch.Report)
	// OnForeign is called when a check finds grants signed by your keys
	// that this computer didn't sign, n of them, newly in this run.
	OnForeign func(n int)
	// OnRequest is told when another of the owner's devices asks for a
	// grant from a key here, once per request in this run.
	OnRequest func(device string)
	// Events is where grants are read (relays by default; tests swap
	// it). Publish sends an event to the relays and Stamp asks the
	// OpenTimestamps calendars for a proof (tests swap both).
	Events  grant.ListSource
	Publish func(context.Context, *nostr.Event) ([]relays.Result, error)
	Stamp   func(ctx context.Context, eventID string) ([]byte, error)
	// Verify runs "Verify a download" (relays and mempool.space headers
	// by default; tests swap it).
	Verify VerifyFunc
	// Heights gives proven Bitcoin block heights for event ids (relays
	// and mempool.space headers by default; tests swap it).
	Heights watch.Heights
	Now     func() time.Time
	// BunkerFile keeps the websites' connections (A022; default
	// bunker.json next to the keystore). PublishTo sends the answers to
	// a connection's relays (tests swap it). OnSiteRequest is told when
	// a website's request waits for the user: the tray notifies.
	BunkerFile    string
	PublishTo     func(ctx context.Context, relays []string, evt nostr.Event) error
	OnSiteRequest func(site, what string)
	// Tunnel is the local cindertunnel's address ("" for its default),
	// for sharing with the owner's other devices (D006).
	Tunnel string
	// Signer is the address of a local signer that may hold keys, asked
	// for access when the user connects it ("" for notevault's; D007).
	Signer string
	// NewKey makes a key without the user's movement: tests only (the
	// app itself always uses the movement collected through /api/mix).
	NewKey func(purpose string) (identity.Persona, error)
}

// Server is one running web UI.
type Server struct {
	cfg    Config
	addr   string
	static http.Handler

	// OnQuit stops the process for `persona quit`; nil refuses quit.
	OnQuit func()

	mu       sync.Mutex
	launch   string // one-time launch token; empty once used
	ownerKey string // what `persona open|quit` must show; see owner.go
	sessions map[string]bool
	keys     map[string]*keystore.Record // unlocked keys by label
	acting   string                      // the label the page acts as
	active   time.Time
	report   *watch.Report
	watchErr string
	notified []string // alert event ids last reported through OnAlert
	foreign  []foreignView
	shared   devices.Snapshot // what the owner's other devices reported
	sharer   *devices.Sharer
	signer   signerConn
	shareNow chan struct{} // wakes RunShare
	// Grants asked for (requests.go). Only RunShare touches the last two.
	imports    atomic.Int64 // rounds that took in records
	reqStates  map[string]reqState
	reqTold    []string
	reqChecked time.Time
	foreignN   []string // foreign grant ids last reported through OnForeign
	checking   bool
	bunker     *bunker.Service
	mixPool    *seedmix.Pool // movement for the next new key
	mixToken   string
}

// New makes a server for addr (127.0.0.1:port) and returns it with the
// launch URL to open.
func New(cfg Config, addr string) (*Server, string, error) {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Idle == 0 {
		cfg.Idle = 5 * time.Minute
	}
	if cfg.WatchEvery == 0 {
		cfg.WatchEvery = time.Hour
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 20 * time.Second
	}
	if len(cfg.Relays) == 0 {
		cfg.Relays = relays.Default
	}
	if cfg.Source == nil {
		cfg.Source = revocation.RelaySource{URLs: cfg.Relays}
	}
	if cfg.Events == nil {
		if ls, ok := cfg.Source.(grant.ListSource); ok {
			cfg.Events = ls
		} else {
			cfg.Events = revocation.RelaySource{URLs: cfg.Relays}
		}
	}
	if cfg.Publish == nil {
		urls := cfg.Relays
		cfg.Publish = func(ctx context.Context, evt *nostr.Event) ([]relays.Result, error) {
			// Per-relay results, also when none took it: callers count
			// the acceptances and show each relay's error.
			res, err := relays.Publish(ctx, evt, urls)
			if res != nil {
				return res, nil
			}
			return nil, err
		}
	}
	if cfg.Stamp == nil {
		cfg.Stamp = func(ctx context.Context, id string) ([]byte, error) { return ots.Stamp(ctx, id, ots.Calendars) }
	}
	if cfg.Verify == nil {
		cfg.Verify = RelayVerify(cfg.Relays, ots.DefaultEsplora)
	}
	if cfg.Heights == nil {
		r := revocation.Resolver{Source: revocation.RelaySource{URLs: cfg.Relays}, Chain: ots.NewEsplora(ots.DefaultEsplora)}
		cfg.Heights = func(ctx context.Context, ids []string) (map[string]int64, error) {
			tip, err := r.Chain.TipHeight()
			if err != nil {
				return nil, err
			}
			return r.ProvenHeights(ctx, ids, tip)
		}
	}
	tok, err := token()
	if err != nil {
		return nil, "", err
	}
	sub, _ := fs.Sub(static, "static")
	s := &Server{cfg: cfg, addr: addr, static: http.FileServerFS(sub), launch: tok, sessions: map[string]bool{},
		keys: map[string]*keystore.Record{}, acting: keyring.Main, shareNow: make(chan struct{}, 1), reqStates: map[string]reqState{}}
	s.sharer = &devices.Sharer{Store: s.devices(), URL: cfg.Tunnel, Entries: s.entries, Relays: cfg.Relays, Now: cfg.Now,
		OnImport: func() { s.loadShared(); s.imports.Add(1) }}
	if err := s.openBunker(); err != nil {
		return nil, "", err
	}
	return s, s.link(tok), nil
}

func (s *Server) link(tok string) string { return "http://" + s.addr + "/launch?t=" + tok }

func token() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// FreshLink makes a new one-time launch link, voiding any unused one.
func (s *Server) FreshLink() (string, error) {
	tok, err := token()
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	s.launch = tok
	s.mu.Unlock()
	return s.link(tok), nil
}

// Lock forgets the unlocked key.
func (s *Server) Lock() {
	s.mu.Lock()
	s.keys = map[string]*keystore.Record{}
	s.mu.Unlock()
}

// LockIfIdle locks when nothing has been asked for in cfg.Idle.
func (s *Server) LockIfIdle() {
	s.mu.Lock()
	if len(s.keys) > 0 && s.cfg.Now().Sub(s.active) >= s.cfg.Idle {
		s.keys = map[string]*keystore.Record{}
	}
	s.mu.Unlock()
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", csp)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	if r.Host != s.addr {
		http.Error(w, "wrong host", http.StatusForbidden)
		return
	}
	switch r.URL.Path {
	case "/launch":
		s.handleLaunch(w, r)
		return
	case "/owner/open":
		s.handleOwnerOpen(w, r)
		return
	case "/owner/ping":
		s.handleOwnerPing(w, r)
		return
	case "/owner/quit":
		s.handleOwnerQuit(w, r)
		return
	}
	if !s.hasSession(r) {
		http.Error(w, "Open persona from its own link: run `persona open`, or use the tray icon.", http.StatusForbidden)
		return
	}
	if r.Method == http.MethodPost {
		if r.Header.Get("Origin") != "http://"+s.addr || r.Header.Get(headerName) != "1" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		limit := int64(maxBody)
		if r.URL.Path == "/api/devices/import" {
			limit = devices.MaxFile + 1 // a whole records file
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
	}
	s.mu.Lock()
	s.active = s.cfg.Now()
	s.mu.Unlock()
	switch {
	case r.URL.Path == "/api/state" && r.Method == http.MethodGet:
		s.handleState(w, r)
	case r.URL.Path == "/api/about" && r.Method == http.MethodGet:
		// The release notes built into this program (RELEASES.md), and
		// the version that's running.
		writeJSON(w, http.StatusOK, map[string]string{"version": s.cfg.Version, "notes": persona.ReleaseNotes})
	case r.URL.Path == "/api/events" && r.Method == http.MethodGet:
		s.handleEvents(w, r)
	case r.URL.Path == "/api/create" && r.Method == http.MethodPost:
		s.handleCreate(w, r)
	case r.URL.Path == "/api/unlock" && r.Method == http.MethodPost:
		s.handleUnlock(w, r)
	case r.URL.Path == "/api/keys/new" && r.Method == http.MethodPost:
		s.handleNewKey(w, r)
	case r.URL.Path == "/api/keys/export-text" && r.Method == http.MethodPost:
		s.handleExportText(w, r)
	case r.URL.Path == "/api/keys/import-text" && r.Method == http.MethodPost:
		s.handleImportText(w, r)
	case r.URL.Path == "/api/act-as" && r.Method == http.MethodPost:
		s.handleActAs(w, r)
	case r.URL.Path == "/api/devices" && r.Method == http.MethodGet:
		s.handleDevices(w, r)
	case r.URL.Path == "/api/devices/export" && r.Method == http.MethodGet:
		s.handleDevicesExport(w, r)
	case r.URL.Path == "/api/devices/import" && r.Method == http.MethodPost:
		s.handleDevicesImport(w, r)
	case r.URL.Path == "/api/devices/name" && r.Method == http.MethodPost:
		s.handleDevicesName(w, r)
	case r.URL.Path == "/api/devices/forget" && r.Method == http.MethodPost:
		s.handleDevicesForget(w, r)
	case r.URL.Path == "/api/devices/share" && r.Method == http.MethodGet:
		s.handleShareStatus(w, r)
	case r.URL.Path == "/api/devices/share" && r.Method == http.MethodPost:
		s.handleShare(w, r)
	case r.URL.Path == "/api/devices/leave-out" && r.Method == http.MethodPost:
		s.handleLeaveOut(w, r)
	case r.URL.Path == "/api/devices/ask" && r.Method == http.MethodPost:
		s.handleAsk(w, r)
	case r.URL.Path == "/api/devices/unask" && r.Method == http.MethodPost:
		s.handleUnask(w, r)
	case r.URL.Path == "/api/devices/decline" && r.Method == http.MethodPost:
		s.handleDecline(w, r)
	case r.URL.Path == "/api/devices/answer" && r.Method == http.MethodPost:
		s.handleDevicesAnswer(w, r)
	case r.URL.Path == "/api/signer" && r.Method == http.MethodPost:
		s.handleSigner(w, r)
	case r.URL.Path == "/api/signer/keep" && r.Method == http.MethodPost:
		s.handleSignerKeep(w, r)
	case r.URL.Path == "/api/signer/forget" && r.Method == http.MethodPost:
		s.handleSignerForget(w, r)
	case r.URL.Path == "/api/tree" && r.Method == http.MethodGet:
		s.handleTree(w, r)
	case r.URL.Path == "/api/grants" && r.Method == http.MethodGet:
		s.handleGrants(w, r)
	case r.URL.Path == "/api/grant" && r.Method == http.MethodPost:
		s.handleGrant(w, r)
	case r.URL.Path == "/api/grant/accept" && r.Method == http.MethodPost:
		s.handleGrantAccept(w, r)
	case r.URL.Path == "/api/grant/since" && r.Method == http.MethodPost:
		s.handleGrantSince(w, r)
	case r.URL.Path == "/api/grant/withdraw" && r.Method == http.MethodPost:
		s.handleGrantWithdraw(w, r)
	case r.URL.Path == "/api/mix/start" && r.Method == http.MethodPost:
		s.handleMixStart(w, r)
	case r.URL.Path == "/api/mix" && r.Method == http.MethodPost:
		s.handleMixEvents(w, r)
	case r.URL.Path == "/seedmix.js" && r.Method == http.MethodGet:
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = w.Write(seedmix.CollectorJS)
	case r.URL.Path == "/api/sites" && r.Method == http.MethodGet:
		s.handleSites(w, r)
	case r.URL.Path == "/api/sites/new" && r.Method == http.MethodPost:
		s.handleSiteNew(w, r)
	case r.URL.Path == "/api/sites/connect" && r.Method == http.MethodPost:
		s.handleSiteConnect(w, r)
	case r.URL.Path == "/api/sites/remove" && r.Method == http.MethodPost:
		s.handleSiteRemove(w, r)
	case r.URL.Path == "/api/sites/answer" && r.Method == http.MethodPost:
		s.handleSiteAnswer(w, r)
	case r.URL.Path == "/api/lock" && r.Method == http.MethodPost:
		s.Lock()
		w.WriteHeader(http.StatusNoContent)
	case r.URL.Path == "/api/check" && r.Method == http.MethodPost:
		s.Check(r.Context())
		s.handleState(w, r)
	case r.URL.Path == "/api/publish" && r.Method == http.MethodPost:
		s.handlePublish(w, r)
	case r.URL.Path == "/api/verify-release" && r.Method == http.MethodPost:
		s.handleVerifyRelease(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/"):
		http.Error(w, "not found", http.StatusNotFound)
	case r.Method == http.MethodGet:
		s.static.ServeHTTP(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleLaunch(w http.ResponseWriter, r *http.Request) {
	t := r.URL.Query().Get("t")
	s.mu.Lock()
	ok := s.launch != "" && subtle.ConstantTimeCompare([]byte(t), []byte(s.launch)) == 1
	if ok {
		s.launch = ""
	}
	s.mu.Unlock()
	if !ok {
		http.Error(w, "This link has been used or replaced. Run `persona open` for a new one.", http.StatusForbidden)
		return
	}
	sess, err := token()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	s.mu.Lock()
	s.sessions[sess] = true
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: sess, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) hasSession(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[c.Value]
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func readJSON(r *http.Request, v any) error {
	b, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

type reportView struct {
	// Missing are the relays that did not answer everything.
	Missing  []string      `json:"missing,omitempty"`
	Checked  string        `json:"checked"`
	Alerts   int           `json:"alerts"`
	Findings []findingView `json:"findings"`
}

type findingView struct {
	Key       string `json:"key"`
	ClaimType string `json:"claim_type"`
	Attester  string `json:"attester"`
	Value     string `json:"value"`
	EventID   string `json:"event_id"`
	Mine      bool   `json:"mine"`
	Device    string `json:"device,omitempty"` // the owner's device it was signed on, as reported
	Via       string `json:"via,omitempty"`    // the signer that says so; "" is the device itself
}

func npub(hex string) string {
	if n, err := nostrNpub(hex); err == nil {
		return n
	}
	return hex
}

// ContestAdvice is what to do about an alert; the CLI prints the same.
var ContestAdvice = []string{
	"Contest inside the 2016-block (~2 week) window, or the other side's succession becomes final.",
	"With the old key (or its archive): persona revoke --successor <a key you hold> --publish, then from that key: persona successor accept --old <old npub> --publish.",
	"Or have your guardians each run: persona guardian revoke --owner <old npub> ...",
	"A contested succession gives the identity to nobody; you then rebuild from re-attestation.",
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.state())
}

type eventView struct {
	ID        string     `json:"id"`
	Kind      int        `json:"kind"`
	CreatedAt int64      `json:"created_at"`
	Content   string     `json:"content"`
	Tags      nostr.Tags `json:"tags"`
}

// handleEvents lists the newest key's recent events from the relays.
// Only events that verify and are really by that key are shown
// (relays.Fetch checks both).
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	pk := s.currentKey()
	if pk == "" {
		writeJSON(w, http.StatusOK, map[string]any{"npub": "", "events": []eventView{}})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Timeout)
	defer cancel()
	got, err := relays.Fetch(ctx, nostr.Filter{Authors: []string{pk}, Limit: 30}, s.cfg.Relays)
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	out := []eventView{}
	for _, e := range got.Events {
		c := e.Content
		if len(c) > 2000 {
			c = c[:2000] + "…"
		}
		out = append(out, eventView{ID: e.ID, Kind: e.Kind, CreatedAt: int64(e.CreatedAt), Content: c, Tags: e.Tags})
	}
	writeJSON(w, http.StatusOK, map[string]any{"npub": npub(pk), "events": out, "rejected": got.Rejected})
}

type relayResult struct {
	Relay string `json:"relay"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// handlePublish signs an unsigned event with the unlocked key, or takes
// an already-signed one as it is, and publishes it.
func (s *Server) handlePublish(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Event json.RawMessage `json:"event"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	evt := &nostr.Event{}
	if err := json.Unmarshal(req.Event, evt); err != nil {
		fail(w, http.StatusBadRequest, "the event isn't valid JSON: "+err.Error())
		return
	}
	if evt.Kind < 0 || evt.Kind > 65535 {
		fail(w, http.StatusBadRequest, "kind out of range")
		return
	}
	if evt.Sig == "" {
		key := s.actingKey(r.Context())
		if key == nil {
			fail(w, http.StatusForbidden, "unlock this key to sign")
			return
		}
		if evt.CreatedAt == 0 {
			evt.CreatedAt = nostr.Now()
		}
		if evt.Tags == nil {
			evt.Tags = nostr.Tags{}
		}
		evt.ID = ""
		if err := key.Persona.Sign(evt); err != nil {
			fail(w, http.StatusConflict, err.Error())
			return
		}
	} else if err := relays.Check(evt); err != nil {
		fail(w, http.StatusBadRequest, "the event's signature doesn't verify: "+err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Timeout)
	defer cancel()
	res, err := s.cfg.Publish(ctx, evt)
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	out := []relayResult{}
	for _, x := range res {
		rr := relayResult{Relay: x.Relay, OK: x.Err == nil}
		if x.Err != nil {
			rr.Error = x.Err.Error()
		}
		out = append(out, rr)
	}
	writeJSON(w, http.StatusOK, map[string]any{"event": evt, "results": out})
}

// Check looks for revocation claims about the watched keys now. A
// check already running is joined rather than doubled.
func (s *Server) Check(ctx context.Context) {
	s.mu.Lock()
	if s.checking {
		s.mu.Unlock()
		return
	}
	s.checking = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.checking = false
		s.mu.Unlock()
	}()

	keys, err := s.watchedKeys()
	if err == nil && len(keys) == 0 {
		return // nothing to watch until a key exists and has been unlocked once
	}
	var rep watch.Report
	if err == nil {
		c, cancel := context.WithTimeout(ctx, 2*s.cfg.Timeout)
		rep, err = watch.CheckAlso(c, s.cfg.Source, keys, s.loadShared().Watched(), s.cfg.Now())
		cancel()
	}
	s.mu.Lock()
	if err != nil {
		s.watchErr = err.Error()
		s.mu.Unlock()
		return
	}
	s.watchErr = ""
	s.report = &rep
	ids := rep.AlertIDs()
	fresh := len(ids) > 0 && !slices.Equal(ids, s.notified)
	if len(ids) > 0 {
		s.notified = ids
	}
	s.mu.Unlock()
	if fresh && s.cfg.OnAlert != nil {
		s.cfg.OnAlert(rep)
	}

	c, cancel := context.WithTimeout(ctx, s.cfg.Timeout)
	c, missing := relays.Track(c)
	foreign, err := s.checkForeign(c)
	cancel()
	if err != nil {
		return // the next check tries again; revocation results above stand
	}
	var fids []string
	s.mu.Lock()
	for _, f := range foreign {
		if s.shared.Answered(f.EventID) != devices.Mine {
			fids = append(fids, f.EventID)
		}
	}
	s.foreign = foreign
	also := rep // the one shown may be read right now
	also.Missing = slices.Compact(slices.Sorted(slices.Values(append(missing.Relays(), rep.Missing...))))
	s.report = &also
	// Only a grant not reported before is news: answering one must not
	// announce the rest again.
	freshF := slices.ContainsFunc(fids, func(id string) bool { return !slices.Contains(s.foreignN, id) })
	if len(fids) > 0 {
		s.foreignN = fids
	}
	s.mu.Unlock()
	s.nameSigned(ctx)
	if freshF && s.cfg.OnForeign != nil {
		s.cfg.OnForeign(len(fids))
	}
}

// WatchLoop checks once shortly after start and then every
// cfg.WatchEvery, until ctx ends.
func (s *Server) WatchLoop(ctx context.Context) {
	t := time.NewTimer(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Check(ctx)
			s.UpgradeTimestamps(ctx)
			t.Reset(s.cfg.WatchEvery)
		}
	}
}
