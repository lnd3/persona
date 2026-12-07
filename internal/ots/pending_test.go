package ots

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"
)

func TestKnownAndUpgradeDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ots")
	a := &nostr.Event{ID: "aa", Kind: 3300}
	if err := Save(dir, a, []byte("not a proof")); err != nil {
		t.Fatal(err)
	}
	if err := MarkSigned(dir, "bb"); err != nil {
		t.Fatal(err)
	}
	k := Known(dir)
	if !k["aa"] || !k["bb"] || len(k) != 2 {
		t.Fatalf("known %v", k)
	}
	// An unreadable proof stays pending, with its error, and isn't published.
	published := 0
	res, err := UpgradeDir(context.Background(), dir, time.Second, func(context.Context, *nostr.Event) error { published++; return nil })
	if err != nil || len(res) != 1 || res[0].Complete || res[0].Err == nil || published != 0 {
		t.Fatalf("upgrade %+v %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "aa.ots")); err != nil {
		t.Fatal("pending proof removed")
	}
}
