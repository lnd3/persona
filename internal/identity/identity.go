// Package identity implements D001's identity layer: a persona is a
// secp256k1 keypair using Nostr's own key format, not a custom scheme.
package identity

import (
	"encoding/hex"
	"errors"

	"github.com/lnd3/seedmix"

	"github.com/nbd-wtf/go-nostr/nip19"

	"github.com/nbd-wtf/go-nostr"
)

// Persona is a keypair identifying one persona, per D001's Identity
// layer: a secp256k1 keypair using Nostr's own key format.
type Persona struct {
	PrivateKey string // hex-encoded secp256k1 private key; "" when Signer holds it
	PublicKey  string // hex-encoded x-only public key (Nostr's own format)
	// Signer holds the key instead, outside persona (D007); nil for a key
	// persona holds itself.
	Signer Signer
}

// Signer signs with keys persona doesn't have (D007). It returns the
// events signed, in order: all of them or an error. Persona.Sign checks
// what comes back.
type Signer interface {
	SignEvents(publicKey string, evts []nostr.Event) ([]nostr.Event, error)
}

// ErrNoPrivateKey: the operation needs the private key itself, and it
// isn't in persona.
var ErrNoPrivateKey = errors.New("this needs a key kept in persona, and this one is kept outside it")

// Sign signs evts with the persona's key, wherever it is. Either all are
// signed or none is changed. What an outside signer returns counts only
// as far as its signatures verify, for this key, over exactly the events
// asked for.
func (p Persona) Sign(evts ...*nostr.Event) error {
	out := make([]nostr.Event, len(evts))
	for i, e := range evts {
		out[i] = *e
		out[i].PubKey, out[i].ID, out[i].Sig = p.PublicKey, "", ""
		if out[i].Tags == nil {
			out[i].Tags = nostr.Tags{}
		}
	}
	if p.Signer == nil {
		if p.PrivateKey == "" {
			return ErrNoPrivateKey
		}
		for i := range out {
			if err := out[i].Sign(p.PrivateKey); err != nil {
				return err
			}
		}
	} else {
		signed, err := p.Signer.SignEvents(p.PublicKey, out)
		if err != nil {
			return err
		}
		if len(signed) != len(out) {
			return errors.New("the signer didn't return every event it was asked to sign")
		}
		for i := range out {
			out[i].ID, out[i].Sig = out[i].GetID(), signed[i].Sig
			if ok, err := out[i].CheckSignature(); err != nil || !ok || signed[i].ID != out[i].ID {
				return errors.New("the signer returned something else than it was asked to sign; nothing was used")
			}
		}
	}
	for i, e := range evts {
		*e = out[i]
	}
	return nil
}

// New generates a keypair from the operating system's randomness alone.
// Tests and throwaway keys only: a key someone keeps comes from
// FromInput, which mixes in the user's own randomness (superplan D019).
// TestNoOSOnlyKeys keeps it out of the rest of the code.
func New() (Persona, error) {
	sk := nostr.GeneratePrivateKey()
	if sk == "" {
		return Persona{}, errors.New("identity: failed to generate private key")
	}
	pk, err := nostr.GetPublicKey(sk)
	if err != nil {
		return Persona{}, err
	}
	return Persona{PrivateKey: sk, PublicKey: pk}, nil
}

// FromPrivateKey derives a Persona from an existing hex-encoded private key.
func FromPrivateKey(sk string) (Persona, error) {
	pk, err := nostr.GetPublicKey(sk)
	if err != nil {
		return Persona{}, err
	}
	return Persona{PrivateKey: sk, PublicKey: pk}, nil
}

// Npub returns the bech32 (NIP-19) encoding of the public key, for
// human-facing display/copy-paste.
func (p Persona) Npub() (string, error) {
	return nip19.EncodePublicKey(p.PublicKey)
}

// Nsec returns the bech32 (NIP-19) encoding of the private key. Callers
// must treat this the same as the raw private key — it is not a
// separate secret, just a different encoding of the same one.
func (p Persona) Nsec() (string, error) {
	if p.PrivateKey == "" {
		return "", ErrNoPrivateKey
	}
	return nip19.EncodePrivateKey(p.PrivateKey)
}

// DecodeNpub decodes a bech32 npub back into a hex public key.
func DecodeNpub(npub string) (string, error) {
	prefix, value, err := nip19.Decode(npub)
	if err != nil {
		return "", err
	}
	if prefix != "npub" {
		return "", errors.New("identity: not an npub")
	}
	pk, ok := value.(string)
	if !ok {
		return "", errors.New("identity: malformed npub payload")
	}
	return pk, nil
}

// Purposes for FromInput: the mixer's domain separation.
const (
	PurposeIdentity = "persona/identity"
	PurposeUtility  = "persona/utility"
)

// FromInput makes a keypair from the user's input (mouse movement or
// typing, collected by seedmix) mixed with fresh OS randomness, through
// seedmix's mixer. The device seed is made here from the same input
// and used once: persona doesn't keep one yet (every key it keeps is
// made while asking the user). in is wiped.
func FromInput(purpose string, in *seedmix.Input) (Persona, error) {
	defer in.Wipe()
	seed, err := seedmix.NewDeviceSeed(in)
	if err != nil {
		return Persona{}, err
	}
	defer seed.Wipe()
	b, err := seedmix.Secp256k1(purpose, in, seed)
	if err != nil {
		return Persona{}, err
	}
	defer seedmix.Wipe(b)
	return FromPrivateKey(hex.EncodeToString(b))
}
