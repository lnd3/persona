// Package watch finds revocation claims (D002) about keys you hold and
// sorts them into yours and alerts. It's what `persona watch` prints and
// what the running app checks on a timer: a thief holding an old key can
// make a succession final if nobody contests it inside the 2016-block
// window, so the owner has to hear about it in time.
//
// Watching needs only public keys. The app keeps the list of the
// owner's keys (current and archived generations) in a plain file next
// to the keystore (Keys, SaveKeys), refreshed whenever the keystore is
// unlocked, so the timer runs without the passphrase. A stale list errs
// safe: a claim naming a key missing from it shows as an alert, never
// the other way round.
package watch

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/attestation"
	"github.com/lnd3/persona/internal/relays"
	"github.com/lnd3/persona/internal/revocation"
)

// Finding is one revocation or successor claim about a watched key.
type Finding struct {
	Key       string `json:"key"` // the watched key (the claim's subject)
	ClaimType string `json:"claim_type"`
	Attester  string `json:"attester"`
	Value     string `json:"value"`
	EventID   string `json:"event_id"`
	// Mine: the claim hands the identity to a key you hold (or is your
	// own accept), so it's your doing.
	Mine bool `json:"mine"`
}

// Report is one check.
type Report struct {
	Checked  time.Time `json:"checked"`
	Keys     []string  `json:"keys"`
	Findings []Finding `json:"findings"`
	// Missing are the relays that didn't answer everything: a claim only
	// they hold isn't in Findings.
	Missing []string `json:"missing,omitempty"`
}

// Alerts counts the findings that aren't yours.
func (r Report) Alerts() int {
	n := 0
	for _, f := range r.Findings {
		if !f.Mine {
			n++
		}
	}
	return n
}

// AlertIDs are the event ids of the findings that aren't yours, sorted:
// two reports with the same set mean nothing new happened.
func (r Report) AlertIDs() []string {
	var ids []string
	for _, f := range r.Findings {
		if !f.Mine {
			ids = append(ids, f.EventID)
		}
	}
	slices.Sort(ids)
	return ids
}

// Source is what Check reads: revocation.RelaySource in the app.
type Source interface {
	About(ctx context.Context, key string) ([]*nostr.Event, error)
}

// Check looks up every claim about each of keys. ours is every key the
// owner holds (normally the same set).
func Check(ctx context.Context, src Source, keys []string, now time.Time) (Report, error) {
	return CheckAlso(ctx, src, keys, nil, now)
}

// CheckAlso is Check that also looks up claims about the keys in also:
// those another of the owner's devices says it holds (D006). They never
// count as held here, so a claim handing an identity to one of them
// stays an alert; a hacked device could otherwise vouch for a thief.
func CheckAlso(ctx context.Context, src Source, keys, also []string, now time.Time) (Report, error) {
	rep := Report{Checked: now, Keys: keys}
	ours := map[string]bool{}
	for _, k := range keys {
		ours[k] = true
	}
	for _, k := range also {
		if !slices.Contains(rep.Keys, k) {
			rep.Keys = append(slices.Clip(rep.Keys), k)
		}
	}
	ctx, missing := relays.Track(ctx)
	abouts := make([][]*nostr.Event, len(rep.Keys))
	errs := make([]error, len(rep.Keys))
	var wg sync.WaitGroup
	for i, k := range rep.Keys { // side by side: many keys, one deadline
		wg.Add(1)
		go func() { defer wg.Done(); abouts[i], errs[i] = src.About(ctx, k) }()
	}
	wg.Wait()
	rep.Missing = missing.Relays()
	for i, k := range rep.Keys {
		about, err := abouts[i], errs[i]
		if err != nil {
			return rep, err
		}
		for _, e := range about {
			cl, err := attestation.Verify(e)
			if err != nil || cl.SubjectKey != k {
				continue
			}
			f := Finding{Key: k, ClaimType: cl.ClaimType, Attester: cl.AttesterKey, Value: cl.ClaimValue, EventID: e.ID}
			switch cl.ClaimType {
			case revocation.SuccessorClaimType:
				f.Mine = ours[cl.AttesterKey]
			case revocation.RevokeClaimType:
				v, err := revocation.ParseRevoke(cl)
				if err != nil {
					continue
				}
				f.Mine = v.Successor != "" && ours[v.Successor]
			default:
				continue
			}
			rep.Findings = append(rep.Findings, f)
		}
	}
	return rep, nil
}

// KeysPath is where the list of the owner's public keys lives, next to
// the keystore at keystorePath.
func KeysPath(keystorePath string) string {
	return filepath.Join(filepath.Dir(keystorePath), "watch.json")
}

type keysFile struct {
	Current string   `json:"current"`
	Keys    []string `json:"keys"`
}

func load(keystorePath string) (keysFile, error) {
	var kf keysFile
	raw, err := os.ReadFile(KeysPath(keystorePath))
	if errors.Is(err, os.ErrNotExist) {
		return kf, nil
	}
	if err != nil {
		return kf, err
	}
	err = json.Unmarshal(raw, &kf)
	return kf, err
}

// Keys reads the saved list; an empty list if there's none yet.
func Keys(keystorePath string) ([]string, error) {
	kf, err := load(keystorePath)
	return kf.Keys, err
}

// Current is the key the keystore held when last unlocked ("" if none
// saved): shown while the app is locked.
func Current(keystorePath string) string {
	kf, _ := load(keystorePath)
	return kf.Current
}

// SaveKeys records current as the keystore's key and adds it and older
// (archived generations) to the saved list. It never drops a key: an
// archived generation stays watched.
func SaveKeys(keystorePath, current string, older ...string) error {
	kf, err := load(keystorePath)
	if err != nil {
		kf = keysFile{} // a damaged list is rewritten from what we know now
	}
	have := kf.Keys
	changed := err != nil || kf.Current != current
	for _, k := range append([]string{current}, older...) {
		if !slices.Contains(have, k) {
			have = append(have, k)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	raw, _ := json.MarshalIndent(keysFile{Current: current, Keys: have}, "", "  ")
	path := KeysPath(keystorePath)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
