package ots

// Pending timestamps on disk. Each key keeps its own folder (ots/ next
// to its keystore): <id>.ots is a proof waiting for a Bitcoin block,
// <id>.kind the event's kind (for the NIP-03 event), done/<id>.ots a
// finished proof that has been published, and signed/<id> marks an
// event signed on this machine (timestamped or not).

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nbd-wtf/go-nostr"
)

// Save stores a pending proof for evt in dir.
func Save(dir string, evt *nostr.Event, proof []byte) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, evt.ID+".ots"), proof, 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, evt.ID+".kind"), []byte(strconv.Itoa(evt.Kind)), 0o600)
}

// MarkSigned records that this machine signed the event id.
func MarkSigned(dir, id string) error {
	if err := os.MkdirAll(filepath.Join(dir, "signed"), 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "signed", id), nil, 0o600)
}

// Known reports the event ids this machine signed (MarkSigned) or
// timestamped, pending or done.
func Known(dir string) map[string]bool {
	out := map[string]bool{}
	for _, pat := range []string{filepath.Join(dir, "*.ots"), filepath.Join(dir, "done", "*.ots"), filepath.Join(dir, "signed", "*")} {
		files, _ := filepath.Glob(pat)
		for _, f := range files {
			out[strings.TrimSuffix(filepath.Base(f), ".ots")] = true
		}
	}
	return out
}

// Waiting reports whether dir holds a proof for id that isn't in a
// Bitcoin block yet.
func Waiting(dir, id string) bool {
	_, err := os.Stat(filepath.Join(dir, id+".ots"))
	return err == nil
}

// Upgraded is what UpgradeDir did with one pending proof.
type Upgraded struct {
	ID       string
	Complete bool  // in a Bitcoin block, and its NIP-03 event published
	Err      error // couldn't ask the calendars, or couldn't publish
}

// UpgradeDir finishes the pending proofs in dir. A complete one is
// published as a NIP-03 event signed with a throwaway key (the proof
// verifies itself, so nothing links it to the owner) and moved to
// done/. each bounds asking the calendars about one proof, and then
// publishing it, separately: a slow calendar doesn't use up the time
// the relays get.
func UpgradeDir(ctx context.Context, dir string, each time.Duration, publish func(context.Context, *nostr.Event) error) ([]Upgraded, error) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.ots"))
	var out []Upgraded
	for _, f := range files {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		id := strings.TrimSuffix(filepath.Base(f), ".ots")
		data, err := os.ReadFile(f)
		if err != nil {
			return out, err
		}
		out = append(out, upgradeOne(ctx, dir, id, data, each, publish))
	}
	return out, nil
}

func upgradeOne(ctx context.Context, dir, id string, data []byte, each time.Duration, publish func(context.Context, *nostr.Event) error) Upgraded {
	c, cancel := context.WithTimeout(ctx, each)
	up, complete, err := Upgrade(c, data)
	cancel()
	if err != nil || !complete {
		return Upgraded{ID: id, Err: err}
	}
	kind := 0
	if b, err := os.ReadFile(filepath.Join(dir, id+".kind")); err == nil {
		kind, _ = strconv.Atoi(strings.TrimSpace(string(b)))
	}
	evt := NIP03Event(id, kind, up)
	if err := evt.Sign(nostr.GeneratePrivateKey()); err != nil {
		return Upgraded{ID: id, Err: err}
	}
	c, cancel = context.WithTimeout(ctx, each)
	defer cancel()
	if err := publish(c, evt); err != nil {
		return Upgraded{ID: id, Err: err}
	}
	done := filepath.Join(dir, "done")
	if err := os.MkdirAll(done, 0o700); err != nil {
		return Upgraded{ID: id, Err: err}
	}
	if err := os.WriteFile(filepath.Join(done, id+".ots"), up, 0o600); err != nil {
		return Upgraded{ID: id, Err: err}
	}
	os.Remove(filepath.Join(dir, id+".ots"))
	os.Remove(filepath.Join(dir, id+".kind"))
	return Upgraded{ID: id, Complete: true}
}
