// Package grant is decentralized permission control (D003): any key
// can grant another key capabilities (named, scoped, time-limited
// permissions), the grantee accepts, and any grantor up the chain (or
// the grantee) can later withdraw some or all of them. All three are
// ordinary kind 3300 attestations:
//
//	grant           author = grantor, p = grantee, value = Value
//	grant_accept    author = grantee, p = grantor, value = {"grant": id}
//	grant_withdraw  author = a grantor up the chain or the grantee,
//	                p = grantee, value = {"grant": id, "capabilities": [...]}
//
// A grant counts only once accepted: anyone can publish a grant naming
// anyone's key, and the acceptance shows the key agreed to act for
// that grantor. Check (check.go) decides whether a signed claim counts
// as a root identity's.
package grant

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/attestation"
	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/recovery"
	"github.com/lnd3/persona/internal/revocation"
)

// Claim types.
const (
	GrantType    = "network.solemn.core.grant"
	AcceptType   = "network.solemn.core.grant_accept"
	WithdrawType = "network.solemn.core.grant_withdraw"
)

// Limits (the user's decisions, D003).
const (
	SuggestedWindow = 90 * 24 * time.Hour
	MaxWindow       = 366 * 24 * time.Hour
	MaxDepth        = 3 // grants between a root and the signer
	maxLabel        = 64
)

// NeverGrantable are capabilities no grant may carry: a grant can't
// touch anyone's key lifecycle or recovery, and accepting or
// withdrawing a grant is each key's own act.
var NeverGrantable = []string{
	revocation.RevokeClaimType, revocation.SuccessorClaimType,
	recovery.GuardianClaimType, recovery.ConfirmClaimType,
	AcceptType, WithdrawType,
}

// Capability is one permission. Can is a namespaced name: a claim type
// the grantee may sign, GrantType (may grant further, never more than
// it holds), or a name an application defines. Where constrains fields
// of a signed claim's value (exactly equal), or an application's own
// parameters.
type Capability struct {
	Can   string            `json:"can"`
	Where map[string]string `json:"where,omitempty"`
}

