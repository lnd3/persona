package webui

// Several keys (D003): the app shows every key in the ring, one
// passphrase unlocks every key that shares it, and the page acts as one
// key at a time. Grants: give, accept, withdraw, list.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/attestation"
	"github.com/lnd3/persona/internal/devices"
	"github.com/lnd3/persona/internal/grant"
	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/keyring"
	"github.com/lnd3/persona/internal/keystore"
	"github.com/lnd3/persona/internal/ots"
	"github.com/lnd3/persona/internal/relays"
	"github.com/lnd3/persona/internal/signer"
	"github.com/lnd3/persona/internal/watch"
)

// ring is the keys next to the main keystore.
func (s *Server) ring() keyring.Ring {
	return keyring.Ring{Root: filepath.Dir(s.cfg.Keystore.Path), WorkFactor: s.cfg.Keystore.WorkFactor}
}

// entries lists every key: main is always the configured keystore
// (which may have another file name under --keystore).
func (s *Server) entries() []keyring.Entry {
	var out []keyring.Entry
	if e, ok := keyring.At(keyring.Main, s.cfg.Keystore.Path); ok {
		out = append(out, e)
	}
	all, _ := s.ring().List()
	for _, e := range all {
		if e.Label != keyring.Main {
			out = append(out, e)
		}
	}
	return out
}

func (s *Server) entry(label string) (keyring.Entry, bool) {
	for _, e := range s.entries() {
		if e.Label == label {
			return e, true
		}
	}
	return keyring.Entry{}, false
}

// find resolves a label or an npub/hex key among the entries.
func (s *Server) find(sel string) (keyring.Entry, bool) {
	pk := sel
	if p, err := parseNpub(sel); err == nil {
		pk = p
	}
	for _, e := range s.entries() {
		if e.Label == sel || (e.PubKey != "" && e.PubKey == pk) {
			return e, true
		}
	}
	return keyring.Entry{}, false
}

func otsDir(e keyring.Entry) string { return filepath.Join(filepath.Dir(e.Path), "ots") }

// actingKey is the key the page acts as, or nil while it's locked.
func (s *Server) actingKey(ctx context.Context) *keystore.Record {
	_, rec, _ := s.actingEntry(ctx)
	return rec
}

// currentKey is the acting key's public key: unlocked, or else the one
// last unlocked.
func (s *Server) currentKey() string {
	if k := s.actingKey(context.Background()); k != nil {
		return k.Persona.PublicKey
	}
	s.mu.Lock()
	label := s.acting
	s.mu.Unlock()
	if e, ok := s.entry(label); ok {
		return e.PubKey
	}
	return ""
}

