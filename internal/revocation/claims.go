// Package revocation implements D002: self-revocation, guardian-quorum
// revoke-and-migrate, and the reader procedure that follows the chain
// from an old key to the current one using public events alone.
//
// Every claim here is an ordinary D001 attestation (kind 3300) whose
// subject ("p") is the OLD key, so one query on #p finds the chain.
package revocation

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/attestation"
	"github.com/lnd3/persona/internal/identity"
)

const (
	// RevokeClaimType revokes the subject key, optionally naming a successor.
	RevokeClaimType = "network.solemn.core.key_revoke"
	// SuccessorClaimType is the new key accepting the subject's identity.
	SuccessorClaimType = "network.solemn.core.key_successor"
	// successorAccept is SuccessorClaimType's only claim_value.
	successorAccept = "accept"

	// Window is D002's challenge window in Bitcoin blocks (~2 weeks,
	// one difficulty period); the operator confirmed 2 weeks 2026-12-01.
	Window = 2016
	// MaxDepth bounds how many migrations a reader follows.
	MaxDepth = 16
)

// Reason is informational only: no rule depends on it.
type Reason string

const (
	ReasonLost        Reason = "lost"
	ReasonCompromised Reason = "compromised"
	ReasonRetired     Reason = "retired"
)

// RevokeValue is key_revoke's claim_value. Field order is fixed, so
// json.Marshal is canonical.
type RevokeValue struct {
	Successor string `json:"successor"`
	Reason    Reason `json:"reason"`
	Group     string `json:"group"`
	Nonce     string `json:"nonce"`
}

var hexRE = regexp.MustCompile(`^[0-9a-f]+$`)

func (v RevokeValue) validate(guardian bool) error {
	switch v.Reason {
	case ReasonLost, ReasonCompromised, ReasonRetired:
	default:
		return fmt.Errorf("revocation: unknown reason %q", v.Reason)
	}
	if v.Successor != "" && !nostr.IsValidPublicKey(v.Successor) {
		return errors.New("revocation: successor isn't a valid public key")
	}
	if guardian {
		if !hexRE.MatchString(v.Group) || !hexRE.MatchString(v.Nonce) {
			return errors.New("revocation: a guardian revocation needs a hex group and nonce")
		}
	} else if v.Group != "" || v.Nonce != "" {
		return errors.New("revocation: a self-revocation has no group or nonce")
	}
	return nil
}

// NewSelfRevoke is the old key revoking itself, optionally naming a
// successor (which must also publish NewSuccessorAccept).
func NewSelfRevoke(old identity.Persona, successor string, reason Reason) (*nostr.Event, error) {
	return NewSelfRevokeSince(old, successor, reason, 0)
}

// NewSelfRevokeSince is NewSelfRevoke that also marks the key
// compromised from Bitcoin block since (D004; 0 for none): the key's
// claims proven at or after it stop counting, the owner's included.
func NewSelfRevokeSince(old identity.Persona, successor string, reason Reason, since int64) (*nostr.Event, error) {
	v := RevokeValue{Successor: successor, Reason: reason}
	if err := v.validate(false); err != nil {
		return nil, err
	}
	if successor == old.PublicKey {
		return nil, errors.New("revocation: a key can't succeed itself")
	}
	b, _ := json.Marshal(v)
	return attestation.NewTagged(old, old.PublicKey, RevokeClaimType, string(b), summary(v, since), attestation.SinceBlockTags(since))
}

// NewGuardianRevoke is one guardian's share of a quorum revocation of
// oldKey. It counts only alongside threshold-many others for the same
// group, nonce and successor.
func NewGuardianRevoke(guardian identity.Persona, oldKey, successor string, reason Reason, group, nonce string) (*nostr.Event, error) {
	return NewGuardianRevokeSince(guardian, oldKey, successor, reason, group, nonce, 0)
}

// NewGuardianRevokeSince is NewGuardianRevoke with D004's "compromised
// since block since". A quorum's cutoff is the earliest block that
// threshold-many of its guardians name or precede.
func NewGuardianRevokeSince(guardian identity.Persona, oldKey, successor string, reason Reason, group, nonce string, since int64) (*nostr.Event, error) {
	v := RevokeValue{Successor: successor, Reason: reason, Group: group, Nonce: nonce}
	if err := v.validate(true); err != nil {
		return nil, err
	}
	if successor == oldKey {
		return nil, errors.New("revocation: a key can't succeed itself")
	}
	b, _ := json.Marshal(v)
	return attestation.NewTagged(guardian, oldKey, RevokeClaimType, string(b), summary(v, since), attestation.SinceBlockTags(since))
}

// NewSuccessorAccept is the new key accepting oldKey's identity.
func NewSuccessorAccept(newKey identity.Persona, oldKey string) (*nostr.Event, error) {
	if newKey.PublicKey == oldKey {
		return nil, errors.New("revocation: a key can't succeed itself")
	}
	return attestation.New(newKey, oldKey, SuccessorClaimType, successorAccept,
		"This key continues the identity of the key it names.")
}

func summary(v RevokeValue, since int64) string {
	s := "This key is revoked."
	if v.Successor != "" {
		s = "This key is revoked; its identity continues under another key."
	}
	if since > 0 {
		s += fmt.Sprintf(" It is considered compromised since Bitcoin block %d: what it signed from then doesn't count.", since)
	}
	return s
}

// ParseRevoke decodes a verified key_revoke claim.
func ParseRevoke(c attestation.Claim) (RevokeValue, error) {
	if c.ClaimType != RevokeClaimType {
		return RevokeValue{}, errors.New("revocation: not a key_revoke claim")
	}
	var v RevokeValue
	dec := json.NewDecoder(strings.NewReader(c.ClaimValue))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		return RevokeValue{}, fmt.Errorf("revocation: claim_value: %w", err)
	}
	self := c.AttesterKey == c.SubjectKey
	if err := v.validate(!self); err != nil {
		return RevokeValue{}, err
	}
	if v.Successor == c.SubjectKey {
		return RevokeValue{}, errors.New("revocation: a key can't succeed itself")
	}
	return v, nil
}
