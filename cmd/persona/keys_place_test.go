package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/grant"
	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/keyring"
	"github.com/lnd3/persona/internal/keystore"
)

type grantEvents struct {
	mu  sync.Mutex
	evs []*nostr.Event
}

func (f *grantEvents) Authored(_ context.Context, k string) ([]*nostr.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*nostr.Event
	for _, e := range f.evs {
		if e.PubKey == k {
			out = append(out, e)
		}
	}
	return out, nil
}

func (f *grantEvents) About(_ context.Context, k string) ([]*nostr.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*nostr.Event
	for _, e := range f.evs {
		if e.Tags.FindWithValue("p", k) != nil {
			out = append(out, e)
		}
	}
	return out, nil
}

// keys list puts each key once, under the key it holds its oldest live
// grant from, names the other grantors beside it, and lets a key that
// was made as an identity sit under another (no stored kind).
func TestKeysListTree(t *testing.T) {
	dir := t.TempDir()
	r := keyring.Ring{Root: dir, WorkFactor: 10}
	ps := map[string]identity.Persona{}
	for _, l := range []string{"main", "cinderapps", "seedmix-builds", "other"} {
		p, _ := identity.New()
		ps[l] = p
		if _, err := r.Create(l, []byte("pass"), keystore.NewRecord(p)); err != nil {
			t.Fatal(err)
		}
	}
	src := &grantEvents{}
	now := time.Now().Unix()
	give := func(from, to string, at int64) {
		t.Helper()
		v := grant.Value{Capabilities: []grant.Capability{{Can: grant.GrantType}}, NotBefore: now - 3600, NotAfter: now + 86400}
		g, err := grant.NewGrant(ps[from], ps[to].PublicKey, v)
		if err != nil {
			t.Fatal(err)
		}
		g.CreatedAt = nostr.Timestamp(at)
		g.Sign(ps[from].PrivateKey)
		acc, err := grant.NewAccept(ps[to], g)
		if err != nil {
			t.Fatal(err)
		}
		src.evs = append(src.evs, g, acc)
	}
	give("main", "cinderapps", now-300)           // an identity under the person
	give("cinderapps", "seedmix-builds", now-200) // oldest: its main parent
	give("other", "seedmix-builds", now-100)      // drawn beside it, not twice

	env := map[string]string{"PERSONA_KEYSTORE": filepath.Join(dir, "keystore.age")}
	a, out, _ := ringApp(t, env, "")
	a.grantSource = src
	if err := a.run([]string{"keys", "list"}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	got := []string{}
	for _, l := range lines {
		got = append(got, strings.Join(strings.Fields(strings.Split(l, "npub1")[0]), "")+indent(l))
	}
	want := []string{"main0", "cinderapps1", "seedmix-builds2", "other0"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("tree %v\n%s", got, out)
	}
	if !strings.Contains(lines[2], "also acts for other") || strings.Count(out.String(), "seedmix-builds") != 1 {
		t.Fatalf("second grantor:\n%s", out)
	}

	a, out, _ = ringApp(t, env, "")
	a.grantSource = src
	if err := a.run([]string{"keys", "list", "--json"}); err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		Label, Parent string
		Also          []string
	}
	json.Unmarshal(out.Bytes(), &rows)
	if len(rows) != 4 || rows[3].Label != "seedmix-builds" || rows[3].Parent != "cinderapps" || len(rows[3].Also) != 1 || rows[3].Also[0] != "other" {
		t.Fatalf("json %+v", rows)
	}
}

func indent(l string) string {
	return string(rune('0' + (len(l)-len(strings.TrimLeft(l, " ")))/2))
}

// A machine holding only a builder key says so, rather than "no
// keystore yet".
func TestNoMainKey(t *testing.T) {
	dir := t.TempDir()
	p, _ := identity.New()
	if _, err := (keyring.Ring{Root: dir, WorkFactor: 10}).Create("seedmix-builds", []byte("pass"), keystore.NewRecord(p)); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"PERSONA_KEYSTORE": filepath.Join(dir, "keystore.age")}
	_, _, err := ringRun(t, env, "pass\n", "whoami")
	if err == nil || !strings.Contains(err.Error(), "no main key") || !strings.Contains(err.Error(), "--as") || !strings.Contains(err.Error(), "seedmix-builds") {
		t.Fatalf("got %v", err)
	}
}