// watchedKeys is every key of every entry's watch list.
func (s *Server) watchedKeys() ([]string, error) {
	var out []string
	for _, e := range s.entries() {
		ks, err := watch.Keys(e.Path)
		if err != nil {
			return nil, err
		}
		for _, k := range ks {
			if !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
	}
	return out, nil
}

type keyView struct {
	Label    string `json:"label"`
	Npub     string `json:"npub,omitempty"`
	Unlocked bool   `json:"unlocked"`
	// Signer is how a key kept outside persona stands (signer.go); ""
	// for a key kept here. Unlocked is then whether the signer answers.
	Signer string `json:"signer,omitempty"`
}

type stateResp struct {
	Version    string        `json:"version"`
	Keystore   string        `json:"keystore"`
	Exists     bool          `json:"exists"`
	Keys       []keyView     `json:"keys"`
	Acting     string        `json:"acting"`
	Unlocked   bool          `json:"unlocked"` // the acting key
	AnyOpen    bool          `json:"any_unlocked"`
	Npub       string        `json:"npub,omitempty"`
	Generation uint64        `json:"generation,omitempty"`
	Created    string        `json:"created,omitempty"`
	Watched    []string      `json:"watched"` // npubs
	Report     *reportView   `json:"report,omitempty"`
	Foreign    []foreignView `json:"foreign"`
	WatchErr   string        `json:"watch_error,omitempty"`
	Checking   bool          `json:"checking"`
	EveryMin   int           `json:"watch_every_minutes"`
	IdleMin    int           `json:"idle_minutes"`
	Relays     []string      `json:"relays"`
	Advice     []string      `json:"advice,omitempty"`
	Asking     []askingView  `json:"asking"`  // other devices want a grant from a key here
	Asked      []askedView   `json:"asked"`   // what this device waits for
	Sharing    bool          `json:"sharing"` // through cindertunnel
	Signer     signerView    `json:"signer"`
}

// foreignView is a grant signed by one of your keys that this computer
// didn't sign: someone else may hold that key.
type foreignView struct {
	Label   string `json:"label"`
	Grantee string `json:"grantee"`
	What    string `json:"what"`
	EventID string `json:"event_id"`
	// Device names the owner's other devices that say they signed it, and
	// Answer is what the user said here about that (D006).
	Device string `json:"device,omitempty"`
	Answer string `json:"answer,omitempty"`
	Via    string `json:"via,omitempty"` // the signer that names Device; "" is the device itself
	key    string // the grantor, hex
}

func (s *Server) state() stateResp {
	entries := s.entries()
	watched, _ := s.watchedKeys()
	asking, asked := s.requestViews(entries)
	sharing := s.sharer.Status().On
	sig := s.signerView(entries)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.keys[s.acting]; !ok && !slices.ContainsFunc(entries, func(e keyring.Entry) bool { return e.Label == s.acting }) {
		s.acting = keyring.Main
		if len(entries) > 0 { // main itself, unless there is none here
			s.acting = entries[0].Label
		}
	}
	st := stateResp{Version: s.cfg.Version, Keystore: s.cfg.Keystore.Path, Exists: len(entries) > 0,
		Acting: s.acting, WatchErr: s.watchErr, Checking: s.checking, Relays: s.cfg.Relays,
		EveryMin: int(s.cfg.WatchEvery / time.Minute), IdleMin: int(s.cfg.Idle / time.Minute),
		Watched: []string{}, Keys: []keyView{}, Foreign: []foreignView{}, Asking: asking, Asked: asked, Sharing: sharing, Signer: sig}
	for _, f := range s.foreign {
		f.Device, f.Via = s.shared.Said(f.EventID)
		f.Answer = s.shared.Answered(f.EventID)
		if f.Answer != devices.Mine {
			st.Foreign = append(st.Foreign, f)
		}
	}
	for _, k := range watched {
		st.Watched = append(st.Watched, npub(k))
	}
	for _, e := range entries {
		rec := s.keys[e.Label]
		v := keyView{Label: e.Label, Unlocked: rec != nil}
		pk := e.PubKey
		if rec != nil {
			pk = rec.Persona.PublicKey
		} else if e.InSigner {
			v.Signer = s.signer.keyState(pk)
			v.Unlocked = v.Signer == sigOK
		}
		if pk != "" {
			v.Npub = npub(pk)
		}
		st.Keys = append(st.Keys, v)
		st.AnyOpen = st.AnyOpen || rec != nil
		if e.Label == s.acting {
			st.Npub, st.Unlocked = v.Npub, v.Unlocked
			if st.Keystore = e.Path; e.InSigner {
				st.Keystore = ""
			}
			if rec != nil {
				st.Generation = rec.Generation
				st.Created = rec.Created.UTC().Format(time.RFC3339)
			}
		}
	}
	if rep := s.report; rep != nil {
		v := &reportView{Checked: rep.Checked.UTC().Format(time.RFC3339), Alerts: rep.Alerts(), Findings: []findingView{}, Missing: rep.Missing}
		for _, f := range rep.Findings {
			device, via := s.shared.Said(f.EventID)
			v.Findings = append(v.Findings, findingView{Key: npub(f.Key), ClaimType: f.ClaimType,
				Attester: npub(f.Attester), Value: f.Value, EventID: f.EventID, Mine: f.Mine, Device: device, Via: via})
		}
		st.Report = v
		if v.Alerts > 0 {
			st.Advice = ContestAdvice
		}
	}
	return st
}

func (s *Server) handleCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Passphrase string `json:"passphrase"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	if len(req.Passphrase) < minPassBytes {
		fail(w, http.StatusBadRequest, "use a passphrase of at least 8 characters")
		return
	}
	if e, ok := s.entry(keyring.Main); ok {
		fail(w, http.StatusConflict, "a key already exists in "+filepath.Dir(e.Path))
		return
	}
	p, err := s.newPersona(identity.PurposeIdentity)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	rec := keystore.NewRecord(p)
	if err := s.cfg.Keystore.Create([]byte(req.Passphrase), rec); err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = watch.SaveKeys(s.cfg.Keystore.Path, p.PublicKey)
	s.mu.Lock()
	s.keys[keyring.Main] = &rec
	s.acting = keyring.Main
	s.mu.Unlock()
	s.handleState(w, r)
}

// handleNewKey makes another key: on its own (an organisation, a
// pseudonym) or under a key here (a build machine's key). It's unlocked
// at once. A key made under another gets its grant in the same step:
// signed by that key, accepted by the new one. Nothing about its kind
// is stored: the grant is what puts it under its grantor.
func (s *Server) handleNewKey(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Label      string `json:"label"`
		Passphrase string `json:"passphrase"`
		SameAs     string `json:"same_as"` // a key whose passphrase this is: checked, so a typo doesn't split them
		Under      string `json:"under"`   // the key it acts for, if any
		Grant      *struct {
			Can   []string `json:"can"`
			Days  int      `json:"days"`
			Label string   `json:"label"`
		} `json:"grant"`
		// Ask is the npub of a key on another device: the new key asks
		// it for Grant, instead of getting it from Under here (D006).
		Ask string `json:"ask"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	if len(s.entries()) == 0 {
		fail(w, http.StatusConflict, "create your own key first")
		return
	}
	if len(req.Passphrase) < minPassBytes {
		fail(w, http.StatusBadRequest, "use a passphrase of at least 8 characters")
		return
	}
	if req.Label == keyring.Main {
		fail(w, http.StatusBadRequest, "\"main\" is your first key's name; pick another")
		return
	}
	if !keyring.ValidLabel(req.Label) {
		fail(w, http.StatusBadRequest, "a name of lowercase letters, digits and dashes")
		return
	}
	if _, taken := s.entry(req.Label); taken {
		fail(w, http.StatusBadRequest, "there's already a key named "+req.Label)
		return
	}
	// Everything that can fail is checked before the movement is used up.
	var parent keyring.Entry
	var parentKey *keystore.Record
	var v grant.Value
	if req.Under != "" {
		var ok bool
		if parent, ok = s.entry(req.Under); !ok || req.Grant == nil {
			fail(w, http.StatusBadRequest, "a key made under another needs a grant saying what it may do")
			return
		}
		parentKey = s.key(r.Context(), parent)
		if parentKey == nil {
			fail(w, http.StatusForbidden, fmt.Sprintf("unlock %q first: it signs the new key's grant", parent.Label))
			return
		}
		var err error
		if v, err = s.grantValue(req.Grant.Can, req.Grant.Days, req.Grant.Label); err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	var ask devices.Request
	if req.Ask != "" {
		if req.Under != "" || req.Grant == nil {
			fail(w, http.StatusBadRequest, "say what the key may do for the key you ask")
			return
		}
		var err error
		// Checked with a stand-in for the key that isn't made yet.
		if ask, err = s.newRequest(strings.Repeat("0", 64), req.Ask, req.Grant.Can, req.Grant.Days, req.Grant.Label); err != nil {
			fail(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), "devices: "))
			return
		}
	}
	if req.SameAs != "" {
		e, ok := s.entry(req.SameAs)
		if !ok {
			fail(w, http.StatusBadRequest, "no key named "+req.SameAs)
			return
		}
		if e.InSigner {
			fail(w, http.StatusBadRequest, e.Label+" is kept in "+signer.Name+" and has no passphrase here: give the new key its own")
			return
		}
		st := keystore.FileStore{Path: e.Path, WorkFactor: s.cfg.Keystore.WorkFactor}
		if _, err := st.Unlock([]byte(req.Passphrase)); err != nil {
			fail(w, http.StatusForbidden, "that isn't "+e.Label+"'s passphrase")
			return
		}
	}
	purpose := identity.PurposeIdentity
	if req.Under != "" || req.Ask != "" {
		purpose = identity.PurposeUtility
	}
	p, err := s.newPersona(purpose)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	rec := keystore.NewRecord(p)
	e, err := s.ring().Create(req.Label, []byte(req.Passphrase), rec)
	if err != nil {
		fail(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), "keyring: "))
		return
	}
	s.mu.Lock()
	s.keys[e.Label] = &rec
	s.acting = e.Label
	if parentKey != nil {
		s.acting = parent.Label // the grant shows in its tree
	}
	s.mu.Unlock()
	if parentKey != nil {
		if _, code, err := s.give(r.Context(), parent, parentKey, rec.Persona.PublicKey, &e, &rec, v); err != nil {
			fail(w, code, "the key "+e.Label+" is made, but its grant isn't: "+err.Error()+". Give it again with Give a grant.")
			return
		}
	}
	if req.Ask != "" {
		ask.Key = rec.Persona.PublicKey
		if err := s.devices().Ask(ask); err != nil {
			fail(w, http.StatusBadRequest, "the key "+e.Label+" is made, but nothing was asked for: "+strings.TrimPrefix(err.Error(), "devices: "))
			return
		}
		s.wakeShare()
	}
	s.handleState(w, r)
}

