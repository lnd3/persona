package devices

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lnd3/persona/internal/keyring"
	"github.com/lnd3/persona/internal/ots"
	"github.com/lnd3/persona/internal/tunnel"
	"github.com/lnd3/persona/internal/tunnel/tunneltest"
)

type clock struct{ at time.Time }

func (c *clock) now() time.Time { return c.at }

// sharer is a persona folder with one key, on pc.
func sharer(t *testing.T, pc *tunneltest.PC, c *clock) *Sharer {
	st, ring, _ := laptop(t)
	if _, err := st.SetName(pc.Name); err != nil {
		t.Fatal(err)
	}
	return &Sharer{Store: st, URL: pc.URL, Now: c.now, Relays: []string{"wss://relay.example"},
		Entries: func() []keyring.Entry { all, _ := ring.List(); return all }}
}

func dirOf(s *Sharer) string { return filepath.Join(filepath.Dir(s.Entries()[0].Path), "ots") }

func on(t *testing.T, s *Sharer, host bool) {
	t.Helper()
	if err := s.TurnOn(context.Background(), host); err != nil {
		t.Fatal(err)
	}
}

func round(t *testing.T, ss ...*Sharer) {
	t.Helper()
	for _, s := range ss {
		if err := s.Round(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
}

// from is what s knows from the device named name.
func from(t *testing.T, s *Sharer, name string) *Known {
	t.Helper()
	all, err := s.Store.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range all {
		if k.Name == name {
			return &k
		}
	}
	return nil
}

func TestSharerBetweenThree(t *testing.T) {
	c := &clock{now}
	_, pcs := tunneltest.New(t, c.now, "Desktop", "Laptop", "Phone")
	pcs[0].Licensed = true
	desk, lap, phone := sharer(t, pcs[0], c), sharer(t, pcs[1], c), sharer(t, pcs[2], c)
	pcs[2].Set(func(p *tunneltest.PC) { p.Offline = true })
	imported := 0
	lap.OnImport = func() { imported++ }
	on(t, desk, true)
	on(t, lap, false)
	round(t, desk, lap, desk)
	if k := from(t, desk, "Laptop"); k == nil || len(k.Signed) != 2 || k.Via != pcs[1].ID {
		t.Fatalf("desktop has %+v", k)
	}
	if k := from(t, lap, "Desktop"); k == nil || len(k.Signed) != 2 || imported == 0 {
		t.Fatalf("laptop has %+v", k)
	}
	// Nothing changed: nothing more is sent.
	round(t, desk, lap)
	n := pcs[0].SentItems() + pcs[1].SentItems()
	round(t, desk, lap, desk, lap)
	if m := pcs[0].SentItems() + pcs[1].SentItems(); m != n {
		t.Fatalf("sent %d more items with nothing new", m-n)
	}
	if st := desk.Status(); !st.On || !st.Host || st.Problem != "" || len(st.Peers) != 2 ||
		st.Peers[0].State != "has this device's latest records" || st.Peers[1].State != "gets your records when it's online" {
		t.Fatalf("status %+v", st)
	}
	// Changes while the phone is off don't pile up for it.
	for i := range 5 {
		if err := ots.MarkSigned(dirOf(desk), strings.Repeat(fmt.Sprint(i), 64)); err != nil {
			t.Fatal(err)
		}
		round(t, desk)
	}
	if _, out := pcs[0].Waiting(); out != 2 { // its ask and one set of records
		t.Fatalf("%d items queued for a phone that's off", out)
	}
	pcs[2].Set(func(p *tunneltest.PC) { p.Offline = false })
	on(t, phone, false)
	round(t, desk, lap, phone, desk, lap, phone)
	for _, s := range []*Sharer{lap, phone} {
		if k := from(t, s, "Desktop"); k == nil || len(k.Signed) != 7 {
			t.Fatalf("a device has %+v", k)
		}
	}
	// Nothing received counts as signed here.
	if k := ots.Known(dirOf(lap)); len(k) != 2 {
		t.Fatalf("known here: %v", k)
	}
	// A week later cindertunnel has forgotten what was sent: no resending.
	pcs[0].ForgetSent()
	round(t, desk, desk)
	if n := pcs[0].SentItems(); n != 0 {
		t.Fatalf("sent %d items again", n)
	}
}

// A device set up afresh gets everything again, though the others think
// it has it.
func TestSharerAsksForAll(t *testing.T) {
	c := &clock{now}
	_, pcs := tunneltest.New(t, c.now, "Desktop", "Laptop")
	pcs[0].Licensed = true
	desk, lap := sharer(t, pcs[0], c), sharer(t, pcs[1], c)
	on(t, desk, true)
	on(t, lap, false)
	round(t, desk, lap, desk, lap)
	fresh := sharer(t, pcs[1], c)
	on(t, fresh, false)
	round(t, desk, fresh)
	if from(t, fresh, "Desktop") == nil {
		t.Fatal("the new installation didn't get the records")
	}
}

func TestSharerProblems(t *testing.T) {
	c := &clock{now}
	net, pcs := tunneltest.New(t, c.now, "Desktop", "Laptop")
	desk, lap := sharer(t, pcs[0], c), sharer(t, pcs[1], c)
	want := func(s *Sharer, err error, text string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), text) || !strings.Contains(s.Status().Problem, text) {
			t.Fatalf("want %q: %v, status %+v", text, err, s.Status())
		}
	}
	ctx := context.Background()
	// Off: cindertunnel hears nothing.
	round(t, desk)
	if pcs[0].Calls != 0 {
		t.Fatal("contacted cindertunnel while off")
	}
	gone := sharer(t, pcs[0], c)
	gone.URL = "http://127.0.0.1:1"
	want(gone, gone.TurnOn(ctx, false), "isn't running")
	pcs[0].Set(func(p *tunneltest.PC) { p.Answer = "denied" })
	want(desk, desk.TurnOn(ctx, true), "denied")
	if desk.Status().On {
		t.Fatal("on after a no")
	}
	pcs[0].Set(func(p *tunneltest.PC) { p.Answer = "" })
	want(desk, desk.TurnOn(ctx, true), "needs a cindertunnel license")
	want(lap, lap.TurnOn(ctx, false), "no device of yours hosts")
	pcs[0].Set(func(p *tunneltest.PC) { p.Licensed = true })
	round(t, desk, lap, desk)

	// The license lapses: sharing says so, and goes on once it's back.
	pcs[0].Set(func(p *tunneltest.PC) { p.Lapsed = true })
	if err := ots.MarkSigned(dirOf(lap), id("e")); err != nil {
		t.Fatal(err)
	}
	want(lap, lap.Round(ctx), "lapsed")
	pcs[0].Set(func(p *tunneltest.PC) { p.Lapsed = false })
	round(t, lap, desk)
	if k := from(t, desk, "Laptop"); k == nil || len(k.Signed) != 3 || lap.Status().Problem != "" {
		t.Fatalf("after the lapse: %+v", k)
	}

	// Two hosts.
	pcs[1].Set(func(p *tunneltest.PC) { p.Licensed = true })
	asked := pcs[1].Requests
	if err := ots.MarkSigned(dirOf(lap), id("f")); err != nil {
		t.Fatal(err)
	}
	want(lap, lap.TurnOn(ctx, true), "more than one")
	if pcs[1].Requests != asked+1 {
		t.Fatal("hosting needs to be allowed, and that wasn't asked")
	}
	// Turning it off on one settles it, and on again asks nothing new.
	if err := lap.TurnOff(ctx); err != nil {
		t.Fatal(err)
	}
	on(t, lap, false)
	if pcs[1].Requests != asked+1 {
		t.Fatal("asked again for what was allowed")
	}

	// Another group than the one agreed to.
	net.NewGroup(pcs[1], pcs[0])
	want(lap, lap.Round(ctx), "new group")
	// Removed in cindertunnel's Apps.
	pcs[0].Revoke()
	if err := desk.Round(ctx); err == nil || !strings.Contains(err.Error(), "allow") {
		t.Fatal(err)
	}
	calls := pcs[0].Calls
	round(t, desk)
	if st := desk.Status(); st.On || !strings.Contains(st.Problem, "turn sharing on again") || pcs[0].Calls != calls {
		t.Fatalf("after a revoke: %+v", st)
	}
}

