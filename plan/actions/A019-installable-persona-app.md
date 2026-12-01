---
id: A019
title: Installable persona app (CLI + local UI) distributed through hearth
status: IN_PROGRESS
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
with a persona key, so hearth, notevault and cindertunnel have no way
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
  it serves itself, following notevault and cindertunnel.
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

- **The key lives in several stores at once, on purpose** (the user,
  2026-12-01: "the key could live in both as long as it is encrypted
  and sign with some kind of version counter or date so we can discard
  older keys" and "it's actually good to store in multiple storages,
  because it can be restored much easier. Especially if we use
  cindertunnel with friend backup"). The app's age keystore, a field in
  notevault's vault (T019) and a cindertunnel friend backup each hold
  the same encrypted **record**: key + `Generation` counter + `Created`
  date. On restore, the newest record wins (`keystore.Newest`; higher
  generation beats a later date) and older copies are discarded;
  `Replace` refuses a downgrade. The generation only changes when the
  key changes (A017 migration). It's a local hint among the owner's own
  copies — after theft the authority on which key is current is A017's
  public chain, not this counter.

## Open questions

- Exporting/importing the encrypted record to notevault and
  cindertunnel friend backup — needs those apps' sides; not stage 1.
- Default relay set for publish/verify (A018's page already moved off
  `relay.damus.io` after repeated friction).

## Tasks

### Stage 1: skeleton — what hearth D006 needs first
- [x] `cmd/persona` with `init` (generate or `--import` nsec/hex, set
      passphrase), `whoami` (npub)
- [x] Encrypted keystore (`internal/keystore`, age scrypt) behind a
      `Store` interface, with generation/date records, `Newest`, and
      downgrade-refusing `Replace`
- [x] `sign` — sign an event given as JSON, print the signed event
- [x] `publish` — signs if unsigned (an already-signed event needs no
      key), publishes concurrently, reports per-relay ok/fail
      (`internal/relays`)
- [x] `verify` — a local event, or fetch by npub + kind + tag filter;
      only events that verify *and* match the filter are printed (a
      relay isn't trusted to filter honestly)
- [x] `attest build` (`internal/buildattest`)
- [x] Real interop test against real relays (`TestRelayRoundTrip`)

### Stage 2: hearth distribution
- [x] Cross-builds: `build/build.sh`, hearth's nine platforms
      (linux amd64/arm64/arm/386, darwin amd64/arm64, windows
      amd64/arm64/386), CGO off, reproducible
- [x] `release.json` (product, version, commit, bin, files, summary).
      **No `desktop` block yet** — added with stage 3's UI; a
      shortcut to a CLI would open nothing. Icon likewise.
- [ ] Tag `v0.1.0` and hand `out/persona-v0.1.0` to the user for
      `hearth catalog publish` (the user tags and signs)

### Stage 3: local UI
- [ ] Loopback-only web UI: identity, recent signed events, publish
- [ ] Tray icon / shortcut launch, as the hearth apps do

## Log

2026-12-01 — Filed from superplan's steering ([[I002]], [[I003]]).
Checked the real attestation code (`internal/attestation`, kind 3300,
`p`/`claim_type`/`claim_value` tags) before answering hearth's
question 3: the reproduced-build claim fits the existing format
without a new kind. Nothing built yet.

2026-12-01 (later) — **Stage 1 built and verified.** New packages
`internal/keystore`, `internal/relays`, `internal/buildattest` and
`cmd/persona`, reusing `identity`/`attestation`. Added the user's
multi-store direction (see Decisions) to the keystore while building:
each stored copy carries a generation counter and date so the newest
wins on restore. Verified for real, not just unit tests: the built
binary created a keystore (age file, mode 0600, no nsec on disk),
signed and published a kind 3300 reproduced-build claim to `nos.lol`,
and fetched it back verified over a fresh connection;
`TestRelayRoundTrip` does the same through the CLI. Finding:
`relay.primal.net` answered queries but timed out on publish (once,
in TestRelayRoundTrip) — kept in the defaults since one ok relay is enough, but
worth watching. Passphrase input: terminal without echo,
`--passphrase-file`, or a stdin line; refused clearly when the event
itself is on stdin. All seven hearth targets compile.

2026-12-01 (later still) — **Stage 2 built.** `build/build.sh`,
modelled on notevault's but without its zig/cgo machinery (persona has
no cgo). Same discipline: refuses a dirty tree or a non-vX.Y.Z tag
unless `--snapshot`, never deletes in OUT, `-trimpath -buildid=`,
SOURCE_DATE_EPOCH, fixed tar/gzip. Added `persona version` (set by
`-X main.version`). Verified for real: two snapshot builds were
byte-identical across all nine archives and release.json; and
hearth's own `catalog.AddRelease` (run from a throwaway copy of
hearth's HEAD in the scratchpad, against a throwaway `catalog.Init`
catalog — the hearth repo itself untouched) accepted and signed a
copy relabelled v0.1-style, with no platforms missing. Not yet done:
an install through a real hearth client, and the real tag + publish,
which are the user's.