// handleExportText gives a key as text for a vault: encrypted (never
// the bare private key) under a new passphrase, or under its own. The
// key's passphrase is asked even if it's unlocked. Nothing is kept: the
// text is in the answer only, as `persona keys export --text` prints it.
func (s *Server) handleExportText(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Label         string `json:"label"`
		Passphrase    string `json:"passphrase"`
		NewPassphrase string `json:"new_passphrase"` // "" keeps the key's own
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	e, ok := s.entry(req.Label)
	if !ok {
		fail(w, http.StatusNotFound, "no key named "+req.Label)
		return
	}
	if e.InSigner {
		fail(w, http.StatusConflict, e.Label+"'s key is in "+signer.Name+", not here: copy it there")
		return
	}
	if req.NewPassphrase != "" && len(req.NewPassphrase) < minPassBytes {
		fail(w, http.StatusBadRequest, "use a passphrase of at least 8 characters")
		return
	}
	rec, err := keystore.FileStore{Path: e.Path, WorkFactor: s.cfg.Keystore.WorkFactor}.Unlock([]byte(req.Passphrase))
	if err != nil {
		fail(w, http.StatusForbidden, "that isn't "+e.Label+"'s passphrase")
		return
	}
	pass := req.Passphrase
	if req.NewPassphrase != "" {
		pass = req.NewPassphrase
	}
	sealed, err := keystore.Seal([]byte(pass), rec, s.cfg.Keystore.WorkFactor)
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"label": e.Label, "text": string(keystore.Armor(sealed))})
}

