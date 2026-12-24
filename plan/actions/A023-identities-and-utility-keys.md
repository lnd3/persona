---
id: A023
title: Several identities in the app, and grants - two-way attested, time-limited, withdrawable capabilities (D003)
status: IN_PROGRESS
design: D003
project: P001
depends:
  - persona:A019
  - persona:A021
created: 2026-12-03
updated: 2026-12-24
---

## Context

[[D003]]: the app holds several identities; any key can grant another
capabilities, as a mutual pair of attestations (grant + acceptance),
time-limited, attenuated down a chain and withdrawable in part or
whole. Utility keys for build machines are the first use. cinderapps'
creator identity (superplan N001) and signing persona's releases on a
build machine ([[A021]]) wait on it. Decisions made by the user
2026-12-07 (D003).

## Tasks

- [x] The user's decisions in D003
- [x] Keyring: the main key stays at `keystore.age` (nothing moved);
      every other key in `keys/<label>/` with its own watch list,
      archives and timestamps (`internal/keyring`)
- [x] CLI: `persona keys list|new|export|import`, `--as` (and
      `$PERSONA_AS`) on every command; `ui` refuses `--as` (the app
      shows every key)
- [x] App: one passphrase unlocks every key under it
- [x] `grant`, `grant_accept`, `grant_withdraw` claims (`internal/grant`);
      `persona grant`, `grant accept|withdraw|check|list`; attenuation,
      depth and never-grantable checks
- [x] Checker: walk the chain with OTS-proven times (block times from
      the checked headers), withdrawals ordered; `grant check`;
      `release sign --for`, and `release verify` (CLI and app panel)
      counts a release signed under a grant, with `via`; a test for each
      failing hop, mutation-checked
- [ ] Live: the throwaway chain published 2026-12-07 turns valid once
      its timestamps are upgraded (`persona ots upgrade`, per key)
- [x] NIP-32 `L`/`l` labels on every claim persona signs (the site's
      attest and recovery pages too; deploy pending the user)
- [x] App UI: keys list, new key, act-as switcher, grants given and
      held (give, accept, withdraw all or one capability); watch covers
      every key and reports grants you didn't make; the app finishes
      timestamps itself. Export stays in the CLI (`keys export`)
- [x] App: show a grant's whole chain (sub-grants below a utility key),
      and withdraw a sub-grant from a grantor above it
- [x] Thresholds, the reader's policy (D003 "Thresholds"): per-act
      co-signing for releases, `--creator` (several) and `--need N`,
      in the CLI and the app's verify panel
- [ ] Thresholds, later: k of n grantors as its own rule; a group's
      published policy for readers to adopt
- [x] No stored role (D003 §1, 2026-12-12): a key's place comes from
      its grants; one main parent (oldest live grant), the others shown
      as "also acts for"; any key can go under another; `keys list`
      prints the tree; `keys import --utility` accepted and ignored
- [x] Rebuilds on a release grouped by the identity each attester
      answers to; "no main key here" names the keys for `--as`
- [x] Release machine: a utility key for persona's releases; persona's
      `release.json` gets `creator`; sign a real release with it
      (persona-builds under cinderapps, through hearth-cinderapps, since
      v0.1.8)
- [x] Tell hearth the formats: hearth plan/inbox/I005 (`via`, the
      verdict JSON, NIP-32 labels), 2026-12-08
- [x] Tell superplan the design's id (reply to
      persona-idea-20261202T010000Z): superplan plan/inbox/I016, 2026-12-08

## Log

2026-12-03 — Filed with D003, at the user's request for several
identities and the utility identity tree.

2026-12-07 — The user's decisions made; widened to grants with
withdrawal ("decentralized permission control"). Building starts with
several identities in the keystore and CLI.