func (c Capability) String() string {
	if len(c.Where) == 0 {
		return c.Can
	}
	keys := make([]string, 0, len(c.Where))
	for k := range c.Where {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	s := c.Can
	for _, k := range keys {
		s += fmt.Sprintf(" %s=%s", k, c.Where[k])
	}
	return s
}

// Equal reports whether c and o are the same capability.
func (c Capability) Equal(o Capability) bool {
	if c.Can != o.Can || len(c.Where) != len(o.Where) {
		return false
	}
	for k, v := range c.Where {
		if w, ok := o.Where[k]; !ok || w != v {
			return false
		}
	}
	return true
}

// Covers reports whether holding c allows o: the same name, and every
// constraint of c is in o (o is at least as narrow).
func (c Capability) Covers(o Capability) bool {
	if c.Can != o.Can {
		return false
	}
	for k, v := range c.Where {
		if w, ok := o.Where[k]; !ok || w != v {
			return false
		}
	}
	return true
}

// Allows reports whether c allows signing a claim of claimType whose
// value is claimValue (JSON): the name is the claim type, and each
// Where field is a string field of the value with the same text.
func (c Capability) Allows(claimType, claimValue string) bool {
	if c.Can != claimType {
		return false
	}
	if len(c.Where) == 0 {
		return true
	}
	var v map[string]any
	if json.Unmarshal([]byte(claimValue), &v) != nil {
		return false
	}
	for k, want := range c.Where {
		if got, ok := v[k].(string); !ok || got != want {
			return false
		}
	}
	return true
}

func (c Capability) validate() error {
	if err := attestation.ValidateClaimType(c.Can); err != nil {
		return fmt.Errorf("grant: capability %q: %w", c.Can, err)
	}
	if slices.Contains(NeverGrantable, c.Can) {
		return fmt.Errorf("grant: %s can't be granted: a grant can't touch key revocation, succession or recovery, or accept or withdraw grants", c.Can)
	}
	for k := range c.Where {
		if k == "" {
			return errors.New("grant: empty field name in where")
		}
	}
	return nil
}

// Value is a grant's claim_value.
type Value struct {
	Capabilities []Capability `json:"capabilities"`
	NotBefore    int64        `json:"not_before"` // unix seconds
	NotAfter     int64        `json:"not_after"`
	Label        string       `json:"label,omitempty"`
}

// Validate checks v against the limits every grant has to keep.
func (v Value) Validate() error {
	if len(v.Capabilities) == 0 {
		return errors.New("grant: at least one capability")
	}
	for _, c := range v.Capabilities {
		if err := c.validate(); err != nil {
			return err
		}
	}
	if v.NotBefore <= 0 || v.NotAfter <= v.NotBefore {
		return errors.New("grant: the window needs not_before < not_after")
	}
	if time.Duration(v.NotAfter-v.NotBefore)*time.Second > MaxWindow {
		return fmt.Errorf("grant: the window is longer than %d days; renew with a new grant instead", int(MaxWindow.Hours()/24))
	}
	if len(v.Label) > maxLabel {
		return fmt.Errorf("grant: label longer than %d", maxLabel)
	}
	return nil
}

// Window is the grant's time window.
func (v Value) Window() (time.Time, time.Time) {
	return time.Unix(v.NotBefore, 0).UTC(), time.Unix(v.NotAfter, 0).UTC()
}

// Has reports whether one of v's capabilities covers c.
func (v Value) Has(c Capability) bool {
	for _, h := range v.Capabilities {
		if h.Covers(c) {
			return true
		}
	}
	return false
}

// NewGrant signs a grant from grantor to grantee.
func NewGrant(grantor identity.Persona, grantee string, v Value) (*nostr.Event, error) {
	if err := v.Validate(); err != nil {
		return nil, err
	}
	if grantee == grantor.PublicKey {
		return nil, errors.New("grant: a key can't grant to itself")
	}
	b, _ := json.Marshal(v)
	caps := make([]string, len(v.Capabilities))
	for i, c := range v.Capabilities {
		caps[i] = c.String()
	}
	_, until := v.Window()
	summary := fmt.Sprintf("Grant: this key may act for me (%s) until %s. Counts only once the key accepts.",
		joinCaps(caps), until.Format("2006-01-02"))
	return attestation.New(grantor, grantee, GrantType, string(b), summary)
}

func joinCaps(caps []string) string {
	s := ""
	for i, c := range caps {
		if i > 0 {
			s += "; "
		}
		s += c
	}
	return s
}

type acceptValue struct {
	Grant string `json:"grant"`
}

// NewAccept signs grantee's acceptance of the grant evt (checked first).
func NewAccept(grantee identity.Persona, grantEvt *nostr.Event) (*nostr.Event, error) {
	g, err := ParseGrant(grantEvt)
	if err != nil {
		return nil, err
	}
	if g.Grantee != grantee.PublicKey {
		return nil, errors.New("grant: this grant names another key")
	}
	b, _ := json.Marshal(acceptValue{Grant: grantEvt.ID})
	return attestation.New(grantee, g.Grantor, AcceptType, string(b),
		"I accept the grant "+grantEvt.ID[:16]+"… and act for this key within it.")
}

// WithdrawValue is a withdrawal's claim_value. No capabilities means
// all: the grant ends.
type WithdrawValue struct {
	Grant        string       `json:"grant"`
	Capabilities []Capability `json:"capabilities,omitempty"`
}

// NewWithdraw signs a withdrawal of some (or, with none, all) of
// grant's capabilities. by must be a grantor up the chain or the
// grantee; Check enforces that, since only the chain says who's above.
func NewWithdraw(by identity.Persona, grantEvt *nostr.Event, caps []Capability) (*nostr.Event, error) {
	return NewWithdrawSince(by, grantEvt, caps, 0)
}

// NewWithdrawSince is NewWithdraw that also voids what was done under
// the grant from Bitcoin block since on (D004; 0 for none). It counts
// only when a grantor makes it: a grantee's since_block is ignored.
func NewWithdrawSince(by identity.Persona, grantEvt *nostr.Event, caps []Capability, since int64) (*nostr.Event, error) {
	g, err := ParseGrant(grantEvt)
	if err != nil {
		return nil, err
	}
	for _, c := range caps {
		if !slices.ContainsFunc(g.Value.Capabilities, c.Equal) {
			return nil, fmt.Errorf("grant: %s isn't one of this grant's capabilities", c)
		}
	}
	b, _ := json.Marshal(WithdrawValue{Grant: grantEvt.ID, Capabilities: caps})
	what := "all of it"
	if len(caps) > 0 {
		s := make([]string, len(caps))
		for i, c := range caps {
			s[i] = c.String()
		}
		what = joinCaps(s)
	}
	sum := fmt.Sprintf("Withdrawn from grant %s…: %s.", grantEvt.ID[:16], what)
	if since > 0 {
		sum += fmt.Sprintf(" Considered compromised since Bitcoin block %d: what was done under it from then doesn't count.", since)
	}
	return attestation.NewTagged(by, g.Grantee, WithdrawType, string(b), sum, attestation.SinceBlockTags(since))
}

// Grant is a parsed, signature-checked grant event.
type Grant struct {
	Event   *nostr.Event
	Grantor string
	Grantee string
	Value   Value
}

// ParseGrant verifies evt and returns it as a grant.
func ParseGrant(evt *nostr.Event) (Grant, error) {
	c, err := attestation.Verify(evt)
	if err != nil {
		return Grant{}, err
	}
	if c.ClaimType != GrantType {
		return Grant{}, fmt.Errorf("grant: claim_type %q is not a grant", c.ClaimType)
	}
	var v Value
	if err := json.Unmarshal([]byte(c.ClaimValue), &v); err != nil {
		return Grant{}, fmt.Errorf("grant: claim_value: %w", err)
	}
	if err := v.Validate(); err != nil {
		return Grant{}, err
	}
	if c.SubjectKey == c.AttesterKey {
		return Grant{}, errors.New("grant: granted to itself")
	}
	return Grant{Event: evt, Grantor: c.AttesterKey, Grantee: c.SubjectKey, Value: v}, nil
}

// accepts returns the grant id evt accepts, if it's a valid acceptance.
func accepts(evt *nostr.Event) (grantor, grantID string, ok bool) {
	c, err := attestation.Verify(evt)
	if err != nil || c.ClaimType != AcceptType {
		return "", "", false
	}
	var v acceptValue
	if json.Unmarshal([]byte(c.ClaimValue), &v) != nil || v.Grant == "" {
		return "", "", false
	}
	return c.SubjectKey, v.Grant, true
}

// withdrawal returns evt as a withdrawal, if it is one.
func withdrawal(evt *nostr.Event) (WithdrawValue, bool) {
	c, err := attestation.Verify(evt)
	if err != nil || c.ClaimType != WithdrawType {
		return WithdrawValue{}, false
	}
	var v WithdrawValue
	if json.Unmarshal([]byte(c.ClaimValue), &v) != nil || v.Grant == "" {
		return WithdrawValue{}, false
	}
	return v, true
}
