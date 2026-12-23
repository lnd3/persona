---
id: A021
title: Creator-signed releases and a release verification procedure (who made it, who reproduced it, is the creator's key still good)
status: IN_PROGRESS
design: D001
project: P001
depends:
  - persona:A017
  - persona:A019
created: 2026-12-01
updated: 2026-12-23
---

## Context

The user, 2026-12-01: "So now we can basically sign hearth binaries
themselves, including any downloadable app, with a product creator id.
Not only that, others can attest the builds are what they claim they
are."

Some of this already exists:

- **Reproduced builds.** hearth D006 and superplan T020 cover them.
  persona built the claim in A019 stage 1 (`persona attest build`,
  `internal/buildattest`, `org.cinderapps.hearth.software.build_reproduced`).
  Its subject is "the publisher key whose catalog was reproduced",
  meaning the catalog operator (cinderapps).
- **Key revocation.** [[A017]] / [[D002]] are built. A reader can tell
  whether a key is `active`, `revoked`, `pending`, `contested` or
  `final`, with Bitcoin ordering (OpenTimestamps, OTS) of what was
  signed when.
- **Reproducibility.** persona's own release is reproducible: two
  builds of `v0.1.0` were byte-identical.

What's new is the **product creator** as its own identity, separate
from whoever runs the catalog:

- the creator's persona key signs each release, so "who made this"
  doesn't depend on the catalog, its server or its DNS;
- rebuild attestations can point at the creator's release claim;
- one reader procedure answers three questions at once: is the
  signature good, has the creator's key been revoked or handed on,
  and who reproduced the build.

This also works for a download that never goes through hearth.

## Decisions made here

- **No new event kind.** A release signature is a kind 3300
  attestation, like `build_reproduced` and `key_revoke`:
  - attester = the creator;
  - subject `p` = the creator's own key (a self-claim, as `key_revoke`
    already is);
  - `claim_type` = **`org.cinderapps.hearth.software.release`** (settled by the user,
    2026-12-01; written as a domain, `release.software.hearth.cinderapps.org`);
  - `claim_value` = canonical JSON:
    `{app, tag, commit, source, artifacts: {name: sha256}}`. `source`
    is the public repository URL. It is optional, and a release
    without it can't be reproduced by others.
- **One claim type for every product, in hearth's namespace.** The
  user, 2026-12-01: a name used by every product can't sit under
  `network.solemn.*` (persona's); it belongs to hearth, which serves
  them all, next to `org.cinderapps.hearth.software.build_reproduced`. Every
  creator — persona's, notevault's, anyone's — signs releases with
  `org.cinderapps.hearth.software.release`; the product is `app` in the value and the creator is the
  signing key. hearth owns the definition; persona implements it, as it
  does `build_reproduced`.
- **The creator claim doesn't depend on hearth's servers.** Only its
  name is hearth's: the value names no catalog, so it works for a
  download that never went through hearth.
  hearth can carry it in addition to its own TUF signature, without
  replacing it (see the hearth note, hearth I004).
- **Each release claim gets an OTS proof** (NIP-03, as for D002 claims).
  That proof is what keeps old releases valid after the creator's key
  is revoked:
  - proven before the revocation's block → still valid;
  - proven after, or never proven while the key is revoked → rejected;
  - key `pending` or `contested` → shown as such, never silently
    accepted;
  - key `final` → the successor key signs new releases. Old releases
    stay valid by the first rule.
- **Trust stays relative to the viewer** (D001, A002):
  - the verifier counts rebuild attestations only from attesters it
    chooses, or weighs them with its own trust computation;
  - there is no global "verified" flag;
  - the default output lists attesters with their npubs, and reports
    a count only under a policy the viewer chose.
- **Honest limit, stated wherever this is described:**
  - a thief holding the creator's key can sign a malicious release
    before the owner notices and revokes;
  - rebuild attestations only show that a binary matches *its* source,
    not that the source is benign: a thief who also pushes malicious
    source can get honest reproductions;
  - what helps is the revocation watch (A017) and attesters who review
    the source diff as well as rebuilding;
  - this reduces the risk; it doesn't remove it.

## Open questions

- **Rebuilds outside hearth.** `build_reproduced` requires
  `catalog_sha256`. Two options:
  - a generic rebuild claim whose subject is the creator and which
    references the creator's release event id;
  - make `catalog_sha256` optional in hearth's claim.

  This is hearth's call for its namespace. Ask before adding a second
  claim type.
- **Which `p` a hearth rebuild names** when the release has a creator:
  the creator, the catalog operator, or both (two events). This is in
  the hearth note.
- **Discovery for a plain download:** where the user learns the
  creator's npub (the product page, `release.json`, a NIP-05 name on
  `solemn.network`?).

## Tasks

- [x] User settles the claim_type name
- [x] `internal/release`: build, canonicalise and validate the claim
      value; tests in the style of `buildattest`
- [x] `persona release sign --app --tag --commit [--source] FILES...`:
      hashes the files, signs, publishes and requests an OTS proof