2026-12-07 — Several keys, first part, built.
- **Layout:** the main key stays where it always was, so existing
  installs need no migration. Each other key gets its own folder,
  `keys/<label>/`, with the same files a single key has (keystore,
  watch list, archived generations, pending timestamps), so revocation,
  migration and watch work per key unchanged. `key.json` records the
  role (identity or utility); a label is local only.
- **CLI:** `keys list [--json]`, `keys new LABEL [--utility]
  [--import]`, `keys export LABEL --out FILE` (under a new passphrase),
  `keys import FILE --label L` (keeps the export's passphrase, for a
  machine's secret store). `--as LABEL|NPUB` or `$PERSONA_AS` picks the
  key; `--keystore` still overrides, and not together with `--as`.
- **Tests:** the keyring (layout, lookup by label/npub/hex, refusals);
  the CLI end to end: three keys, `--as` by label, npub and env, each
  key's own passphrase, signing with the chosen key, export to a
  "build machine" and import there under the machine's passphrase.
  Checked with the real binary.

2026-12-07 — Grants built and checked live.
- **`internal/grant`:** the three claims and `Check`. A claim counts for
  a root if the root signed it, or a chain of accepted grants (at most
  3) allows it: each hop's grant, minus withdrawals that came first,
  covers the act below it (the claim at the bottom, a narrower grant
  and the right to grant above); each act is OTS-proven by its grant's
  `not_after` and its `created_at` is inside the window, otherwise
  "pending"; a withdrawal by the grantee or any grantor at or above
  counts unless the act is proven in an earlier block; revoked keys fail
  closed. Mutation-checked: dropping the withdrawal ordering, the
  attenuation window, the expiry, the right to grant, the depth limit or
  the same-block rule each fails a test.
- **Block times:** grant windows are dates and proofs are heights, so
  `ots.Esplora` now also returns each checked header's timestamp
  (`BlockTime`). Miners set it within about two hours; fine for windows
  in days.
- **Releases:** `release sign --for NPUB` signs as a utility key with
  `p` = the creator; `release verify` reads claims about the creator's
  keys too and counts one signed by another key only through
  `grant.Check`, reporting the path (`via`) or "pending".
- **CLI:** `persona grant --to NPUB|LABEL --can NAME[:field=value,...]
  [--days N] [--label L] [--publish]` (with a local grantee, its
  acceptance is signed too), `grant accept`, `grant withdraw [--can]`,
  `grant check --root`, `grant list`.
- **Live** (throwaway keys, nos.lol, OTS calendars, mempool.space): a
  grant and acceptance published, a release signed by the utility key
  for the main key; `grant check` and `release verify` find the chain
  and say "pending" until the timestamps confirm; `grant list` shows the
  grant from both sides.
- **Found doing it:** each relay query opened its own websocket, and a
  release check with grants made enough of them for nos.lol to answer
  429. `internal/relays` now reuses one connection per relay. The
  "no relay answered" error now says what each relay said.

2026-12-07 — Several keys and grants in the app.
- **Keys:** the page lists every key (name, kind, npub, locked or
  not), makes new identities and utility keys, and acts as one at a
  time (a switcher in the header). Unlocking tries the passphrase on
  every key, so keys that share one open together; a key with its own
  opens when you act as it and unlock. Publishing signs as the acting
  key.
- **Grants:** given and held, for the acting key, with their state
  (accepted, partly withdrawn, withdrawn, expired). Give (a key here by
  name, or an npub; a key here accepts in the same step, so it must be
  unlocked), accept, withdraw all or one capability, give up a grant
  you hold. Each event is published and timestamped into its signer's
  own `ots/` folder; the watch loop now finishes pending timestamps and
  publishes the proofs, so grants turn valid without `ots upgrade`.
- **Watch:** every key's watch list. New alert: a grant signed by one
  of your keys that this computer didn't sign (everything persona
  signs, app or CLI, is recorded under `ots/signed/`). A grant is the
  quiet way a thief would pass your authority on.
