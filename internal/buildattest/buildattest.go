// Package buildattest is the reproduced-build claim hearth D006 asked
// for: "I rebuilt this tag and got the same hashes as the publisher's
// signed catalog." It is an ordinary kind 3300 attestation (see A019's
// Decisions), so it gets the same viewer-relative trust as any other
// claim — there is no global "reproduced" flag.
//
//	attester    = the rebuilder
//	subject (p) = the release's creator, or the catalog operator's key
//	              when the release names no creator (hearth D006 §5)
//	claim_type  = ClaimType (hearth's namespace; hearth owns the name)
//	claim_value = canonical JSON of Value
package buildattest

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/attestation"
	"github.com/lnd3/persona/internal/identity"
)

// ClaimType is hearth's name (D006), settled by the user 2026-12-01.
const ClaimType = "org.cinderapps.hearth.software.build_reproduced"

// Value is what was reproduced. Artifacts maps file name to SHA-256.
type Value struct {
	App           string            `json:"app"`
	Tag           string            `json:"tag"`
	CatalogSHA256 string            `json:"catalog_sha256,omitempty"` // optional (hearth D006): the artifact hashes carry the proof
	Artifacts     map[string]string `json:"artifacts"`
}

func (v Value) validate() error {
	if v.App == "" || v.Tag == "" {
		return errors.New("buildattest: app and tag are required")
	}
	if v.CatalogSHA256 != "" && !isSHA256(v.CatalogSHA256) {
		return errors.New("buildattest: catalog_sha256, if given, must be 64 lowercase hex characters")
	}
	if len(v.Artifacts) == 0 {
		return errors.New("buildattest: at least one artifact hash is required")
	}
	for name, h := range v.Artifacts {
		if name == "" || !isSHA256(h) {
			return fmt.Errorf("buildattest: artifact %q: hash must be 64 hex characters", name)
		}
	}
	return nil
}

func isSHA256(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == 32 && s == hex.EncodeToString(b) // lowercase only
}

// Canonical encodes v deterministically: encoding/json sorts map keys
// and Value's fields have a fixed order, so equal values give equal bytes.
func (v Value) Canonical() (string, error) {
	if err := v.validate(); err != nil {
		return "", err
	}
	b, err := json.Marshal(v)
	return string(b), err
}

// New builds and signs the claim.
func New(rebuilder identity.Persona, subjectPubKey string, v Value) (*nostr.Event, error) {
	cv, err := v.Canonical()
	if err != nil {
		return nil, err
	}
	summary := fmt.Sprintf("Reproduced build: rebuilt %s %s from source; these %d artifact hashes are what I got.", v.App, v.Tag, len(v.Artifacts))
	return attestation.New(rebuilder, subjectPubKey, ClaimType, cv, summary)
}

// Parse verifies evt and, if it's a reproduced-build claim, returns
// its attestation fields and decoded value.
func Parse(evt *nostr.Event) (attestation.Claim, Value, error) {
	c, err := attestation.Verify(evt)
	if err != nil {
		return c, Value{}, err
	}
	if c.ClaimType != ClaimType {
		return c, Value{}, fmt.Errorf("buildattest: claim_type %q is not %q", c.ClaimType, ClaimType)
	}
	var v Value
	if err := json.Unmarshal([]byte(c.ClaimValue), &v); err != nil {
		return c, Value{}, fmt.Errorf("buildattest: claim_value: %w", err)
	}
	if err := v.validate(); err != nil {
		return c, Value{}, err
	}
	return c, v, nil
}
