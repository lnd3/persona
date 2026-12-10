package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/grant"
	"github.com/lnd3/persona/internal/release"
	"github.com/lnd3/persona/internal/revocation"
)

// events splits the CLI's output (one JSON event per line).
func events(t *testing.T, out string) []*nostr.Event {
	t.Helper()
	var evs []*nostr.Event
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		var e nostr.Event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("not an event: %q", line)
		}
		evs = append(evs, &e)
	}
	return evs
}

type pubRecord []*nostr.Event

func (p pubRecord) Authored(_ context.Context, k string) ([]*nostr.Event, error) {
	var out []*nostr.Event
	for _, e := range p {
		if e.PubKey == k {
			out = append(out, e)
		}
	}
	return out, nil
}

func TestGrantCLI(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{"PERSONA_KEYSTORE": filepath.Join(dir, "keystore.age")}
	pf := writeFile(t, dir, "pf", "main pass\n")
	bf := writeFile(t, dir, "bf", "build pass\n")
	run := func(stdin string, args ...string) string {
		t.Helper()
		out, errOut, err := ringRun(t, env, stdin, args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, errOut)
		}
		return out
	}
	run("", "init", "--passphrase-file", pf)
	run("", "keys", "new", "persona-builds", "--utility", "--passphrase-file", bf)

	// Main grants the build key persona releases; the build key is on
	// this machine, so its acceptance comes too.
	out := run("", "grant", "--to", "persona-builds", "--can", "org.cinderapps.hearth.software.release:app=persona",
		"--days", "30", "--label", "persona builds", "--passphrase-file", pf, "--grantee-passphrase-file", bf)
	evs := events(t, out)
	if len(evs) != 2 {
		t.Fatalf("want grant and acceptance, got %d", len(evs))
	}
	g, err := grant.ParseGrant(evs[0])
	if err != nil || g.Value.Label != "persona builds" || g.Value.Capabilities[0].Where["app"] != "persona" {
		t.Fatalf("grant %+v %v", g, err)
	}
	if d := time.Unix(g.Value.NotAfter, 0).Sub(time.Now()); d < 29*24*time.Hour || d > 31*24*time.Hour {
		t.Fatalf("window ends in %v", d)
	}
	if evs[1].PubKey != g.Grantee || evs[1].Tags.Find("p").Value() != g.Grantor {
		t.Fatal("acceptance isn't the grantee's")
	}

	// The build key signs a release for main.
	mainKey := g.Grantor
	rel := events(t, run("", "release", "sign", "--as", "persona-builds", "--passphrase-file", bf, "--for", npubOf(mainKey),
		"--app", "persona", "--tag", "v9.9.9", "--commit", strings.Repeat("ab", 20),
		"--artifact", "persona-linux-amd64.tar.gz="+strings.Repeat("cd", 32)))[0]
	if c, v, err := release.Parse(rel); err != nil || c.SubjectKey != mainKey || c.AttesterKey != g.Grantee || v.App != "persona" {
		t.Fatalf("release claim %+v %v", c, err)
	}

	// What the CLI printed is a complete chain: pending until its
	// timestamps are proven, valid once they are.
	record := pubRecord{evs[0], evs[1], rel}
	in := grant.Inputs{Source: record,
		Proven:  func(context.Context, []string) (map[string]grant.Proof, error) { return nil, nil },
		Revoked: func(context.Context, string) (revocation.Step, bool, error) { return revocation.Step{}, false, nil }}
	res, _ := grant.Check(context.Background(), in, rel, mainKey)
	if res.Status != grant.Pending || len(res.Path) != 1 {
		t.Fatalf("check: %+v", res)
	}
	in.Proven = func(_ context.Context, ids []string) (map[string]grant.Proof, error) {
		out := map[string]grant.Proof{}
		for i, id := range ids {
			out[id] = grant.Proof{Height: int64(900_000 + i), Time: time.Now()}
		}
		return out, nil
	}
	if res, _ = grant.Check(context.Background(), in, rel, mainKey); res.Status != grant.Valid {
		t.Fatalf("check with proofs: %+v", res)
	}

	// Main withdraws it, from the grant given as a file.
	gf := writeFile(t, dir, "grant.json", strings.SplitN(out, "\n", 2)[0])
	wd := events(t, run("", "grant", "withdraw", gf, "--passphrase-file", pf))[0]
	if wd.PubKey != mainKey || !strings.Contains(wd.Tags.Find("claim_value").Value(), g.Event.ID) {
		t.Fatalf("withdrawal %+v", wd)
	}
	record = append(record, wd)
	in.Source = record
	// Withdrawn before the release claim (an earlier block): not valid.
	// After it: the claim stands.
	at := func(relH, wdH int64) func(context.Context, []string) (map[string]grant.Proof, error) {
		return func(_ context.Context, ids []string) (map[string]grant.Proof, error) {
			out := map[string]grant.Proof{}
			for _, id := range ids {
				h := int64(800_000)
				switch id {
				case rel.ID:
					h = relH
				case wd.ID:
					h = wdH
				}
				out[id] = grant.Proof{Height: h, Time: time.Now()}
			}
			return out, nil
		}
	}
	in.Proven = at(900_010, 900_005)
	if res, _ = grant.Check(context.Background(), in, rel, mainKey); res.Status != grant.Invalid {
		t.Fatalf("valid after an earlier withdrawal: %+v", res)
	}
	in.Proven = at(900_005, 900_010)
	if res, _ = grant.Check(context.Background(), in, rel, mainKey); res.Status != grant.Valid {
		t.Fatalf("a later withdrawal undid an earlier claim: %+v", res)
	}

	// Refused: never-grantable capabilities, an over-long window, a
	// grantee nobody can resolve, a malformed capability.
	for _, args := range [][]string{
		{"grant", "--to", "persona-builds", "--can", "network.solemn.core.key_revoke"},
		{"grant", "--to", "persona-builds", "--can", "org.example.x", "--days", "400"},
		{"grant", "--to", "nobody", "--can", "org.example.x"},
		{"grant", "--to", "persona-builds", "--can", "org.example.x:app"},
	} {
		args = append(args, "--passphrase-file", pf, "--grantee-passphrase-file", bf)
		if _, _, err := ringRun(t, env, "", args...); err == nil {
			t.Fatalf("%v accepted", args)
		}
	}

	// Accepting someone else's grant: printed from a file, signed by
	// the key --as names.
	other := filepath.Join(t.TempDir(), "keystore.age")
	oenv := map[string]string{"PERSONA_KEYSTORE": other}
	if _, _, err := ringRun(t, oenv, "", "init", "--passphrase-file", pf); err != nil {
		t.Fatal(err)
	}
	onpub, _, _ := ringRun(t, oenv, "main pass\n", "whoami")
	gOut := run("", "grant", "--to", strings.TrimSpace(onpub), "--can", "org.example.thing", "--passphrase-file", pf)
	if len(events(t, gOut)) != 1 {
		t.Fatal("a grant to a key elsewhere has no acceptance yet")
	}
	acc, errOut, err := ringRun(t, oenv, "", "grant", "accept", writeFile(t, dir, "g2.json", gOut), "--passphrase-file", pf)
	if err != nil || !strings.Contains(errOut, "may: org.example.thing") {
		t.Fatalf("accept: %v %s", err, errOut)
	}
	if a := events(t, acc)[0]; a.Tags.Find("claim_type").Value() != grant.AcceptType {
		t.Fatalf("accept printed %+v", a)
	}
}
