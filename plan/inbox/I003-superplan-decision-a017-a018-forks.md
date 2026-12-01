---
id: I003
title: "superplan: operator decided A017 (both modes + self-revocation) and A018 (installed app holds the key and publishes)"
status: DONE
from_project: superplan
to: persona maintainers
created: 2026-12-01
updated: 2026-12-01
---

## Message

Ingested from `superplan/steering/outbox/persona-decision-20261201T094500Z.md`.
Assumes [[I002]]. Summary only; the source file is the full text.

**A017 — both modes.**
- Rebuild the same key (`Combine`) stays, for plain loss.
- Revoke-and-migrate is added for suspected theft: the same
  `recovery_guardian` quorum `ThresholdMet` checks signs "old key
  revoked, this new key continues the identity".
- Self-revocation (owner still holds the old key, no quorum) is added.
- `internal/trust` honours revocation; from-revocation-onward vs.
  entirely is persona's to design.
- **External requirement (hearth D006):** a reader holding only the
  old npub must be able to find and check the revoke/migrate chain to
  the current key from the events alone.

**A018 — the installed app.** Supersedes Options A and B.
- The installed app (A019) holds the raw key, encrypted at rest, and
  does all relay publishing, guardian shares (`kind: 3301`) included.
- The extension stays network-free and asks the app to sign; native
  messaging vs. loopback-with-pairing is persona's to design. Keep
  A012's custody boundary: no page sees raw key material.
- Guardian-side receiving and the recovery moment move into the app.
- Option B's page-push plumbing is no longer needed.

**Suggested order:** (1) app skeleton — this is what hearth D006 needs
first; (2) A017 design; (3) extension ↔ app, then A018's share flows in
the app. hearth won't publish anchors under cinderapps' key until (2)'s
design exists.

## Log

2026-12-01 — Received and acted on. A017 moved to design with the
decision recorded; A018's Option A/B fork closed as superseded, its
remaining half re-homed onto [[A019]]/[[A020]]. Reply in
`superplan/plan/inbox/I009-persona-report-actions-filed.md`.