- [x] `persona release verify --creator NPUB --app --tag FILES...`:
      - hashes the files and finds the creator's matching claim;
      - runs the D002 reader on the creator's key and applies the OTS
        ordering rules above;
      - lists `build_reproduced` (and any generic rebuild) attestations
        whose hashes match;
      - exits non-zero on mismatch, on revocation, or when nothing was
        found.
- [x] Same check in the app UI: a "Verify a download" panel
- [x] Sign persona's own next release with this (dogfood): every
      release since v0.1.8 is signed under cinderapps' grant by
      hearth-cinderapps, with `creator` in `release.json`
- [ ] The creator npub on `solemn.network`, next to "Verified downloads"
- [x] Document the honest limit on `solemn.network` next to the
      feature
- [x] Reply from hearth on I004 (creator field, rebuild subject,
      install display): answered, see [[I004]]

## Log

2026-12-01 — Filed at the user's request, from their observation above.
Builds on what's there (`build_reproduced`, D002 revocation, a
reproducible `v0.1.0`). Note to hearth: hearth `plan/inbox/I004`.

2026-12-01 — Proposed name changed to `network.solemn.software.release`
(solemn.network reversed; the user pointed out persona.net isn't ours).
Clarified it's one claim type shared by every product's creator.

2026-12-01 — Name settled by the user: `org.cinderapps.hearth.software.release`
(`release.software.hearth.cinderapps.org`). A name every product uses
belongs to hearth's namespace, not persona's `network.solemn.*`.

2026-12-01 — For consistency the user renamed the rebuild claim too:
`org.cinderapps.hearth.software.build_reproduced`. Both software claims
now sit under `org.cinderapps.hearth.software.*`.

2026-12-01 — Rebuild check, no attestation published: a fresh clone of
tag `v0.1.1` rebuilt with `build/build.sh` gave archives whose SHA-256
matches all 9 persona v0.1.1 targets in hearth's live TUF `targets.json`
(and all 10 files of the release folder). Same machine and toolchain as
the release build, and the TUF signatures on the fetched metadata were
not checked, only its hashes read. Attestations wait on hearth's I004
answer (subject key, what `catalog_sha256` hashes) and D006 adopting
the renamed claim. The user notes an own attestation still has value: it
publicly names the builder and a Nostr contact.

2026-12-01 — hearth I004 answered by the user (persona [[I004]]): creator
field yes, rebuilds name the creator, `catalog_sha256` optional. `attest
build` gained `--creator` and `--dir`; `catalog_sha256` optional in
`internal/buildattest`.

2026-12-02 — **Built `internal/release` and `persona release sign|verify`.**
- **Claim:** kind 3300 self-claim, `org.cinderapps.hearth.software.release`.
  `Parse` rejects a release claim whose `p` isn't the signer. `commit`
  must be a full git id; `source` is optional and `https://` only.
- **Verify:**
  - resolves the creator's chain (D002) and reads release claims by
    every key in it;
  - a claim by the current key is valid; one by a since-revoked key
    is valid only if its OTS height is strictly below the
    revocation's proven height (unproven either way → not valid);
  - two valid claims with different hashes for a checked file fail
    the check (stolen-key signature); a file that simply doesn't
    match is reported as such;
  - rebuild attestations naming any chain key are listed, agreeing or
    DIFFERS, and never judged.

  Exits non-zero unless OK. `revocation.Resolver.ProvenHeights` is now
  exported for this.
- **Tests:** a unit test for each rule, and mutation-checked (breaking
  the ordering, the conflict, the unlisted-file and the
  unrelated-rebuild rules each fails a test).
- **Live check on nos.lol** with throwaway keys (app
  `persona-selftest`): a release claim over the real v0.1.2 archives
  and a rebuild attestation were published.
  - the full folder and a single archive verify OK (exit 0);
  - a tampered archive gives NOT OK, "these files aren't what the
    creator signed", with the rebuild shown as DIFFERS (exit 1).

2026-12-02 — **"Verify a download" panel in the app** (`internal/webui/verify.go`,
`POST /api/verify-release`).
- The page hashes the files with `crypto.subtle` and sends only names
  and hashes. The server runs the same `release.Verify` as the CLI.
- It sits behind the same gate as the rest (session cookie, Origin,
  `X-Persona`) and needs no key.
- The honest-limit lines are shown with every result.
- **Tests:** gate, input checks, npub conversion.
- **Real Chromium** (Playwright, headless) against nos.lol and the
  `persona-selftest` claims:
  - two real v0.1.2 archives → OK, one agreeing rebuild;
  - the tampered archive → NOT OK, rebuild DIFFERS;
  - no page errors.

2026-12-02 — **Shipped in v0.1.3** (tag on commit `26042df`), published
by the user through hearth. All 9 archives in hearth's live catalog
match the local build. solemn.network got a "Verified downloads"
section with the honest limit in a callout, and the status row now
says "in the app since v0.1.3" (deployed). The README describes the
commands and the limit too. Left: signing persona's own releases with
the user's key, and hearth's install-time display (its D006 §5).
