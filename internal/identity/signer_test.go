package identity

import (
	"errors"
	"testing"

	"github.com/nbd-wtf/go-nostr"
)

// outside signs with sk and then does what twist says.
type outside struct {
	sk    string
	twist func([]nostr.Event) []nostr.Event
	err   error
}

func (o *outside) SignEvents(_ string, evts []nostr.Event) ([]nostr.Event, error) {
	out := append([]nostr.Event(nil), evts...)
	for i := range out {
		_ = out[i].Sign(o.sk)
	}
	if o.twist != nil {
		out = o.twist(out)
	}
	return out, o.err
}

func TestSignOutside(t *testing.T) {
	local, _ := New()
	other, _ := New()
	two := func() []*nostr.Event {
		return []*nostr.Event{{Kind: 1, CreatedAt: 1, Content: "a <b> & \"c\"\n"}, {Kind: 3300, CreatedAt: 2, Tags: nostr.Tags{{"p", "x"}}}}
	}
	o := &outside{sk: local.PrivateKey}
	p := Persona{PublicKey: local.PublicKey, Signer: o}

	evts := two()
	if err := p.Sign(evts...); err != nil {
		t.Fatal(err)
	}
	for _, e := range evts {
		if ok, err := e.CheckSignature(); !ok || err != nil || e.ID != e.GetID() || e.PubKey != p.PublicKey {
			t.Fatalf("not signed: %+v", e)
		}
	}

	for name, bad := range map[string]*outside{
		"another key":  {sk: other.PrivateKey},
		"too few":      {sk: local.PrivateKey, twist: func(e []nostr.Event) []nostr.Event { return e[:1] }},
		"swapped":      {sk: local.PrivateKey, twist: func(e []nostr.Event) []nostr.Event { return []nostr.Event{e[1], e[0]} }},
		"no signature": {sk: local.PrivateKey, twist: func(e []nostr.Event) []nostr.Event { e[1].Sig = ""; return e }},
		"wrong id":     {sk: local.PrivateKey, twist: func(e []nostr.Event) []nostr.Event { e[1].ID = e[0].ID; return e }},
		"changed event, signed": {sk: local.PrivateKey, twist: func(e []nostr.Event) []nostr.Event {
			e[1].Content = "I hand over everything"
			_ = e[1].Sign(local.PrivateKey)
			return e
		}},
		"refused": {sk: local.PrivateKey, err: errors.New("no")},
	} {
		evts := two()
		p.Signer = bad
		if err := p.Sign(evts...); err == nil {
			t.Errorf("%s: accepted", name)
		}
		for _, e := range evts {
			if e.Sig != "" || e.ID != "" || e.PubKey != "" {
				t.Errorf("%s: an event was changed", name)
			}
		}
	}

	// Without a key or a signer nothing is signed, and there's no nsec.
	p.Signer = nil
	if err := p.Sign(two()...); !errors.Is(err, ErrNoPrivateKey) {
		t.Fatalf("%v", err)
	}
	if _, err := p.Nsec(); !errors.Is(err, ErrNoPrivateKey) {
		t.Fatalf("%v", err)
	}
	// And a key kept here signs as before.
	evts = two()
	if err := local.Sign(evts...); err != nil {
		t.Fatal(err)
	}
}