func TestSharerRetriesWhatFailed(t *testing.T) {
	c := &clock{now}
	_, pcs := tunneltest.New(t, c.now, "Desktop", "Laptop")
	pcs[0].Licensed = true
	desk := sharer(t, pcs[0], c)
	pcs[1].Offline = true
	on(t, desk, true)
	pcs[0].Fail("not attached")
	n := pcs[0].SentItems()
	round(t, desk, desk)
	if m := pcs[0].SentItems(); m != n {
		t.Fatalf("sent %d items again at once", m-n)
	}
	if st := desk.Status(); !strings.Contains(st.Peers[0].State, "trying again soon (not attached)") {
		t.Fatalf("%+v", st)
	}
	c.at = c.at.Add(retryAfter + time.Second)
	round(t, desk)
	if pcs[0].SentItems() <= n {
		t.Fatal("never tried again")
	}
}

// Who is believed: only current members, each for itself, and nothing
// malformed.
func TestSharerBelievesOnlyMembers(t *testing.T) {
	c := &clock{now}
	net, pcs := tunneltest.New(t, c.now, "Desktop", "Laptop", "Tablet")
	pcs[0].Licensed = true
	friend := net.Add(t, "Friend")
	desk, lap := sharer(t, pcs[0], c), sharer(t, pcs[1], c)
	on(t, desk, true)
	on(t, lap, false)
	round(t, desk)
	self, _ := lap.Store.Self()
	as := func(id, name string, signed ...string) []byte {
		r := Records{Version: Version, Device: Device{ID: id, Name: name}, Made: now.Add(time.Hour)}
		for _, x := range signed {
			r.Signed = append(r.Signed, Signed{ID: x, Key: x})
		}
		b, _ := json.Marshal(r)
		return b
	}
	stranger := strings.Repeat("cd", 16)

	// A friend's records wait an hour (it may be a new device), then go.
	friend.Put(pcs[0], as(stranger, "Friend", id("7")))
	round(t, desk)
	if in, _ := pcs[0].Waiting(); in != 1 || from(t, desk, "Friend") != nil {
		t.Fatal("a friend's records were taken, or dropped at once")
	}
	c.at = c.at.Add(strangerWait + time.Second)
	round(t, desk)
	if in, _ := pcs[0].Waiting(); in != 0 || from(t, desk, "Friend") != nil {
		t.Fatal("a friend's records were kept")
	}

	// The tablet can't speak for the laptop.
	pcs[2].Put(pcs[0], as(self.ID, "Laptop", id("8")))
	pcs[2].Put(pcs[0], []byte("{"))
	round(t, desk)
	sn, _ := desk.Store.Load()
	if sn.By(id("8")) != "" {
		t.Fatal("the tablet wrote into the laptop's records")
	}
	problem := ""
	for _, p := range desk.Status().Peers {
		if p.Name == "Tablet" {
			problem = p.Problem
		}
	}
	if problem == "" {
		t.Fatalf("not said: %+v", desk.Status())
	}
	// It can pick the laptop's name, but then its own is shown too.
	pcs[2].Put(pcs[0], as(stranger, "Laptop", id("8")))
	round(t, desk)
	sn, _ = desk.Store.Load()
	if got := sn.By(id("8")); got != "Laptop (Tablet in cindertunnel)" {
		t.Fatalf("shown as %q", got)
	}
	// Nor can it fill the disk as ever new installations.
	for i := range 10 {
		pcs[2].Put(pcs[0], as(fmt.Sprintf("%032x", i+1), "x"))
	}
	round(t, desk)
	if all, _ := desk.Store.List(); len(all) != 1+maxPerVia {
		t.Fatalf("%d devices stored", len(all))
	}

	// Removed from My devices, still a friend: not sent to, not heard,
	// and the name is closed to it.
	net.Remove(pcs[2])
	_ = ots.MarkSigned(dirOf(desk), id("6"))
	before := len(from(t, desk, "x").Signed)
	pcs[2].Put(pcs[0], as(fmt.Sprintf("%032x", 1), "x", id("5")))
	n, _ := pcs[2].Waiting()
	round(t, desk)
	if m, _ := pcs[2].Waiting(); m != n {
		t.Fatal("sent records to a removed device")
	}
	sn, _ = desk.Store.Load()
	if sn.By(id("5")) != "" || len(from(t, desk, "x").Signed) != before {
		t.Fatal("heard a removed device")
	}
}

