---
id: D005
title: Several relays - publish to and read from more than one relay, so one relay going away can't stop persona
status: DONE
project: P001
created: 2026-12-22
updated: 2026-12-22
description: "persona publishes to and reads from wss://nos.lol only. On 2026-12-22 nos.lol blocked this machine's IP (likely after hearth-cinderapps' finish loop polled it for days; superplan I053), and persona v0.1.11 couldn't finish its release: every claim, grant and proof persona ever published is on that one relay. Use several relays by default, make reads fail loudly when none answer, and copy existing events across."
---

## Problem

- **One relay is a single point of failure.** `relays.Default` is
  `["wss://nos.lol"]`. Everything persona published (release claims,
  grants and acceptances, revocations, OTS proofs) is there and nowhere
  else.
- **2026-12-22:** nos.lol is up for everyone else (check-host.net from
  three countries) but drops this machine's TCP connections; nostr.mom
  (same IP) too. Probably a block after `release.sh finish` retried 31
  unverified releases every 20 minutes for days (superplan inbox I053).
  persona v0.1.11 is published but can't verify.
- **A down relay reads as "nothing there".** `relays.Fetch` returns no
  error when every relay failed, so a check says "not found" instead of
  "couldn't ask".
- **A blackholed relay eats the whole timeout.** Fetch and Publish wait
  for every relay; a relay that never answers TCP holds a command until
  its overall deadline.

What already works: `Fetch` queries every URL in parallel and merges
by event id; `Publish` sends to every URL in parallel and reports each;
`--relay` is repeatable; the app takes `Config.Relays`; the site pages
already use two relays each.

## Proposal

### 1. Defaults and choosing relays

- `relays.Default` becomes three relays. Candidates that worked from
  here on 2026-12-22: `wss://nos.lol` (keep: our history is there),
  `wss://relay.nostr.net` (returned kind 3300 events), `wss://offchain.pub`.
  Also answered: relay.primal.net (removed 2026-12-01 for timeouts),
  relay.snort.social, nostr.wine (paid for writes?), purplepag.es
  (profiles only). relay.damus.io stays out (A018; answered 503).
  **Before choosing, test each:** publish a kind 3300 and a kind 1040,
  read them back by id and by `#p`/`#e` tag, `limit` honoured.
- **`PERSONA_RELAYS`** (comma or space separated) overrides the
  defaults for every command and the app; `--relay` still overrides
  both. hearth-cinderapps can then set it once.
- `persona relays` prints the list in use and checks each (connect,
  read one event) — the quick answer to "is it the relay or me?".

### 2. Reads: merge, and say when nobody answered

- `Fetch` keeps merging by id across relays.
- **When every relay failed, return an error** (`relays: no relay
  answered: ...`), so callers report "couldn't reach the relays", not
  "not found". When some failed, results stand; the failures stay in
  `Fetched.Results` for callers that want to warn.
- **Fail closed where it matters.** Revocation and grant checks already
  treat a source error as an error; with the change above a total
  outage becomes an error instead of an empty (clean-looking) history.
  Release verify then says it couldn't check, never "valid".

### 3. Writes: enough relays, not all

- `Publish` sends to every relay in parallel, as now, but reuses the
  shared connection (`conn()`, like reads) instead of a new socket per
  publish.
- **Success = at least one relay accepted;** print which failed.
  Commands that publish something others must find (release sign,
  grant, revoke, ots upgrade) warn when fewer than two accepted.
- `persona publish` and the app show per-relay results, as now.

### 4. Timeouts per relay

- Each relay gets its own connect deadline (8 s) inside the command's
  overall one, so a blackholed relay costs 8 s once per command, not
  the whole budget.
- A relay that failed to connect is skipped for the rest of that
  command (remember the failure in the `conns` map), so a dozen queries
  don't each wait 8 s.

### 5. Copy existing events: `persona relays sync`

- `persona relays sync [--as LABEL ...] [--all-keys]` fetches every
  kind 3300 event authored by or about your keys (`#p`), and the kind
  1040 proofs for them (`#e`), from every configured relay, then
  publishes each to the relays that lack it. It only copies signed
  events as they are (nothing is re-signed), so it's safe to run
  anytime and to repeat.
- Run once nos.lol lets this machine back in (or through a proxy), so
  the history reaches the new relays. Also covers grants signed on
  another computer: once on any relay, sync spreads them.