// handleImportText adds a key from text made by "Export as text" (or
// `persona keys export --text`), kept under the export's passphrase.
// With no key here yet it can only be the main key.
func (s *Server) handleImportText(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text       string `json:"text"`
		Label      string `json:"label"`
		Passphrase string `json:"passphrase"`
	}
	if err := readJSON(r, &req); err != nil || strings.TrimSpace(req.Text) == "" {
		fail(w, http.StatusBadRequest, "paste the exported text")
		return
	}
	first := len(s.entries()) == 0
	switch {
	case first:
		req.Label = keyring.Main
	case req.Label == keyring.Main:
		fail(w, http.StatusBadRequest, "\"main\" is your first key's name; pick another")
		return
	case !keyring.ValidLabel(req.Label):
		fail(w, http.StatusBadRequest, "a name of lowercase letters, digits and dashes")
		return
	}
	if _, taken := s.entry(req.Label); taken && !first {
		fail(w, http.StatusBadRequest, "there's already a key named "+req.Label)
		return
	}
	rec, err := keystore.Open([]byte(req.Text), []byte(req.Passphrase))
	switch {
	case errors.Is(err, keystore.ErrDamaged):
		fail(w, http.StatusBadRequest, "This text is incomplete or changed. Copy the whole block, from -----BEGIN to -----END.")
		return
	case errors.Is(err, keystore.ErrWrongPassphrase):
		fail(w, http.StatusForbidden, "that isn't the export's passphrase")
		return
	case err != nil:
		fail(w, http.StatusBadRequest, "this isn't an exported persona key")
		return
	}
	for _, e := range s.entries() {
		if e.PubKey == rec.Persona.PublicKey {
			fail(w, http.StatusConflict, "that key is already here, as "+e.Label)
			return
		}
	}
	var e keyring.Entry
	if first {
		if err := s.cfg.Keystore.Create([]byte(req.Passphrase), rec); err != nil {
			fail(w, http.StatusInternalServerError, err.Error())
			return
		}
		_ = watch.SaveKeys(s.cfg.Keystore.Path, rec.Persona.PublicKey)
		e.Label = keyring.Main
	} else if e, err = s.ring().Create(req.Label, []byte(req.Passphrase), rec); err != nil {
		fail(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), "keyring: "))
		return
	}
	s.mu.Lock()
	s.keys[e.Label] = &rec
	s.acting = e.Label
	s.mu.Unlock()
	s.handleState(w, r)
}

