---
id: D002
title: Key revocation and migration — self-revocation, guardian-quorum migration, a chain any reader can follow from the old npub
status: IN_PROGRESS
project: P001
created: 2026-12-01
updated: 2026-12-01
description: How a persona key is revoked and continued by a new key, how conflicts resolve, and how trust follows the chain
---

## Summary

[[D001]] can recover a lost key ([[A003]], `Combine`) but nothing can
ever invalidate a stolen one ([[A017]]). The operator decided
(2026-12-01, [[I003]]) on **both modes**: `Combine` rebuild stays for
plain loss; **self-revocation** and **guardian-quorum revoke-and-
migrate** are added; `internal/trust` must honour revocation. hearth
D006 adds a hard external requirement: cinderapps' persona key will
sign hearth's trust anchors, and **a reader holding only the old npub
must be able to find and check the chain to the current key from
public events alone**.

The design: two new attestation claim types (kind 3300, no new event
kind), all tagged with the **old key as subject**, so one relay query
on `#p: old` finds everything. Revocation takes effect at once and is
never undone. Succession (which new key continues the identity) only
becomes **final** after a challenge window measured in Bitcoin blocks
via NIP-03 OpenTimestamps proofs — not `created_at`, which the signer
chooses and a thief can backdate. Conflicting successors **fail
closed**: the old key is revoked and nobody inherits.

## Threat model — what this does and does not stop

