# Focus

*Rewritten each session. Not append-only — reflects current state only.*
*Overflow background and context → `FOCUS_context.md`. Scratch → `FOCUS_tmp.md`.*

---

## Active

[[A019]] stages 1–3 built: CLI, reproducible hearth build, and the local
UI with tray, icon and `desktop` block. [[A017]] was designed ([[D002]],
approved) and built, the real OTS loop proven on mainnet, including the app's hourly revocation watch with
notifications. superplan was told via its inbox I009/I011, which are
uncommitted there.

---

## Next

1. **[[A019]]:** see the tray and a notification on a real desktop. The
   user tags `v0.1.0`, runs `build/build.sh`, then
   `hearth catalog publish`.
2. **[[A020]]** extension ↔ app bridge, then **[[A018]]**'s share flows
   inside the app.
3. **[[A021]]** creator-signed releases and `persona release verify`:
   waits on the user settling the claim_type name and on hearth's reply
   to hearth `plan/inbox/I004` (uncommitted in hearth).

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

- The key lives in several encrypted stores at once (the app keystore, a
  notevault vault field, a cindertunnel friend backup). Each copy carries
  a generation number and date; the newest wins.
- The D002 challenge window is 2016 blocks (~2 weeks), and rival
  successors fail closed (the user, 2026-12-01).
- The app UI can create a key but not import one. Importing stays
  `persona init --import`.