func TestLeaveOut(t *testing.T) {
	c := &clock{now}
	_, pcs := tunneltest.New(t, c.now, "Desktop", "Laptop")
	pcs[0].Licensed = true
	desk, lap := sharer(t, pcs[0], c), sharer(t, pcs[1], c)
	if err := desk.Store.LeaveOut(desk.Entries()[0].PubKey, true); err != nil {
		t.Fatal(err)
	}
	on(t, desk, true)
	on(t, lap, false)
	if k := from(t, lap, "Desktop"); k == nil || len(k.Keys)+len(k.Signed) != 0 {
		t.Fatalf("shared a key left out: %+v", k)
	}
	if err := desk.TurnOff(context.Background()); err != nil {
		t.Fatal(err)
	}
	if out, _ := desk.Store.LeftOut(); len(out) != 1 {
		t.Fatal("turning sharing off forgot the choice")
	}
	if err := desk.Store.LeaveOut(desk.Entries()[0].PubKey, false); err != nil {
		t.Fatal(err)
	}
	on(t, desk, true)
	round(t, lap)
	if k := from(t, lap, "Desktop"); len(k.Keys) != 1 || len(k.Signed) != 2 {
		t.Fatalf("not shared again: %+v", k)
	}
}

// Many records go in several items, and all arrive.
func TestSplit(t *testing.T) {
	r := Records{Version: Version, Device: Device{ID: strings.Repeat("ab", 16), Name: "big"}, Made: now}
	for i := range 4000 {
		r.Signed = append(r.Signed, Signed{ID: fmt.Sprintf("%064x", i), Key: id("1"), At: now.Unix()})
	}
	for i := range 100 {
		x := fmt.Sprintf("%064x", i)
		r.Pending = append(r.Pending, Proof{ID: x, Kind: 1, Proof: pendingProof(x, ots.Calendars[0])})
	}
	items, hash, err := split(r)
	if err != nil || len(items) < 3 {
		t.Fatalf("%d items, %v", len(items), err)
	}
	r.Made = now.Add(time.Hour)
	if _, h, _ := split(r); h != hash {
		t.Fatal("the time alone changes the hash")
	}
	s := Store{Root: t.TempDir()}
	for _, raw := range items {
		if len(raw) > tunnel.MaxItem {
			t.Fatalf("an item of %d bytes", len(raw))
		}
		if _, err := s.ImportFrom(strings.NewReader(string(raw)), now, "via", "big"); err != nil {
			t.Fatal(err)
		}
	}
	all, _ := s.List()
	files, _ := filepath.Glob(filepath.Join(s.ProofDir(), "*.ots"))
	if len(all[0].Signed) != 4000 || len(files) != 100 {
		t.Fatalf("%d signed, %d proofs", len(all[0].Signed), len(files))
	}
}

