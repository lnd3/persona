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
updated: 2026-12-07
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
- [ ] Keystore: one file per key in `keys/`, migrate `keystore.age` in,
      one passphrase unlocks all keys under it
- [ ] CLI: `persona keys list|new|export|import`, `--as` on every
      signing command
- [ ] `grant`, `grant_accept`, `grant_withdraw` claims; `persona grant`,
      `accept`, `withdraw`; attenuation, depth and never-grantable checks
- [ ] Checker: walk the chain with OTS-proven times, withdrawals
      ordered; `persona check`; `release verify --json` gains `via`;
      a test for each failing hop
- [ ] NIP-32 `L`/`l` labels on every claim persona signs
- [ ] App UI: the tree, make/export/withdraw, act-as switcher; watch
      covers every identity and reports grants you didn't make
- [ ] Release machine: a utility key for persona's releases; persona's
      `release.json` gets `creator`; sign a real release with it
- [ ] Tell superplan the design's id (reply to
      persona-idea-20261202T010000Z) and hearth what `via` looks like

## Log

2026-12-03 — Filed with D003, at the user's request for several
identities and the utility identity tree.

2026-12-07 — The user's decisions made; widened to grants with
withdrawal ("decentralized permission control"). Building starts with
several identities in the keystore and CLI.
