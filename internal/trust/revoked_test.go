package trust

import (
	"context"
	"testing"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/attestation"
	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/revocation"
)

// fakeResolver: keys not listed are active.
func fakeResolver(m map[string]revocation.Result) KeyResolver {
	return func(_ context.Context, pk string) (revocation.Result, error) {
		if r, ok := m[pk]; ok {
			return r, nil
		}
		return revocation.Result{Steps: []revocation.Step{{Key: pk, State: revocation.Active}}, Current: pk, State: revocation.Active}, nil
	}
}

func TestResolvedMatchesComputeWithoutRevocations(t *testing.T) {
	graph := map[string][]string{"a": {"b", "c"}, "b": {"d"}, "c": {"d", "e"}}
	plain, _ := Compute(context.Background(), graphFetcher(graph), []string{"a"})
	r, err := ComputeResolved(context.Background(), graphFetcher(graph), fakeResolver(nil), []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if len(plain) != len(r.Weights) {
		t.Fatalf("plain %v vs resolved %v", plain, r.Weights)
	}
	for k, v := range plain {
		if !almostEqual(r.Weights[k], v) {
			t.Fatalf("%s: plain %v resolved %v", k, v, r.Weights[k])
		}
	}
}

func TestTrustFollowsFinalMigration(t *testing.T) {
	graph := map[string][]string{"a": {"b"}, "b": {"x"}, "b2": {"c"}}
	res := map[string]revocation.Result{"b": {
		Steps: []revocation.Step{
			{Key: "b", State: revocation.Final, Successor: "b2", RevokedHeight: 100},
			{Key: "b2", State: revocation.Active},
		},
		Current: "b2", State: revocation.Active,
	}}
	r, err := ComputeResolved(context.Background(), graphFetcher(graph), fakeResolver(res), []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if !almostEqual(r.Weights["b2"], 0.5) || !almostEqual(r.Weights["c"], 0.25) {
		t.Fatalf("weight didn't pass to the successor: %v", r.Weights)
	}
	if _, ok := r.Weights["x"]; ok {
		t.Fatalf("revoked key's own edge followed: %v", r.Weights)
	}
}

func TestPendingRevocationStopsTheWalk(t *testing.T) {
	graph := map[string][]string{"a": {"b"}, "b": {"x"}, "b2": {"y"}}
	res := map[string]revocation.Result{"b": {
		Steps: []revocation.Step{{Key: "b", State: revocation.Pending, Successor: "b2"}},
		State: revocation.Pending,
	}}
	r, _ := ComputeResolved(context.Background(), graphFetcher(graph), fakeResolver(res), []string{"a"})
	if _, ok := r.Weights["x"]; ok {
		t.Fatal("pending-revoked key's edges followed")
	}
	if _, ok := r.Weights["b2"]; ok {
		t.Fatal("trust passed to a successor that isn't final")
	}
}

func TestRevokedSeed(t *testing.T) {
	graph := map[string][]string{"s": {"x"}}
	res := map[string]revocation.Result{"s": {
		Steps: []revocation.Step{{Key: "s", State: revocation.Contested}}, State: revocation.Contested,
	}}
	r, _ := ComputeResolved(context.Background(), graphFetcher(graph), fakeResolver(res), []string{"s"})
	if _, ok := r.Weights["x"]; ok {
		t.Fatal("contested seed's edges followed")
	}
}

func TestScoreResolvedDropsPostRevocationClaims(t *testing.T) {
	revoked, _ := identity.New()
	subject, _ := identity.New()
	claim := func(v string) *nostr.Event {
		e, err := attestation.New(revoked, subject.PublicKey, "org.example.skill.go", v, "")
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	before, after, unproven := claim("before"), claim("after"), claim("unproven")
	r := Resolved{
		Weights: Weights{revoked.PublicKey: 1},
		Steps:   map[string]revocation.Step{revoked.PublicKey: {Key: revoked.PublicKey, State: revocation.Revoked, RevokedHeight: 800_000}},
	}
	proven := map[string]int64{before.ID: 799_999, after.ID: 800_000}
	got := ScoreResolved([]*nostr.Event{before, after, unproven}, r, proven)["org.example.skill.go"]
	if len(got) != 1 || got[0].ClaimValue != "before" {
		t.Fatalf("want only the claim proven before revocation, got %+v", got)
	}
	// Unproven revocation: nothing of the revoked key's survives.
	r.Steps[revoked.PublicKey] = revocation.Step{Key: revoked.PublicKey, State: revocation.Revoked}
	if got := ScoreResolved([]*nostr.Event{before}, r, proven); len(got) != 0 {
		t.Fatalf("claims survived an unproven revocation: %+v", got)
	}
}
