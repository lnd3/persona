---
id: A027
title: A new device's own key and grant in one step (D006 stage 3)
status: DONE
design: D006
project: P001
created: 2026-12-26
updated: 2026-12-26
---

## Context

[[D006]] stage 3: a new computer makes its own key and asks the computer
that holds the identity for a grant, so the identity's key isn't copied.
The user started it 2026-12-26, after v0.1.15.

## Decisions made here

- **The request travels in the records** ([[A025]], [[A026]]), so it
  works through cindertunnel and through a file, and v0.1.14 and v0.1.15
  skip it. A device that updates asks for the others' records again, or
  it would miss a request sent before.
- **The answer is the grant itself, on the relays.** No second channel,
  and nothing the asking device has to believe.
- **A request signs nothing.** The user looks at it on the device that
  holds the key, in the ordinary grant dialog, with the asking key's
  npub to compare: the asking device may be the hacked one.
- **The asking device accepts by itself only what it asked for, or
  less:** same two keys, no other permission, no longer. Anything else
  waits for the user.
- **An answer is told from an earlier grant by time:** accepted since
  the request was made (one clock), or, not yet accepted, dated at most
  an hour before it (two clocks). The first version used the hour for
  both, and a second request soon after a first was closed at once;
  found in the browser run.
- **A request is named by its device and its id,** since every device
  sees the others' requests and could copy an id.
- **Declining is told to the asking device** but only shown there: it's
  another device's word.
- **The relays are asked every minute for half an hour, then every ten
  minutes,** and at once when records come in or a key is unlocked.

## Tasks

- [x] `internal/devices/request.go`: the request, its checks, answers
- [x] The app: "New key" under a key on another device, "Ask another
      device for a grant", the request with "Look at the grant…" and
      "Decline", a tray notification
- [x] `persona devices ask`, `asks`, `give`, `decline`, `accept`, `unask`
- [x] docs/how-to.md, recipe 5
- [ ] Try it on two real computers: the user, with a dev release

## Log

2026-12-26 — Built. Tests cover the file, the stand-in cindertunnel with
the app's own loop, and the command line; ten deliberate breaks of the
rules above were each caught, one only after adding a test for it. Two
real personas with a local relay driven through the page in Chromium.
Not tried: a real cindertunnel (stage 2's transport is unchanged) and
two real computers.

2026-12-26 — Committed; in v0.1.16, tagged for the dev channel.