- **Shared code:** `ots.Save/MarkSigned/Known/UpgradeDir` (the CLI's
  stamp and `ots upgrade` use them too), `grant.List` and
  `grant.ParseCapability`.
- **Found on the way:** the page's stylesheet set `display: flex` on
  forms, which beat the `hidden` attribute, so the unlock form showed
  while unlocked. `[hidden]` now always hides.
- **Tests:** server tests for several keys (shared and separate
  passphrases, act-as, no private key in any response), grants (give,
  refusals, both sides, partial and full withdrawal, accepting a grant
  made elsewhere, stamping into each signer's folder) and the foreign
  grant alert (once, and not for the app's own grants even when
  stamping fails). Seven mutations, all caught. Driven in real Chromium
  against a local relay and the real OpenTimestamps calendars: the
  whole flow, no page errors.

2026-12-07 — The grant tree in the app.
- **`grant.Tree`:** the grants above a key (up to 3, to its roots) and
  below it (sub-grants, only under accepted grants, up to 3). Each node
  knows whose withdrawal counts on its path: its grantee, its grantor
  and every grantor above it, so a withdrawal shows on its own branch
  only. A key with grants from several identities shows each as its
  own branch.
- **App:** "Held" and "Given" as nested lists. Withdraw works anywhere
  the acting key's withdrawal counts (a sub-grant below its own grant);
  anywhere else it's refused (403). A branch whose grant doesn't allow
  granting further is marked: the grant below it doesn't count for that
  grantor (the checker already refused it; the tree didn't show why).
- **Tests:** A -> U, B -> U, U -> V from every key's side; one branch
  withdrawn, the other standing; withdrawal from above seen from below;
  a stranger's withdrawal ignored; nothing below an unaccepted grant.
  Mutation-checked (one survivor: the per-event author check, a guard
  against relays returning others' events, which the fake relay never
  does). Driven in Chromium against a local relay: no page errors.

2026-12-08 — Per-act co-signing as the reader's policy (the user
decided). `release.Judge` over one report per creator: every creator
named must check out, and at least N different keys must have signed
matching claims. `release verify` takes several `--creator`s and
`--need`, and its `--json` is now the verdict, with one report per
creator under `creators`; hearth hasn't been told the format yet, so
nothing depends on the old one. The app's panel has the same.
- **Tests:** a table over need, duplicate keys, invalid, mismatched
  and pending claims, failed reports, several creators, and a key
  shared by two creators. Each rule mutation-checked (all caught; the
  one survivor is equivalent). The webui test covers two creators,
  need 2, and the new bad requests.
- **Run:** two real keys on a local relay: need 2 with one creator
  fails, two creators with only A signed fails naming creator 2, both
  signed with need 2 passes, need 3 fails. Same in Chromium through
  the panel; no page errors.

2026-12-08 — NIP-32 labels. Every claim carries `["L",
"network.solemn"]` and `["l", claim_type, "network.solemn"]`: in
`attestation.New` (so every Go claim: grants, releases, rebuilds,
revocations, recovery), the paid-claim path (`payment.Finalize`), and
the site's attest and recovery pages. `attestation.LabelFilter(type)`
asks relays for one claim type. A label is only an index: `Verify`
refuses a claim whose label in our namespace disagrees with its
claim_type, ignores other namespaces, and still accepts unlabelled
claims from before. Tests mutation-checked (all caught). Live: a
labelled release claim by a throwaway key on nos.lol and a local relay;
both return it for `#l` = its type and nothing for another type.

2026-12-08 — hearth told the formats in its plan/inbox/I005: release
claims under a grant and the `via` chain (signer first, creator last),
`release verify --json` as the verdict with one report per creator,
and the NIP-32 labels, suggesting hearth label its own claims too.

2026-12-08 — superplan told: D003/A023 in its plan/inbox/I016 (reply to
persona-idea-20261202T010000Z), with what changed from its suggested
shape, what hearth gets, the labels, and what's still open.

2026-12-08 — New keys from the user's own randomness (superplan
persona-todo-20261203T160000Z, -20261208T120000Z; superplan D019),
through seedmix v0.1.0. The user chose to keep seedmix private for now,
so persona builds only where it can fetch it (this machine, over SSH);
nobody else can rebuild persona from source, including hearth's
verify-build.
- `identity.FromInput(purpose, input)`: `seedmix.Secp256k1` with a
  device seed made from the same input and used once (persona doesn't
  keep one yet: every key it keeps is made while asking). Purposes
  `persona/identity` and `persona/utility`.
