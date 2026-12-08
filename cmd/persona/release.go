package main

// Creator-signed releases (A021, hearth D006 §5): `persona release sign`
// and `persona release verify`.

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lnd3/persona/internal/grant"
	"github.com/lnd3/persona/internal/ots"
	"github.com/lnd3/persona/internal/release"
)

const releaseUsage = `
Releases (creator-signed; hearth's org.cinderapps.hearth.software.release):
  persona release sign --app APP --tag TAG --commit SHA [--source https://REPO]
         (--dir DIR | --artifact NAME=HEX ...) [--for NPUB] [--publish]
                                     sign your release's file hashes as its creator
                                     (or, with --for, for a creator who granted you that);
                                     --publish also timestamps it (run 'persona ots upgrade'
                                     later), which keeps it valid if your key is revoked
  persona release verify --creator NPUB [--creator NPUB ...] [--need N]
         --app APP --tag TAG (--dir DIR | FILE ...) [--esplora URL] [--no-chain] [--json]
                                     check downloaded files against the creator's signed
                                     release, the creator key's revocation status, and
                                     who reproduced the build; exits non-zero unless it checks out.
                                     Your policy: every --creator must have signed these files,
                                     and --need N different keys must have (default 1). --need 2
                                     guards against one stolen build key; naming several creators
                                     guards against one stolen identity key

A rebuild only shows that the files match their source, not that the
source is safe, and a stolen key can sign releases until it's revoked.
This lowers the risk; it doesn't remove it.
`

func (a *app) cmdRelease(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: persona release sign|verify ... (see persona help)")
	}
	switch args[0] {
	case "sign":
		return a.cmdReleaseSign(args[1:])
	case "verify":
		return a.cmdReleaseVerify(args[1:])
	default:
		return fmt.Errorf("unknown release command %q (sign or verify)", args[0])
	}
}

// artifactsFrom merges --artifact NAME=HEX entries and a --dir.
func artifactsFrom(entries multi, dir string) (map[string]string, error) {
	out := map[string]string{}
	for _, kv := range entries {
		name, h, ok := strings.Cut(kv, "=")
		if !ok {
			return nil, fmt.Errorf("--artifact %q: want NAME=SHA256", kv)
		}
		if _, dup := out[name]; dup {
			return nil, fmt.Errorf("--artifact %q given twice", name)
		}
		out[name] = strings.ToLower(h)
	}
	if dir != "" {
		hashed, err := release.HashDir(dir)
		if err != nil {
			return nil, fmt.Errorf("--dir: %w", err)
		}
		for name, h := range hashed {
			if _, dup := out[name]; dup {
				return nil, fmt.Errorf("%s is given by --artifact and found in --dir", name)
			}
			out[name] = h
		}
	}
	return out, nil
}

