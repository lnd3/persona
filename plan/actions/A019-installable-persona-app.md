---
id: A019
title: Installable persona app (CLI + local UI) distributed through hearth
status: PLANNING
design: D001
project: P001
created: 2026-12-01
updated: 2026-12-01
---

## Context

From [[I002]]/[[I003]] (superplan steering, 2026-12-01). The user:
"persona needs to build a full command line tool + ui, similar to the
hearth apps". Today the only signer is the NIP-07 extension (A012),
which serves websites; nothing on the command line or desktop can sign
with a persona key, so hearth, Notenigma and cindertunnel have no way
in. hearth D006 is the first real consumer: cinderapps' persona key
publishes hearth's trust anchors.

The operator also decided (I003) that this app — not the extension —
holds the raw key and does all relay publishing, which is what closes
A018's old Option A/B fork.

## Decisions made here

- **One Go binary, `persona`**, new `cmd/persona/`, reusing the
  existing `internal/identity`, `internal/attestation`,
  `internal/recovery`, `internal/trust` packages — no second
  implementation of anything. Subcommands plus a loopback-only web UI
  it serves itself, following notevault (Notenigma) and cindertunnel.
- **Keys at rest:** encrypted under a passphrase with age's scrypt
  recipient, same as notevault's keystore. Never a plain file; the
  decrypted key lives only in the running process.
- **The reproduced-build attestation needs no new format.** It fits
  the existing kind 3300 attestation: attester = the rebuilder,
  subject (`p`) = the publisher key whose catalog was reproduced
  (cinderapps'), `claim_type` in hearth's own namespace (proposed
  `org.cinderapps.hearth.build_reproduced`; hearth owns that name, per
  D001's permission-free reverse-domain governance), `claim_value` =
  canonical JSON `{app, tag, catalog_sha256, artifacts:{name:sha256}}`.
  It is therefore weighted by the same viewer-relative trust walk as
  any other claim — no global "reproduced" flag.
- **The anchor event itself is hearth's to shape;** the app just has to
  sign and publish an arbitrary event kind with given tags/content,
  plus verify it. `publish` takes the event as JSON, not a hearth-
  specific schema.
- **Out of scope here:** revocation (A017), extension bridge (A020),
  guardian share flows (A018), L402 paid channels (Lightning paused by
  the user 2026-12-01).

## Open questions (not blocking the skeleton)

- **Where the key lives long-term:** the app's own age-encrypted
  keystore (default, built here) vs. a write-once field in Notenigma's
  vault covered by its SSKR and friend backups (superplan T019). That's
  the user's and Notenigma's call; the keystore is built behind a small
  interface so a Notenigma-backed store can drop in later.
- Default relay set for publish/verify (A018's page already moved off
  `relay.damus.io` after repeated friction).

## Tasks

### Stage 1: skeleton — what hearth D006 needs first
- [ ] `cmd/persona` with `init` (generate or import nsec, set
      passphrase), `whoami` (npub)
- [ ] Encrypted keystore (age scrypt), behind a `KeyStore` interface
- [ ] `sign` — sign an event given as JSON, print the signed event
- [ ] `publish` — sign and publish to a relay set, report per-relay
      OK/fail
- [ ] `verify` — fetch events by npub + kind (+ optional tag filter),
      check signatures, print what verified
- [ ] `attest build` — the reproduced-build claim above, built on
      `attestation.New`
- [ ] Real interop test against real relays, same discipline as every
      other claim type: publish, fetch back from a fresh connection,
      verify

### Stage 2: hearth distribution
- [ ] Cross-builds: linux/darwin/windows, amd64 + arm64, linux/arm
- [ ] `release.json` with a `desktop` block (shortcut, optional start
      at login, `icon` PNG for Linux/macOS — hearth ≥ v0.1.14); check
      hearth's README "Publishing" and notevault's own release.json
      rather than guessing the shape
- [ ] Hand to the user for `hearth catalog publish` (the user signs)

### Stage 3: local UI
- [ ] Loopback-only web UI: identity, recent signed events, publish
- [ ] Tray icon / shortcut launch, as the hearth apps do

## Log

2026-12-01 — Filed from superplan's steering ([[I002]], [[I003]]).
Checked the real attestation code (`internal/attestation`, kind 3300,
`p`/`claim_type`/`claim_value` tags) before answering hearth's
question 3: the reproduced-build claim fits the existing format
without a new kind. Nothing built yet.