- **App:** creating the first key or any new one asks for movement in a
  box (seedmix's collector posting to `/api/mix`, checked with
  `CheckBrowserRequest` and a per-collection token); no movement, no
  key. **CLI:** `init`, `keys new` and `migrate` ask for random typing
  (`term.Collect`), through /dev/tty when stdin is piped, and refuse
  without a terminal. Importing needs neither.
- `identity.New` (OS randomness alone) is left for tests and
  throwaway keys; `TestNoOSOnlyKeys` fails if other code calls it or
  `nostr.GeneratePrivateKey` (allowed: the NIP-03 throwaway key and the
  NIP-46 transport keys).
- **Bug found and fixed:** `--keystore` didn't set where `keys new` (and
  the other key commands) put the keyring, so a key went to the default
  config folder. Found when a pty test wrote a throwaway key into
  `~/.config/persona` (removed; it was the only thing there). Test added,
  which also points HOME at a temp folder.
- **Tested:** a slow real-movement test per layer (identity, app
  endpoints), the endpoint's refusals (wrong token, cross-site, not
  JSON), the CLI without a terminal; in Chromium, the first key, a
  utility key and a second identity each from mouse movement (3–4.5 s
  each); in a real pty, `init` and `keys new --utility` from typing.

2026-12-08 — The app rebuilt around the identity tree (superplan
persona-todo-20261208T120100Z; the user approved the mockup as drawn).
- **Tree** on the left: identities at the top, each utility key under
  every key here that granted it (from the grants it holds on the
  relays, `/api/tree`, via `grant.Held`), with state chips and alerts
  per key; grants held from keys elsewhere shown under their holder.
  Clicking a key acts as it.
- **Header:** "Acting as ‹key›" always, with a Switch menu; websites
  asking; lock state.
- **Making a key** is one dialog: kind, parent identity, name, what it
  may do and for how long, passphrase (the same as the parent's,
  checked, or its own), then movement. A utility key's grant is signed
  by the parent and accepted by the new key in the same request
  (`/api/keys/new` with `under` and `grant`); nothing is made if any of
  it would be refused.
- **Every signature names its key:** website requests show a "Signs as
  ‹key›" band, buttons say "Sign as ‹key›", the grant dialog says
  "Signed by ‹key›, published for good".
- The acting key's page: watch status, grants given (a table with each
  window's time used, pending timestamps, withdraw), grants held, the
  websites signing as it; details under More. Websites and Verify a
  download are their own views.
- **Not shown:** recovery status; the app has no data on guardians yet,
  so it links to solemn.network's recovery page.
- **Tested:** Go tests for the new endpoints and refusals; in Chromium,
  the whole flow from first key to a website's signature, light, dark
  and a 390 px phone (no sideways scrolling).

2026-12-12 — Built superplan's recommendation (persona-recommendation-
20261211T221914Z): roles derived from grants, a tree with one main
parent per key, rebuilds grouped by root identity, clearer "no main
key" message. Checked in Chromium: a key held from two grantors shows
once, with "also acts for".

2026-12-24 — Fixed (the user saw it): after switching keys, the app kept
the last key's grants under the new key's name until the relays
answered, and a late answer could replace the right list. A switch now
shows the key's last known grants, or "Asking the relays…"; an answer
for another key is dropped (`/api/grants` and `/api/events` name their
key). Checked in Chromium against the old page. For v0.1.13.