// handleUnlock opens one key (label given) or every key the passphrase
// opens. Each key's archived generations are added to its watch list.
func (s *Server) handleUnlock(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Passphrase string `json:"passphrase"`
		Label      string `json:"label"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	entries := s.entries()
	if len(entries) == 0 {
		fail(w, http.StatusNotFound, "no key yet")
		return
	}
	opened := 0
	for _, e := range entries {
		if e.InSigner || req.Label != "" && e.Label != req.Label {
			continue
		}
		st := keystore.FileStore{Path: e.Path, WorkFactor: s.cfg.Keystore.WorkFactor}
		rec, err := st.Unlock([]byte(req.Passphrase))
		if err != nil {
			continue
		}
		keys := []string{rec.Persona.PublicKey}
		// Archived generations (left by `persona migrate`) are watched
		// too: right after a migration the old key is the one at risk.
		archives, _ := filepath.Glob(e.Path + ".gen*")
		for _, f := range archives {
			if old, err := (keystore.FileStore{Path: f}).Unlock([]byte(req.Passphrase)); err == nil {
				keys = append(keys, old.Persona.PublicKey)
			}
		}
		_ = watch.SaveKeys(e.Path, keys[0], keys[1:]...)
		s.mu.Lock()
		s.keys[e.Label] = &rec
		s.mu.Unlock()
		opened++
	}
	s.wakeShare() // a grant may be waiting for this key to accept it
	if opened == 0 {
		fail(w, http.StatusForbidden, "wrong passphrase")
		return
	}
	s.handleState(w, r)
}

func (s *Server) handleActAs(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Label string `json:"label"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	if _, ok := s.entry(req.Label); !ok {
		fail(w, http.StatusNotFound, "no key named "+req.Label)
		return
	}
	s.mu.Lock()
	s.acting = req.Label
	s.mu.Unlock()
	s.handleState(w, r)
}

// sendSigned publishes evt and asks for its timestamp, kept in the
// signer's ots folder; grants count only once timestamped (D003). The
// event is recorded as made here either way, so the watch doesn't
// mistake it for someone else's.
func (s *Server) sendSigned(ctx context.Context, e keyring.Entry, evt *nostr.Event) (publishView, error) {
	dir := otsDir(e)
	_ = ots.MarkSigned(dir, evt.ID)
	pv := publishView{ID: evt.ID}
	c, cancel := context.WithTimeout(ctx, s.cfg.Timeout)
	res, err := s.cfg.Publish(c, evt)
	cancel()
	if err != nil {
		return pv, err
	}
	for _, x := range res {
		rr := relayResult{Relay: x.Relay, OK: x.Err == nil}
		if x.Err != nil {
			rr.Error = x.Err.Error()
		} else {
			pv.Accepted++
		}
		pv.Relays = append(pv.Relays, rr)
	}
	if pv.Accepted == 0 {
		return pv, errors.New("no relay took it")
	}
	c, cancel = context.WithTimeout(ctx, s.cfg.Timeout)
	proof, err := s.cfg.Stamp(c, evt.ID)
	cancel()
	if err == nil {
		err = ots.Save(dir, evt, proof)
	}
	if err != nil {
		pv.StampErr = err.Error()
	} else {
		pv.Stamped = true
	}
	return pv, nil
}

type publishView struct {
	ID       string        `json:"id"`
	Relays   []relayResult `json:"relays"`
	Accepted int           `json:"accepted"`
	Stamped  bool          `json:"stamped"`
	StampErr string        `json:"stamp_error,omitempty"`
}

// actingEntry returns the acting entry and the key that signs as it.
// ctx ends the wait for a signer outside persona.
func (s *Server) actingEntry(ctx context.Context) (keyring.Entry, *keystore.Record, error) {
	s.mu.Lock()
	label := s.acting
	s.mu.Unlock()
	e, ok := s.entry(label)
	if !ok {
		return e, nil, errors.New("no key to act as")
	}
	rec := s.key(ctx, e)
	if rec == nil {
		return e, nil, fmt.Errorf("unlock %q to sign", label)
	}
	return e, rec, nil
}

type grantView struct {
	ID           string             `json:"id"`
	Depth        int                `json:"depth"`
	Gave         bool               `json:"gave"` // in the tree below the acting key
	From         string             `json:"from"` // grantor npub
	FromLabel    string             `json:"from_label,omitempty"`
	To           string             `json:"to"` // grantee npub
	ToLabel      string             `json:"to_label,omitempty"`
	Label        string             `json:"label"`
	Capabilities []string           `json:"capabilities"`
	Caps         []grant.Capability `json:"caps"`
	Partly       []bool             `json:"partly"` // per capability: withdrawn on its own
	NotBefore    string             `json:"not_before"`
	NotAfter     string             `json:"not_after"`
	Stamping     bool               `json:"stamping"` // its timestamp isn't in a Bitcoin block yet
	State        string             `json:"state"`
	Accepted     bool               `json:"accepted"`
	Withdrawn    bool               `json:"withdrawn"`
	Expired      bool               `json:"expired"`
	CanWithdraw  bool               `json:"can_withdraw"` // the acting key's withdrawal would count
	CanAccept    bool               `json:"can_accept"`
	Onward       bool               `json:"onward"` // lets its grantee grant further
	Next         []grantView        `json:"next"`
}

