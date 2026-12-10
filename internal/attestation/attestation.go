// Package attestation implements D001's attestation primitive: a
// signed claim (attester_key, subject_key, claim_type, claim_value,
// timestamp, signature) published as a Nostr event, and D001's
// claim_type namespace-governance resolution (reverse-domain
// namespacing, permission-free to mint).
package attestation

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/identity"
)

// Kind is this design's attestation event kind, decided 2026-09-28
// (see plan/actions/A001): regular-event range (1000-9999), not
// parameterized-replaceable — an attestation is a permanent,
// independent record, not "latest wins."
const Kind = 3300

// claimTypeRE enforces D001's reverse-domain namespacing convention
// for claim_type (e.g. "network.solemn.core.skill"): at least two
// lowercase, dot-separated labels, so minting a new claim_type never
// collides with anyone else's without needing a registry to prevent
// it. Labels may use hyphens or underscores — underscores specifically
// so D001's own established vocabulary (recovery_guardian,
// recovery_confirm) validates without renaming it; this was found and
// fixed at A003 implementation time (see plan/actions/A003's Log).
var claimTypeRE = regexp.MustCompile(`^[a-z0-9]+([_-][a-z0-9]+)*(\.[a-z0-9]+([_-][a-z0-9]+)*)+$`)

// LabelNamespace is the NIP-32 namespace persona's claims label
// themselves under. Relays only index single-letter tags, so
// "claim_type" can't be queried; the labels ["L", LabelNamespace] and
// ["l", claim_type, LabelNamespace] can, which lets anyone ask relays
// for every claim of one type (LabelFilter). A label is only an index:
// the claim_type tag is what a claim says, and Verify refuses a claim
// whose label in this namespace disagrees with it.
const LabelNamespace = "network.solemn"

// Labels are the NIP-32 tags for a claim of claimType.
func Labels(claimType string) nostr.Tags {
	return nostr.Tags{{"L", LabelNamespace}, {"l", claimType, LabelNamespace}}
}

// LabelFilter asks relays for claims of claimType. What comes back
// still has to pass Verify and be checked for its claim_type: anyone
// can label anything.
func LabelFilter(claimType string) nostr.Filter {
	return nostr.Filter{Kinds: []int{Kind}, Tags: nostr.TagMap{"L": {LabelNamespace}, "l": {claimType}}}
}

// ErrInvalidClaimType is returned when a claim_type isn't
// reverse-domain namespaced per D001's governance resolution.
var ErrInvalidClaimType = errors.New("attestation: claim_type must be reverse-domain namespaced (e.g. \"org.example.skill.rust\")")

// ValidateClaimType reports whether claimType follows the
// reverse-domain namespacing convention.
func ValidateClaimType(claimType string) error {
	if !claimTypeRE.MatchString(claimType) {
		return fmt.Errorf("%w: got %q", ErrInvalidClaimType, claimType)
	}
	return nil
}

// New builds and signs an attestation event: attester vouches for
// subjectPubKey with the given claim_type/claim_value. summary is a
// human-readable sentence stored in the event's content field, so
// generic (non-persona-aware) Nostr clients can still render
// something meaningful — D001's interop-scope resolution.
func New(attester identity.Persona, subjectPubKey, claimType, claimValue, summary string) (*nostr.Event, error) {
	return NewTagged(attester, subjectPubKey, claimType, claimValue, summary, nil)
}

// SinceBlockTag is D004's optional tag on a key_revoke or grant_withdraw:
// the Bitcoin block from which the key (or grant) is considered
// compromised. It's a tag, not part of claim_value, so readers that
// don't know it still see the revocation and apply the older rule.
const SinceBlockTag = "since_block"

// NewTagged is New with extra tags, signed with the rest.
func NewTagged(attester identity.Persona, subjectPubKey, claimType, claimValue, summary string, extra nostr.Tags) (*nostr.Event, error) {
	if err := ValidateClaimType(claimType); err != nil {
		return nil, err
	}
	if !nostr.IsValidPublicKey(subjectPubKey) {
		return nil, errors.New("attestation: invalid subject public key")
	}

	evt := &nostr.Event{
		Kind:      Kind,
		CreatedAt: nostr.Now(),
		Content:   summary,
		Tags: nostr.Tags{
			{"p", subjectPubKey},
			{"claim_type", claimType},
			{"claim_value", claimValue},
		},
	}
	evt.Tags = append(evt.Tags, Labels(claimType)...)
	evt.Tags = append(evt.Tags, extra...)
	if err := evt.Sign(attester.PrivateKey); err != nil {
		return nil, err
	}
	return evt, nil
}

