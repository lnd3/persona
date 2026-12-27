package grant

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/attestation"
	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/revocation"
)

const releaseType = "org.cinderapps.hearth.software.release"

func key(t *testing.T) identity.Persona {
	p, err := identity.New()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// world is a fake public record: events by author, OTS proofs and
// revocations.
type world struct {
	t       *testing.T
	events  map[string][]*nostr.Event
	proofs  map[string]Proof
	revoked map[string]int64 // key -> proven revocation height (0 = unproven)
	since   map[string]int64 // key -> block it was marked compromised since (D004)
	block   int64
}

func newWorld(t *testing.T) *world {
	return &world{t: t, events: map[string][]*nostr.Event{}, proofs: map[string]Proof{}, revoked: map[string]int64{}, since: map[string]int64{}, block: 900_000}
}

func (w *world) Authored(_ context.Context, k string) ([]*nostr.Event, error) {
	return w.events[k], nil
}

// add publishes evt, unproven.
func (w *world) add(evt *nostr.Event, err error) *nostr.Event {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
	w.events[evt.PubKey] = append(w.events[evt.PubKey], evt)
	return evt
}

func (w *world) stamp(evt *nostr.Event, at time.Time) {
	w.block++
	w.proofs[evt.ID] = Proof{Height: w.block, Time: at}
}

func (w *world) inputs() Inputs {
	return Inputs{
		Source: w,
		Proven: func(_ context.Context, ids []string) (map[string]Proof, error) {
			out := map[string]Proof{}
			for _, id := range ids {
				if p, ok := w.proofs[id]; ok {
					out[id] = p
				}
			}
			return out, nil
		},
		Revoked: func(_ context.Context, k string) (revocation.Step, bool, error) {
			h, ok := w.revoked[k]
			return revocation.Step{Key: k, RevokedHeight: h, CompromisedSince: w.since[k]}, ok, nil
		},
	}
}

func (w *world) check(evt *nostr.Event, root string) Result {
	w.t.Helper()
	r, err := Check(context.Background(), w.inputs(), evt, root)
	if err != nil {
		w.t.Fatal(err)
	}
	return r
}

func window(days int) (int64, int64) {
	now := time.Now().Unix()
	return now - 86400, now + int64(days)*86400
}

func release(app string) Capability {
	return Capability{Can: releaseType, Where: map[string]string{"app": app}}
}

// claim is a release claim signed by signer on behalf of root.
func claim(t *testing.T, signer identity.Persona, root, app string) (*nostr.Event, error) {
	return attestation.New(signer, root, releaseType, `{"app":"`+app+`","tag":"v1"}`, "release")
}

// grantAccepted publishes a grant from g to e and e's acceptance.
func (w *world) grantAccepted(g, e identity.Persona, v Value) *nostr.Event {
	w.t.Helper()
	ge := w.add(NewGrant(g, e.PublicKey, v))
	w.stamp(ge, time.Now())
	w.add(NewAccept(e, ge))
	return ge
}

func expect(t *testing.T, r Result, want Status, why string) {
	t.Helper()
	if r.Status != want || (why != "" && !strings.Contains(r.Why, why)) {
		t.Fatalf("got %s (%s), want %s containing %q", r.Status, r.Why, want, why)
	}
}

func TestOneHop(t *testing.T) {
	w := newWorld(t)
	root, build, other := key(t), key(t), key(t)
	nb, na := window(90)
	g := w.grantAccepted(root, build, Value{Capabilities: []Capability{release("persona")}, NotBefore: nb, NotAfter: na, Label: "persona builds"})

	ok := w.add(claim(t, build, root.PublicKey, "persona"))
	expect(t, w.check(ok, root.PublicKey), Pending, "timestamp")
	w.stamp(ok, time.Now())
	r := w.check(ok, root.PublicKey)
	expect(t, r, Valid, "")
	if len(r.Path) != 1 || r.Path[0].Grant != g.ID || r.Path[0].Label != "persona builds" || r.Path[0].Grantor != root.PublicKey {
		t.Fatalf("path %+v", r.Path)
	}

	// Another app, another root, the root itself, a stranger.
	expect(t, w.check(w.add(claim(t, build, root.PublicKey, "hearth")), root.PublicKey), Invalid, "doesn't allow")
	expect(t, w.check(ok, other.PublicKey), Invalid, "no chain")
	expect(t, w.check(w.add(claim(t, root, root.PublicKey, "anything")), root.PublicKey), Valid, "root itself")
	expect(t, w.check(w.add(claim(t, other, root.PublicKey, "persona")), root.PublicKey), Invalid, "no chain")
}

func TestAcceptanceRequired(t *testing.T) {
	w := newWorld(t)
	root, victim := key(t), key(t)
	nb, na := window(90)
	// Anyone can name anyone's key in a grant; without the key's
	// acceptance its signatures don't become the grantor's.
	w.add(NewGrant(root, victim.PublicKey, Value{Capabilities: []Capability{release("persona")}, NotBefore: nb, NotAfter: na}))
	c := w.add(claim(t, victim, root.PublicKey, "persona"))
	expect(t, w.check(c, root.PublicKey), Invalid, "no chain")

	// An acceptance of a grant that names another key doesn't count either.
	other := key(t)
	g := w.add(NewGrant(root, other.PublicKey, Value{Capabilities: []Capability{release("persona")}, NotBefore: nb, NotAfter: na}))
	if _, err := NewAccept(victim, g); err == nil {
		t.Fatal("accepted a grant naming another key")
	}
}

func TestTime(t *testing.T) {
	w := newWorld(t)
	root, build := key(t), key(t)
	now := time.Now().Unix()
	w.grantAccepted(root, build, Value{Capabilities: []Capability{release("persona")}, NotBefore: now - 10*86400, NotAfter: now - 86400})

	// Proven after the window ended: a thief with an expired key.
	late := w.add(claim(t, build, root.PublicKey, "persona"))
	w.stamp(late, time.Now())
	expect(t, w.check(late, root.PublicKey), Invalid, "outside")

	// Backdated into the window, but its proof is after it ended.
	back := &nostr.Event{Kind: attestation.Kind, CreatedAt: nostr.Timestamp(now - 2*86400), Content: "x",
		Tags: nostr.Tags{{"p", root.PublicKey}, {"claim_type", releaseType}, {"claim_value", `{"app":"persona"}`}}}
	back.Sign(build.PrivateKey)
	w.add(back, nil)
	w.stamp(back, time.Now())
	expect(t, w.check(back, root.PublicKey), Invalid, "after grant")

	// Not yet valid.
	w2 := newWorld(t)
	w2.grantAccepted(root, build, Value{Capabilities: []Capability{release("persona")}, NotBefore: now + 86400, NotAfter: now + 10*86400})
	early := w2.add(claim(t, build, root.PublicKey, "persona"))
	expect(t, w2.check(early, root.PublicKey), Invalid, "outside")
}

func TestWithdrawal(t *testing.T) {
	root, build := key(t), key(t)
	nb, na := window(90)
	v := Value{Capabilities: []Capability{release("persona"), release("hearth")}, NotBefore: nb, NotAfter: na}

	// A withdrawal after the claim leaves it valid; before or in the
	// same block, or unproven, it doesn't.
	for _, tc := range []struct {
		name  string
		order func(w *world, c, wd *nostr.Event)
		want  Status
	}{
		{"claim first", func(w *world, c, wd *nostr.Event) { w.stamp(c, time.Now()); w.stamp(wd, time.Now()) }, Valid},
		{"withdrawal first", func(w *world, c, wd *nostr.Event) { w.stamp(wd, time.Now()); w.stamp(c, time.Now()) }, Invalid},
		{"same block", func(w *world, c, wd *nostr.Event) {
			w.stamp(c, time.Now())
			w.proofs[wd.ID] = w.proofs[c.ID]
		}, Invalid},
		{"withdrawal unproven", func(w *world, c, wd *nostr.Event) { w.stamp(c, time.Now()) }, Invalid},
	} {
		w := newWorld(t)
		g := w.grantAccepted(root, build, v)
		c := w.add(claim(t, build, root.PublicKey, "persona"))
		wd := w.add(NewWithdraw(root, g, nil))
		tc.order(w, c, wd)
		if r := w.check(c, root.PublicKey); r.Status != tc.want {
			t.Fatalf("%s: %s (%s)", tc.name, r.Status, r.Why)
		}
	}

	// Partial: withdrawing persona leaves hearth.
	w := newWorld(t)
	g := w.grantAccepted(root, build, v)
	w.add(NewWithdraw(root, g, []Capability{release("persona")}))
	p := w.add(claim(t, build, root.PublicKey, "persona"))
	h := w.add(claim(t, build, root.PublicKey, "hearth"))
	w.stamp(p, time.Now())
	w.stamp(h, time.Now())
	expect(t, w.check(p, root.PublicKey), Invalid, "withdrawn")
	expect(t, w.check(h, root.PublicKey), Valid, "")

	// The grantee can renounce; a stranger's withdrawal is ignored.
	w = newWorld(t)
	g = w.grantAccepted(root, build, v)
	w.add(NewWithdraw(key(t), g, nil))
	c := w.add(claim(t, build, root.PublicKey, "persona"))
	w.stamp(c, time.Now())
	expect(t, w.check(c, root.PublicKey), Valid, "")
	w.add(NewWithdraw(build, g, nil))
	expect(t, w.check(c, root.PublicKey), Invalid, "")

	if _, err := NewWithdraw(root, g, []Capability{release("cinder")}); err == nil {
		t.Fatal("withdrew a capability the grant doesn't have")
	}
}

func TestChain(t *testing.T) {
	root, mid, leaf := key(t), key(t), key(t)
	nb, na := window(90)
	upper := Value{Capabilities: []Capability{{Can: GrantType}, release("persona")}, NotBefore: nb, NotAfter: na, Label: "release machines"}
	lower := Value{Capabilities: []Capability{release("persona")}, NotBefore: nb, NotAfter: na - 86400, Label: "machine 1"}

	build := func(up, low Value) (*world, *nostr.Event, *nostr.Event, *nostr.Event) {
		w := newWorld(t)
		g1 := w.grantAccepted(root, mid, up)
		g2 := w.grantAccepted(mid, leaf, low)
		c := w.add(claim(t, leaf, root.PublicKey, "persona"))
		w.stamp(c, time.Now())
		return w, g1, g2, c
	}

	w, _, g2, c := build(upper, lower)
	r := w.check(c, root.PublicKey)
	expect(t, r, Valid, "")
	if len(r.Path) != 2 || r.Path[0].Grantee != leaf.PublicKey || r.Path[1].Grantor != root.PublicKey {
		t.Fatalf("path %+v", r.Path)
	}

	// The root can cut off the lower grant directly.
	w.add(NewWithdraw(root, g2, nil))
	expect(t, w.check(c, root.PublicKey), Invalid, "")

	// Attenuation: no right to grant, a wider capability, a longer window.
	noGrant := upper
	noGrant.Capabilities = []Capability{release("persona")}
	w, _, _, c = build(noGrant, lower)
	expect(t, w.check(c, root.PublicKey), Invalid, "granting further")

	wider := lower
	wider.Capabilities = []Capability{{Can: releaseType}}
	w, _, _, c = build(upper, wider)
	expect(t, w.check(c, root.PublicKey), Invalid, "doesn't cover")

	longer := lower
	longer.NotAfter = na + 86400
	w, _, _, c = build(upper, longer)
	expect(t, w.check(c, root.PublicKey), Invalid, "outside its window")

	// The middle grant is unproven: pending.
	w, _, g2, c = build(upper, lower)
	delete(w.proofs, g2.ID)
	expect(t, w.check(c, root.PublicKey), Pending, "")
}

func TestDepth(t *testing.T) {
	w := newWorld(t)
	nb, na := window(90)
	v := Value{Capabilities: []Capability{{Can: GrantType}, release("persona")}, NotBefore: nb, NotAfter: na}
	keys := []identity.Persona{key(t), key(t), key(t), key(t), key(t)} // root + 4 grants
	for i := 0; i+1 < len(keys); i++ {
		w.grantAccepted(keys[i], keys[i+1], v)
	}
	c := w.add(claim(t, keys[4], keys[0].PublicKey, "persona"))
	w.stamp(c, time.Now())
	expect(t, w.check(c, keys[0].PublicKey), Invalid, "no chain")
	expect(t, w.check(c, keys[1].PublicKey), Valid, "") // 3 grants deep
}

func TestRevoked(t *testing.T) {
	root, build := key(t), key(t)
	nb, na := window(90)
	v := Value{Capabilities: []Capability{release("persona")}, NotBefore: nb, NotAfter: na}

	w := newWorld(t)
	w.grantAccepted(root, build, v)
	c := w.add(claim(t, build, root.PublicKey, "persona"))
	w.stamp(c, time.Now())
	w.revoked[build.PublicKey] = w.block + 1 // revoked after the claim
	expect(t, w.check(c, root.PublicKey), Valid, "")
	w.revoked[build.PublicKey] = w.proofs[c.ID].Height // the same block
	expect(t, w.check(c, root.PublicKey), Invalid, "revocation")
	w.revoked[build.PublicKey] = 0 // revoked, unproven
	expect(t, w.check(c, root.PublicKey), Invalid, "isn't timestamped")
	delete(w.revoked, build.PublicKey)

	// The root revoked before it made the grant.
	w.revoked[root.PublicKey] = 1
	expect(t, w.check(c, root.PublicKey), Invalid, "revocation")
}

func TestGrantRules(t *testing.T) {
	root, other := key(t), key(t)
	nb, na := window(90)
	bad := []Value{
		{NotBefore: nb, NotAfter: na},
		{Capabilities: []Capability{release("persona")}, NotBefore: nb, NotAfter: nb + int64(MaxWindow.Seconds()) + 1},
		{Capabilities: []Capability{release("persona")}, NotBefore: na, NotAfter: nb},
		{Capabilities: []Capability{{Can: "not namespaced"}}, NotBefore: nb, NotAfter: na},
	}
	for _, ct := range NeverGrantable {
		bad = append(bad, Value{Capabilities: []Capability{{Can: ct}}, NotBefore: nb, NotAfter: na})
	}
	for _, v := range bad {
		if _, err := NewGrant(root, other.PublicKey, v); err == nil {
			t.Fatalf("grant accepted: %+v", v)
		}
	}
	if _, err := NewGrant(root, root.PublicKey, Value{Capabilities: []Capability{release("x")}, NotBefore: nb, NotAfter: na}); err == nil {
		t.Fatal("granted to itself")
	}
	if !slicesContains(NeverGrantable, revocation.RevokeClaimType) {
		t.Fatal("key_revoke grantable")
	}
	// An application's own capability, with parameters.
	app := Capability{Can: "org.cinderapps.cinder.login", Where: map[string]string{"service": "notes"}}
	if _, err := NewGrant(root, other.PublicKey, Value{Capabilities: []Capability{app}, NotBefore: nb, NotAfter: na}); err != nil {
		t.Fatal(err)
	}
	if !app.Covers(Capability{Can: app.Can, Where: map[string]string{"service": "notes", "tier": "x"}}) ||
		app.Covers(Capability{Can: app.Can}) {
		t.Fatal("covers")
	}
}

func slicesContains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// D004: a grantor's withdrawal "since block N" voids acts from N on,
// even those made before the withdrawal; the grantee's is ignored.
func TestWithdrawSince(t *testing.T) {
	root, build := key(t), key(t)
	nb, na := window(90)
	v := Value{Capabilities: []Capability{release("persona")}, NotBefore: nb, NotAfter: na}

	setup := func() (*world, *nostr.Event, *nostr.Event, *nostr.Event) {
		w := newWorld(t)
		g := w.grantAccepted(root, build, v)
		early := w.add(claim(t, build, root.PublicKey, "persona"))
		w.stamp(early, time.Now()) // block b+1
		late := w.add(claimTag(t, build, root.PublicKey, "v2"))
		w.stamp(late, time.Now()) // block b+2, the thief's
		return w, g, early, late
	}

	w, g, early, late := setup()
	n := w.proofs[late.ID].Height
	wd := w.add(NewWithdrawSince(root, g, nil, n))
	w.stamp(wd, time.Now())
	expect(t, w.check(early, root.PublicKey), Valid, "")
	expect(t, w.check(late, root.PublicKey), Invalid, "withdrawn")

	// Unproven, the withdrawal still voids from N on (it can't help).
	w, g, early, late = setup()
	w.add(NewWithdrawSince(root, g, nil, w.proofs[late.ID].Height))
	expect(t, w.check(late, root.PublicKey), Invalid, "")

	// The grantee's since_block is ignored: it only gives the grant up.
	w, g, early, late = setup()
	wd = w.add(NewWithdrawSince(build, g, nil, 1))
	w.stamp(wd, time.Now())
	expect(t, w.check(early, root.PublicKey), Valid, "")
	expect(t, w.check(late, root.PublicKey), Valid, "")

	// A since_block above the withdrawal's own block changes nothing.
	w, g, early, late = setup()
	wd = w.add(NewWithdrawSince(root, g, nil, w.block+100))
	w.stamp(wd, time.Now())
	expect(t, w.check(late, root.PublicKey), Valid, "")
}

// D004 down a chain: the root withdraws the middle grant since N, and
// the leaf's acts from N on stop counting, though the leaf's own grant
// was made before N and wasn't touched.
func TestWithdrawSinceChain(t *testing.T) {
	root, mid, leaf := key(t), key(t), key(t)
	nb, na := window(90)
	upper := Value{Capabilities: []Capability{{Can: GrantType}, release("persona")}, NotBefore: nb, NotAfter: na}
	lower := Value{Capabilities: []Capability{release("persona")}, NotBefore: nb, NotAfter: na - 86400}
	w := newWorld(t)
	g1 := w.grantAccepted(root, mid, upper)
	w.grantAccepted(mid, leaf, lower)
	early := w.add(claim(t, leaf, root.PublicKey, "persona"))
	w.stamp(early, time.Now())
	late := w.add(claimTag(t, leaf, root.PublicKey, "v2"))
	w.stamp(late, time.Now())
	wd := w.add(NewWithdrawSince(root, g1, nil, w.proofs[late.ID].Height))
	w.stamp(wd, time.Now())
	expect(t, w.check(early, root.PublicKey), Valid, "")
	expect(t, w.check(late, root.PublicKey), Invalid, "since block")

	// The mid key (likelier stolen than the root) can't do this to g1.
	w = newWorld(t)
	g1 = w.grantAccepted(root, mid, upper)
	w.grantAccepted(mid, leaf, lower)
	early = w.add(claim(t, leaf, root.PublicKey, "persona"))
	w.stamp(early, time.Now())
	wd = w.add(NewWithdrawSince(mid, g1, nil, 1))
	w.stamp(wd, time.Now())
	expect(t, w.check(early, root.PublicKey), Valid, "")
}

// D004 for a revoked signer: the cutoff is the block it was marked
// compromised since, when that's before the revocation.
func TestRevokedSince(t *testing.T) {
	root, build := key(t), key(t)
	nb, na := window(90)
	v := Value{Capabilities: []Capability{release("persona")}, NotBefore: nb, NotAfter: na}
	w := newWorld(t)
	w.grantAccepted(root, build, v)
	c := w.add(claim(t, build, root.PublicKey, "persona"))
	w.stamp(c, time.Now())
	h := w.proofs[c.ID].Height
	w.revoked[build.PublicKey] = h + 10
	expect(t, w.check(c, root.PublicKey), Valid, "")
	w.since[build.PublicKey] = h
	expect(t, w.check(c, root.PublicKey), Invalid, "marked compromised from block")
	w.since[build.PublicKey] = h + 1
	expect(t, w.check(c, root.PublicKey), Valid, "")
}

func claimTag(t *testing.T, signer identity.Persona, root, tag string) (*nostr.Event, error) {
	return attestation.New(signer, root, releaseType, `{"app":"persona","tag":"`+tag+`"}`, "release")
}

// deaf answers for every key but one.
type deaf struct {
	ListSource
	to string
}

func (d deaf) Authored(ctx context.Context, k string) ([]*nostr.Event, error) {
	if k == d.to {
		return nil, errors.New("no relay answered")
	}
	return d.ListSource.Authored(ctx, k)
}

func (w *world) About(_ context.Context, k string) ([]*nostr.Event, error) {
	var out []*nostr.Event
	for _, evs := range w.events {
		for _, e := range evs {
			if e.Tags.Find("p") != nil && e.Tags.Find("p").Value() == k {
				out = append(out, e)
			}
		}
	}
	return out, nil
}

// Not being able to ask for a grantee's acceptance is an error, not "not
// accepted".
func TestListCantAskGrantee(t *testing.T) {
	w, g, e := newWorld(t), key(t), key(t)
	from, until := window(30)
	w.grantAccepted(g, e, Value{Capabilities: []Capability{release("x")}, NotBefore: from, NotAfter: until})
	if l, err := List(context.Background(), w, g.PublicKey, time.Now()); err != nil || len(l) != 1 || !l[0].Accepted {
		t.Fatalf("%v %+v", err, l)
	}
	if l, err := List(context.Background(), deaf{w, e.PublicKey}, g.PublicKey, time.Now()); err == nil {
		t.Fatalf("guessed: %+v", l)
	}
}
