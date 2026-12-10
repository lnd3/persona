---
id: D004
title: Compromised since a block - a revocation or grant withdrawal that voids a thief's timely claims
status: DONE
project: P001
created: 2026-12-10
updated: 2026-12-10
description: "A key revocation (D002) or grant withdrawal (D003) can name the Bitcoin block from which the key is considered compromised; claims by that key timestamped at or after it stop counting, not only those after the revocation. Asked by superplan (persona-todo-20261210T120000Z) after the user asked what stops a key holder from backdating."
---

## Problem

Today a claim by a revoked key counts if its OpenTimestamps proof is in
an earlier block than the revocation's ([[A021]], `release.valid`), and
an act under a grant counts if it's proven before the withdrawal
([[D003]], `grant.Check`). That stops backdating, but it rewards a fast
thief: whatever they sign and timestamp between stealing a key and the
owner noticing stays valid for good. `--reason compromised` changes
nothing; it's informational.

The likeliest case is a stolen build key: cinderapps' builders sign
releases under 90-day grants. A catalog entry also needs hearth's
targets key, so a stolen builder alone doesn't reach installers through
the catalog, but other verifiers (`persona release verify`, anyone
reading the claims) would accept its releases.

## Proposal

1. **A revocation can say "compromised since block N".**
   `persona revoke --reason compromised --since-block N` (also
   `migrate` and `guardian revoke`). A claim by that key counts only if
   it's proven at a block **below N** (and below the revocation, as
   today). Without the option, today's rule stays.
2. **A grant withdrawal can say the same.**
   `persona grant withdraw --id G --since-block N`: acts under that
   grant (and grants below it) proven at block N or later stop
   counting. Without it, today's rule stays.
3. **Where it goes:** a separate tag, `["since_block", "N"]`, on the
   existing kind 3300 claim, not in `claim_value`. v0.1.8 and earlier
   reject a `key_revoke` whose value has unknown fields, and would then
   treat the key as **not revoked**. With a tag they still see the
   revocation and apply today's rule. Older readers are less strict,
   never wrong in the dangerous direction.
4. **The cutoff** is the lowest `since_block` among the valid
   revocations (or counting withdrawals) of that key or grant, capped
   at the revocation's own proven height. A `since_block` above it
   changes nothing. One honest revocation is enough to void a thief's
   claims, whatever else is published.
5. **Verify explains it:** "timestamped at block 871204, after the key
   was marked compromised from block 871100 (revocation abc…)". The
   app's "Verify a download" and `grant check` say the same.
6. **Choosing N:** the app and `persona watch` already list claims
   about your keys that this computer didn't make. They'll also list
   claims **made by** your keys that this computer didn't sign, with
   their blocks, and suggest N as the earliest such block. Without a
   foreign claim, the suggestion is the block after the last claim you
   recognise.

## The cost, and the misuse

- **The owner's own claims from N on are voided too.** They re-sign
  them with the successor key (or a new builder under a new grant).
  That's the intended price of choosing N; `release sign` will take a
  list of tags to re-sign in one go.
- **A thief holding the key can publish "compromised since block 0"**
  and void everything the key ever signed. That forges nothing (no
  claim becomes valid that wasn't), so it's a denial of service. It's
  the same power a thief already has over the key's future (revoking
  it, contesting the succession); this extends it to the key's past.
  Limits on it:
  - **Grants:** only a grantor at or above the grant can withdraw it
    "since a block". The grantee (the key a thief is likeliest to
    hold, a build machine's) can still give a grant up, but its
    `since_block` is ignored. So a stolen builder can't void past
    releases; only cinderapps can.
  - **Identity keys:** anyone holding the key can do it, owner or
    thief; nobody can tell them apart (D002). `persona watch` already
    alerts within the hour on any revocation you didn't make; the
    owner then contests as today, and re-signs what they want kept
    with the successor.
  - **Not done: a lookback limit** (e.g. N at most 4 weeks before the
    revocation). It would cap the damage of a "since block 0", but
    leave a thief who stole the key long ago with valid claims, which
    is the worse failure: a forgery can't be undone, a voided release
    can be re-signed.

  Wherever this is described, state it plainly: marking a key
  compromised since a block voids everything it signed from then, the
  owner's claims included, and someone holding the key can do this
  too.

## What doesn't change

- Unproven claims by a revoked key don't count (fail closed), as today.
- Succession, the challenge window and contests (D002) are untouched:
  `since_block` only decides which of the old key's claims count.
- Grants' own windows (`not_before`/`not_after`) still apply.

## Open

- **Old readers:** v0.1.8 and earlier, and anything else reading these
  claims (hearth's own checks), keep today's rule until updated. hearth
  is told the tag's format when this ships.

## Tasks

- [x] `since_block` tag on `key_revoke` (self and guardian) and
      `grant_withdraw`; CLI flags; app: "Withdraw since a block…" on
      grants you gave, with the suggested block (the app has no revoke
      yet: revoking stays on the command line)
- [x] Readers: `release.Verify`, `grant.Check`, `revocation.Resolve`
      (the cutoff per key), grantee's `since_block` ignored
- [x] Watch: claims made by your keys that this computer didn't sign,
      with blocks; suggested N
- [x] `persona release resign` re-signs several tags with a new key
- [x] Tests, including an old-format reader seeing the revocation;
      docs/how-to.md: "A key was stolen"
- [x] Tell hearth the tag's format (superplan inbox I017)

## Log

2026-12-10 — Proposed from superplan's todo. The tag (not the value)
was chosen after finding that `ParseRevoke` rejects unknown fields.

2026-12-10 — Built as designed, with these details settled in code:
the tag's value is a decimal block height of at least 1 (a malformed
one reads as absent, so the older rule applies; "since block 1" voids
everything). A guardian quorum's cutoff is the threshold-th lowest
block its guardians name, so one guardian alone can't void the past.
A partial grant withdrawal's `since_block` narrows that grant only; a
whole one voids every act below it from the block on. `release
resign` copies only claims this computer signed, never one the old
key made elsewhere.