func (a *app) cmdReleaseSign(args []string) error {
	var c common
	fs := a.flags("release sign", &c)
	appName := fs.String("app", "", "app name, as in its release.json")
	tag := fs.String("tag", "", "release tag")
	commit := fs.String("commit", "", "full git commit id the release was built from")
	source := fs.String("source", "", "public https:// repository the release builds from (optional)")
	dir := fs.String("dir", "", "the release folder: hash every file in it except release.json")
	pub := fs.Bool("publish", false, "publish and timestamp the claim as well as printing it")
	timeout := fs.Duration("timeout", 30*time.Second, "overall publish timeout")
	forCreator := fs.String("for", "", "sign for this creator (npub) under a grant, e.g. --as a build machine's utility key (D003)")
	var arts multi
	fs.Var(&arts, "artifact", "NAME=SHA256 (repeatable)")
	if err := parse(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	files, err := artifactsFrom(arts, *dir)
	if err != nil {
		return err
	}
	v := release.Value{App: *appName, Tag: *tag, Commit: strings.ToLower(*commit), Source: *source, Artifacts: files}
	if _, err := v.Canonical(); err != nil { // fail before asking for a passphrase
		return err
	}
	p, err := a.unlock(&c, false)
	if err != nil {
		return err
	}
	creator := p.PublicKey
	if *forCreator != "" {
		if creator, err = parsePublic(*forCreator); err != nil {
			return fmt.Errorf("--for: %w", err)
		}
	}
	evt, err := release.NewFor(p, creator, v)
	if err != nil {
		return err
	}
	if creator != p.PublicKey {
		fmt.Fprintf(a.stderr, "Signed for %s; it counts as theirs only while a grant you accepted allows it.\n", npubOf(creator))
	}
	return a.emit(&c, evt, *pub, *timeout)
}

func (a *app) cmdReleaseVerify(args []string) error {
	var c common
	fs := a.flags("release verify", &c)
	var creators multi
	fs.Var(&creators, "creator", "npub (or hex) of the release's creator (repeatable: every one must have signed)")
	need := fs.Int("need", 1, "how many different keys must have signed these files")
	appName := fs.String("app", "", "app name")
	tag := fs.String("tag", "", "release tag")
	dir := fs.String("dir", "", "check every file in this folder except release.json")
	esplora := fs.String("esplora", ots.DefaultEsplora, "esplora API for Bitcoin block headers (your choice of source)")
	noChain := fs.Bool("no-chain", false, "don't check timestamps: a release by a since-revoked key then never counts")
	asJSON := fs.Bool("json", false, "print the full report as JSON")
	timeout := fs.Duration("timeout", 60*time.Second, "network timeout")
	if err := parse(fs, args); err != nil {
		return err
	}
	if len(creators) == 0 || *appName == "" || *tag == "" {
		return errors.New("usage: persona release verify --creator NPUB --app APP --tag TAG (--dir DIR | FILE ...)")
	}
	if *need < 1 {
		return errors.New("--need must be at least 1")
	}
	var cks []string
	for _, c := range creators {
		ck, err := parsePublic(c)
		if err != nil {
			return fmt.Errorf("--creator: %w", err)
		}
		if slices.Contains(cks, ck) {
			return fmt.Errorf("--creator %s given twice", c)
		}
		cks = append(cks, ck)
	}
	var err error
	files := map[string]string{}
	if *dir != "" {
		if files, err = release.HashDir(*dir); err != nil {
			return fmt.Errorf("--dir: %w", err)
		}
	}
	for _, path := range fs.Args() {
		h, err := release.HashFile(path)
		if err != nil {
			return err
		}
		name := filepath.Base(path)
		if old, dup := files[name]; dup && old != h {
			return fmt.Errorf("two different files named %s", name)
		}
		files[name] = h
	}
	if len(files) == 0 {
		return errors.New("give the files to check, or --dir")
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	r := a.resolver(&c, *esplora, *noChain)
	var reps []release.Report
	for _, ck := range cks {
		chain, err := r.Resolve(ctx, ck)
		if err != nil {
			return err
		}
		rep, err := release.Verify(ctx, release.Inputs{
			Source: r.Source,
			Chain:  chain,
			Heights: func(ctx context.Context, ids []string) (map[string]int64, error) {
				return r.ProvenHeights(ctx, ids, chain.Tip)
			},
			Granted: grant.Checker(r, chain.Tip),
		}, *appName, *tag, files)
		if err != nil {
			return err
		}
		reps = append(reps, rep)
	}
	v := release.Judge(reps, *need)
	if *asJSON {
		if err := a.printJSON(v); err != nil {
			return err
		}
	} else {
		for i, rep := range reps {
			a.printReleaseReport(rep, cks[i], len(reps) > 1)
		}
		a.printVerdict(v)
	}
	if !v.OK {
		return errors.New("release check failed")
	}
	return nil
}

func (a *app) printVerdict(v release.Verdict) {
	w := a.stdout
	if v.Need > 1 || len(v.Reports) > 1 {
		names := make([]string, len(v.Signers))
		for i, k := range v.Signers {
			names[i] = npubOf(k)
		}
		fmt.Fprintf(w, "your policy: %d creator(s) must each sign, and %d different key(s); signed by %d: %s\n",
			len(v.Reports), v.Need, len(v.Signers), strings.Join(names, ", "))
	}
	for _, p := range v.Problems {
		fmt.Fprintf(w, "  PROBLEM: %s\n", p)
	}
	switch {
	case v.OK && v.Need == 1 && len(v.Reports) == 1:
		fmt.Fprintln(w, "OK: the creator signed exactly these files with a good key.")
	case v.OK:
		fmt.Fprintln(w, "OK: these files were signed as your policy asks.")
	default:
		fmt.Fprintln(w, "NOT OK: don't trust these files on the creator's word.")
	}
}

func (a *app) printReleaseReport(rep release.Report, creator string, several bool) {
	w := a.stdout
	fmt.Fprintf(w, "%s %s, creator %s\n", rep.App, rep.Tag, npubOf(creator))
	fmt.Fprintf(w, "  creator key: %s", rep.Chain.State)
	if rep.Chain.Current != "" && rep.Chain.Current != creator {
		fmt.Fprintf(w, " (moved to %s)", npubOf(rep.Chain.Current))
	}
	fmt.Fprintln(w)
	fmt.Fprintf(w, "  files checked: %d\n", len(rep.Files))
	for _, s := range rep.Signed {
		mark := "no"
		if s.Valid && s.Match {
			mark = "yes"
		}
		fmt.Fprintf(w, "  signed release %s… [%s] commit %s: %s", s.EventID[:12], mark, s.Commit[:12], s.Why)
		if !s.Match {
			fmt.Fprintf(w, "; files that don't match: %s", strings.Join(s.Mismatch, ", "))
		}
		fmt.Fprintln(w)
		if s.Source != "" {
			fmt.Fprintf(w, "    source: %s\n", s.Source)
		}
	}
	if len(rep.Rebuilds) == 0 {
		fmt.Fprintln(w, "  rebuilds: nobody has attested rebuilding these files yet")
	} else {
		fmt.Fprintf(w, "  rebuilds: %d attester(s) got the same hashes; you decide whose word counts:\n", rep.Agreeing())
		for _, b := range rep.Rebuilds {
			if b.Agrees {
				fmt.Fprintf(w, "    same     %s\n", npubOf(b.Attester))
			} else {
				fmt.Fprintf(w, "    DIFFERS  %s (%s)\n", npubOf(b.Attester), strings.Join(b.Differs, ", "))
			}
		}
	}
	for _, n := range rep.Notes {
		fmt.Fprintf(w, "  note: %s\n", n)
	}
	for _, p := range rep.Problems {
		fmt.Fprintf(w, "  PROBLEM: %s\n", p)
	}
	if several {
		if rep.OK {
			fmt.Fprintln(w, "  this creator: signed these files with a good key")
		} else {
			fmt.Fprintln(w, "  this creator: NOT signed with a good key")
		}
	}
}
