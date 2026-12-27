// Package signer asks a signer on this computer to sign with keys that
// persona doesn't have (D007). The interface is persona's own and open:
// docs/signer.md describes it, and any program may offer it. notevault
// is the first that does; no notevault code is imported.
//
// persona is complete without a signer. Nothing here runs until the user
// connects one.
//
// The signer never hands over a private key, only public keys and
// signatures, and it decides (with the user, in its own window) what it
// signs. identity.Persona.Sign checks what comes back.
package signer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/identity"
)

const (
	// Name is what the signer is called in persona's texts.
	Name = "notevault"
	// DefaultURL is where notevault listens.
	DefaultURL = "http://127.0.0.1:8095"
	// AppName is how persona names itself to the signer.
	AppName = "persona"
	// MaxBatch is how many events one request may hold.
	MaxBatch = 3

	scope   = "nostr"
	maxKeys = 200
)

// The signer waits 5 minutes for access and 2 for a signature; persona
// waits a little longer, so the signer's own answer arrives.
var (
	accessWait = 5*time.Minute + 15*time.Second
	signWait   = 2*time.Minute + 15*time.Second
	listWait   = 5 * time.Second
)

var (
	ErrNotRunning = errors.New(Name + " isn't running on this computer")
	ErrNoAccess   = errors.New(Name + " doesn't allow persona (any more): connect it again")
	ErrRefused    = errors.New("refused in " + Name)
	ErrNotOffered = errors.New(Name + " doesn't offer this key to apps: turn that on for it there, outside folders with their own PIN")
	ErrNoAnswer   = errors.New("nobody answered in " + Name + " in time: try again")
	ErrChanged    = errors.New("the key changed in " + Name + " meanwhile: try again")
	ErrLocked     = errors.New(Name + " is locked: unlock it, then try again")
	ErrBusy       = errors.New("too many programs are waiting for an answer in " + Name + ": answer them, then try again")
)

// Key is one key the signer offers: public only.
type Key struct {
	PubKey string `json:"pubkey"`
	Name   string `json:"name"`
}

// Client is a connection to the local signer.
type Client struct {
	URL   string // "" means DefaultURL
	Token string
}

// CheckURL accepts only an http address on this computer: what is sent
// there is a token and events nobody has seen yet.
func CheckURL(s string) error {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "http" || u.Host == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" {
		return fmt.Errorf("the signer's address must look like %s", DefaultURL)
	}
	if ip := net.ParseIP(u.Hostname()); u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return errors.New("the signer must be on this computer (127.0.0.1)")
	}
	return nil
}

// No proxy: the address is this computer's. No redirects: the token must
// not follow one.
var httpClient = &http.Client{Transport: &http.Transport{Proxy: nil, MaxIdleConns: 2, IdleConnTimeout: 30 * time.Second},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (c Client) do(ctx context.Context, wait time.Duration, path string, in, out any) error {
	base := c.URL
	if base == "" {
		base = DefaultURL
	}
	if err := CheckURL(base); err != nil {
		return err
	}
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, strings.TrimRight(base, "/")+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	res, err := httpClient.Do(req)
	if err != nil {
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case callCtx.Err() != nil:
			return ErrNoAnswer
		}
		return ErrNotRunning
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return ErrNoAccess
	case http.StatusForbidden:
		return ErrRefused
	case http.StatusNotFound:
		return ErrNotOffered
	case http.StatusRequestTimeout:
		return ErrNoAnswer
	case http.StatusConflict:
		return ErrChanged
	case http.StatusLocked:
		return ErrLocked
	case http.StatusTooManyRequests:
		return ErrBusy
	default:
		var a struct{ Error string }
		_ = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&a)
		if a.Error = clean(a.Error); a.Error == "" {
			a.Error = fmt.Sprintf("HTTP %d", res.StatusCode)
		}
		return errors.New(Name + " answered: " + a.Error)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(out); err != nil {
		return errors.New("what answers at " + Name + "'s address isn't a signer persona knows")
	}
	return nil
}

// clean keeps the signer's text to one short printable line.
func clean(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, s))
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + "…"
	}
	return s
}

// RequestAccess asks to be allowed and waits for the user's answer in
// the signer's window. The token is given once: keep it (Save).
func (c Client) RequestAccess(ctx context.Context) (string, error) {
	c.Token = ""
	var a struct{ Token string }
	err := c.do(ctx, accessWait, "/v1/apps/request", map[string]string{"name": AppName, "scope": scope}, &a)
	if errors.Is(err, ErrNotOffered) { // 404 here: no vault to ask
		return "", errors.New(Name + " has no vault yet: make one there first")
	}
	if err == nil && a.Token == "" {
		err = errors.New(Name + " gave an unexpected answer")
	}
	return a.Token, err
}

