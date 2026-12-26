package devices

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/lnd3/persona/internal/grant"
	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/keyring"
	"github.com/lnd3/persona/internal/revocation"
	"github.com/lnd3/persona/internal/tunnel/tunneltest"
)

const rel = "org.cinderapps.hearth.software.release:app=persona"

func entriesOf(t *testing.T, r keyring.Ring) []keyring.Entry {
	t.Helper()
	all, err := r.List()
	if err != nil {
		t.Fatal(err)
	}
	return all
}

// give hands from's records to to, through JSON as a file does.
func give(t *testing.T, from Store, fr keyring.Ring, to Store, at time.Time) {
	t.Helper()
	keys, err := from.Shared(entriesOf(t, fr))
	if err != nil {
		t.Fatal(err)
	}
	r, err := from.Export(keys, nil, at)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(r)
	if _, err := to.Import(bytes.NewReader(raw), at); err != nil {
		t.Fatal(err)
	}
}

func TestRequestRoundTrip(t *testing.T) {
	lap, lapRing, _ := laptop(t)
	desk, deskRing, _ := laptop(t)
	lapKey, deskKey := entriesOf(t, lapRing)[0].PubKey, entriesOf(t, deskRing)[0].PubKey
	want := Request{Key: lapKey, From: deskKey, Can: []string{rel, " "}, Days: 30, Name: "laptop builds"}
	if _, err := lap.NewRequest(want, now); err == nil {
		t.Fatal("asked for a key no device says it holds")
	}
	give(t, desk, deskRing, lap, now)
	q, err := lap.NewRequest(want, now)
	if err != nil || len(q.Can) != 1 {
		t.Fatalf("%+v %v", q, err)
	}
	if err := lap.LeaveOut(lapKey, true); err != nil {
		t.Fatal(err)
	}
	if err := lap.Ask(q); err == nil {
		t.Fatal("asked with a key that's left out, so nobody would hear it")
	}
	if err := lap.LeaveOut(lapKey, false); err != nil {
		t.Fatal(err)
	}
	if err := lap.Ask(q); err != nil {
		t.Fatal(err)
	}
	give(t, lap, lapRing, desk, now.Add(time.Minute))
	in, err := desk.Asking(entriesOf(t, deskRing))
	if err != nil || len(in) != 1 || in[0].Key != lapKey || in[0].Days != 30 || in[0].Label != "builds" || in[0].Can[0] != rel {
		t.Fatalf("asking %+v %v", in, err)
	}
	// A device without the key asked for isn't bothered.
	if in, _ := desk.Asking(nil); len(in) != 0 {
		t.Fatalf("shown to the wrong device: %+v", in)
	}
	// Declined: gone here, and the laptop hears it.
	if err := desk.Settle(in[0].Ref, "maybe"); err == nil {
		t.Fatal("took a bad answer")
	}
	if err := desk.Settle(in[0].Ref, Declined); err != nil {
		t.Fatal(err)
	}
	give(t, lap, lapRing, desk, now.Add(2*time.Minute)) // again: stays gone
	if in, _ := desk.Asking(entriesOf(t, deskRing)); len(in) != 0 {
		t.Fatalf("still asking: %+v", in)
	}
	give(t, desk, deskRing, lap, now.Add(3*time.Minute))
	if sn, _ := lap.Load(); sn.DeclinedBy(q.ID) == "" {
		t.Fatal("the laptop doesn't hear it was declined")
	}
	// Asking again replaces the request; stopping takes it off the desktop.
	q2, _ := lap.NewRequest(want, now)
	if err := lap.Ask(q2); err != nil {
		t.Fatal(err)
	}
	if mine, _ := lap.Asked(); len(mine) != 1 || mine[0].ID != q2.ID {
		t.Fatalf("open: %+v", mine)
	}
	give(t, lap, lapRing, desk, now.Add(4*time.Minute))
	if in, _ := desk.Asking(entriesOf(t, deskRing)); len(in) != 1 {
		t.Fatalf("the new request: %+v", in)
	}
	if err := lap.Unask(q2.ID); err != nil {
		t.Fatal(err)
	}
	give(t, lap, lapRing, desk, now.Add(5*time.Minute))
	if in, _ := desk.Asking(entriesOf(t, deskRing)); len(in) != 0 {
		t.Fatalf("still asking after it stopped: %+v", in)
	}
}

// Another device sees every request. Copying one's id must not let it
// answer for, hide or stand in for that one.
func TestRequestIDCopied(t *testing.T) {
	desk, deskRing, _ := laptop(t)
	from := entriesOf(t, deskRing)[0].PubKey
	req := func(dev, key string) {
		r := Records{Version: Version, Device: Device{ID: strings.Repeat(dev, 16), Name: "dev-" + dev}, Made: now, Keys: []Key{{Key: id(key), Label: "k"}},
			Requests: []Request{{ID: strings.Repeat("ab", 16), Key: id(key), From: from, Can: []string{rel}, Days: 1, Made: now}}}
		raw, _ := json.Marshal(r)
		if _, err := desk.Import(bytes.NewReader(raw), now); err != nil {
			t.Fatal(err)
		}
	}
	req("11", "a")
	req("22", "b")
	in, _ := desk.Asking(entriesOf(t, deskRing))
	if len(in) != 2 || in[0].Ref == in[1].Ref {
		t.Fatalf("%+v", in)
	}
	if err := desk.Settle(in[1].Ref, Given); err != nil {
		t.Fatal(err)
	}
	left, _ := desk.Asking(entriesOf(t, deskRing))
	if len(left) != 1 || left[0].Ref != in[0].Ref {
		t.Fatalf("answering one hid the other: %+v", left)
	}
}