// Claim is an attestation event's fields pulled out into their own
// type, per D001's (attester_key, subject_key, claim_type,
// claim_value, timestamp, signature) primitive.
type Claim struct {
	AttesterKey string
	SubjectKey  string
	ClaimType   string
	ClaimValue  string
	Timestamp   nostr.Timestamp
	Summary     string
	Signature   string
	// SinceBlock is the since_block tag (D004), 0 if absent. A malformed
	// value reads as absent, so the claim still counts under the older rule.
	SinceBlock int64
}

// Verify checks an attestation event's signature and shape, and
// extracts it into a Claim. It does not evaluate trust — per D001,
// trust is computed relative to the verifier, not decided here.
func Verify(evt *nostr.Event) (Claim, error) {
	if evt.Kind != Kind {
		return Claim{}, fmt.Errorf("attestation: unexpected kind %d, want %d", evt.Kind, Kind)
	}
	ok, err := evt.CheckSignature()
	if err != nil {
		return Claim{}, fmt.Errorf("attestation: signature check failed: %w", err)
	}
	if !ok {
		return Claim{}, errors.New("attestation: invalid signature")
	}

	subjectKey := evt.Tags.Find("p").Value()
	claimType := evt.Tags.Find("claim_type").Value()
	claimValue := evt.Tags.Find("claim_value").Value()
	if subjectKey == "" || claimType == "" {
		return Claim{}, errors.New("attestation: missing required tag (p or claim_type)")
	}
	if err := ValidateClaimType(claimType); err != nil {
		return Claim{}, err
	}
	for _, t := range evt.Tags {
		if len(t) >= 3 && t[0] == "l" && t[2] == LabelNamespace && t[1] != claimType {
			return Claim{}, fmt.Errorf("attestation: labelled %q but its claim_type is %q", t[1], claimType)
		}
	}

	return Claim{
		AttesterKey: evt.PubKey,
		SubjectKey:  subjectKey,
		ClaimType:   claimType,
		ClaimValue:  claimValue,
		Timestamp:   evt.CreatedAt,
		Summary:     evt.Content,
		Signature:   evt.Sig,
		SinceBlock:  SinceBlock(evt),
	}, nil
}

// Publish signs nothing itself — it publishes an already-built event
// to every given relay URL, per D001's "public Nostr relay network,
// multi-relay for redundancy" resolution. It returns the first error
// encountered but still attempts every relay.
func Publish(ctx context.Context, evt *nostr.Event, relayURLs []string) error {
	if len(relayURLs) == 0 {
		return errors.New("attestation: no relays given")
	}
	var firstErr error
	for _, url := range relayURLs {
		if err := publishOne(ctx, evt, url); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func publishOne(ctx context.Context, evt *nostr.Event, url string) error {
	relay, err := nostr.RelayConnect(ctx, url)
	if err != nil {
		return fmt.Errorf("attestation: connect %s: %w", url, err)
	}
	defer relay.Close()
	if err := relay.Publish(ctx, *evt); err != nil {
		return fmt.Errorf("attestation: publish to %s: %w", url, err)
	}
	return nil
}

// FetchForSubject queries relayURL for attestation events about
// subjectPubKey and returns every one it finds, without evaluating
// trust — per D001, "cheap to verify, no central lookup required."
func FetchForSubject(ctx context.Context, relayURL, subjectPubKey string) ([]*nostr.Event, error) {
	relay, err := nostr.RelayConnect(ctx, relayURL)
	if err != nil {
		return nil, fmt.Errorf("attestation: connect %s: %w", relayURL, err)
	}
	defer relay.Close()

	events, err := relay.QuerySync(ctx, nostr.Filter{
		Kinds: []int{Kind},
		Tags:  nostr.TagMap{"p": []string{subjectPubKey}},
	})
	if err != nil {
		return nil, fmt.Errorf("attestation: query %s: %w", relayURL, err)
	}
	return events, nil
}

// SinceBlock reads evt's since_block tag: a block height of at least 1,
// or 0 when absent or malformed.
func SinceBlock(evt *nostr.Event) int64 {
	t := evt.Tags.Find(SinceBlockTag)
	if t == nil {
		return 0
	}
	n, err := strconv.ParseInt(t.Value(), 10, 64)
	if err != nil || n < 1 || strconv.FormatInt(n, 10) != t.Value() {
		return 0
	}
	return n
}

// SinceBlockTags is the tag list for NewTagged; none for n <= 0. Block 1
// is the earliest that means anything (nothing is proven in block 0), so
// "since block 1" voids everything the key ever signed.
func SinceBlockTags(n int64) nostr.Tags {
	if n <= 0 {
		return nil
	}
	return nostr.Tags{{SinceBlockTag, strconv.FormatInt(n, 10)}}
}
