package revocation

import (
	"context"
	"testing"

	"github.com/btcsuite/btcd/chaincfg/chainhash"
	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/recovery"
)

// memSource is an in-memory relay.
type memSource struct{ evs []*nostr.Event }

func (m *memSource) add(e *nostr.Event, err error) *nostr.Event {
	if err != nil {
		panic(err)
	}
	m.evs = append(m.evs, e)
	return e
}
func (m *memSource) About(_ context.Context, k string) ([]*nostr.Event, error) {
	var out []*nostr.Event
	for _, e := range m.evs {
		if t := e.Tags.Find("p"); t != nil && t[1] == k {
			out = append(out, e)
		}
	}
	return out, nil
}

// Authored deliberately ignores the filter and returns every event, like
// a relay that doesn't filter: the resolver must check authorship itself.
func (m *memSource) Authored(context.Context, string) ([]*nostr.Event, error) {
	return append([]*nostr.Event(nil), m.evs...), nil
}
func (m *memSource) Proofs(context.Context, []string) ([]*nostr.Event, error) { return nil, nil }

type tipChain int64

func (t tipChain) MerkleRoot(int64) (chainhash.Hash, error) { return chainhash.Hash{}, nil }
func (t tipChain) TipHeight() (int64, error)                { return int64(t), nil }

const tip = 900_000

type world struct {
	t   *testing.T
	src *memSource
	h   map[string]int64
}

func newWorld(t *testing.T) *world { return &world{t: t, src: &memSource{}, h: map[string]int64{}} }

func key(t *testing.T) identity.Persona {
	p, err := identity.New()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// prove gives an event a proven height.
func (w *world) prove(e *nostr.Event, h int64) { w.h[e.ID] = h }

func (w *world) resolve(k string, chain bool) Result {
	r := Resolver{Source: w.src, testHeights: w.h}
	if chain {
		r.Chain = tipChain(tip)
	} else {
		r.testHeights = map[string]int64{} // no chain: nothing proven
	}
	res, err := r.Resolve(context.Background(), k)
	if err != nil {
		w.t.Fatal(err)
	}
	return res
}

// migrate publishes a self-revocation of old naming next, plus next's
// accept, proven at heights hr and ha (0 = unproven).
func (w *world) migrate(old, next identity.Persona, hr, ha int64) {
	r := w.src.add(NewSelfRevoke(old, next.PublicKey, ReasonRetired))
	a := w.src.add(NewSuccessorAccept(next, old.PublicKey))
	if hr > 0 {
		w.prove(r, hr)
	}
	if ha > 0 {
		w.prove(a, ha)
	}
}

func TestActive(t *testing.T) {
	w := newWorld(t)
	k := key(t)
	if r := w.resolve(k.PublicKey, true); r.State != Active || r.Current != k.PublicKey {
		t.Fatalf("%+v", r)
	}
}

func TestSelfRevokeNoSuccessor(t *testing.T) {
	w := newWorld(t)
	k := key(t)
	e := w.src.add(NewSelfRevoke(k, "", ReasonCompromised))
	w.prove(e, 800_000)
	r := w.resolve(k.PublicKey, true)
	if r.State != Revoked || r.Current != "" || r.Steps[0].RevokedHeight != 800_000 {
		t.Fatalf("%+v", r)
	}
}

func TestMigrationPendingThenFinalAndChainFollowed(t *testing.T) {
	k0, k1, k2 := key(t), key(t), key(t)
	cases := []struct {
		name     string
		hr, ha   int64
		want     State
		wantCurr string
	}{
		{"unproven", 0, 0, Pending, ""},
		{"accept unproven", tip - 3000, 0, Pending, ""},
		{"inside window", tip - 100, tip - 100, Pending, ""},
		{"window passed", tip - 3000, tip - Window, Active, k1.PublicKey},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			w.migrate(k0, k1, c.hr, c.ha)
			r := w.resolve(k0.PublicKey, true)
			if r.State != c.want || r.Current != c.wantCurr {
				t.Fatalf("got %s current=%q, want %s %q; %+v", r.State, r.Current, c.want, c.wantCurr, r.Steps)
			}
		})
	}
	// Two hops.
	w := newWorld(t)
	w.migrate(k0, k1, tip-9000, tip-9000)
	w.migrate(k1, k2, tip-5000, tip-5000)
	r := w.resolve(k0.PublicKey, true)
	if r.State != Active || r.Current != k2.PublicKey || len(r.Steps) != 3 {
		t.Fatalf("two-hop chain: %+v", r)
	}
}

func TestNoChainNeverFinal(t *testing.T) {
	w := newWorld(t)
	k0, k1 := key(t), key(t)
	w.migrate(k0, k1, tip-9000, tip-9000)
	r := w.resolve(k0.PublicKey, false)
	if r.State != Pending || r.Current != "" {
		t.Fatalf("without a chain, succession must not be final: %+v", r)
	}
}

