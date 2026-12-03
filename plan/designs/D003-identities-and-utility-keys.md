---
id: D003
title: Several identities in one app, and utility keys - purpose-limited, time-limited keys an identity delegates to, forming a tree any reader can check
status: PLANNING
project: P001
created: 2026-12-03
updated: 2026-12-03
description: "The app holds several independent identities (personal, an organisation like cinderapps). Each can delegate to utility keys: keys made for one purpose (signing releases on a build machine, rebuild attestations), limited in time and scope, that can delegate further only within their own limits. A delegation is a published kind 3300 claim, so any reader can walk from a signature back to the identity it speaks for. The user's idea (superplan persona-idea-20261202T010000Z, director need N001): cinderapps' creator identity waits on it."
---

## Why

- **One account isn't realistic** (the user, 2026-12-03). People have a
  personal identity and act for organisations; cinderapps needs its own
  identity, with its own guardians, next to the user's.
- **The identity key shouldn't sit on a build machine.** Signing
  releases (A021) needs the creator's key at release time today. The
  user, 2026-12-02: "utility identities for certain purposes like build
  signing etc, that are created and signed by the creator, but
  disposable or time limited. Could be used on the machine then."
  Losing that machine should cost one disposable key, not the identity.
- **cinderapps' creator identity waits on this** (superplan N001, the
  user 2026-12-03): "Before we can create a cinderapps creator
  identity, I wanted persona to support utility identities, like an
  identity tree for multi-purpose proofs."
- hearth A015 stage 4 counts a release claim signed by a utility key as
  the creator's once persona can say so.

## Terms

- **Identity:** a key that speaks for a person or an organisation. It
  has guardians (D001), can be revoked and succeeded (D002), and
  doesn't expire. Today's single persona key is one.
- **Utility key:** an ordinary Nostr key that an identity (or another
  utility key) **delegates** to, for named purposes, within a time
  window. It has no guardians and isn't succeeded: when it's lost or
  done, it's ended and a new one made.
- **The tree:** identities are roots; delegations are edges. A
  signature by a utility key counts as its root identity's only through
  an unbroken chain of delegations that each cover it.

## 1. Several identities in the app

- **Storage.** One encrypted keystore file per key in
  `<config>/persona/keys/`, each a `keystore.Record` plus a label, its
  role (identity or utility) and, for utility keys, the delegation it
  holds. Today's `keystore.age` is migrated in as the first identity,
  untouched otherwise. One file per key keeps exporting a utility key
  to a build machine a file copy, and limits what one corrupted file
  loses.
- **Passphrases.** One passphrase unlocks every key encrypted under it,
  so a person with three keys types one passphrase. A key can have its
  own (an organisation identity shared with a co-founder; a utility key
  exported to a machine). Unlocking tries the passphrase on each file.
- **The app shows the tree:** each identity, its utility keys under it
  with purpose, scope, window and state (active, expired, ended,
  revoked), and buttons to make, export and end them. Every view and
  action names the identity it acts as; the CLI takes `--as LABEL|NPUB`
  and keeps today's behaviour when there's one key.
- **Revocation watch** (A017) watches every identity, not just one.

## 2. Delegation

**A delegation is an attestation** (CLAUDE.md: reuse the primitive). A
kind 3300 claim, author = the delegating key, `p` = the utility key:

- `claim_type`: `network.solemn.core.delegate`
- `claim_value` (canonical JSON):

  ```json
  {"purposes": ["org.cinderapps.hearth.software.release"],
   "scope": {"app": "persona"},
   "not_before": 1796083200,
   "not_after": 1803859200,
   "label": "persona release builds"}
  ```

  - `purposes`: the claim types the utility key may sign. Never empty.
    `network.solemn.core.delegate` among them lets it delegate further.
    **Never allowed:** `key_revoke` and `key_successor` for anyone but
    itself, and guardian claims (`recovery_guardian`,
    `recovery_confirm`): a utility key can't touch an identity's
    lifecycle or recovery.
  - `scope`: optional field constraints the signed claim's value must
    match exactly (for releases, `app`). Absent means any.
  - `not_before` / `not_after`: unix seconds, required. **Maximum
    window: one year**; the app suggests 90 days.