func TestBadRequestsRefused(t *testing.T) {
	desk, _, _ := laptop(t)
	ok := Request{ID: strings.Repeat("ab", 16), Key: id("a"), From: id("b"), Can: []string{rel}, Days: 1, Made: now}
	try := func(f func(*Records)) error {
		r := Records{Version: Version, Device: Device{ID: strings.Repeat("cd", 16), Name: "x"}, Made: now, Keys: []Key{{Key: id("a"), Label: "k"}}, Requests: []Request{ok}}
		r.Requests[0].Can = []string{rel}
		f(&r)
		raw, _ := json.Marshal(r)
		_, err := desk.Import(bytes.NewReader(raw), now)
		return err
	}
	if err := try(func(*Records) {}); err != nil {
		t.Fatal(err)
	}
	for name, f := range map[string]func(*Records){
		"id":             func(r *Records) { r.Requests[0].ID = "../../x" },
		"key":            func(r *Records) { r.Requests[0].Key = "zz" },
		"someone's key":  func(r *Records) { r.Requests[0].Key = id("c") },
		"itself":         func(r *Records) { r.Requests[0].From = id("a") },
		"no days":        func(r *Records) { r.Requests[0].Days = 0 },
		"too long":       func(r *Records) { r.Requests[0].Days = 1000 },
		"nothing":        func(r *Records) { r.Requests[0].Can = nil },
		"revocation":     func(r *Records) { r.Requests[0].Can = []string{revocation.RevokeClaimType} },
		"accepting":      func(r *Records) { r.Requests[0].Can = []string{grant.AcceptType} },
		"escape codes":   func(r *Records) { r.Requests[0].Can = []string{rel + "\x1b[2K"} },
		"hidden newline": func(r *Records) { r.Requests[0].Can = []string{rel + "\n" + grant.GrantType} },
		"right-to-left":  func(r *Records) { r.Requests[0].Name = "a\u202eb" },
		"too many":       func(r *Records) { r.Requests = append(make([]Request, 0), slicesRepeat(ok, maxRequests+1)...) },
		"declined id":    func(r *Records) { r.Declined = []string{"nope"} },
	} {
		if err := try(f); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
}

func slicesRepeat(r Request, n int) (out []Request) {
	for range n {
		out = append(out, r)
	}
	return out
}

// Only a grant within what was asked is accepted unseen.
func TestRequestFits(t *testing.T) {
	from, _ := identity.New()
	key, _ := identity.New()
	other, _ := identity.New()
	q := Request{Key: key.PublicKey, From: from.PublicKey, Can: []string{rel, "org.example.a"}, Days: 30, Made: time.Now()}
	mk := func(by identity.Persona, to string, days int, can ...string) grant.Grant {
		v := grant.Value{NotBefore: time.Now().Add(-5 * time.Minute).Unix(), NotAfter: time.Now().Add(time.Duration(days) * 24 * time.Hour).Unix()}
		for _, c := range can {
			p, err := grant.ParseCapability(c)
			if err != nil {
				t.Fatal(err)
			}
			v.Capabilities = append(v.Capabilities, p)
		}
		e, err := grant.NewGrant(by, to, v)
		if err != nil {
			t.Fatal(err)
		}
		g, err := grant.ParseGrant(e)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	k := key.PublicKey
	for _, c := range []struct {
		name string
		g    grant.Grant
		ok   bool
	}{
		{"as asked", mk(from, k, 30, rel, "org.example.a"), true},
		{"less", mk(from, k, 7, rel), true},
		{"narrower", mk(from, k, 30, rel+",tag=v1"), true},
		{"longer", mk(from, k, 31, rel), false},
		{"wider", mk(from, k, 30, "org.cinderapps.hearth.software.release"), false},
		{"another app", mk(from, k, 30, "org.cinderapps.hearth.software.release:app=wisp"), false},
		{"granting on", mk(from, k, 30, rel, grant.GrantType), false},
		{"someone else's", mk(other, k, 30, rel), false},
		{"another key", mk(from, other.PublicKey, 30, rel), false},
	} {
		if err := q.Fits(c.g); (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	old := q
	old.Made = time.Now().Add(2 * time.Hour)
	l := grant.Listed{Grant: mk(from, k, 30, rel)}
	if !q.Answers(l) || old.Answers(l) {
		t.Error("an earlier grant counts as the answer")
	}
	// Accepted just before asking for something more: not the answer.
	l.Accepted, l.AcceptedAt = true, q.Made.Add(-2*time.Second)
	if q.Answers(l) {
		t.Error("a grant accepted before the request answers it")
	}
	l.AcceptedAt = q.Made.Add(time.Second)
	if !q.Answers(l) {
		t.Error("a grant accepted since the request doesn't")
	}
	l.Withdrawn = true
	if q.Answers(l) {
		t.Error("a withdrawn grant answers")
	}
}

// A persona that didn't read requests before asks for the records again
// after its update: the other device thinks it has them.
func TestReadsMoreAsksAgain(t *testing.T) {
	c := &clock{now}
	_, pcs := tunneltest.New(t, c.now, "Desktop", "Laptop")
	pcs[0].Licensed = true
	desk, lap := sharer(t, pcs[0], c), sharer(t, pcs[1], c)
	on(t, desk, true)
	on(t, lap, false)
	round(t, desk, lap, desk, lap, desk, lap)
	n := pcs[1].SentItems()
	round(t, desk, lap)
	if pcs[1].SentItems() != n {
		t.Fatal("not settled")
	}
	if err := desk.Store.changeSharing(func(x *sharing) {
		for _, p := range x.Peers {
			p.Asked = 1
		}
	}); err != nil {
		t.Fatal(err)
	}
	round(t, desk, lap)
	if pcs[1].SentItems() != n+1 {
		t.Fatalf("sent %d more", pcs[1].SentItems()-n)
	}
}
