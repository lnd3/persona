package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lnd3/persona/internal/relays/relaytest"
)

// hearth reads `persona grant check --json` (superplan I081): the JSON is
// printed whatever the verdict, with status, signer, root and
// path[0].not_after. Change none of it without telling hearth first.
func TestGrantCheckJSONForHearth(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{"PERSONA_KEYSTORE": filepath.Join(dir, "keystore.age")}
	pf, bf := writeFile(t, dir, "p1", "main pass\n"), writeFile(t, dir, "p2", "build pass\n")
	run := func(args ...string) string {
		t.Helper()
		out, errOut, err := ringRun(t, env, "", args...)
		if err != nil {
			t.Fatalf("%v: %v %s", args, err, errOut)
		}
		return out
	}
	run("init", "--passphrase-file", pf)
	run("keys", "new", "b", "--passphrase-file", bf)
	const cap = "org.cinderapps.hearth.software.release:app=x"
	evs := events(t, run("grant", "--to", "b", "--can", cap, "--passphrase-file", pf, "--grantee-passphrase-file", bf))
	root, signer := evs[0].PubKey, evs[1].PubKey
	relFor := func(app string) string {
		return writeFile(t, dir, app+".json", run("release", "sign", "--as", "b", "--passphrase-file", bf, "--for", npubOf(root),
			"--app", app, "--tag", "v1", "--commit", strings.Repeat("ab", 20), "--artifact", "x.tar.gz="+strings.Repeat("cd", 32)))
	}
	r := relaytest.Start(t)
	r.Add(evs...)
	for app, status := range map[string]string{"x": "pending", "y": "invalid"} {
		out, _, err := ringRun(t, env, "", "grant", "check", relFor(app), "--root", npubOf(root), "--json", "--no-chain", "--relay", r.URL)
		if err == nil {
			t.Fatalf("%s: exit 0", status)
		}
		var got struct {
			Status, Signer, Root string
			Path                 []map[string]any
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("%s: %v in %q", status, err, out)
		}
		if got.Status != status || got.Signer != signer || got.Root != root {
			t.Fatalf("%s: %+v", status, got)
		}
		if status == "pending" && (len(got.Path) != 1 || !strings.HasPrefix(got.Path[0]["not_after"].(string), "20")) {
			t.Fatalf("path: %+v", got.Path)
		}
	}

	// With a relay that refuses, a list says which one, and with none
	// answering it fails rather than show a grant as not accepted.
	bad := relaytest.Start(t)
	bad.Deny("blocked: no")
	_, errOut, err := ringRun(t, env, "", "grant", "list", "--relay", r.URL, "--relay", bad.URL)
	if err != nil || !strings.Contains(errOut, "no answer from "+bad.URL) {
		t.Fatalf("list: %v %q", err, errOut)
	}
	if out, _, err := ringRun(t, env, "", "grant", "list", "--relay", bad.URL); err == nil {
		t.Fatalf("list from a relay that refuses: %q", out)
	}
	_, errOut, err = ringRun(t, env, "", "watch", "--passphrase-file", pf, "--relay", bad.URL)
	if err == nil || strings.Contains(errOut, "no unexpected") {
		t.Fatalf("watch from a relay that refuses: %v %q", err, errOut)
	}
}