// Keys lists the keys the user offers to apps.
func (c Client) Keys(ctx context.Context) ([]Key, error) {
	var a struct{ Keys []Key }
	if err := c.do(ctx, listWait, "/v1/nostr/keys", struct{}{}, &a); err != nil {
		return nil, err
	}
	out := []Key{}
	seen := map[string]bool{}
	for _, k := range a.Keys {
		k.PubKey, k.Name = strings.ToLower(k.PubKey), clean(k.Name)
		if nostr.IsValidPublicKey(k.PubKey) && !seen[k.PubKey] && len(out) < maxKeys {
			seen[k.PubKey] = true
			out = append(out, k)
		}
	}
	return out, nil
}

// Signed says on which computer the signer signed an event.
type Signed struct {
	ID         string `json:"id"`
	PubKey     string `json:"pubkey"`
	DeviceName string `json:"device_name"`
	Device     string `json:"device"` // the signer's id for that computer
	This       bool   `json:"this"`   // it was this one
}

// maxAsk is how many events one request asks about.
const maxAsk = 500

// Signed asks which of the events ids, by pubKey, the signer signed on
// any of the user's computers, and where. It never asks the user. Only
// events asked about are returned, each once and with a name.
func (c Client) Signed(ctx context.Context, pubKey string, ids []string) ([]Signed, error) {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var out []Signed
	for len(ids) > 0 { // never with an empty list: that means every event
		n := min(len(ids), maxAsk)
		var a struct{ Signed []Signed }
		if err := c.do(ctx, listWait, "/v1/nostr/signed", map[string]any{"pubkey": pubKey, "ids": ids[:n]}, &a); err != nil {
			return nil, err
		}
		ids = ids[n:]
		for _, x := range a.Signed {
			if !want[x.ID] || x.PubKey != pubKey {
				continue
			}
			delete(want, x.ID)
			if x.DeviceName = clean(x.DeviceName); x.DeviceName == "" {
				if x.DeviceName = clean(x.Device); x.DeviceName == "" {
					x.DeviceName = "a computer without a name"
				}
			}
			out = append(out, x)
		}
	}
	return out, nil
}

// unsigned is an event as it's sent: the signer sets the rest itself.
type unsigned struct {
	Kind      int             `json:"kind"`
	CreatedAt nostr.Timestamp `json:"created_at"`
	Content   string          `json:"content"`
	Tags      nostr.Tags      `json:"tags"`
}

// Sign asks for signatures on one to MaxBatch events and waits for the
// user's answer. The caller checks the result (identity.Persona.Sign).
func (c Client) Sign(ctx context.Context, pubKey string, evts []nostr.Event) ([]nostr.Event, error) {
	if len(evts) == 0 || len(evts) > MaxBatch {
		return nil, fmt.Errorf("a signer takes 1 to %d events at a time", MaxBatch)
	}
	in := make([]unsigned, len(evts))
	for i, e := range evts {
		in[i] = unsigned{e.Kind, e.CreatedAt, e.Content, e.Tags}
		if in[i].Tags == nil {
			in[i].Tags = nostr.Tags{}
		}
	}
	var a struct{ Events []nostr.Event }
	err := c.do(ctx, signWait, "/v1/nostr/sign", map[string]any{"pubkey": pubKey, "events": in}, &a)
	return a.Events, err
}

// Bound is a Client as an identity.Signer: Ctx ends the wait for the
// user, and Asking (if set) is called before each request.
type Bound struct {
	Client Client
	Ctx    context.Context
	Asking func()
}

func (b *Bound) SignEvents(pubKey string, evts []nostr.Event) ([]nostr.Event, error) {
	if b.Asking != nil {
		b.Asking()
	}
	return b.Client.Sign(b.Ctx, pubKey, evts)
}

// testKind is an ephemeral kind nothing uses: relays don't keep it, and
// the test event isn't sent to any.
const testKind = 20330

// Test has key sign an event that says what it is and is then dropped,
// to be sure the signer holds that very key.
func Test(key identity.Persona) error {
	return key.Sign(&nostr.Event{Kind: testKind, CreatedAt: nostr.Now(),
		Content: "A test from persona, to check that this key works in " + Name + ". It isn't published."})
}

// file is where the connection is kept, in persona's folder.
const file = "signer.json"

type saved struct {
	URL   string `json:"url,omitempty"`
	Token string `json:"token"`
}

// Load reads the connection kept in root; ok is false if there is none.
func Load(root string) (Client, bool) {
	raw, err := os.ReadFile(filepath.Join(root, file))
	if err != nil {
		return Client{}, false
	}
	var s saved
	if json.Unmarshal(raw, &s) != nil || s.Token == "" {
		return Client{}, false
	}
	return Client{URL: s.URL, Token: s.Token}, true
}

// Save keeps the connection in root, readable by this user only.
func Save(root string, c Client) error {
	raw, err := json.Marshal(saved{c.URL, c.Token})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	path := filepath.Join(root, file)
	if err := os.WriteFile(path+".tmp", raw, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// Forget drops the connection. Revoking the access is the user's to do
// in the signer.
func Forget(root string) error {
	err := os.Remove(filepath.Join(root, file))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
