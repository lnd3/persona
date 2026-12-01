package ots

import (
	"encoding/base64"
	"encoding/json"
	"math/rand"
	"os"
	"testing"

	"github.com/btcsuite/btcd/chaincfg/chainhash"
	"github.com/nbd-wtf/go-nostr"
)

// Real NIP-03 events fetched from wss://nos.lol on 2026-12-01, each a
// Bitcoin-attested proof for some other event id.
func realProofs(t *testing.T) []*nostr.Event {
	t.Helper()
	b, err := os.ReadFile("testdata/nip03_real.json")
	if err != nil {
		t.Fatal(err)
	}
	var evs []*nostr.Event
	if err := json.Unmarshal(b, &evs); err != nil {
		t.Fatal(err)
	}
	return evs
}

// fakeChain answers merkle roots from a map, recording what's asked.
type fakeChain struct {
	roots map[int64]chainhash.Hash
	asked []int64
}

func (f *fakeChain) MerkleRoot(h int64) (chainhash.Hash, error) {
	f.asked = append(f.asked, h)
	return f.roots[h], nil
}
func (f *fakeChain) TipHeight() (int64, error) { return 0, nil }

func TestRealProofsAgainstLiveHeaders(t *testing.T) {
	if testing.Short() {
		t.Skip("needs mempool.space")
	}
	chain := NewEsplora(DefaultEsplora)
	if _, err := chain.TipHeight(); err != nil {
		t.Skipf("esplora unreachable: %v", err)
	}
	for _, e := range realProofs(t) {
		id := e.Tags.Find("e")[1]
		h, ok, err := ProvenHeight(e, id, chain)
		if err != nil || !ok {
			t.Fatalf("real proof for %s didn't verify: ok=%v err=%v", id, ok, err)
		}
		t.Logf("event %s… proven before block %d", id[:12], h)
		// The same proof must not verify for a different event.
		other := "00" + id[2:]
		if other == id {
			other = "11" + id[2:]
		}
		if _, ok, _ := ProvenHeight(e, other, chain); ok {
			t.Fatal("proof verified for the wrong event id")
		}
	}
}

func TestWrongMerkleRootRejected(t *testing.T) {
	for _, e := range realProofs(t) {
		id := e.Tags.Find("e")[1]
		fc := &fakeChain{roots: map[int64]chainhash.Hash{}} // every root is zero: wrong
		if _, ok, err := ProvenHeight(e, id, fc); ok || err == nil {
			t.Fatalf("verified against a wrong chain: ok=%v err=%v", ok, err)
		}
		if len(fc.asked) == 0 {
			t.Fatal("chain never consulted")
		}
	}
}

// Malformed proofs from a relay must give errors, never panics: the
// underlying library panics on truncated input and on unimplemented ops.
func TestMalformedProofsDontPanic(t *testing.T) {
	good, _ := base64.StdEncoding.DecodeString(realProofs(t)[0].Content)
	id := realProofs(t)[0].Tags.Find("e")[1]
	fc := &fakeChain{roots: map[int64]chainhash.Hash{}}
	rng := rand.New(rand.NewSource(1))
	cases := [][]byte{nil, {0}, good[:20], good[:len(good)/2], good[:len(good)-1]}
	for i := 0; i < 3000; i++ {
		b := append([]byte(nil), good...)
		for j := 0; j < 1+rng.Intn(4); j++ {
			b[rng.Intn(len(b))] = byte(rng.Intn(256))
		}
		cases = append(cases, b[:rng.Intn(len(b)+1)])
	}
	// A proof using an op the library panics on (0xf2 reverse) right after the digest.
	withReverse := append(append([]byte(nil), good[:len(good)-0]...), 0xf2)
	cases = append(cases, withReverse)
	for _, c := range cases {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("panic escaped on %x: %v", c, r)
				}
			}()
			_, _, _ = VerifyProof(c, id, fc)
		}()
	}
	if _, err := Parse(make([]byte, MaxProofBytes+1)); err == nil {
		t.Fatal("oversize proof parsed")
	}
}
