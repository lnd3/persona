---
id: A022
title: Websites sign through the app - NIP-46 remote signing, and solemn.network's signing steps opened in the app
status: PLANNING
design: D001
project: P001
depends:
  - persona:A019
created: 2026-12-03
updated: 2026-12-03
---

## Context

The browser extension is discontinued (the user, 2026-12-03; [[A012]],
[[A020]]). Websites still need signatures from the key the app holds.
Chosen by the user on 2026-12-03, from the options discussed:

1. **The app is a NIP-46 remote signer ("bunker").** A site shows a
   `nostrconnect://` code, or you paste the app's `bunker://` address;
   requests travel encrypted (NIP-44) through a relay; the app asks
   "‹site› wants to sign as ‹identity›" and remembers per-site
   permissions ("always for this kind", "ask each time"). Works in any
   browser, nothing to install there, and existing Nostr web clients
   already speak it.
2. **solemn.network's own signing steps open in the app.** `/attest`
   and `/recovery` keep reading and looking things up; their signing
   step offers "Open in persona", which opens the app with the form
   filled in, and the app signs in its own window.

Rejected: web pages calling the app on `127.0.0.1` directly (Chrome's
Private Network Access is closing that, and it would put a web-facing
door on the app that holds the key).

**Limits to state:** the app must be running and online; each request
takes a relay round trip; the relay can't read requests but sees two
parties talking.

## Tasks

- [x] Cleanup first: v0.1.5 removes A020's native messaging host and
      unregisters it on every start; site and README no longer offer
      the extension
- [ ] NIP-46 in the app: bunker and nostrconnect connections,
      `connect`/`get_public_key`/`sign_event`/`nip44_*`, per-site
      permissions, approval in the app's window and tray notification
- [ ] Refuse `key_revoke`, `key_successor` (and, with [[A023]],
      delegations) for websites whatever is approved (from [[A020]])
- [ ] Choose the identity per site once the app holds several ([[A023]])
- [ ] Test against a real NIP-46 client library in a real browser
- [ ] "Open in persona" for `/attest` and `/recovery` (a `persona:` link
      or the launch link carrying the form), and solemn.network's pages
      accept a NIP-46 connection next to NIP-07

## Log

2026-12-03 — Filed after the user discontinued the extension and chose
NIP-46 plus "open in the app". Cleanup shipped first.
