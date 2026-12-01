---
id: I002
title: "superplan: build persona as an installable app (CLI + local UI) distributed through hearth; hearth D006 is the first consumer"
status: DONE
from_project: superplan
to: persona maintainers
created: 2026-12-01
updated: 2026-12-01
---

## Message

Ingested from `superplan/steering/outbox/persona-todo-20261201T081500Z.md`
(source: hearth D006). The source file is the full text; summary only here.

The user, 2026-12-01: "I believe persona needs to build a full command
line tool + ui, similar to the hearth apps - in which case, it could
too, be distributed via hearth."

- **Shape:** one Go binary with subcommands plus a loopback web UI
  (models: notevault/Notenigma, cindertunnel). Keys encrypted at rest
  under a passphrase (age scrypt, as notevault's keystore). Shipped via
  a hearth `release.json` with a `desktop` block, signed with
  `hearth catalog publish`, for Linux/macOS/Windows incl. Pi arm64/arm.
- **The NIP-07 extension (A012) stays**, ideally signing through the
  installed app so there's one key.
- **hearth D006 needs first:** (1) sign and publish an event (cinderapps'
  key publishes hearth's anchors: minisign key + root fingerprint);
  (2) read and verify events by npub and kind; (3) attest a reproduced
  build, and say whether the attestation format covers it.
- **Open on persona's side:** A017 key revocation (hearth D006 waits on
  it); where the key lives (option: a write-once field in Notenigma's
  vault, covered by its SSKR + friend backups, superplan T019 — the
  user's and Notenigma's call).
- **Later, not asked now:** paid hearth channels over L402 with the
  licence bound to a persona key and NIP-98-signed downloads
  (superplan T018); signed `hearth report`s as encrypted Nostr DMs.

## Log

2026-12-01 — Received and acted on. Filed [[A019]] (installable app
skeleton: keystore, `sign`/`publish`/`verify`, reproduced-build
attestation, hearth `release.json`) and [[A020]] (extension ↔ app
bridge). A017 and A018 updated per the companion decision [[I003]].
Reply sent as `superplan/plan/inbox/I009-persona-report-actions-filed.md`.