Stated plainly, per CLAUDE.md ("never claim the recovery mechanism
eliminates the key-loss risk"):

- **Someone holding the old key (owner or thief) can always revoke
  it.** That's the point of revocation and can't be otherwise.
- **A thief holding the old key can name a successor, and so can the
  owner.** Neither can out-sign the other: both hold the same key.
  The only things that separate them are *time* (who acts first,
  provably) and *the owner noticing*. So:
  - if the owner contests within the challenge window, **nobody
    inherits** — the thief is denied the identity, and so is the
    owner, who rebuilds from direct re-attestation (trust edges are
    viewer-relative; contacts re-vouch for the new key);
  - if the owner never notices within the window, **the thief's
    succession becomes final**. This is the residual risk. The
    persona app must watch for claims about its own key and alert
    (task in [[A017]]); the window is how long the owner has.
- **Guardian set manipulation by a thief adds nothing.** A thief with
  the old key can publish new `recovery_guardian` designations naming
  their own sybils — but that gives them no power the stolen key
  didn't already give (they could self-migrate directly). Any quorum
  of any group the old key designated counts exactly like the old key
  itself, and the conflict rules below treat both the same.
- **A colluding or coerced guardian threshold can revoke the key and
  contest succession** even against an owner who still holds it —
  denial of identity, never hijack (the owner contests; fail closed).
  This is D001's already-stated residual guardian-collusion risk, now
  bounded: guardians can kill an identity, not take it.
- **Old revoked keys don't stay weapons forever.** Once a succession
  is final, a later-stolen copy of the old key can't reopen it: any
  new conflicting claim is provably later (OTS) than the window.

## Claim types

Both are ordinary [[D001]] attestations (kind 3300) built on
`attestation.New`. **`p` (subject) is always the old key**, for every
claim below — that single choice is what makes the chain findable
from the old npub alone.

### `network.solemn.core.key_revoke`

`claim_value`: canonical JSON

```json
{"successor": "<hex pubkey or empty>", "reason": "lost|compromised|retired",
 "group": "<guardian group id, guardian-signed only>",
 "nonce": "<hex, guardian-signed only>"}
```

- **Self-revocation**: authored by the old key itself. `group`/`nonce`
  empty. `successor` optional (empty = revoke only, no continuation).
- **Guardian revocation/migration**: authored by a guardian. Counts
  only toward a quorum: threshold-many distinct guardians of one
  `group` the old key designated ([[A003]]'s `GuardianSet`), all
  naming the same `group`, `nonce` and `successor`. `nonce` ties one
  round together, as `recovery_confirm`'s does.
- `reason` is informational only; no rule depends on it (a thief
  would just pick whatever reason suited them).

### `network.solemn.core.key_successor`

Authored by the **new** key, `p` = the old key, `claim_value`
`"accept"`. Required for any succession to count. It proves the new
key is controlled by whoever's migrating, and stops anyone binding an
identity to an unwilling key (e.g. making a victim's key look like the
continuation of a disreputable one).

## Timing: NIP-03 OpenTimestamps, measured in blocks

`created_at` is self-asserted, so every ordering rule uses an
**OpenTimestamps proof** (NIP-03, kind 1040, `e` tag = the claim's
event id) instead. An OTS proof shows an event *existed before*
Bitcoin block N; it can't be backdated. The migrating party publishes
OTS proofs for its `key_revoke` and `key_successor` events (the app
does this; public OTS calendars, no persona infrastructure).

- A claim's **proven height** = the block height its OTS proof
  commits to. A claim with no (verified) proof has no proven height.
- **Challenge window `W` = 2016 blocks** (~2 weeks, one difficulty
  period). Long enough to notice; short enough that a legitimate
  migration settles.
- A succession's proven height = the **later** of its `key_revoke`
  quorum/self claim and its `key_successor` accept (both must exist).

## Reader procedure (from the old npub alone)

Given old key `K`:

1. Query kind 3300 with `#p: [K]` (revocations, successor accepts,
   guardian designations' confirmations) and `authors: [K]` (K's own
   `recovery_guardian` designations); query kind 1040 with `#e` for
   the OTS proofs of what came back. Multiple relays; verify every
   signature; don't trust relay filtering ([[A019]]'s `relays.Fetch`
   already does both).
2. **Revoked?** K is revoked if any valid self-`key_revoke` exists, or
   any guardian quorum is met for any group. Immediate on sight; never
   undone; no OTS needed (revocation only ever *reduces* trust, so
   it's safe to honour early).
3. **Candidates**: every successor `S` named by a self-revocation or a
   met quorum, that also has `S`'s `key_successor` accept.
4. **Final successor**: candidate `S` is final iff
   - its proven height `h` exists and `tip − h ≥ W`, and
   - no *other* candidate has a proven height `< h + W`, and no other
     candidate lacks a proof while `tip − h < W` (an unproven rival
     inside an open window contests; after the window closes an
     unproven rival can't be placed in time, so it doesn't).
   Two or more rivals inside one window → **contested: no successor**.
   One candidate, window still open → **pending**.
5. Recurse on the final successor (depth limit 16; a cycle is treated
   as contested). The end of the chain is the **current key**.

Result for a reader: `active` (not revoked), `revoked` (no
successor), `pending → S`, `contested`, or `final → S … → current`.

**Readers that can't check OTS** (no source of Bitcoin block headers)
treat every candidate as pending: they still honour revocation, they
just never transfer trust. Fail closed. Header source is the reader's
choice (own node, an esplora instance, a header file) — the same
viewer-relative principle as trust itself, no blessed oracle.

## Trust: how `internal/trust` honours this

Operator left "from revocation onward vs. entirely" to us. Since
`created_at` can be backdated by a thief, **"from revocation onward"
by timestamp is unsafe**. So:

- **A revoked key's own claims and outgoing trust edges are dropped
  entirely**, except claims with an OTS proof at a height *below* the
  revocation's earliest proven height (provably made before). As built,
  outgoing **trust edges** get no such exception — stricter and simpler;
  the owner re-issues them from the successor. The
  owner carries over anything else that matters by re-issuing it from
  the successor — cheap, and signed by a key the thief doesn't hold.
- **Incoming trust to a revoked key transfers to its final successor
  at the same weight** (that's what "continues the identity" means),
  and walking continues from the successor. Pending or contested: the
  weight stops at the revoked key and goes nowhere.
- `Compute`'s `EdgeFetcher` gains a resolver step (`K → current key or
  none`) applied to every node before its edges are followed; `Score`
  drops claims whose attester resolves to revoked.

## Relation to the other pieces

- **`Combine` rebuild ([[A003]])** is unchanged and emits no claims:
  same key back, for plain loss with no suspicion of theft.
- **Keystore records ([[A019]])**: a migration makes a new record with
  `Generation + 1`; `keystore.Newest` then prefers it over any stored
  copy of the old key. That's the owner's local view; this design is
  everyone else's.
- **hearth D006**: publish anchors under cinderapps' current key; a
  hearth reader runs the procedure above from the npub it already
  pins. During a pending window it should keep using the last
  final anchors and say so.

## Open questions

- ~~OTS verification library~~ — resolved 2026-12-01: using
  `github.com/nbd-wtf/opentimestamps` v0.4.0 for the proof format and
  calendar protocol only, behind `internal/ots`'s guard (see Log).
- Whether the browser extension / web pages should show revocation
  state; out of scope until [[A020]].
- `W` as a protocol constant vs. a per-reader parameter. Constant for
  now: if readers disagree on `W`, they disagree on who owns an
  identity, which is worse than a slightly wrong window.

## Log

2026-12-01 — Written from [[A017]]'s scoping and the operator's
decision ([[I003]]). Key finding while designing: every
"first-come"/"from-revocation-onward" rule is broken by `created_at`
being signer-chosen, so ordering moved to NIP-03 OTS block heights,
and conflicts fail closed. Not built.

2026-12-01 (later) — **Operator approved the 2016-block window and the
fail-closed rule; built** ([[A017]]): `internal/ots`, `internal/revocation`,
`internal/trust` (`ComputeResolved`/`ScoreResolved`), and the app commands
`migrate`, `revoke`, `successor accept`, `guardian revoke`, `resolve`,
`watch`, `ots stamp|upgrade`. Findings while building:
- the OTS library panics on malformed input (36 of 3,000 mutated real
  proofs, slice out of range) and has an esplora client with no
  timeouts. Hence: a size cap and panic guard on every parse/compute,
  and our own header client with timeouts that checks each header's
  hash and proof of work;
- default header source is mempool.space's esplora API (sees only
  block heights/hashes), overridable per reader (`--esplora`,
  `--no-chain`), as the design requires;
- NIP-03 proofs are published under a throwaway key: a proof verifies
  itself, so its author is irrelevant, and this avoids both a
  passphrase prompt and linking the proof to the user;
- `watch` must cover archived generations too: right after a
  migration the old key is the one at risk.