- Rate: one connection per relay, events published one at a time,
  sequentially.

### 6. The app

- The app uses `PERSONA_RELAYS`/defaults; its "Relays" line already
  lists them. Per-relay results already show after a publish.
- NIP-46 connections keep the relays they were made with (they're in
  the bunker URL the site holds); new connections use the new list.
- The revocation watch reads all relays; "Watch: the last check failed"
  appears only when none answered.

### 7. The site and hearth

- site/signer.js, attest.html, recovery.html: use the same default list
  (one constant in signer.js, the other pages import it).
- **hearth** reads persona's claims (release claims, rebuilds) from its
  own relay list: tell hearth (inbox note) the new defaults and that
  persona's history will be on all three.

## What doesn't change

- Event formats, claim types, verification rules. Relays only carry
  signed events; any relay's copy verifies the same.
- Trust stays relative to the viewer; relays are transport, not
  authority. A relay can withhold an event but can't forge one; reading
  several relays makes withholding harder.

## Open

- ~~Which three exactly~~: decided by the 2026-12-22 test (see Log).
- **NIP-65 relay lists** (the proper Nostr answer, the user asked why
  we depend on one host at all): each key publishes its own relay list
  (kind 10002) and readers fetch a key's events from that key's relays,
  so nothing depends on a shared default list. Next step after this.
- Whether `ots upgrade` should publish upgraded proofs to every relay
  or only where the original claim is. (Every relay: simplest.)
- Whether the app gets a relay editor (not now: `PERSONA_RELAYS` and
  `--relay` are enough).

## Tasks

- [x] Test candidate relays: publish/read kind 3300 and 1040 by id and
      tag; pick three; record the result in the log
- [x] `relays.Default` (nos.lol plus three), `PERSONA_RELAYS`, help text
- [x] `Fetch`: error when no relay answered; per-relay connect deadline
      (8 s); a relay that failed is skipped for 5 minutes
- [x] `Publish`: reuse connections; error only when no relay took it;
      a warning when one relay took a claim or proof
- [x] `persona relays` (list and check) and `persona relays sync`
      (`--key LABEL|NPUB`, `--dry-run`)
- [x] Tests: an in-memory relay (`internal/relays/relaytest`) that can
      refuse writes, and one that blackholes; merge, all down, skip,
      publish, sync copies only what's missing and nothing unrelated
- [x] App: relays from the env through the CLI; per-relay results kept
- [x] Site pages: one shared relay list (signer.js)
- [x] Note to superplan and hearth (superplan inbox I058)
- [x] Run `persona relays sync --key CREATOR_NPUB` once from a place
      that reaches nos.lol (through bh2), so the history reaches the
      others
- [x] RELEASES.md section; release (v0.1.12)

## Log

2026-12-22 — Drafted after nos.lol blocked this machine and persona
v0.1.11 couldn't verify (superplan inbox I053). The user asked for the
plan before a WSL restart.

2026-12-22 — Relay test from this machine (a throwaway key published a
kind 3300 claim and a kind 1040 proof, then read them back by id, #p
and #e): full pass on relay.primal.net, offchain.pub, relay.snort.social,
nostr.bitcoiner.social and relay.mostr.pub (a fediverse bridge, so not
chosen). nostr.wine wants an account to write; nostr.oxtr.dev blocked
the events; relay.damus.io answered 503 on some connections;
relay.nostr.net, fine in the morning, timed out by afternoon. Defaults:
nos.lol (the history), relay.primal.net, offchain.pub, relay.snort.social.

2026-12-22 — Built (the user: "build D005"). A dry-run sync showed the
other relays hold nothing of ours yet: the copy needs one run where
nos.lol answers.

2026-12-23 — History copied through a bh2 tunnel: 140 events by or
about cinderapps and the seven build keys. The copy showed which relays
can hold history: offchain.pub and nostr.bitcoiner.social refuse old
events, relay.snort.social acknowledges but doesn't serve them,
relay.damus.io answered 503. Defaults changed to nos.lol,
relay.primal.net, nostr.data.haus, relay.nostr.wirednet.jp; all three
new ones hold the full 140, confirmed by a second read. Released in
v0.1.12 (the user needed it for a tradeflow build key's grant).
