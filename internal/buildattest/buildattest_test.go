package buildattest

import (
	"strings"
	"testing"

	"github.com/lnd3/persona/internal/identity"
)

var h = strings.Repeat("ab", 32)

func sample() Value {
	return Value{App: "cindertunnel", Tag: "v0.3.1", CatalogSHA256: h,
		Artifacts: map[string]string{"z-linux-amd64": h, "a-darwin-arm64": strings.Repeat("cd", 32)}}
}

func TestRoundTrip(t *testing.T) {
	rebuilder, _ := identity.New()
	publisher, _ := identity.New()
	evt, err := New(rebuilder, publisher.PublicKey, sample())
	if err != nil {
		t.Fatal(err)
	}
	c, v, err := Parse(evt)
	if err != nil {
		t.Fatal(err)
	}
	if c.AttesterKey != rebuilder.PublicKey || c.SubjectKey != publisher.PublicKey {
		t.Fatalf("keys wrong: %+v", c)
	}
	if v.App != "cindertunnel" || len(v.Artifacts) != 2 {
		t.Fatalf("value wrong: %+v", v)
	}
}

func TestCanonicalIsDeterministicAndSorted(t *testing.T) {
	a, _ := sample().Canonical()
	b, _ := sample().Canonical()
	if a != b {
		t.Fatal("not deterministic")
	}
	if strings.Index(a, "a-darwin") > strings.Index(a, "z-linux") {
		t.Fatalf("artifact keys not sorted: %s", a)
	}
}

func TestRejectsBadValues(t *testing.T) {
	bad := []Value{
		{Tag: "v1", CatalogSHA256: h, Artifacts: map[string]string{"x": h}},
		{App: "a", Tag: "v1", CatalogSHA256: "nothex", Artifacts: map[string]string{"x": h}},
		{App: "a", Tag: "v1", CatalogSHA256: strings.ToUpper(h), Artifacts: map[string]string{"x": h}},
		{App: "a", Tag: "v1", CatalogSHA256: h},
		{App: "a", Tag: "v1", CatalogSHA256: h, Artifacts: map[string]string{"x": "short"}},
	}
	// catalog_sha256 is optional (hearth D006): absent is fine, and the
	// encoding then leaves it out.
	ok := Value{App: "a", Tag: "v1", Artifacts: map[string]string{"x": h}}
	cv, err := ok.Canonical()
	if err != nil || strings.Contains(cv, "catalog_sha256") {
		t.Fatalf("no catalog: %q %v", cv, err)
	}
	for i, v := range bad {
		if _, err := v.Canonical(); err == nil {
			t.Errorf("case %d accepted", i)
		}
	}
}

func TestParseRejectsTamperAndOtherClaims(t *testing.T) {
	rebuilder, _ := identity.New()
	publisher, _ := identity.New()
	evt, _ := New(rebuilder, publisher.PublicKey, sample())
	evt.Tags[2][1] = strings.Replace(evt.Tags[2][1], "v0.3.1", "v0.3.2", 1)
	if _, _, err := Parse(evt); err == nil {
		t.Fatal("tampered event parsed")
	}
}