func TestSuccessorMustAccept(t *testing.T) {
	w := newWorld(t)
	k0, k1 := key(t), key(t)
	e := w.src.add(NewSelfRevoke(k0, k1.PublicKey, ReasonRetired))
	w.prove(e, tip-9000)
	r := w.resolve(k0.PublicKey, true)
	if r.State != Revoked || len(r.Steps[0].Candidates) != 0 {
		t.Fatalf("unaccepted successor counted: %+v", r)
	}
}

// Thief and owner both hold k0 and name different successors inside
// one window: nobody inherits.
func TestRivalsInsideWindowFailClosed(t *testing.T) {
	w := newWorld(t)
	k0, thief, owner := key(t), key(t), key(t)
	w.migrate(k0, thief, tip-5000, tip-5000)
	w.migrate(k0, owner, tip-5000+Window-1, tip-5000+Window-1)
	r := w.resolve(k0.PublicKey, true)
	if r.State != Contested || r.Current != "" {
		t.Fatalf("%+v", r)
	}
}

// A rival proven after the window closed can't reopen a final succession:
// a later-stolen copy of an old key isn't a weapon.
func TestLateRivalIgnored(t *testing.T) {
	w := newWorld(t)
	k0, owner, thief := key(t), key(t), key(t)
	w.migrate(k0, owner, tip-6000, tip-6000)
	w.migrate(k0, thief, tip-6000+Window, tip-6000+Window)
	r := w.resolve(k0.PublicKey, true)
	if r.State != Active || r.Current != owner.PublicKey {
		t.Fatalf("%+v", r)
	}
}

// An unproven rival (e.g. backdated created_at) contests only while the
// window is open.
func TestUnprovenRival(t *testing.T) {
	k0, a, b := key(t), key(t), key(t)
	w := newWorld(t)
	w.migrate(k0, a, tip-100, tip-100)
	w.migrate(k0, b, 0, 0)
	if r := w.resolve(k0.PublicKey, true); r.State != Contested {
		t.Fatalf("open window: %+v", r)
	}
	w = newWorld(t)
	w.migrate(k0, a, tip-5000, tip-5000)
	w.migrate(k0, b, 0, 0)
	if r := w.resolve(k0.PublicKey, true); r.State != Active || r.Current != a.PublicKey {
		t.Fatalf("closed window: %+v", r)
	}
}

func designate(t *testing.T, w *world, owner identity.Persona, threshold int, group string, gs ...identity.Persona) {
	for _, g := range gs {
		w.src.add(recovery.NewGuardianClaim(owner, g.PublicKey, threshold, len(gs), group))
	}
}

func TestGuardianQuorumMigration(t *testing.T) {
	w := newWorld(t)
	k0, k1 := key(t), key(t)
	g1, g2, g3 := key(t), key(t), key(t)
	designate(t, w, k0, 2, "aa11", g1, g2, g3)
	e1 := w.src.add(NewGuardianRevoke(g1, k0.PublicKey, k1.PublicKey, ReasonLost, "aa11", "0f0f"))
	a := w.src.add(NewSuccessorAccept(k1, k0.PublicKey))
	w.prove(e1, tip-6000)
	w.prove(a, tip-6000)
	if r := w.resolve(k0.PublicKey, true); r.State != Active || r.Current != k0.PublicKey {
		t.Fatalf("one of two guardians must not revoke: %+v", r)
	}
	e2 := w.src.add(NewGuardianRevoke(g3, k0.PublicKey, k1.PublicKey, ReasonLost, "aa11", "0f0f"))
	w.prove(e2, tip-5000)
	r := w.resolve(k0.PublicKey, true)
	if r.State != Active || r.Current != k1.PublicKey {
		t.Fatalf("quorum migration not final: %+v", r)
	}
	if got := r.Steps[0].RevokedHeight; got != tip-5000 {
		t.Fatalf("quorum height = %d, want the 2nd guardian's %d", got, tip-5000)
	}
}

func TestGuardianRoundMustAgree(t *testing.T) {
	w := newWorld(t)
	k0, k1 := key(t), key(t)
	g1, g2 := key(t), key(t)
	designate(t, w, k0, 2, "aa11", g1, g2)
	w.src.add(NewGuardianRevoke(g1, k0.PublicKey, k1.PublicKey, ReasonLost, "aa11", "0001"))
	w.src.add(NewGuardianRevoke(g2, k0.PublicKey, k1.PublicKey, ReasonLost, "aa11", "0002"))
	w.src.add(NewSuccessorAccept(k1, k0.PublicKey))
	if r := w.resolve(k0.PublicKey, true); r.State != Active {
		t.Fatalf("different nonces combined into a quorum: %+v", r)
	}
}

// Only the key itself can designate its guardians.
func TestForeignDesignationsIgnored(t *testing.T) {
	w := newWorld(t)
	k0, k1, attacker := key(t), key(t), key(t)
	sybil := key(t)
	// attacker publishes a "designation" for k0 — signed by attacker, not k0.
	e, _ := recovery.NewGuardianClaim(attacker, sybil.PublicKey, 1, 1, "bb22")
	w.src.add(e, nil)
	w.src.add(NewGuardianRevoke(sybil, k0.PublicKey, k1.PublicKey, ReasonLost, "bb22", "01"))
	w.src.add(NewSuccessorAccept(k1, k0.PublicKey))
	if r := w.resolve(k0.PublicKey, true); r.State != Active || r.Current != k0.PublicKey {
		t.Fatalf("foreign guardian designation counted: %+v", r)
	}
}

