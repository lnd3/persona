// Package ots wraps OpenTimestamps for D002: it stamps Nostr event ids
// at public calendars, upgrades pending proofs, wraps finished proofs
// as NIP-03 (kind 1040) events, and verifies them against Bitcoin block
// headers to get a proven block height — the only clock D002 trusts,
// since an event's created_at is whatever its signer says.
//
// It uses github.com/nbd-wtf/opentimestamps for the proof format and
// calendar protocol, but never calls it on untrusted bytes without a
// guard: that library's parser doesn't bounds-check reads and several
// of its operations panic("not implemented"), so a malformed proof from
// a relay would otherwise crash the reader (found vetting v0.4.0,
// 2026-12-01). Every parse/compute goes through guard(), with a size cap.
package ots

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/nbd-wtf/go-nostr"
	ots "github.com/nbd-wtf/opentimestamps"
)

// MaxProofBytes caps a proof's size before any parsing.
const MaxProofBytes = 32 << 10

// Calendars are the public OpenTimestamps calendars a stamp is sent to.
// More than one, so one calendar being down or dishonest doesn't lose
// the stamp.
var Calendars = []string{
	"https://alice.btc.calendar.opentimestamps.org",
	"https://bob.btc.calendar.opentimestamps.org",
	"https://finney.calendar.eternitywall.com",
}

// guard runs f and turns a panic inside the OTS library into an error.
func guard[T any](f func() (T, error)) (out T, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("ots: malformed proof (%v)", r)
		}
	}()
	return f()
}

// Parse decodes an .ots file, refusing oversize input and catching
// library panics.
func Parse(data []byte) (*ots.File, error) {
	if len(data) > MaxProofBytes {
		return nil, fmt.Errorf("ots: proof is %d bytes, over the %d cap", len(data), MaxProofBytes)
	}
	return guard(func() (*ots.File, error) { return ots.ReadFromFile(data) })
}

func eventDigest(eventID string) ([32]byte, error) {
	var d [32]byte
	b, err := hex.DecodeString(eventID)
	if err != nil || len(b) != 32 {
		return d, errors.New("ots: event id must be 32 bytes of hex")
	}
	copy(d[:], b)
	return d, nil
}

// Stamp submits an event id to every calendar and returns a pending
// .ots file holding every calendar that answered. It fails only if
// none did.
func Stamp(ctx context.Context, eventID string, calendars []string) ([]byte, error) {
	d, err := eventDigest(eventID)
	if err != nil {
		return nil, err
	}
	var (
		mu   sync.Mutex
		seqs []ots.Sequence
		errs []error
		wg   sync.WaitGroup
	)
	for _, cal := range calendars {
		wg.Add(1)
		go func() {
			defer wg.Done()
			seq, err := guard(func() (ots.Sequence, error) { return ots.Stamp(ctx, cal, d) })
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
				return
			}
			seqs = append(seqs, seq)
		}()
	}
	wg.Wait()
	if len(seqs) == 0 {
		return nil, fmt.Errorf("ots: no calendar accepted the stamp: %w", errors.Join(errs...))
	}
	f := ots.File{Digest: d[:], Sequences: seqs}
	return guard(func() ([]byte, error) { return f.SerializeToFile(), nil })
}

// Upgrade asks each pending calendar, all at once, for its finished
// path to a Bitcoin block. It returns the (possibly unchanged) file and
// whether it now holds at least one Bitcoin attestation. A calendar
// that hasn't finished yet isn't an error: confirmation takes hours.
// But when the proof isn't complete and a calendar couldn't be asked,
// the error says so: that calendar may well have finished.
func Upgrade(ctx context.Context, data []byte) ([]byte, bool, error) {
	f, err := Parse(data)
	if err != nil {
		return nil, false, err
	}
	pending := f.GetPendingSequences()
	seqs := make([]ots.Sequence, len(pending))
	errs := make([]error, len(pending))
	var wg sync.WaitGroup
	for i, seq := range pending {
		wg.Add(1)
		go func() {
			defer wg.Done()
			seqs[i], errs[i] = guard(func() (ots.Sequence, error) { return ots.UpgradeSequence(ctx, seq, f.Digest) })
		}()
	}
	wg.Wait()
	var failed []error
	for i, up := range seqs {
		switch {
		case errs[i] == nil && up.GetAttestation().BitcoinBlockHeight > 0:
			f.Sequences = append(f.Sequences, up)
		case errs[i] != nil && !notYet(errs[i]):
			failed = append(failed, errs[i])
		}
	}
	out, err := guard(func() ([]byte, error) { return f.SerializeToFile(), nil })
	if err != nil {
		return nil, false, err
	}
	if len(f.GetBitcoinAttestedSequences()) > 0 {
		return out, true, nil
	}
	if len(failed) > 0 {
		return out, false, fmt.Errorf("ots: %d of %d calendars couldn't be asked: %w", len(failed), len(pending), errors.Join(failed...))
	}
	return out, false, nil
}

