---
id: A026
title: Own devices share records through cindertunnel (D006 stage 2)
status: DONE
design: D006
project: P001
created: 2026-12-25
updated: 2026-12-26
---

## Context

[[D006]] stage 2: the records of [[A025]] travel between the owner's
devices by themselves. The user started it 2026-12-25, after pushing
v0.1.14.

## Decisions made here

- **All records on every change, not a list of additions.** 18 KB
  today, cut into items under cindertunnel's 256 KiB that each stand
  alone. Nothing more is queued for a device until it has fetched the
  last ones. A device that turns sharing on asks the others for theirs.
- **The hosting device is the user's choice,** and only it asks for
  `host:` and `attach:`; the others ask for `devices:read` and
  `use:persona`.
- **The signed My devices chain is checked here** (`internal/tunnel`,
  tested against a chain made by cinder's own code). An operation it
  doesn't know makes it refuse. Which friend reaches which device is
  still cindertunnel's word.
- **The group is held to** from when sharing is turned on; another one
  stops it until the user turns it on again.
- **A device speaks only for itself:** records are tied to the My
  devices id they came from. A name that differs from the one there is
  shown with both.
- **Limits for what now arrives unasked:** 3 persona installations per
  device, 2000 waiting proofs in all.
- **An unknown friend's items wait an hour** (perhaps a new device),
  then go.
- **While off, persona never contacts cindertunnel.** While on, a round
  every minute.
- `PERSONA_CINDERTUNNEL` names another address, mainly for tests.

## Tasks

- [x] `internal/tunnel`: client, chain check; `tunneltest`, a stand-in
- [x] `internal/devices/share.go`: Sharer, leaving keys out
- [x] The app ("Your devices"), `persona devices share`, `leave-out`,
      `share-key`
- [x] Tried with two real cindertunnels and a local cinder server
- [x] docs/how-to.md, recipe 5
- [ ] Try it on two real computers, with a license: the user, with a
      dev release

## Log

2026-12-25 — Built. Checked with two real cindertunnels (built from
cinder e64d9db with its own test flag for no license; the sibling relay
address patched for a local server): pairing, sharing both ways, a
device that was off, removal from My devices, revoking the app, and the
"needs a license" refusal from a normal build. A real license, its
lapse and two real networks weren't tried; the lapse only against the
stand-in. The page checked in Chromium. Breaking seven safety rules in
turn was caught each time, one only after adding a test for it.

2026-12-26 — Committed; in v0.1.15, tagged for the dev channel.

2026-12-26 — First use on real computers (v0.1.16): the app said the
other device "has this device's latest records" when only cindertunnel
there had them; its persona hadn't answered two requests (why is still
to be found on that computer). Changed: persona confirms what it read
with a receipt (`Records.receipt`, `persona_got`; older personas skip
the first and are never sent the second), and until then the app says
it isn't confirmed. "Share now" sends everything again and asks for the
others' records, so ones removed on either side come back. In v0.1.17,
tagged for the dev channel.
