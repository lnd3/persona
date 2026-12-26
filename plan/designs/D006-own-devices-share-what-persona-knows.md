---
id: D006
title: Own devices share what persona knows locally, over cindertunnel when it's there - records and settings, not keys
status: IN_PROGRESS
project: P001
created: 2026-12-24
updated: 2026-12-26
description: "Claims, grants and finished proofs are on the relays, so every device sees them. What each device knows only locally (which claims it signed, key names, watch lists, unfinished timestamp proofs) stays behind, so a second device flags the owner's own grants as possibly a thief's, and a dead disk loses proofs. Share those records between the owner's own devices over cindertunnel, optionally. Private keys aren't shared: each device gets its own key and a grant."
---

## Problem

The user, 2026-12-24: "it could make sense to use cindertunnel to share
the persona data to other owned devices just to make it a distributed
app."

Anything persona publishes is already readable from every device. What
it keeps only on the computer that made it:

- **What was signed here** (`ots/signed/`, `ots.Known`). The watch
  treats a grant signed by your key but not on this computer as a
  possible theft (`checkForeign`). With two devices, each one warns
  about the other's honest grants. A warning that is usually wrong
  stops being read.
- **Unfinished timestamp proofs** (`ots/*.ots`). They wait hours for a
  Bitcoin block. If the disk dies first, the proof is lost, and with it
  the claim's proven time.
- **Key names, watched keys** (current and archived generations) and
  **relay settings**: set up again by hand on every device.

## Proposal

### 1. What is shared

| Data | Shared | Merge |
|---|---|---|
| Signed-event records: event id, key npub, device, time noted | yes | set union; never removed |
| Unfinished proofs | yes | union; finished once any device finishes it |
| Watched keys | yes | kept apart and watched too, but never counted as keys held here (see 2) |
| Key names | yes | per npub, last change wins; this device's own name for a key it holds always stays |
| Relay settings | shown | "It uses other relays: …"; persona's relays are an environment variable, so nothing to apply |
| Website connections and permissions | **no** | two devices would both answer the same sign-in request |
| Private keys, passphrases, unlocked state | **no** | see 3 |

The data is a small set of records, nearly all of it only ever added
to. It doesn't need notevault's operation log.

### 2. A synced record never silences a warning

This is the rule the design stands on. A hacked device could otherwise
report a thief's grant as "signed here" and hide it everywhere else.

- `ots.Known` keeps meaning **signed on this computer**. Records from
  other devices are stored apart from it and never merged into it.
- A grant that another device reports is still listed, as "signed on
  *laptop*", with **That was me** and **Not me**. Only the user's answer
  on this device clears it here.
- One that no device reports is a full alert, as today.
- **Keys another device holds are watched, not trusted.** A succession
  to one of them stays an alert: otherwise a hacked device could list
  the thief's key as its own.
- `persona watch` and `release resign` follow the same split. `resign`
  works only from what was signed here.

### 3. Keys: one per device, not one copied around

- **Default:** a new device makes its own key, and the identity grants
  it what that device needs ([[D003]]). Losing a laptop means
  withdrawing one grant, since a block if needed ([[D004]]), instead of
  replacing the identity.
- The app offers this as one step: the new device sends its npub, the
  device holding the identity shows the grant dialog filled in, and the
  user signs there.
- **Copying a key** stays what it is today: a deliberate text export
  under its own passphrase. Sync never does it.

### 4. Transport: cindertunnel's My devices, optional

- persona talks to cindertunnel's local app API with an app token the
  user approves, as notevault does. No cinder code is imported.
- **persona works fully without it.** Not installed, not running, not
  licensed or lapsed: the app says so once, in the devices view, and
  nothing else changes. `CLAUDE.md`'s "no runtime dependency on
  `cinder`" stands.
- Records go in a channel under a hosted name (`persona/records`).
  **The device that hosts the name needs a cindertunnel license**
  (cinder D036; hosting answers 402 without one). The others don't.
