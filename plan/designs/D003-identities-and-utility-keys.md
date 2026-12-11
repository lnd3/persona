---
id: D003
title: Several identities in one app, and grants - decentralized permission control by two-way attestation (time-limited capabilities, attenuated down a chain, withdrawable)
status: IN_PROGRESS
project: P001
created: 2026-12-03
updated: 2026-12-12
description: "The app holds several identities. Any key can grant another key capabilities: named, scoped, time-limited permissions, recorded as a mutual pair of kind 3300 attestations (the grant, and the grantee's acceptance). Grants chain, each hop only narrowing; any grantor up the chain can withdraw some or all of them later. Utility keys (a build machine's release key) are the first use; org membership and service access follow from the same mechanism. The user's idea (superplan persona-idea-20261202T010000Z, director need N001; 2026-12-07: 'decentralized permission control')."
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
- **It generalises** (the user, 2026-12-07): "It's basically identity
  as a time limited token with custom capabilities enscribed via a two
  way attestation process. It's decentralized permission control. We
  could even add depermission attestation: removing permissions."
- hearth A015 stage 4 counts a release claim signed by a utility key as
  the creator's once persona can say so.

## Terms

- **Key:** any Nostr key. Every key is an ordinary identity; nothing in
  the protocol marks one as "utility".
- **Grant:** an identity's public, signed statement that another key
  may do named things, within a scope and a time window, on its behalf.
  It counts only once the grantee has **accepted** it.
- **Capability:** one named permission, `can` (a namespaced string) plus
  optional `where` constraints.
- **Withdrawal** ("depermission"): a later statement removing some or
  all of a grant's capabilities.
- **Utility key:** a key made only to hold grants: no guardians, never
  succeeded. Lost or done, it's withdrawn and replaced. It's a
  description, not a stored type: nothing records a key's kind (see
  §1, amended 2026-12-12).
- **Root:** the identity a chain of grants starts from. A signature by
  key K counts as root R's for capability C only through an unbroken
  chain of accepted grants from R to K, each covering C at that time.

## 1. Several identities in the app

- **Storage.** One encrypted keystore file per key in
  `<config>/persona/keys/`, each a `keystore.Record` under a label.
  No kind is stored (amended 2026-12-12; a `key.json` role left by
  v0.1.9 or older is ignored). Today's `keystore.age` is migrated in as
  the first identity. One file per key keeps exporting a utility key to
  a build machine a file copy, and limits what one corrupted file loses.
- **Passphrases.** One passphrase unlocks every key encrypted under it.
  A key can have its own (an organisation identity shared with a
  co-founder; a utility key exported to a machine).
- **The app shows the tree:** each identity; the grants it gave and
  holds, with capabilities, window and state (active, pending, expired,
  withdrawn); buttons to make a key under another, grant, export and
  withdraw.
- **Where a key sits comes only from grants** (amended 2026-12-12).
  Grants form a graph; it's drawn as a tree. A key's **main parent**
  is the grantor of its oldest live, accepted grant from a key here;
  the key is drawn once, under it, with its other grantors named on the
  same row ("also acts for X"). A key with no live grant from a key
  here stands at the top. Any key can sit under another, an identity
  included (an organisation granted rights by a person). A loop of
  grants puts its keys at the top. `persona keys list` prints the same
  tree, indented (`--local` skips the relays and lists flat).
- **Attestations are evidence, not hierarchy.** A rebuild attestation
  gives nobody authority, so it isn't in the tree. A release lists its
  rebuilds grouped by the identity each attester answers to (following
  main parents up), so five build machines of one person read as one
  group. Every action names the identity it acts as; the CLI takes
  `--as LABEL|NPUB` and keeps today's behaviour when there's one key.
- **Revocation watch** (A017) covers every identity. It also reports
  grants naming one of your keys that you didn't make or accept.

## 2. Grants: two-way attestation

All three are ordinary kind 3300 attestations (CLAUDE.md: reuse the
primitive), OTS-stamped when published.

**The grant**, author = grantor, `p` = grantee,
`claim_type` = `network.solemn.core.grant`, value (canonical JSON):

```json
{"capabilities": [
   {"can": "org.cinderapps.hearth.software.release", "where": {"app": "persona"}}
 ],
 "not_before": 1796083200,
 "not_after": 1803859200,
 "label": "persona release builds"}
```

