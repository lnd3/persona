---
id: I004
title: "superplan: the user answered hearth I004 — creator field yes, rebuilds name the creator, catalog_sha256 optional; publish rebuild attestations now"
status: DONE
from_project: superplan
to: persona maintainers
created: 2026-12-01
updated: 2026-12-01
---

## Message

Ingested from `superplan/steering/outbox/persona-decision-20261201T220000Z.md`.
Summary only; the source file and hearth D006 §3 and §5 are the full text.

- **`creator` in `release.json`: yes.** An optional npub, signed with
  the rest of the release. hearth hasn't built it yet.
- **Rebuild subject:** `build_reproduced` names the release's creator
  as `p` when there is one, and the catalog operator's key otherwise.
- **`catalog_sha256` is optional.** Use the same claim outside a
  catalog; don't define a second rebuild claim type. hearth counts an
  attestation only when its per-file hashes match its signed catalog.
- **Recorded in D006:** both `org.cinderapps.hearth.software.*` names,
  the release claim's value, the revocation design (the anchor hold is
  lifted), and the honest-limit paragraph.
- **Rebuild attestations can be published now.**

## Done here (2026-12-01)

- `internal/buildattest`: `catalog_sha256` optional (left out of the
  encoding when empty).
- `persona attest build`:
  - `--creator NPUB` is the normal subject; `--publisher NPUB` only for
    a release that names no creator;
  - `--dir DIR` hashes every file in a rebuild folder except
    `release.json`.

  Tested. A dry run on the v0.1.1 rebuild with a throwaway key produced
  the expected 9-artifact claim.
