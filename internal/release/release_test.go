package release

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/buildattest"
	"github.com/lnd3/persona/internal/grant"
	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/revocation"
)

var (
	hA     = strings.Repeat("a1", 32)
	hB     = strings.Repeat("b2", 32)
	commit = strings.Repeat("c3", 20)
)

func newKey(t *testing.T) identity.Persona {
	t.Helper()
	p, err := identity.New()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func value(art map[string]string) Value {
	return Value{App: "persona", Tag: "v0.1.1", Commit: commit, Source: "https://github.com/lnd3/persona", Artifacts: art}
}

func sign(t *testing.T, k identity.Persona, v Value) *nostr.Event {
	t.Helper()
	e, err := New(k, v)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// fakeSource serves a fixed set of events the way relays would.
type fakeSource struct{ evs []*nostr.Event }

func (f fakeSource) About(_ context.Context, key string) ([]*nostr.Event, error) {
	var out []*nostr.Event
	for _, e := range f.evs {
		if e.Tags.Find("p").Value() == key {
			out = append(out, e)
		}
	}
	return out, nil
}

func (f fakeSource) Authored(_ context.Context, key string) ([]*nostr.Event, error) {
	var out []*nostr.Event
	for _, e := range f.evs {
		if e.PubKey == key {
			out = append(out, e)
		}
	}
	return out, nil
}

func (f fakeSource) Proofs(context.Context, []string) ([]*nostr.Event, error) { return nil, nil }

func heightsOf(m map[string]int64) func(context.Context, []string) (map[string]int64, error) {
	return func(_ context.Context, ids []string) (map[string]int64, error) {
		out := map[string]int64{}
		for _, id := range ids {
			if h, ok := m[id]; ok {
				out[id] = h
			}
		}
		return out, nil
	}
}

func active(key string) revocation.Result {
	return revocation.Result{Steps: []revocation.Step{{Key: key, State: revocation.Active}}, Current: key, State: revocation.Active}
}

func TestValueValidation(t *testing.T) {
	good := value(map[string]string{"x.tar.gz": hA})
	if _, err := good.Canonical(); err != nil {
		t.Fatal(err)
	}
	bad := []func(*Value){
		func(v *Value) { v.App = "" },
		func(v *Value) { v.Tag = "" },
		func(v *Value) { v.Commit = "abc123" },
		func(v *Value) { v.Commit = strings.ToUpper(commit) },
		func(v *Value) { v.Source = "http://example.com/repo" },
		func(v *Value) { v.Source = "https://" },
		func(v *Value) { v.Artifacts = nil },
		func(v *Value) { v.Artifacts = map[string]string{"x": "short"} },
	}
	for i, mutate := range bad {
		v := value(map[string]string{"x.tar.gz": hA})
		mutate(&v)
		if _, err := v.Canonical(); err == nil {
			t.Errorf("case %d accepted", i)
		}
	}
	noSource := good
	noSource.Source = ""
	cv, err := noSource.Canonical()
	if err != nil || strings.Contains(cv, "source") {
		t.Fatalf("source should be optional and omitted: %q %v", cv, err)
	}
}

func TestParse(t *testing.T) {
	creator := newKey(t)
	e := sign(t, creator, value(map[string]string{"x": hA}))
	c, v, err := Parse(e)
	if err != nil || c.SubjectKey != creator.PublicKey || v.Artifacts["x"] != hA {
		t.Fatalf("round trip: %+v %+v %v", c, v, err)
	}
	e.Tags = append(e.Tags, nostr.Tag{"x", "tampered"})
	if _, _, err := Parse(e); err == nil {
		t.Fatal("accepted a tampered event")
	}
}

func TestVerifyActiveKey(t *testing.T) {
	creator := newKey(t)
	files := map[string]string{"persona-linux-amd64.tar.gz": hA}
	rel := sign(t, creator, value(map[string]string{"persona-linux-amd64.tar.gz": hA, "persona-windows-amd64.tar.gz": hB}))

	r1, r2, r3 := newKey(t), newKey(t), newKey(t)
	agree, _ := buildattest.New(r1, creator.PublicKey, buildattest.Value{App: "persona", Tag: "v0.1.1", Artifacts: map[string]string{"persona-linux-amd64.tar.gz": hA}})
	agreeAgain, _ := buildattest.New(r1, creator.PublicKey, buildattest.Value{App: "persona", Tag: "v0.1.1", Artifacts: map[string]string{"persona-linux-amd64.tar.gz": hA, "other": hB}})
	differ, _ := buildattest.New(r2, creator.PublicKey, buildattest.Value{App: "persona", Tag: "v0.1.1", Artifacts: map[string]string{"persona-linux-amd64.tar.gz": hB}})
	otherFiles, _ := buildattest.New(r3, creator.PublicKey, buildattest.Value{App: "persona", Tag: "v0.1.1", Artifacts: map[string]string{"persona-darwin-arm64.tar.gz": hB}})
	otherTag, _ := buildattest.New(r3, creator.PublicKey, buildattest.Value{App: "persona", Tag: "v0.1.0", Artifacts: map[string]string{"persona-linux-amd64.tar.gz": hA}})

	in := Inputs{Source: fakeSource{[]*nostr.Event{rel, agree, agreeAgain, differ, otherFiles, otherTag}}, Chain: active(creator.PublicKey), Heights: heightsOf(nil)}
	rep, err := Verify(context.Background(), in, "persona", "v0.1.1", files)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK || len(rep.Signed) != 1 || !rep.Signed[0].Valid || !rep.Signed[0].Match {
		t.Fatalf("want OK: %+v", rep)
	}
	if len(rep.Rebuilds) != 3 || rep.Agreeing() != 1 {
		t.Fatalf("rebuilds: want 3 listed (2 agreeing events from one attester, 1 differing), got %+v", rep.Rebuilds)
	}

	// A file the creator didn't sign.
	rep, _ = Verify(context.Background(), in, "persona", "v0.1.1", map[string]string{"persona-linux-amd64.tar.gz": hB})
	if rep.OK || rep.Signed[0].Match {
		t.Fatalf("tampered file passed: %+v", rep)
	}
	if len(rep.Problems) != 1 || !strings.Contains(rep.Problems[0], "aren't what the creator signed") {
		t.Fatalf("a tampered file is a mismatch, not a conflict: %v", rep.Problems)
	}
	// A file not in the release at all.
	rep, _ = Verify(context.Background(), in, "persona", "v0.1.1", map[string]string{"extra.bin": hA})
	if rep.OK {
		t.Fatal("unlisted file passed")
	}
	// No claim for this tag.
	rep, _ = Verify(context.Background(), in, "persona", "v9", files)
	if rep.OK || len(rep.Problems) == 0 {
		t.Fatal("missing claim passed")
	}
}

func TestVerifyConflictingClaims(t *testing.T) {
	creator := newKey(t)
	files := map[string]string{"x": hA}
	good := sign(t, creator, value(map[string]string{"x": hA}))
	evil := sign(t, creator, value(map[string]string{"x": hB}))
	in := Inputs{Source: fakeSource{[]*nostr.Event{good, evil}}, Chain: active(creator.PublicKey), Heights: heightsOf(nil)}
	rep, err := Verify(context.Background(), in, "persona", "v0.1.1", files)
	if err != nil {
		t.Fatal(err)
	}
	if rep.OK || len(rep.Problems) != 1 || !strings.Contains(rep.Problems[0], "two different hashes") {
		t.Fatalf("a second, different signature for the same release must fail: %+v", rep)
	}
	// Checking a file the two claims agree on isn't a conflict.
	both := map[string]string{"x": hA, "y": hB}
	agreeOnY := sign(t, creator, value(both))
	agreeOnY2 := sign(t, creator, value(map[string]string{"x": hB, "y": hB}))
	in = Inputs{Source: fakeSource{[]*nostr.Event{agreeOnY, agreeOnY2}}, Chain: active(creator.PublicKey), Heights: heightsOf(nil)}
	if rep, _ := Verify(context.Background(), in, "persona", "v0.1.1", map[string]string{"y": hB}); !rep.OK {
		t.Fatalf("claims agreeing on the checked file should pass: %+v", rep)
	}
}

func TestVerifyRevokedKeyOrdering(t *testing.T) {
	creator := newKey(t)
	files := map[string]string{"x": hA}
	rel := sign(t, creator, value(files))
	revoked := func(at, since int64) revocation.Result {
		return revocation.Result{Steps: []revocation.Step{{Key: creator.PublicKey, State: revocation.Revoked, RevokedHeight: at, CompromisedSince: since}}, State: revocation.Revoked}
	}
	cases := []struct {
		name      string
		releaseAt int64 // 0 = no proof
		revokedAt int64 // 0 = revocation unproven
		since     int64 // D004: compromised since; 0 = not named
		ok        bool
	}{
		{"release before revocation", 100, 200, 0, true},
		{"compromised before the release", 100, 200, 90, false},
		{"compromised since the release's block", 100, 200, 100, false},
		{"compromised after the release", 100, 200, 101, true},
		{"since above the revocation", 100, 200, 500, true},
		{"release same block", 200, 200, 0, false},
		{"release after revocation", 300, 200, 0, false},
		{"release unproven", 0, 200, 0, false},
		{"revocation unproven", 100, 0, 0, false},
	}
	for _, tc := range cases {
		h := map[string]int64{}
		if tc.releaseAt > 0 {
			h[rel.ID] = tc.releaseAt
		}
		in := Inputs{Source: fakeSource{[]*nostr.Event{rel}}, Chain: revoked(tc.revokedAt, tc.since), Heights: heightsOf(h)}
		rep, err := Verify(context.Background(), in, "persona", "v0.1.1", files)
		if err != nil {
			t.Fatal(err)
		}
		if rep.OK != tc.ok {
			t.Errorf("%s: OK=%v, want %v (%+v)", tc.name, rep.OK, tc.ok, rep.Signed)
		}
		if len(rep.Notes) == 0 {
			t.Errorf("%s: a revoked creator key must be noted", tc.name)
		}
		if tc.since == 90 && !strings.Contains(rep.Signed[0].Why, "marked compromised from block 90") {
			t.Errorf("%s: should explain the cutoff: %s", tc.name, rep.Signed[0].Why)
		}
		if tc.revokedAt == 0 && (len(rep.Signed) != 1 || !strings.Contains(rep.Signed[0].Why, "isn't timestamped yet")) {
			t.Errorf("%s: should say the revocation can't be ordered yet: %+v", tc.name, rep.Signed)
		}
	}
}

func TestVerifyAcrossMigration(t *testing.T) {
	old, cur := newKey(t), newKey(t)
	oldRel := sign(t, old, value(map[string]string{"x": hA}))
	newRel := sign(t, cur, Value{App: "persona", Tag: "v0.2.0", Commit: commit, Artifacts: map[string]string{"y": hB}})
	chain := revocation.Result{
		Steps:   []revocation.Step{{Key: old.PublicKey, State: revocation.Final, Successor: cur.PublicKey, RevokedHeight: 500}, {Key: cur.PublicKey, State: revocation.Active}},
		Current: cur.PublicKey, State: revocation.Active,
	}
	in := Inputs{Source: fakeSource{[]*nostr.Event{oldRel, newRel}}, Chain: chain, Heights: heightsOf(map[string]int64{oldRel.ID: 400})}
	rep, err := Verify(context.Background(), in, "persona", "v0.1.1", map[string]string{"x": hA})
	if err != nil || !rep.OK {
		t.Fatalf("old key's release before its revocation should stand: %+v %v", rep, err)
	}
	rep, err = Verify(context.Background(), in, "persona", "v0.2.0", map[string]string{"y": hB})
	if err != nil || !rep.OK {
		t.Fatalf("successor key's release should stand: %+v %v", rep, err)
	}
}

func TestHashDir(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.tar.gz"), []byte("a"), 0o600)
	os.WriteFile(filepath.Join(dir, "release.json"), []byte("{}"), 0o600)
	os.Mkdir(filepath.Join(dir, "sub"), 0o700)
	got, err := HashDir(dir)
	if err != nil || len(got) != 1 || got["a.tar.gz"] != "ca978112ca1bbdcafac231b39a23dc4da786eff8147c4e72b9807785afee48bb" {
		t.Fatalf("%v %v", got, err)
	}
	if _, err := HashDir(t.TempDir()); err == nil {
		t.Fatal("empty dir accepted")
	}
}

// A claim signed by another key for the creator counts only through a
// grant (D003): Verify asks Granted, and without it ignores the claim.
func TestVerifyGranted(t *testing.T) {
	creator, build, stranger := newKey(t), newKey(t), newKey(t)
	files := map[string]string{"persona-linux-amd64.tar.gz": hA}
	byBuild, err := NewFor(build, creator.PublicKey, value(files))
	if err != nil {
		t.Fatal(err)
	}
	byStranger, _ := NewFor(stranger, creator.PublicKey, value(map[string]string{"persona-linux-amd64.tar.gz": hB}))
	if byBuild.Tags.Find("p").Value() != creator.PublicKey || byBuild.PubKey != build.PublicKey {
		t.Fatal("NewFor names the creator as subject")
	}
	src := fakeSource{[]*nostr.Event{byBuild, byStranger}}
	granted := func(_ context.Context, evt *nostr.Event, root string) (grant.Result, error) {
		if evt.PubKey == build.PublicKey && root == creator.PublicKey {
			return grant.Result{Status: grant.Valid, Path: []grant.Hop{{Grantor: creator.PublicKey, Grantee: build.PublicKey,
				Label: "persona builds", NotAfter: time.Now().Add(24 * time.Hour)}}}, nil
		}
		return grant.Result{Status: grant.Invalid, Why: "no chain"}, nil
	}

	// Pending: listed as such, not OK, and the problem says to wait.
	pending := func(context.Context, *nostr.Event, string) (grant.Result, error) {
		return grant.Result{Status: grant.Pending, Why: "timestamps"}, nil
	}
	rep, _ := Verify(context.Background(), Inputs{Source: fakeSource{[]*nostr.Event{byBuild}}, Chain: active(creator.PublicKey),
		Heights: heightsOf(nil), Granted: pending}, "persona", "v0.1.1", files)
	if rep.OK || !rep.Signed[0].Pending || len(rep.Problems) != 1 || !strings.Contains(rep.Problems[0], "check again later") {
		t.Fatalf("pending: %+v", rep)
	}

	// Without a grant checker, neither counts.
	rep, _ = Verify(context.Background(), Inputs{Source: src, Chain: active(creator.PublicKey), Heights: heightsOf(nil)}, "persona", "v0.1.1", files)
	if rep.OK || len(rep.Signed) != 0 {
		t.Fatalf("counted without grants: %+v", rep)
	}
	// With it: the build key's claim counts, with its path; the
	// stranger's is listed, not valid, and isn't a conflict.
	rep, _ = Verify(context.Background(), Inputs{Source: src, Chain: active(creator.PublicKey), Heights: heightsOf(nil), Granted: granted},
		"persona", "v0.1.1", files)
	if !rep.OK || len(rep.Signed) != 2 || len(rep.Problems) != 0 {
		t.Fatalf("want OK: %+v", rep)
	}
	for _, s := range rep.Signed {
		switch s.Signer {
		case build.PublicKey:
			if !s.Valid || len(s.Via) != 1 || !strings.Contains(s.Why, "persona builds") {
				t.Fatalf("build key's claim: %+v", s)
			}
		case stranger.PublicKey:
			if s.Valid {
				t.Fatalf("stranger's claim valid: %+v", s)
			}
		}
	}
}
