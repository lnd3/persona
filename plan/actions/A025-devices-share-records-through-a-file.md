---
id: A025
title: Own devices share records through a file, and the watch says which device signed (D006 stage 1)
status: DONE
design: D006
project: P001
created: 2026-12-24
updated: 2026-12-24
---

## Context

[[D006]] stage 1: the record format, a separate store, "signed on
laptop" with the user's answer, and export/import through a file. No
network. The user started it 2026-12-24.

## Decisions made here

- **Kept apart, in `devices/`** next to the keystore: `self.json`,
  `from/<id>.json`, `answers.json`, `proofs/`. Nothing imported goes
  into a key's `ots/` folder or watch list.
- **Another device's watched keys are watched but never "ours".**
  Found while building: `watch.Check` calls a succession yours when it
  goes to a watched key, so a plain union would let a hacked device
  vouch for a thief's key. `watch.CheckAlso` keeps the two apart.
- **A shared proof may name only persona's own calendars.** Upgrading
  asks whatever address a proof names, so a planted one could make
  persona contact any server.
- **Only an event some device reported can be answered**, and "That was
  me" is this computer's alone; it isn't exported.
- **Revocation claims get the device's name but no answer buttons:** a
  contest window is running, so they stay full alerts.
- **Another device's proofs wait a day** before the app here finishes
  them; `persona devices upgrade` does it at once.
- **A grant already announced isn't announced again** when another one
  is answered (the tray compared whole lists before).
- **Relay settings are only shown.** The app has no relay setting to
  apply them to (`PERSONA_RELAYS` is an environment variable).

## Tasks

- [x] `internal/devices`: format, limits, store, answers
- [x] `ots`: KnownAt, Pending, SaveShared, CheckPending, UpgradeOlder
- [x] `persona devices` (list, name, export, import, mine, not-mine,
      upgrade, forget); `persona watch` names the device
- [x] The app: "Your devices" (⋮), the question on the warning
- [x] docs/how-to.md, recipe 5
- [ ] Try it on two real computers: the user will, with a dev release
      (hearth's dev channel)

## Log

2026-12-24 — Built. Tests cover both ways a hacked device could hide a
theft, and what an import refuses; four deliberate breaks of those rules
were each caught. The page checked in Chromium. An export of a copy of
this machine's records (78 events, 7 keys, 2 waiting proofs) is 18 KB
and imports. Not released.