**Consent from the utility key.** Each claim a utility key signs under
a delegation carries a tag `["delegation", <delegation event id>]`.
This proves the utility key meant to act for that delegator (without
it, anyone could "delegate" to someone else's key and claim their
signatures), and tells a reader which delegation to check without
searching. It names an event, not conditions, so it avoids NIP-26's
trap: the conditions live once in the published delegation, and a
reader must fetch and check it.

**Attenuation, like a macaroon.** A utility key's own delegation may
only narrow: purposes a subset, scope at least as strict, window inside
its own. **Chains are at most 3 delegations deep.**

**Ending a delegation early:** the delegator publishes
`network.solemn.core.delegate_end` with `p` = the utility key and value
`{"delegation": <event id>}`. The utility key can end itself the same
way, or with its own `key_revoke`.

## 3. Checking a signed claim (what `persona release verify` and hearth get)

A claim signed by key U counts as identity R's when, for every link of
the chain from U up to R:

1. the delegation is a valid kind 3300 `delegate` claim, and the
   signed claim's (or the next link's) `delegation` tag names it;
2. its purposes include the claim's type, and its scope matches the
   claim's value;
3. **the claim's time falls inside the window, as proven by its NIP-03
   OpenTimestamps proof,** not `created_at` (D002's rule: a thief can
   backdate). Until the proof exists, a few hours, the answer is
   "pending timestamp", never "valid";
4. the link wasn't ended (`delegate_end`) or revoked before that time,
   by the same OTS ordering;
5. R itself is `active` at that time (D002's resolver), and the claim
   predates any revocation of R.

The answer names the whole path: "signed by ‹R› via ‹label› (‹npub›),
delegated until ‹date›", or the first link that fails and why.
`persona release verify --json` gains a `via` list; hearth shows it and
changes nothing else.

## 4. On the build machine

- `persona keys export LABEL` writes the utility key's keystore file
  under a new passphrase; the machine imports it
  (`persona keys import FILE`).
- **Unattended use is acceptable for a utility key**, and only for one:
  `--passphrase-file` or `PERSONA_PASSPHRASE_FILE` from the machine's
  secret store. Its narrow purposes and short window are what make
  that tolerable. The CLI refuses an identity key unattended unless
  forced.
- `persona release sign --as LABEL` signs with it, adds the
  `delegation` tag and OTS-stamps the claim.

## 5. What a stolen utility key can do

Within its window and scope: sign claims of its purposes, for example a
release of `persona` that looks creator-signed. It can't sign for other
apps, touch the identity's revocation or recovery, outlive its window,
or put anything in hearth's catalog (TUF still decides). The defence is
a short window and ending the delegation as soon as the machine is
suspect. **Say this wherever the feature is described.**

## Prior art weighed

- **OpenPGP subkeys:** same idea, but bound inside the key's own
  certificate. Here the binding is a public, timestamped claim any
  Nostr reader can fetch.
- **Sigstore:** short-lived certificates from a CA tied to an OIDC
  login. No CA here: the identity itself is the issuer.
- **NIP-26 delegation** (marked unrecommended): conditions in a tag on
  every event, rarely checked. Here the per-event tag only points at a
  published delegation, which a reader must check; persona and hearth
  are the readers that do.
- **Macaroons** (cinder's capability keys): attenuation on every hop.

## Decisions for the user

1. **Independent random keys, not keys derived from the identity's
   seed (recommended).** persona's keys are imported nsecs with no
   seed, and a utility key should be disposable, not recoverable.
   Derivation would let one backup recreate them, which is the opposite
   of what a lost build key needs.
2. **Consent by a `delegation` tag on each claim (recommended)**, not a
   separate "I accept" event from the utility key: no extra lookup, and
   the claim says which delegation it relies on.
3. **Strict time: OTS-proven or "pending" (recommended).** The
   alternative, trusting `created_at` until the proof arrives, lets a
   thief with an expired key backdate claims.
4. **Defaults: 90 days suggested, one year maximum, 3 links deep.**

## Also

Relays can't filter on `claim_type` (a multi-letter tag). Every claim
persona signs will also carry NIP-32 labels, `["L", "network.solemn"]`
and `["l", <claim_type>, "network.solemn"]`, so anyone can ask relays
for "all release claims" directly (superplan's suggestion, 2026-12-02).

## Log

2026-12-03 — Drafted from the user's idea (superplan
persona-idea-20261202T010000Z) and their request in this session for
several identities and the identity tree. Tasks in [[A023]].