func (s *Server) grantViews(ns []grant.Node, me string, labels map[string]string) []grantView {
	out := []grantView{}
	for _, n := range ns {
		from, until := n.Value.Window()
		v := grantView{ID: n.Event.ID, Depth: n.Depth, Gave: n.Gave, From: npub(n.Grantor), FromLabel: labels[n.Grantor],
			To: npub(n.Grantee), ToLabel: labels[n.Grantee], Label: n.Value.Label, Caps: n.Value.Capabilities,
			NotBefore: from.Format(time.RFC3339), NotAfter: until.Format(time.RFC3339), Stamping: s.stamping(n.Event.ID), State: n.State(), Accepted: n.Accepted, Withdrawn: n.Withdrawn,
			Expired: n.Expired, Next: s.grantViews(n.Next, me, labels)}
		v.CanWithdraw = !n.Withdrawn && !n.Expired && slices.Contains(n.Withdrawers, me)
		v.CanAccept = n.Grantee == me && !n.Accepted && !n.Withdrawn && !n.Expired
		v.Onward = n.Onward() && !n.Withdrawn
		for _, c := range n.Value.Capabilities {
			v.Capabilities = append(v.Capabilities, c.String())
			v.Partly = append(v.Partly, slices.ContainsFunc(n.Partly, c.Equal))
		}
		out = append(out, v)
	}
	return out
}

func (s *Server) labels() map[string]string {
	out := map[string]string{}
	for _, e := range s.entries() {
		if e.PubKey != "" {
			out[e.PubKey] = e.Label
		}
	}
	return out
}

// handleGrants returns the acting key's tree: the grants above it
// (where its authority comes from) and below it (what it handed on).
// npub says which key the answer is for: the page may have switched.
func (s *Server) handleGrants(w http.ResponseWriter, r *http.Request) {
	me := s.currentKey()
	if me == "" {
		writeJSON(w, http.StatusOK, map[string]any{"npub": "", "up": []grantView{}, "down": []grantView{}})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Timeout)
	defer cancel()
	ctx, missing := relays.Track(ctx)
	up, down, err := grant.Tree(ctx, s.cfg.Events, me, s.cfg.Now())
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	labels := s.labels()
	writeJSON(w, http.StatusOK, map[string]any{"npub": npub(me), "up": s.grantViews(up, me, labels), "down": s.grantViews(down, me, labels), "missing": missing.Relays()})
}

