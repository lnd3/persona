---
id: A017
title: Identity key revocation (stolen-key gap)
status: IN_PROGRESS
design: D002
project: P001
created: 2026-10-23
updated: 2026-12-23
---

## Context

Surfaced while explaining `internal/recovery` to the operator
(2026-10-23): checked the actual code and `D001` directly, and found
there is **no revocation mechanism anywhere in this project** —
neither in `internal/recovery`, `internal/attestation`, nor named as
an open question in `D001`. Guardian-based recovery (`A003`)
re-establishes trust in a key after loss, but nothing ever
invalidates the *old* one. If a key was stolen rather than purely
lost (a real, different threat than the one `A003` was scoped for —
see its own Decisions, which only ever says "lost or stolen" in
passing, never designs for the "stolen" half specifically), an
attacker holding a copy can keep acting under that identity in
parallel, indefinitely, with nothing in this protocol ever flagging
it.

This is a real gap, not a hypothetical one — CLAUDE.md's own core
discipline already states "never claim the recovery mechanism
eliminates key-loss risk, it mitigates it," which is honest about the
guardian-collusion risk but doesn't cover this different gap: even a
perfectly-run recovery today does nothing about a thief's copy of the
old key still working.

## Decisions made here

- **The real fork this action has to resolve first, not a detail**:
  does "recovery" mean reconstructing the *exact same* private key
  (what `Combine` does today), or establishing a *new* key as the
  continuation of identity, with the old one marked revoked?
  These have genuinely different security properties against
  *theft* specifically:
  - Reconstructing the same key via `Combine` does nothing against
    theft — a thief's copy and the "recovered" key are
    cryptographically identical; there's no way to tell them apart,
    and no way to stop the thief from also reconstructing it via
    their own copy if they somehow also compromised enough guardian
    shares.
  - Migrating to a *new* key, with the old one explicitly revoked by
    the same guardian-threshold quorum `A003` already built, is the
    only one of the two that actually addresses theft — the thief's
    copy of the old key still cryptographically works, but every
    other persona-aware verifier would see it as revoked and stop
    trusting it.
  - **Not resolved here, named as the real first design question**:
    whether `A003`'s existing `Combine`-based recovery stays as one
    *mode* (for pure loss, no reason to suspect theft) alongside a
    new revoke-and-migrate mode (for suspected theft), or whether
    migration should just become the only path. Both are real,
    defensible designs; picking one needs more thought than this
    scoping pass, not a reflexive "just add both."
- **Revocation should reuse `A003`'s existing guardian-quorum
  machinery, not invent a second one** — same pattern this project
  already follows (recovery itself reuses the attestation primitive
  rather than being a separate system; CLAUDE.md's own stated rule).
  A new claim type (name TBD — candidates: `network.solemn.core.
  key_revoked`, `network.solemn.core.identity_migrated`) would carry the
  old pubkey and, for the migration mode, the new one — authorized by
  the same threshold of `recovery_guardian`-designated guardians
  `ThresholdMet` already checks for recovery_confirm.
- **A real, necessary consequence this action must also cover, not
  just the claim type itself**: `A002`'s own relative-trust
  computation has no concept of a revoked identity today — it would
  keep weighting claims from a revoked pubkey normally. Closing this
  gap half-way (adding a revocation claim nobody's trust computation
  ever checks) wouldn't actually protect anyone. `internal/trust`
  needs to treat a revoked attester's claims as untrusted (exact
  weighting — zero, or decayed from the revocation timestamp forward
  only — not decided here).
- **Self-revocation (the owner still holds the old key and chooses to
  retire it) is a different, much simpler case worth naming
  separately** — doesn't need guardian quorum at all, since the owner
  can just sign the revocation themselves. The guardian-quorum path is
  specifically for when the owner *can't* sign with the old key
  anymore (lost) but still needs to invalidate it (suspected theft) —
  the harder, actually-new case this action exists for.

## Tasks

### Scoping (this pass)
- [x] Confirm the gap is real — checked `internal/recovery`,
      `internal/attestation`, and `D001` directly, found nothing
- [x] Name the real design fork (reconstruct-same-key vs.
      revoke-and-migrate-to-new-key) rather than assuming one
- [x] Name the real, easy-to-miss consequence: `A002`'s trust
      computation must also change, not just adding a claim type

### Design (unblocked 2026-12-01 — operator decided the fork, see I003)
- [x] Resolve the reconstruct-vs-migrate fork — **operator: both
      modes**, plus self-revocation (see Log 2026-12-01)
- [x] Discoverability from the old npub alone — every claim has the
      old key as subject (D002)
- [x] Claim types and `claim_value` shapes — `key_revoke`,
      `key_successor` (D002)
- [x] Self-revocation alongside the guardian quorum — one claim type,
      distinguished by author (D002)
- [x] Ordering and conflicts — NIP-03 OTS block heights, 2016-block
      challenge window, conflicts fail closed (D002)
- [x] `internal/trust` changes — revoked attester's claims dropped
      entirely unless OTS-proven earlier; incoming weight transfers to
      a final successor (D002)
- [x] Operator review of D002 — approved 2026-12-01 (2 weeks fine)

