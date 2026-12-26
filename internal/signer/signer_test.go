package signer_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/signer"
	"github.com/lnd3/persona/internal/signer/signertest"
)

func TestClient(t *testing.T) {
	ctx := context.Background()
	st := signertest.New(t)
	me, _ := identity.New()
	st.Offer("My\nname", me)
	c := signer.Client{URL: st.URL}
	if _, err := c.Keys(ctx); !errors.Is(err, signer.ErrNoAccess) {
		t.Fatalf("without a token: %v", err)
	}
	st.Refuse(true)
	if _, err := c.RequestAccess(ctx); !errors.Is(err, signer.ErrRefused) {
		t.Fatalf("refused access: %v", err)
	}
	st.Refuse(false)
	tok, err := c.RequestAccess(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c.Token = tok
	keys, err := c.Keys(ctx)
	if err != nil || len(keys) != 1 || keys[0].PubKey != me.PublicKey || keys[0].Name != "My name" {
		t.Fatalf("%+v %v", keys, err)
	}
	p := identity.Persona{PublicKey: me.PublicKey, Signer: &signer.Bound{Client: c, Ctx: ctx}}
	evts := []*nostr.Event{{Kind: 1, CreatedAt: 1, Content: "one"}, {Kind: 1, CreatedAt: 2, Content: "two"}, {Kind: 1, CreatedAt: 3}}
	if err := p.Sign(evts...); err != nil {
		t.Fatal(err)
	}
	if n := len(st.Asked()); n != 1 {
		t.Fatalf("three events took %d questions", n)
	}
	if err := p.Sign(append(evts, evts...)...); err == nil {
		t.Fatal("more than a batch went out")
	}
	for code, want := range map[int]error{401: signer.ErrNoAccess, 403: signer.ErrRefused, 404: signer.ErrNotOffered,
		408: signer.ErrNoAnswer, 409: signer.ErrChanged, 423: signer.ErrLocked, 429: signer.ErrBusy} {
		st.Fail(code)
		if err := signer.Test(p); !errors.Is(err, want) {
			t.Errorf("%d: %v", code, err)
		}
	}
	st.Fail(500)
	if err := signer.Test(p); err == nil {
		t.Error("500 taken for a signature")
	}
	st.Fail(0)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := c.Keys(canceled); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
	if _, err := (signer.Client{URL: "http://127.0.0.1:1", Token: "x"}).Keys(ctx); !errors.Is(err, signer.ErrNotRunning) {
		t.Errorf("nothing there: %v", err)
	}
}

// The token goes to this computer only, and follows no redirect.
func TestStaysHere(t *testing.T) {
	for _, u := range []string{"https://127.0.0.1:8095", "http://example.org", "http://10.0.0.1:8095", "http://127.0.0.1.example.org",
		"http://user@127.0.0.1:8095", "http://127.0.0.1:8095/x", "127.0.0.1:8095", ""} {
		if signer.CheckURL(u) == nil {
			t.Errorf("%q accepted", u)
		}
		if u == "" {
			continue // the default
		}
		if _, err := (signer.Client{URL: u, Token: "x"}).Keys(context.Background()); err == nil || errors.Is(err, signer.ErrNotRunning) {
			t.Errorf("%q was contacted: %v", u, err)
		}
	}
	for _, u := range []string{signer.DefaultURL, "http://localhost:9", "http://[::1]:9/"} {
		if err := signer.CheckURL(u); err != nil {
			t.Error(err)
		}
	}
	hit := false
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer elsewhere.Close()
	from := httptest.NewServer(http.RedirectHandler(elsewhere.URL, http.StatusTemporaryRedirect))
	defer from.Close()
	if _, err := (signer.Client{URL: from.URL, Token: "x"}).Keys(context.Background()); err == nil || hit {
		t.Fatal("followed a redirect")
	}
}

func TestSaved(t *testing.T) {
	root := filepath.Join(t.TempDir(), "new")
	if _, ok := signer.Load(root); ok {
		t.Fatal("a connection out of nothing")
	}
	if err := signer.Save(root, signer.Client{URL: "http://127.0.0.1:1", Token: "tok"}); err != nil {
		t.Fatal(err)
	}
	if c, ok := signer.Load(root); !ok || c.Token != "tok" || c.URL != "http://127.0.0.1:1" {
		t.Fatalf("%+v", c)
	}
	if fi, _ := os.Stat(filepath.Join(root, "signer.json")); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
	if err := signer.Forget(root); err != nil {
		t.Fatal(err)
	}
	if err := signer.Forget(root); err != nil {
		t.Fatal(err)
	}
	if _, ok := signer.Load(root); ok {
		t.Fatal("still connected")
	}
}

// Which computer signed: only what was asked about counts, by the key it
// was asked for, and a long list goes in parts.
func TestSigned(t *testing.T) {
	st := signertest.New(t)
	me, _ := identity.New()
	st.Offer("me", me)
	ctx := context.Background()
	c := signer.Client{URL: st.URL}
	tok, err := c.RequestAccess(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c.Token = tok
	other, _ := identity.New()
	st.SignedOn("mini1\x1b[31m", me.PublicKey, "a")
	st.SignedOn("", me.PublicKey, "b")
	st.SignedOn("mini1", me.PublicKey, signertest.Unasked)
	st.SignedOn("mini1", other.PublicKey, "c") // another key's
	ids := []string{"a", "b", "c"}
	for i := range 1200 {
		ids = append(ids, fmt.Sprint("x", i))
	}
	st.SignedOn("last", me.PublicKey, "x1199")
	got, err := c.Signed(ctx, me.PublicKey, ids)
	if err != nil || len(got) != 3 {
		t.Fatalf("%+v %v", got, err)
	}
	by := map[string]signer.Signed{}
	for _, x := range got {
		by[x.ID] = x
	}
	if by["a"].DeviceName != "mini1 [31m" || !by["b"].This || by["b"].DeviceName == "" || by["x1199"].DeviceName != "last" {
		t.Fatalf("%+v", by)
	}
	if got, err := c.Signed(ctx, me.PublicKey, nil); err != nil || got != nil {
		t.Fatalf("asked about nothing: %+v %v", got, err)
	}
	if _, err := c.Signed(ctx, other.PublicKey, ids); !errors.Is(err, signer.ErrNotOffered) {
		t.Fatal(err)
	}
}