func TestCycleIsContested(t *testing.T) {
	w := newWorld(t)
	a, b := key(t), key(t)
	w.migrate(a, b, tip-9000, tip-9000)
	w.migrate(b, a, tip-6000, tip-6000)
	if r := w.resolve(a.PublicKey, true); r.State != Contested || r.Current != "" {
		t.Fatalf("%+v", r)
	}
}

func TestTamperedClaimIgnored(t *testing.T) {
	w := newWorld(t)
	k0, k1, other := key(t), key(t), key(t)
	w.migrate(k0, k1, tip-9000, tip-9000)
	// Swap the successor in the revoke claim without re-signing.
	for _, e := range w.src.evs {
		if e.PubKey == k0.PublicKey {
			e.Tags[2][1] = `{"successor":"` + other.PublicKey + `","reason":"retired","group":"","nonce":""}`
		}
	}
	if r := w.resolve(k0.PublicKey, true); r.State != Active {
		t.Fatalf("tampered revoke counted: %+v", r)
	}
}

func TestClaimValidation(t *testing.T) {
	k0 := key(t)
	if _, err := NewSelfRevoke(k0, k0.PublicKey, ReasonLost); err == nil {
		t.Fatal("self-succession allowed")
	}
	if _, err := NewSelfRevoke(k0, "", "because"); err == nil {
		t.Fatal("unknown reason allowed")
	}
	if _, err := NewGuardianRevoke(k0, key(t).PublicKey, "", ReasonLost, "", "01"); err == nil {
		t.Fatal("guardian revoke without group allowed")
	}
}

// D004: a self-revocation's since_block becomes the step's cutoff when
// it's earlier than the revocation; the lowest one wins.
func TestCompromisedSince(t *testing.T) {
	w := newWorld(t)
	k := key(t)
	e := w.src.add(NewSelfRevokeSince(k, "", ReasonCompromised, tip-9000))
	w.prove(e, tip-5000)
	st := w.resolve(k.PublicKey, true).Steps[0]
	if st.CompromisedSince != tip-9000 || st.Cutoff() != tip-9000 {
		t.Fatalf("step %+v cutoff %d", st, st.Cutoff())
	}
	if ok, _ := st.Before(tip - 9001); !ok {
		t.Fatal("a claim before the cutoff should count")
	}
	if ok, why := st.Before(tip - 9000); ok || why == "" {
		t.Fatal("a claim at the cutoff must not count")
	}
	// A later, lower one wins; one above the revocation changes nothing.
	w.src.add(NewSelfRevokeSince(k, "", ReasonCompromised, tip-9500))
	if c := w.resolve(k.PublicKey, true).Steps[0].Cutoff(); c != tip-9500 {
		t.Fatalf("cutoff %d, want the lowest since_block", c)
	}
	w2 := newWorld(t)
	e = w2.src.add(NewSelfRevokeSince(k, "", ReasonCompromised, tip-100))
	w2.prove(e, tip-5000)
	if c := w2.resolve(k.PublicKey, true).Steps[0].Cutoff(); c != tip-5000 {
		t.Fatalf("cutoff %d, want the revocation's height", c)
	}
}

// An older reader decodes claim_value strictly; the since_block must
// stay out of it, so a revocation carrying one still parses.
func TestSinceBlockIsATag(t *testing.T) {
	k := key(t)
	e, err := NewSelfRevokeSince(k, "", ReasonCompromised, 123)
	if err != nil {
		t.Fatal(err)
	}
	if v := e.Tags.Find("claim_value").Value(); v != `{"successor":"","reason":"compromised","group":"","nonce":""}` {
		t.Fatalf("claim_value changed: %s", v)
	}
	if got := e.Tags.Find("since_block").Value(); got != "123" {
		t.Fatalf("since_block tag %q", got)
	}
}

// A guardian quorum's cutoff is the threshold-th lowest block named:
// one guardian alone can't void the key's past.
func TestGuardianSince(t *testing.T) {
	w := newWorld(t)
	k0 := key(t)
	g1, g2, g3 := key(t), key(t), key(t)
	designate(t, w, k0, 2, "aa11", g1, g2, g3)
	e1 := w.src.add(NewGuardianRevokeSince(g1, k0.PublicKey, "", ReasonCompromised, "aa11", "0f0f", 1))
	e2 := w.src.add(NewGuardianRevokeSince(g2, k0.PublicKey, "", ReasonCompromised, "aa11", "0f0f", tip-8000))
	e3 := w.src.add(NewGuardianRevoke(g3, k0.PublicKey, "", ReasonCompromised, "aa11", "0f0f"))
	for _, e := range []*nostr.Event{e1, e2, e3} {
		w.prove(e, tip-5000)
	}
	if c := w.resolve(k0.PublicKey, true).Steps[0].Cutoff(); c != tip-8000 {
		t.Fatalf("cutoff %d, want %d", c, tip-8000)
	}
}