// The token file is the user's alone, and a damaged one shares nothing.
func TestShareFile(t *testing.T) {
	c := &clock{now}
	_, pcs := tunneltest.New(t, c.now, "Desktop", "Laptop")
	pcs[0].Licensed = true
	desk := sharer(t, pcs[0], c)
	on(t, desk, true)
	f := desk.Store.path("share.json")
	if st, err := os.Stat(f); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", st, err)
	}
	if err := os.WriteFile(f, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := desk.Round(context.Background()); err == nil {
		t.Fatal("went on with a damaged file")
	}
	if _, err := desk.Store.Shared(desk.Entries()); err == nil {
		t.Fatal("a damaged file forgets which keys are left out")
	}
}

// Cancelling while the user hasn't answered leaves it off.
func TestCancelAsking(t *testing.T) {
	c := &clock{now}
	_, pcs := tunneltest.New(t, c.now, "Desktop", "Laptop")
	pcs[0].Answer = "pending"
	desk := sharer(t, pcs[0], c)
	done := make(chan error)
	go func() { done <- desk.TurnOn(context.Background(), false) }()
	for !desk.Status().Asking {
		time.Sleep(time.Millisecond)
	}
	if err := desk.TurnOn(context.Background(), false); err == nil {
		t.Fatal("asked twice at once")
	}
	if err := desk.TurnOff(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if st := desk.Status(); st.On || st.Asking || st.Problem != "" {
		t.Fatalf("%+v", st)
	}
}

// cindertunnel's list of devices isn't enough: only those in the signed
// chain are sent to or heard.
func TestSharerChecksTheChain(t *testing.T) {
	c := &clock{now}
	net, pcs := tunneltest.New(t, c.now, "Desktop", "Laptop")
	pcs[0].Licensed, pcs[0].Lies = true, true
	friend := net.Add(t, "Friend")
	desk := sharer(t, pcs[0], c)
	on(t, desk, true)
	r, _ := json.Marshal(Records{Version: Version, Device: Device{ID: strings.Repeat("cd", 16), Name: "Friend"}})
	friend.Put(pcs[0], r)
	round(t, desk)
	if in, _ := friend.Waiting(); in != 0 || from(t, desk, "Friend") != nil {
		t.Fatal("shared with a friend the chain doesn't name")
	}
}

func stateOf(s *Sharer, name string) string {
	for _, p := range s.Status().Peers {
		if p.Name == name {
			return p.State
		}
	}
	return "not listed"
}

// Records that only reached the other computer's cindertunnel aren't
// said to be there: persona has to confirm it read them.
func TestSharerWaitsForPersonaToConfirm(t *testing.T) {
	c := &clock{now}
	_, pcs := tunneltest.New(t, c.now, "Desktop", "Laptop")
	pcs[0].Licensed = true
	desk, lap := sharer(t, pcs[0], c), sharer(t, pcs[1], c)
	on(t, desk, true) // the laptop's cindertunnel runs, its persona doesn't
	round(t, desk)
	if got := stateOf(desk, "Laptop"); got != "is reading your latest records" {
		t.Fatalf("at first: %q", got)
	}
	c.at = c.at.Add(readWait)
	round(t, desk)
	if got := stateOf(desk, "Laptop"); !strings.Contains(got, "hasn't confirmed") {
		t.Fatalf("nobody read them: %q", got)
	}
	n := pcs[0].SentItems()
	round(t, desk)
	if pcs[0].SentItems() != n {
		t.Fatal("sent again each round while unconfirmed")
	}
	on(t, lap, false)
	round(t, desk, lap, desk, lap, desk)
	for s, name := range map[*Sharer]string{desk: "Laptop", lap: "Desktop"} {
		if got := stateOf(s, name); got != "has this device's latest records" {
			t.Fatalf("%s: %q", name, got)
		}
	}
}

func TestSharerSaysWhenRefused(t *testing.T) {
	c := &clock{now}
	_, pcs := tunneltest.New(t, c.now, "Desktop", "Laptop")
	pcs[0].Licensed = true
	desk, lap := sharer(t, pcs[0], c), sharer(t, pcs[1], c)
	self, err := desk.Store.Self()
	if err != nil {
		t.Fatal(err)
	}
	if err := write(lap.Store.path("self.json"), self); err != nil { // a copied persona folder
		t.Fatal(err)
	}
	on(t, desk, true)
	on(t, lap, false)
	round(t, desk, lap, desk, lap, desk)
	if got := stateOf(desk, "Laptop"); !strings.Contains(got, "didn't take your records") || !strings.Contains(got, "own records") {
		t.Fatalf("%q", got)
	}
}

// Records removed on either side come back with Again ("Share now").
func TestSharerAgain(t *testing.T) {
	c := &clock{now}
	_, pcs := tunneltest.New(t, c.now, "Desktop", "Laptop")
	pcs[0].Licensed = true
	desk, lap := sharer(t, pcs[0], c), sharer(t, pcs[1], c)
	on(t, desk, true)
	on(t, lap, false)
	round(t, desk, lap, desk, lap, desk)
	for s, name := range map[*Sharer]string{desk: "Laptop", lap: "Desktop"} {
		if _, err := s.Store.Forget(name); err != nil {
			t.Fatal(err)
		}
	}
	desk.Again()
	round(t, desk, lap, desk, lap, desk)
	if from(t, desk, "Laptop") == nil || from(t, lap, "Desktop") == nil {
		t.Fatal("removed records didn't come back")
	}
	// Pressed many times for a device that's off: nothing piles up.
	pcs[1].Set(func(p *tunneltest.PC) { p.Offline = true })
	for range 5 {
		desk.Again()
		round(t, desk)
	}
	if _, out := pcs[0].Waiting(); out > 2 {
		t.Fatalf("%d items queued", out)
	}
}

// A receipt that couldn't be sent goes later; an older persona, which
// doesn't ask for receipts, gets none.
func TestReceipts(t *testing.T) {
	c := &clock{now}
	_, pcs := tunneltest.New(t, c.now, "Desktop", "Laptop")
	pcs[0].Licensed = true
	desk, lap := sharer(t, pcs[0], c), sharer(t, pcs[1], c)
	on(t, desk, true)
	on(t, lap, false)
	round(t, desk, lap, desk, lap, desk)
	if err := ots.MarkSigned(dirOf(desk), id("e")); err != nil {
		t.Fatal(err)
	}
	round(t, desk)
	// The hosting stops, so the laptop can read but not answer.
	hosted := tunnel.Client{URL: desk.URL}
	x, _ := desk.Store.sharing()
	hosted.Token = x.Token
	if err := hosted.Unhost(context.Background()); err != nil {
		t.Fatal(err)
	}
	owed := func() (n int) {
		x, _ := lap.Store.sharing()
		for _, p := range x.Peers {
			n += len(p.Owed)
		}
		return n
	}
	if err := lap.Round(context.Background()); err == nil || owed() != 1 {
		t.Fatalf("%v; owes %d receipts", err, owed())
	}
	round(t, desk, lap, desk)
	if got := stateOf(desk, "Laptop"); got != "has this device's latest records" || owed() != 0 {
		t.Fatalf("%q, owes %d", got, owed())
	}
	n := pcs[0].SentItems()
	old := Records{Version: Version, Device: Device{ID: strings.Repeat("ab", 16), Name: "Old"}, Made: now}
	raw, _ := json.Marshal(old)
	pcs[1].Put(pcs[0], raw)
	round(t, desk)
	if from(t, desk, "Old") == nil || pcs[0].SentItems() != n {
		t.Fatal("an older persona's records weren't taken, or were answered")
	}
}