- **`can`** is a namespaced string, like a claim type. Two kinds:
  - **signing a claim type:** `can` is the claim type; `where`
    constrains fields of the signed claim's value (exactly equal);
  - **anything else an application defines** (logging in to a service,
    posting to a paid channel, publishing to a catalog): `can` is the
    application's own name, `where` its own parameters. persona checks
    the chain; the application decides what the capability means.
- **`network.solemn.core.grant` as a capability** lets the grantee
  grant further, never more than it holds.
- **Never grantable:** `key_revoke` and `key_successor` (except about
  the grantee itself), `recovery_guardian`, `recovery_confirm`. A grant
  can't touch anyone's lifecycle or recovery.
- **Window required:** at most one year; the app suggests 90 days.
  Longer standing permissions are renewed by a new grant.

**The acceptance**, author = grantee, `p` = grantor,
`claim_type` = `network.solemn.core.grant_accept`, value
`{"grant": "<grant event id>"}`. Without it the grant counts for
nothing: anyone can publish a grant naming anyone's key, and the
acceptance is what shows the key agreed to act for that grantor. When
the app makes a utility key it holds both keys and publishes both at
once. A person accepting a grant from an organisation sees it in the
app and accepts there.

**The withdrawal**, `claim_type` = `network.solemn.core.grant_withdraw`,
`p` = the grantee, value
`{"grant": "<grant event id>", "capabilities": [ ... ]}`:

- `capabilities` lists the ones removed (same `can`/`where` shape);
  **absent means all**, ending the grant.
- **Who may withdraw:** the grantor, **any grantor further up the
  chain** (cinderapps can cut off one build machine directly), or the
  grantee itself (renouncing).
- **From when:** its OTS-proven time. Signatures proven earlier stay
  valid, as with key revocation (D002). In the same block, the
  withdrawal wins.

**Attenuation, like a macaroon or a UCAN.** A grant given by a grantee
may only narrow: capabilities a subset, `where` at least as strict, the
window inside its own. **Chains are at most 3 grants deep.**

## 3. Checking

`persona check` answers "may key K do C (with these fields) at time
T, on behalf of R?" and `release verify` uses the same code. For every
hop from K up to R:

1. a valid grant from the hop's grantor to its grantee, and the
   grantee's acceptance naming it;
2. its capabilities, minus any withdrawn before T, cover C, and `where`
   matches;
3. **T is OTS-proven inside the window** (D002's rule: `created_at` can
   be backdated). Until the proof exists, a few hours, the answer is
   "pending timestamp", never "valid";
4. the grantor and grantee keys weren't revoked before T (D002's
   resolver), and R is the root asked about.