// handleGrant gives a grant from the acting key. A grantee that's a
// key here accepts in the same step, so it must be unlocked too.
func (s *Server) handleGrant(w http.ResponseWriter, r *http.Request) {
	var req struct {
		To    string   `json:"to"`
		Can   []string `json:"can"`
		Days  int      `json:"days"`
		Label string   `json:"label"`
		// Request is the request of another device this answers (its ref).
		Request string `json:"request"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	from, key, err := s.actingEntry(r.Context())
	if err != nil {
		fail(w, http.StatusForbidden, err.Error())
		return
	}
	v, err := s.grantValue(req.Can, req.Days, req.Label)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	to := strings.TrimSpace(req.To)
	var local *keyring.Entry
	var localKey *keystore.Record
	grantee, perr := parseNpub(to)
	if e, ok := s.find(to); ok {
		local, grantee, perr = &e, e.PubKey, nil
		localKey = s.key(r.Context(), e)
		if localKey == nil {
			fail(w, http.StatusForbidden, fmt.Sprintf("unlock %q too: a key here accepts its grant in the same step", e.Label))
			return
		}
		grantee = localKey.Persona.PublicKey
	}
	if perr != nil {
		fail(w, http.StatusBadRequest, "grant to: a key's name here, or an npub")
		return
	}
	if req.Request != "" {
		if err := s.asking(req.Request, key.Persona.PublicKey, grantee); err != nil {
			fail(w, http.StatusConflict, err.Error())
			return
		}
	}
	out, code, err := s.give(r.Context(), from, key, grantee, local, localKey, v)
	if err != nil {
		fail(w, code, err.Error())
		return
	}
	if req.Request != "" {
		// The grant is out either way; at worst the request shows again.
		_ = s.devices().Settle(req.Request, devices.Given)
		s.wakeShare()
	}
	writeJSON(w, http.StatusOK, out)
}

// grantValue builds a grant's value from the page's lines of
// capabilities, its days and its name for readers.
func (s *Server) grantValue(can []string, days int, label string) (grant.Value, error) {
	v := grant.Value{Label: strings.TrimSpace(label)}
	for _, c := range can {
		if strings.TrimSpace(c) == "" {
			continue
		}
		cp, err := grant.ParseCapability(c)
		if err != nil {
			return v, err
		}
		v.Capabilities = append(v.Capabilities, cp)
	}
	if len(v.Capabilities) == 0 {
		return v, errors.New("say what the key may do: at least one permission")
	}
	if days <= 0 {
		days = int(grant.SuggestedWindow.Hours() / 24)
	}
	now := s.cfg.Now().UTC().Truncate(time.Second)
	v.NotBefore = now.Add(-5 * time.Minute).Unix() // clock skew between machines
	v.NotAfter = now.Add(time.Duration(days) * 24 * time.Hour).Unix()
	return v, nil
}

// give signs and publishes a grant from key to grantee. A grantee that's
// a key here (local, unlocked as localKey) accepts in the same step.
func (s *Server) give(ctx context.Context, from keyring.Entry, key *keystore.Record, grantee string,
	local *keyring.Entry, localKey *keystore.Record, v grant.Value) (map[string]any, int, error) {
	g, err := grant.NewGrant(key.Persona, grantee, v)
	if err != nil {
		return nil, http.StatusBadRequest, errors.New(strings.TrimPrefix(err.Error(), "grant: "))
	}
	var acc *nostr.Event
	if local != nil {
		if acc, err = grant.NewAccept(localKey.Persona, g); err != nil {
			return nil, http.StatusInternalServerError, err
		}
	}
	out := map[string]any{}
	pv, err := s.sendSigned(ctx, from, g)
	out["grant"] = pv
	if err != nil {
		return nil, http.StatusBadGateway, errors.New("publishing the grant: " + err.Error())
	}
	if acc != nil {
		pa, err := s.sendSigned(ctx, *local, acc)
		out["accept"] = pa
		if err != nil {
			return nil, http.StatusBadGateway, errors.New("the grant is out, but publishing its acceptance failed: " + err.Error())
		}
	}
	return out, http.StatusOK, nil
}

// findNode looks up a grant in the acting key's tree.
func (s *Server) findNode(ctx context.Context, me, id string) (grant.Node, error) {
	c, cancel := context.WithTimeout(ctx, s.cfg.Timeout)
	defer cancel()
	up, down, err := grant.Tree(c, s.cfg.Events, me, s.cfg.Now())
	if err != nil {
		return grant.Node{}, err
	}
	if n, ok := grant.Find(down, id); ok {
		return n, nil
	}
	if n, ok := grant.Find(up, id); ok {
		return n, nil
	}
	return grant.Node{}, errors.New("that grant wasn't found on the relays in this key's tree")
}

func (s *Server) handleGrantAccept(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	e, key, err := s.actingEntry(r.Context())
	if err != nil {
		fail(w, http.StatusForbidden, err.Error())
		return
	}
	l, err := s.findNode(r.Context(), key.Persona.PublicKey, req.ID)
	if err != nil {
		fail(w, http.StatusNotFound, err.Error())
		return
	}
	acc, err := grant.NewAccept(key.Persona, l.Event)
	if err != nil {
		fail(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), "grant: "))
		return
	}
	pv, err := s.sendSigned(r.Context(), e, acc)
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	s.wakeShare() // it may be one this device asked for
	writeJSON(w, http.StatusOK, map[string]any{"accept": pv})
}

// handleGrantWithdraw withdraws some (can) or all of a grant in the
// acting key's tree that its withdrawal counts for: one it gave or
// holds, or a sub-grant below one it gave.
func (s *Server) handleGrantWithdraw(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID    string   `json:"id"`
		Can   []string `json:"can"`
		Since int64    `json:"since"` // D004: compromised since this block; 0 = not
	}
	if err := readJSON(r, &req); err != nil || req.Since < 0 {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	e, key, err := s.actingEntry(r.Context())
	if err != nil {
		fail(w, http.StatusForbidden, err.Error())
		return
	}
	l, err := s.findNode(r.Context(), key.Persona.PublicKey, req.ID)
	if err != nil {
		fail(w, http.StatusNotFound, err.Error())
		return
	}
	if !slices.Contains(l.Withdrawers, key.Persona.PublicKey) {
		fail(w, http.StatusForbidden, "only the grantee or a grantor at or above a grant can withdraw it")
		return
	}
	if req.Since > 0 && l.Grantee == key.Persona.PublicKey {
		fail(w, http.StatusForbidden, "only a grantor can void what was signed under a grant; you can give it up")
		return
	}
	var caps []grant.Capability
	for _, c := range req.Can {
		cp, err := grant.ParseCapability(c)
		if err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		caps = append(caps, cp)
	}
	wd, err := grant.NewWithdrawSince(key.Persona, l.Event, caps, req.Since)
	if err != nil {
		fail(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), "grant: "))
		return
	}
	pv, err := s.sendSigned(r.Context(), e, wd)
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"withdraw": pv})
}

// handleGrantSince lists what the grantee of a grant the acting key gave
// (or one below it) signed that this computer didn't, and the block D004
// suggests withdrawing it since.
func (s *Server) handleGrantSince(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	_, key, err := s.actingEntry(r.Context())
	if err != nil {
		fail(w, http.StatusForbidden, err.Error())
		return
	}
	l, err := s.findNode(r.Context(), key.Persona.PublicKey, req.ID)
	if err != nil {
		fail(w, http.StatusNotFound, err.Error())
		return
	}
	if l.Grantee == key.Persona.PublicKey || !slices.Contains(l.Withdrawers, key.Persona.PublicKey) {
		fail(w, http.StatusForbidden, "only a grantor at or above a grant can withdraw it since a block")
		return
	}
	known := map[string]bool{}
	for _, e := range s.entries() {
		for id := range ots.Known(otsDir(e)) {
			known[id] = true
		}
	}
	c, cancel := context.WithTimeout(r.Context(), 2*s.cfg.Timeout)
	defer cancel()
	el, err := watch.SignedElsewhere(c, s.cfg.Events.Authored, []string{l.Grantee}, known, s.cfg.Heights,
		func(cl attestation.Claim) bool {
			return cl.ClaimType != grant.AcceptType && cl.ClaimType != grant.WithdrawType
		})
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	if el.Foreign == nil {
		el.Foreign = []watch.Made{}
	}
	writeJSON(w, http.StatusOK, el)
}

// checkForeign looks for grants signed by your keys that this computer
// didn't sign. A grant is the one thing a thief with your key can do
// quietly that hands your authority on, so it's worth an alert.
func (s *Server) checkForeign(ctx context.Context) ([]foreignView, error) {
	var out []foreignView
	src := grant.Once(s.cfg.Events)
	var pks []string
	for _, e := range s.entries() {
		if e.PubKey != "" {
			pks = append(pks, e.PubKey)
		}
	}
	grant.Ahead(ctx, src, pks)
	for _, e := range s.entries() {
		if e.PubKey == "" {
			continue
		}
		evs, err := src.Authored(ctx, e.PubKey)
		if err != nil {
			return nil, err
		}
		known := ots.Known(otsDir(e))
		for _, evt := range evs {
			g, err := grant.ParseGrant(evt)
			if err != nil || g.Grantor != e.PubKey || known[evt.ID] {
				continue
			}
			caps := make([]string, len(g.Value.Capabilities))
			for i, c := range g.Value.Capabilities {
				caps[i] = c.String()
			}
			out = append(out, foreignView{Label: e.Label, Grantee: npub(g.Grantee), What: strings.Join(caps, "; "), EventID: evt.ID, key: e.PubKey})
		}
	}
	return out, nil
}

// UpgradeTimestamps finishes pending timestamps for every key and
// publishes the finished proofs. The watch loop runs it.
func (s *Server) UpgradeTimestamps(ctx context.Context) {
	publish := func(ctx context.Context, evt *nostr.Event) error {
		res, err := s.cfg.Publish(ctx, evt)
		if err != nil {
			return err
		}
		for _, x := range res {
			if x.Err == nil {
				return nil
			}
		}
		return errors.New("no relay took the proof")
	}
	for _, e := range s.entries() {
		_, _ = ots.UpgradeDir(ctx, otsDir(e), s.cfg.Timeout, publish)
	}
	// Another device's proofs: that device goes first (D006).
	_, _ = ots.UpgradeOlder(ctx, s.devices().ProofDir(), s.cfg.Now().Add(-devices.ProofWait), s.cfg.Timeout, publish)
}
