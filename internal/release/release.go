// Package release is the creator-signed release claim (A021, hearth
// D006 §5) and the check that answers, for files someone downloaded:
// did the creator sign exactly these, is the key that signed them still
// good (D002), and who else rebuilt them from source?
//
// The claim is an ordinary kind 3300 claim:
//
//	subject (p) = the creator
//	attester    = the creator, or a key the creator granted the claim
//	              type to (D003: a build machine's utility key)
//	claim_type  = ClaimType (hearth's namespace; hearth owns the name)
//	claim_value = canonical JSON of Value
//
// One claim type serves every product: the product is Value.App.
package release

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/attestation"
	"github.com/lnd3/persona/internal/identity"
)

// ClaimType is hearth's name for a creator's release signature (D006),
// settled by the user 2026-12-01.
const ClaimType = "org.cinderapps.hearth.software.release"

// Value is what the creator signs. Artifacts maps file name to SHA-256.
type Value struct {
	App       string            `json:"app"`
	Tag       string            `json:"tag"`
	Commit    string            `json:"commit"`
	Source    string            `json:"source,omitempty"` // public repository URL; optional
	Artifacts map[string]string `json:"artifacts"`
}

var (
	sha256RE = regexp.MustCompile(`^[0-9a-f]{64}$`)
	commitRE = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`) // git SHA-1 or SHA-256
)

func (v Value) validate() error {
	if v.App == "" || v.Tag == "" {
		return errors.New("release: app and tag are required")
	}
	if !commitRE.MatchString(v.Commit) {
		return errors.New("release: commit must be a full git commit id (40 or 64 lowercase hex)")
	}
	if v.Source != "" {
		u, err := url.Parse(v.Source)
		if err != nil || u.Scheme != "https" || u.Host == "" {
			return errors.New("release: source, if given, must be an https:// repository URL")
		}
	}
	if len(v.Artifacts) == 0 {
		return errors.New("release: at least one artifact hash is required")
	}
	for name, h := range v.Artifacts {
		if name == "" || !sha256RE.MatchString(h) {
			return fmt.Errorf("release: artifact %q: hash must be 64 lowercase hex characters", name)
		}
	}
	return nil
}

// Canonical encodes v deterministically (sorted map keys, fixed field
// order), so equal values give equal bytes.
func (v Value) Canonical() (string, error) {
	if err := v.validate(); err != nil {
		return "", err
	}
	b, err := json.Marshal(v)
	return string(b), err
}

// New builds and signs the claim with the creator's key.
func New(creator identity.Persona, v Value) (*nostr.Event, error) {
	cv, err := v.Canonical()
	if err != nil {
		return nil, err
	}
	summary := fmt.Sprintf("Release: %s %s (commit %s, %d artifacts), signed by its creator.", v.App, v.Tag, v.Commit[:12], len(v.Artifacts))
	return attestation.New(creator, creator.PublicKey, ClaimType, cv, summary)
}

// NewFor builds and signs the claim with a key acting for creator
// under a grant (D003). It counts as the creator's only where a grant
// chain from the creator allows it; Verify checks that.
func NewFor(signer identity.Persona, creator string, v Value) (*nostr.Event, error) {
	if creator == signer.PublicKey {
		return New(signer, v)
	}
	cv, err := v.Canonical()
	if err != nil {
		return nil, err
	}
	summary := fmt.Sprintf("Release: %s %s (commit %s, %d artifacts), signed for its creator under a grant.", v.App, v.Tag, v.Commit[:12], len(v.Artifacts))
	return attestation.New(signer, creator, ClaimType, cv, summary)
}

// Parse verifies evt and, if it's a release claim, returns its fields
// and value. The signer is the creator (SubjectKey) only when it equals
// AttesterKey; otherwise it's a claim made under a grant, which counts
// only after grant.Check.
func Parse(evt *nostr.Event) (attestation.Claim, Value, error) {
	c, err := attestation.Verify(evt)
	if err != nil {
		return c, Value{}, err
	}
	if c.ClaimType != ClaimType {
		return c, Value{}, fmt.Errorf("release: claim_type %q is not %q", c.ClaimType, ClaimType)
	}
	var v Value
	if err := json.Unmarshal([]byte(c.ClaimValue), &v); err != nil {
		return c, Value{}, fmt.Errorf("release: claim_value: %w", err)
	}
	if err := v.validate(); err != nil {
		return c, Value{}, err
	}
	return c, v, nil
}

// HashDir returns the SHA-256 of every regular file in dir (not
// recursive) except release.json, which hearth signs separately: the
// artifacts of a release folder as build/build.sh and hearth lay it out.
func HashDir(dir string) (map[string]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, e := range entries {
		if !e.Type().IsRegular() || e.Name() == "release.json" {
			continue
		}
		h, err := HashFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		out[e.Name()] = h
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s: no files to hash", dir)
	}
	return out, nil
}

// HashFile is the lowercase hex SHA-256 of the file at path.
func HashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
