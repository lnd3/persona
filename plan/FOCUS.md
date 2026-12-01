# Focus

*Rewritten each session. Not append-only — reflects current state only.*
*Overflow background and context → `FOCUS_context.md`. Scratch → `FOCUS_tmp.md`.*

---

## Active

Superplan steering ingested 2026-12-01 ([[I002]], [[I003]]): persona
becomes an installable app (CLI + local UI) shipped through hearth, and
the operator decided A017's and A018's forks. Nothing built yet.

---

## Next (superplan's suggested order)

1. **[[A019]] Stage 2 — hearth distribution** (stage 1 done
   2026-12-01: keystore, `sign`/`publish`/`verify`, `attest build`).
2. **[[A017]] design:** self-revocation + quorum migration claim
   shapes, discoverable from the old npub alone; `internal/trust`
   honouring revocation. hearth won't publish its anchors under
   cinderapps' key until this design exists.
3. **[[A020]]** extension ↔ app bridge, then **[[A018]]**'s share
   flows inside the app.

---

## Paused

- **Lightning / real L402 (A008 beyond regtest)** — paused by the user
  2026-12-01. Context: EphemNet's bitcoind + BTCPay on bh3 is mainnet,
  pruned, on-chain only, no Lightning node (EphemNet A025 paused,
  leaning Boltz). Open user calls when resumed: Boltz vs. own `lnd`;
  whether persona gets its own on-chain BTCPay store.

---

## Blocked

- **A006**'s fee-bumping gap on the slashing branch — needs real design
  work. Not to be tested on EphemNet's pruned mainnet node.
- **A007** — waiting on real reviewer engagement, not re-pinging.

---

## Decided this session

- The key lives in several encrypted stores at once (app keystore,
  notevault vault field, cindertunnel friend backup); each copy carries
  a generation + date, newest wins. Stage 1's keystore implements the
  record; export to notevault/cindertunnel needs their sides.