// CheckPending checks a proof that came from elsewhere before it's kept:
// it parses, is for eventID, and waits on Calendars only. Upgrade asks
// whatever address a proof names, so a planted one could otherwise make
// persona contact any server.
func CheckPending(data []byte, eventID string) error {
	d, err := eventDigest(eventID)
	if err != nil {
		return err
	}
	f, err := Parse(data)
	if err != nil {
		return err
	}
	if !bytes.Equal(f.Digest, d[:]) {
		return errors.New("ots: the proof is for another event")
	}
	if len(f.Sequences) == 0 {
		return errors.New("ots: an empty proof")
	}
	for _, seq := range f.Sequences {
		if url := seq.GetAttestation().CalendarServerURL; url != "" && !slices.Contains(Calendars, strings.TrimSuffix(url, "/")) {
			return errors.New("ots: the proof names an unknown calendar")
		}
	}
	return nil
}

// notYet reports whether a calendar's error only means it's still
// waiting for a Bitcoin block: it answers 404 until then. The library
// gives the status only in the error's text.
func notYet(err error) bool {
	return strings.HasSuffix(err.Error(), "returned 404")
}

// NIP03Event builds an unsigned kind 1040 event carrying a proof for
// the given event (NIP-03). Anyone may publish it: the proof verifies
// itself, so its author doesn't matter.
func NIP03Event(eventID string, eventKind int, proof []byte) *nostr.Event {
	return &nostr.Event{
		Kind:      nostr.KindOpenTimestamps,
		CreatedAt: nostr.Now(),
		Tags: nostr.Tags{
			{"e", eventID},
			{"k", fmt.Sprint(eventKind)},
		},
		Content: base64.StdEncoding.EncodeToString(proof),
	}
}

// ProvenHeight verifies a NIP-03 event's proof for eventID against the
// chain and returns the lowest Bitcoin block height it proves the event
// existed before. ok is false if nothing in it verifies.
func ProvenHeight(proofEvt *nostr.Event, eventID string, chain Chain) (height int64, ok bool, err error) {
	if proofEvt.Kind != nostr.KindOpenTimestamps {
		return 0, false, errors.New("ots: not a kind 1040 event")
	}
	if t := proofEvt.Tags.Find("e"); t == nil || t[1] != eventID {
		return 0, false, errors.New("ots: proof event doesn't reference this event")
	}
	if len(proofEvt.Content) > MaxProofBytes*4/3+4 {
		return 0, false, errors.New("ots: proof too large")
	}
	data, err := base64.StdEncoding.DecodeString(proofEvt.Content)
	if err != nil {
		return 0, false, fmt.Errorf("ots: content isn't base64: %w", err)
	}
	return VerifyProof(data, eventID, chain)
}

// VerifyProof is ProvenHeight for a raw .ots file.
func VerifyProof(data []byte, eventID string, chain Chain) (height int64, ok bool, err error) {
	d, err := eventDigest(eventID)
	if err != nil {
		return 0, false, err
	}
	f, err := Parse(data)
	if err != nil {
		return 0, false, err
	}
	// The proof must be for this event, not some other digest.
	if !bytes.Equal(f.Digest, d[:]) {
		return 0, false, errors.New("ots: proof is for a different digest")
	}
	var lastErr error
	for _, seq := range f.GetBitcoinAttestedSequences() {
		h := int64(seq.GetAttestation().BitcoinBlockHeight)
		root, err := guard(func() ([]byte, error) { r, _ := seq.Compute(f.Digest); return r, nil })
		if err != nil {
			lastErr = err
			continue
		}
		mr, err := chain.MerkleRoot(h)
		if err != nil {
			lastErr = err
			continue
		}
		if !bytes.Equal(root, mr[:]) {
			lastErr = fmt.Errorf("ots: proof doesn't match block %d's merkle root", h)
			continue
		}
		if !ok || h < height {
			height, ok = h, true
		}
	}
	if !ok && lastErr != nil {
		return 0, false, lastErr
	}
	return height, ok, nil
}
