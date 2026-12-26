package tunnel

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// testdata/chain.json was made by cinder's own code (v0.3.71): create
// Desktop, add Laptop (one signature), add Phone (two), rename Laptop, a
// recording key, remove Phone.
type golden struct {
	Group, Desktop, Laptop, Phone string
	Chain                         []ChainEntry
}

func load(t *testing.T) golden {
	raw, err := os.ReadFile("testdata/chain.json")
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestCheckChainFromCinder(t *testing.T) {
	g := load(t)
	got, err := CheckChain(g.Chain)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != g.Group || len(got.Members) != 2 || got.Members[g.Desktop] != "Desktop" || got.Members[g.Laptop] != "Work laptop" {
		t.Fatalf("%+v", got)
	}
	if got, err := CheckChain(g.Chain[:3]); err != nil || got.Members[g.Phone] != "Phone" {
		t.Fatalf("before the removal: %+v %v", got, err)
	}
}

func TestCheckChainRefuses(t *testing.T) {
	seed := make([]byte, 32)
	seed[0] = 1 // Desktop's key in the golden chain
	desktop := ed25519.NewKeyFromSeed(seed)
	// next signs body on top of the chain with Desktop's key alone.
	next := func(chain []ChainEntry, g golden, change func(b map[string]any)) []ChainEntry {
		last, _ := base64.StdEncoding.DecodeString(chain[len(chain)-1].Body)
		seed := make([]byte, 32)
		seed[0] = 9
		thief := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
		b := map[string]any{"v": 1, "group": g.Group, "seq": len(chain), "prev": b64sum(last, 32), "op": "add", "at": 1,
			"device": map[string]string{"id": b64sum(thief, 16), "pub": base64.RawURLEncoding.EncodeToString(thief), "name": "Thief"}}
		change(b)
		raw, _ := json.Marshal(b)
		var e ChainEntry
		e.Body = base64.StdEncoding.EncodeToString(raw)
		e.Sigs = append(e.Sigs, struct {
			By  string `json:"by"`
			Sig string `json:"sig"`
		}{g.Desktop, base64.RawURLEncoding.EncodeToString(ed25519.Sign(desktop, raw))})
		return append(slices.Clone(chain), e)
	}
	same := func(map[string]any) {}
	for name, c := range map[string]struct {
		want string
		make func(g golden) []ChainEntry
	}{
		"empty":                      {"no My devices", func(g golden) []ChainEntry { return nil }},
		"starts in the middle":       {"follow", func(g golden) []ChainEntry { return g.Chain[1:] }},
		"an entry left out":          {"follow", func(g golden) []ChainEntry { return slices.Delete(slices.Clone(g.Chain), 3, 4) }},
		"an add by one of two":       {"needs 2", func(g golden) []ChainEntry { return next(g.Chain, g, same) }},
		"an unknown operation":       {"can't apply", func(g golden) []ChainEntry { return next(g.Chain, g, func(b map[string]any) { b["op"] = "crown" }) }},
		"another version":            {"version", func(g golden) []ChainEntry { return next(g.Chain, g, func(b map[string]any) { b["v"] = 2 }) }},
		"removing someone not in it": {"can't apply", func(g golden) []ChainEntry { return next(g.Chain, g, func(b map[string]any) { b["op"] = "remove" }) }},
		"another group's entry":      {"follow", func(g golden) []ChainEntry { return next(g.Chain, g, func(b map[string]any) { b["group"] = "x" }) }},
		"an id that isn't the key's": {"doesn't match", func(g golden) []ChainEntry {
			return next(g.Chain, g, func(b map[string]any) { b["device"].(map[string]string)["id"] = g.Laptop })
		}},
		"a changed name": {"a member's", func(g golden) []ChainEntry {
			c := slices.Clone(g.Chain)
			raw, _ := base64.StdEncoding.DecodeString(c[5].Body)
			c[5].Body = base64.StdEncoding.EncodeToString([]byte(strings.Replace(string(raw), "Phone", "Phony", 1)))
			return c
		}},
		"the same signature twice": {"a member's", func(g golden) []ChainEntry {
			c := next(g.Chain, g, same)
			e := &c[len(c)-1]
			e.Sigs = append(e.Sigs, e.Sigs[0])
			return c
		}},
		"signed by a removed device": {"a member's", func(g golden) []ChainEntry {
			c := next(g.Chain, g, same)
			c[len(c)-1].Sigs[0].By = g.Phone
			return c
		}},
	} {
		if got, err := CheckChain(c.make(load(t))); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	// The same helper makes an entry that counts, so the refusals above
	// are for the reasons named.
	g := load(t)
	ok := next(g.Chain, g, func(b map[string]any) {
		b["op"] = "remove"
		raw, _ := base64.StdEncoding.DecodeString(g.Chain[1].Body)
		var add map[string]any
		_ = json.Unmarshal(raw, &add)
		b["device"] = add["device"]
	})
	if got, err := CheckChain(ok); err != nil || len(got.Members) != 1 {
		t.Fatalf("a good entry: %+v %v", got, err)
	}
}