### Build (after D002 review)
- [x] Pick and vet an OTS library — nbd-wtf/opentimestamps v0.4.0,
      guarded (`internal/ots`); verified against real NIP-03 proofs
      from nos.lol and live mainnet headers
- [x] `internal/revocation`: claims + reader procedure; 18 tests
      incl. thief/rival/late-rival/foreign-designation/cycle/tamper;
      two security rules mutation-checked
- [x] App commands: `migrate`, `revoke`, `successor accept`,
      `guardian revoke`, `resolve`, `watch`, `ots stamp|upgrade`
- [x] `watch` alerts on claims you didn't make, across archived keys
- [x] Finish the real OTS loop: `ots upgrade` the test migration's
      stamps once confirmed (hours), confirm the published NIP-03
      proof verifies and `resolve` shows a proven height (block 978339)
- [x] Persistent alerting (tray/notifications) — built with A019
      stage 3: the running app checks hourly (`internal/watch`) and
      notifies once per new set of claims
- [x] Update `internal/trust` to honor revocation (`internal/trust/revoked.go`; since D004 also a compromised-since block)
- [ ] Real interop test, same discipline as every other claim type:
      publish a real revocation to a real relay, confirm a fresh
      trust computation actually stops weighting the revoked identity

## Log

2026-10-23 — Filed and scoped in the same pass. Found while explaining
`internal/recovery` to the operator, not from a reviewer or a plan
re-read — checked the actual code and `D001` directly rather than
assuming a gap this size would already be covered. Named the real
design fork (reconstruct vs. revoke-and-migrate) as the thing that
actually needs resolving first, and the easy-to-miss consequence that
`A002`'s trust computation has to change too, or a revocation claim
would exist without ever actually being honored by anything. Nothing
implemented yet — this is scoping only.

2026-12-01 — **Operator decided the fork** (via superplan, [[I003]]):
**both modes.** `Combine` rebuild stays for plain loss; revoke-and-
migrate is added for suspected theft, signed by the same
`recovery_guardian` quorum `ThresholdMet` checks; self-revocation (no
quorum) is added. `internal/trust` must honour revocation; the
weighting choice is ours. New external requirement from hearth D006:
cinderapps' persona key will sign hearth's trust anchors, and hearth
won't publish them until this design exists, so a reader with only the
old npub must be able to follow the chain to the current key.

Leading direction to check in the design pass, not yet decided: make
every revocation/migration claim's subject (`p` tag) the **old** key.
Self-revocation is then authored by the old key (`authors: old`), and
quorum migration is N guardian claims tagged `#p: old` naming the new
key in `claim_value`. A reader with only the old npub queries both
filters, checks the quorum against the old key's own
`recovery_guardian` designations (authored by the old key, so not
forgeable after theft *unless* the thief re-designates guardians —
which is exactly the attack surface to work through, and must be
stated honestly per CLAUDE.md, not designed around in prose). Status
stays PLANNING until the design is written; implementation will land
in the installed app ([[A019]]) and `internal/trust`.

2026-12-01 (later) — **Design written as [[D002]].** Main finding:
`created_at` is signer-chosen, so a thief holding the old key can
backdate. That breaks both "first successor wins" and "drop claims
from the revocation onward". Ordering therefore uses NIP-03
OpenTimestamps block heights, with a 2016-block challenge window.
Revocation is immediate and permanent. Rival successors fail closed:
nobody inherits. A thief re-designating guardians gains nothing the
stolen key didn't already give. Residual risk, stated in D002: an
owner who doesn't notice within the window loses the identity to the
thief. Waiting on operator review.

2026-12-01 (later still) — **Built and verified** (see [[D002]]'s Log
for the library and design findings). Real run with throwaway keys on
`nos.lol`: `persona migrate` stored the new key as generation 2,
archived the old one, published accept + revoke and stamped both at
the calendars; `persona resolve` from outside showed `pending`. A
"thief" holding a copy of the old key then named a rival successor:
`resolve` turned to `contested` (nobody inherits) and the owner's
`watch` flagged exactly the thief's two claims, not its own. Fixed
along the way: flags after positional arguments (`resolve NPUB
--relay …`) were silently treated as arguments — Go's flag package
stops at the first positional; `watch` originally only watched the
current key and gave the wrong contest instructions. Left: the OTS
upgrade → NIP-03 publish → verified-height loop needs real Bitcoin
confirmation (hours).

2026-12-01 (later) — Persistent alerting built with [[A019]] stage 3.
`watch`'s logic moved to `internal/watch`, shared by the CLI and the
app's timer. The timer needs only public keys: the keystore's
directory now holds `watch.json` (current key + every archived
generation), refreshed on every unlock. A stale list errs toward
alerting. Checked live against the real thief scenario on nos.lol.

2026-12-01 (evening) — **The real OTS loop works end to end.** About
an hour after stamping, `persona ots upgrade` found both of the test
migration's stamps complete. It published them as NIP-03 proofs to
nos.lol (primal timed out again). A fresh `persona resolve` of the old
npub then verified the proofs against mempool.space's mainnet headers:
the owner's successor is proven at block 978339, with 2010 blocks of
window left at tip 978345. The thief's rival has no proof and is inside
the open window, so the result is **contested**. That's D002's
fail-closed rule, on real data.
