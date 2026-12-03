---
id: A023
title: Several identities in the app, and utility keys delegated by them (D003)
status: PLANNING
design: D003
project: P001
depends:
  - persona:A019
  - persona:A021
created: 2026-12-03
updated: 2026-12-03
---

## Context

[[D003]]: the app holds several identities; each can delegate to
purpose- and time-limited utility keys, checked through a published
chain. cinderapps' creator identity (superplan N001) and signing
persona's releases on a build machine ([[A021]]) wait on it. Four
decisions in D003 wait on the user.

## Tasks

- [ ] The user's four decisions in D003
- [ ] Keystore: one file per key in `keys/`, migrate `keystore.age` in,
      one passphrase unlocks all keys under it
- [ ] CLI: `persona keys list|new|export|import`, `--as` on every
      signing command
- [ ] `delegate` and `delegate_end` claims; `persona delegate`;
      attenuation and depth checks
- [ ] Signing as a utility key adds the `delegation` tag and stamps OTS
- [ ] Verifier: walk the chain with OTS-proven times;
      `release verify --json` gains `via`; tests for each failing link
- [ ] NIP-32 `L`/`l` labels on every claim persona signs
- [ ] App UI: the tree, make/export/end utility keys, act-as switcher;
      revocation watch over every identity
- [ ] Release machine: a utility key for persona's releases; persona's
      `release.json` gets `creator`; sign a real release with it
- [ ] Tell superplan the design's id (reply to
      persona-idea-20261202T010000Z) and hearth what `via` looks like

## Log

2026-12-03 — Filed with D003, at the user's request for several
identities and the utility identity tree.