The answer names the path: "signed by ‹R› via ‹label› (‹npub›), granted
until ‹date›", or the first hop that fails and why. `release verify
--json` gains a `via` list; hearth shows it and changes nothing else.

**Finding the chain:** a reader asks relays for kind 3300 events
authored by K (its acceptances, which name each grant and grantor),
then for the grants and withdrawals by those grantors with `p` = K.
Both are lookups by known authors, which relays index.

## 4. On the build machine

- `persona keys export LABEL` writes the utility key's keystore file
  under a new passphrase; the machine imports it
  (`persona keys import FILE`).
- **Unattended use is acceptable for a utility key**, and only for one:
  `--passphrase-file` or `PERSONA_PASSPHRASE_FILE` from the machine's
  secret store. Its narrow capabilities and short window make that
  tolerable. The CLI refuses an identity key unattended unless forced.
- `persona release sign --as LABEL` signs with it and OTS-stamps.

## 5. Limits, to state wherever this is described

- **A stolen grantee key** can do what it was granted until the window
  ends or someone withdraws it. It can't exceed its grant, touch
  anyone's revocation or recovery, or put anything in hearth's catalog
  (TUF still decides). Short windows and fast withdrawal are the
  defence.
- **A withdrawal only works if readers see it.** Readers that miss it on
  their relays keep honouring the grant until its window ends. The app
  publishes withdrawals to every relay it published the grant to, and
  checks ask several relays; the window is the hard limit.
- **Withdrawal takes hours to be provable** (the OTS proof). Until then
  readers can't order it against a thief's signatures; the same-block
  rule fails closed once proofs exist.
- **Grants are public.** They show which keys act for whom: an
  organisation's machines, its members. Don't grant what you wouldn't
  publish.

## Prior art weighed

- **OpenPGP subkeys:** bound inside the key's own certificate; no
  attenuation, no partial withdrawal.
- **Sigstore:** short-lived certificates from a CA tied to a login. No
  CA here: the identity itself is the issuer.
- **NIP-26 delegation** (marked unrecommended): conditions in a tag on
  every event, rarely checked. Here nothing rides on each event; the
  grant and acceptance are published once and checked by lookup.
- **UCAN and macaroons:** capability chains with attenuation and
  expiry. Closest in spirit. The differences: a UCAN travels with the
  request; here grants are public, timestamped attestations, so any
  reader can check them later, and withdrawal is ordered by Bitcoin
  time.

## Decisions (the user, 2026-12-07)

1. **Independent random keys**, not derived from the identity's seed:
   a utility key is disposable, not recoverable.
2. **Consent by mutual attestation:** the grant plus the grantee's
   acceptance, both ordinary attestations (the user's proposal; it
   replaces a per-claim tag).
3. **Strict time:** OTS-proven inside the window, or "pending".
4. **90 days suggested, one year maximum, 3 grants deep.**
5. **Withdrawal of some or all capabilities** ("depermission", the
   user's addition), by any grantor up the chain or the grantee.

## Thresholds (co-signing), raised by the user 2026-12-07

Several identities can grant the same key (A -> U, B -> U), with the
same or unrelated capabilities. Each grant is its own branch: it counts
only for its own grantor, is withdrawn on its own, and a withdrawal
from above counts on its branch only. Should a permission need n
co-signatures before it's trusted? Two different things, guarding
against different thefts:

- **k of n grantors** (U counts for a group only once k of its members
  granted it): guards against one member's identity key being stolen
  and used to authorize a rogue key.
- **k of n signers per act** (a release counts only when k different
  keys, each holding the capability, signed the same release): guards
  against one utility key being stolen. Utility keys sit on build
  machines and are the likelier theft; signers on separate machines
  that rebuild independently also show the build reproduces.

Decided 2026-12-08 (the user): a threshold is the **reader's policy**,
never baked into grants (trust is relative to the viewer, per
CLAUDE.md). Per-act co-signing first, since it needs nothing new on
the signing side. Built for releases (`release.Judge`):

- `persona release verify --creator A [--creator B ...] [--need N]`,
  and the same in the app's "Verify a download" (creators separated by
  spaces, "Different keys needed").
- Every creator named must have a valid claim matching every file (its
  own report OK, conflicts included).
- At least N **different** signing keys must have such a claim, across
  all the creators. One key granted by both A and B, signing for each,
  counts once.
- The honest limit, shown with the panel: N keys guard against one
  stolen utility key, not a stolen identity key, which can grant new
  keys and sign through them. Naming several creators guards against
  that.
- `--json` now prints the verdict: `{app, tag, files, need, creators:
  [one report per creator], signers, ok, problems}`.

Not built yet: k of n grantors as its own rule (naming creators is
all-of), and a group publishing its policy as a claim each member signs
(the recovery guardians' pattern), for readers to adopt.

## Also

Relays can't filter on `claim_type` (a multi-letter tag). Every claim
persona signs will also carry NIP-32 labels, `["L", "network.solemn"]`
and `["l", <claim_type>, "network.solemn"]`, so anyone can ask relays
for "all release claims" or "all grants" directly (superplan's
suggestion, 2026-12-02).

## Log

2026-12-03 — Drafted from the user's idea (superplan
persona-idea-20261202T010000Z) and their request for several
identities and the identity tree. Tasks in [[A023]].

2026-12-07 — The user decided: random keys, strict OTS time, 90 days /
one year / 3 deep, and mutual attestation for consent. They widened it
to decentralized permission control: capabilities beyond claim types,
and withdrawal of some or all of them. Reworked from "delegation" to
grants, acceptances and withdrawals.

2026-12-07 — The app shows the tree: grants held (up to the roots) and
given (down to sub-grants), several grantors per key, withdrawals from
above. The user raised thresholds; see "Open: thresholds".

2026-12-08 — The user decided thresholds are the reader's policy,
per-act co-signing first. Built for releases: several creators (all
must sign) and N different signing keys.

2026-12-08 — NIP-32 labels built (see "Also"); `Verify` refuses a claim
whose `network.solemn` label disagrees with its claim_type.

2026-12-12 — Amended §1 on superplan's recommendation
(persona-recommendation-20261211T221914Z, from the user's "Weird we even
need the distinction ... It's a directed graph, or more easily
digestible, a basic hierarchy"): no stored role, place from grants, one
main parent per key with the other grantors beside it, rebuilds grouped
by root identity on the release. Built in [[A023]].
