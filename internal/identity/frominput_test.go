package identity

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/lnd3/persona/internal/testmix"
)

func TestFromInput(t *testing.T) {
	in, err := testmix.Input(1)
	if err != nil {
		t.Fatal(err)
	}
	p, err := FromInput(PurposeIdentity, in)
	if err != nil {
		t.Fatal(err)
	}
	if q, err := FromPrivateKey(p.PrivateKey); err != nil || q.PublicKey != p.PublicKey || len(p.PrivateKey) != 64 {
		t.Fatalf("key %+v %v", p, err)
	}
	// The input is wiped: it can't make a second key.
	if _, err := FromInput(PurposeIdentity, in); err == nil {
		t.Fatal("a used input made another key")
	}
	// The same movement twice still gives different keys: OS randomness
	// is mixed in.
	in2, _ := testmix.Input(1)
	q, err := FromInput(PurposeIdentity, in2)
	if err != nil || q.PrivateKey == p.PrivateKey {
		t.Fatalf("same movement, same key: %v", err)
	}
}

// TestNoOSOnlyKeys: outside tests, nothing makes a key from OS
// randomness alone (identity.New, nostr.GeneratePrivateKey), except
// the throwaway keys listed here.
func TestNoOSOnlyKeys(t *testing.T) {
	allowed := map[string]string{
		"internal/identity/identity.go": "New itself",
		"internal/ots/pending.go":       "the throwaway key a NIP-03 event is signed with",
		"internal/bunker/bunker.go":     "a website connection's transport key",
	}
	re := regexp.MustCompile(`identity\.New\(\)|nostr\.GeneratePrivateKey\(\)`)
	root := "../.."
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() && (info.Name() == "deps" || info.Name() == "node_modules" || strings.HasPrefix(info.Name(), ".")) && path != root {
			if info != nil && info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		for prefix := range allowed {
			if strings.HasPrefix(rel, prefix) {
				return nil
			}
		}
		b, _ := os.ReadFile(path)
		if re.Match(b) {
			t.Errorf("%s makes a key from OS randomness alone; use identity.FromInput", rel)
		}
		return nil
	})
}