- Every device gets all the records whenever they change, not only the
  additions (changed while building, [[A026]]): they're small, merging
  only adds, and a lost item then repairs itself. The payload is the
  same versioned JSON as the file and doesn't mention cindertunnel, so
  another transport can carry it.

### 5. Who is believed

- Records are accepted only from current members of My devices, never
  from friends. persona checks the signed membership chain itself
  (cinder D031 allows that) rather than taking the agent's word.
- An incoming proof is checked before it's stored: it parses
  (`ots.Parse`, size cap included), is for the event id it claims, and
  names only the calendars persona uses (upgrading asks whatever address
  the proof gives).
- Records are bounded in size and number per device. Names from another
  device are shown as text only.
- A device removed from My devices can't send any more. What it sent
  stays, marked with its name.
- What a member learns: your npubs and which belong together, key
  names, and which claims came from which device. That links identities
  the owner may keep apart in public, so **each key can be left out of
  sharing.**

## Alternatives considered

- **Encrypted records on Nostr relays**, addressed to each device's own
  key. No license, no second program, and persona already has the
  relays. Against: it shows the world that these keys talk to each
  other, and public relays keep the ciphertext for good, so one leaked
  key opens the whole history. Kept as the fallback if needing a
  license puts people off.
- **Sync the whole persona folder** (Syncthing or similar). It copies
  the keystores to every device and brings conflicting files.
- **Put it in notevault.** It would make persona need the vault.

## Stages

Each is useful by itself, and each waits for the user's go-ahead.

1. **Records and the watch, no transport.** The record format, the
   separate store, "signed on *laptop*" with the two answers, and
   `persona devices export` / `import` through a file. This proves
   section 2 before any network is involved.
2. **cindertunnel.** Approval, the hosted name, sending and receiving,
   a devices view in the app.
3. **A new device's own key and grant in one step** (section 3).

## Open

- **A lapsed license:** cinder cuts apps off at that point, except
  notevault and quorumwallet. Stopping is fine for persona, since
  nothing breaks without sharing.
- **Two personas on one computer** (Windows and WSL) with one
  cindertunnel would take each other's items. Said in the guide, not
  prevented.

Settled in stage 3 ([[A027]]): a request for a grant travels in the
records and the answer is the grant on the relays; the asking device
accepts by itself only what it asked for, or less.

Settled in stage 2 ([[A026]]): the user picks the hosting device; items
go directly between devices, so the host may be off, and wait for a
device that's off (tried with real cindertunnels). A key is left out by
a lasting setting, which the file follows too.

Settled in stage 1 ([[A025]]): the device that made a proof goes first,
others after a day; "That was me" isn't shared.

## Log

2026-12-24 — Written at the user's request after the question above.
Design only, no code. Checked against persona's code (`ots.Known`,
`checkForeign`, `watch.SaveKeys`) and cinder's D030, D031, D036 and
D039; the cindertunnel API itself hasn't been tried from persona.

2026-12-24 — The user: needing a license on the hosting device is fine.
cindertunnel stays the transport; the relays stay the fallback.

2026-12-24 — Stage 1 built ([[A025]]). Building it added two rules to
sections 2 and 5: another device's keys are never "ours", and a shared
proof may name only known calendars.

2026-12-25 — Stage 2 started by the user and built ([[A026]]). Added to
section 5: a device speaks only for itself (its records are tied to its
My devices id), and a new My devices group stops sharing until the user
turns it on again.

2026-12-26 — Stage 3 started by the user and built ([[A027]]). All three
stages are built; the test on two real computers is left.

2026-12-26 — Tried on two real computers: records arrive and are
confirmed (v0.1.17). But the user had meant using the same identities on
both, which this doesn't do; that's [[D007]], with the key in notevault.
This stays for people without notevault, off by default, with no new
features planned.
