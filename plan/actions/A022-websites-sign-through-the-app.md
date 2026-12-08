---
id: A022
title: Websites sign through the app - NIP-46 remote signing, and solemn.network's signing steps opened in the app
status: IN_PROGRESS
design: D001
project: P001
depends:
  - persona:A019
created: 2026-12-03
updated: 2026-12-08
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
- [x] NIP-46 in the app: bunker and nostrconnect connections,
      `connect`/`get_public_key`/`sign_event`/`nip44_*`/`nip04_*`/`ping`/
      `switch_relays`, per-site permissions, approval in the app's window
      and tray notification (`internal/bunker`, `internal/webui/sites.go`)
- [x] Refuse `key_revoke`, `key_successor` and grants for websites
      whatever is approved; kind 3300 asked about every time
- [x] Identity per site: each connection signs as the key that was
      acting when it was made
- [x] Test against a real NIP-46 client library in a real browser
      (nostr-tools 2.26 BunkerSigner in Chromium, local relay)
- [x] The app's own release with this (v0.1.6; v0.1.7 is the one on hearth)
- [x] solemn.network's pages accept a NIP-46 connection next to NIP-07
- [ ] "Open in persona" for `/attest` and `/recovery`: probably not
      needed once those pages speak NIP-46 (the app then signs their
      steps); the user to decide

## Log

2026-12-03 — Filed after the user discontinued the extension and chose
NIP-46 plus "open in the app". Cleanup shipped first.

2026-12-08 — NIP-46 in the app.
- **Design:** one transport key per connection (a website never sees
  another's channel; disconnecting ends it). bunker:// carries a
  one-time secret, compared in constant time; the first site to
  connect with it is bound and nobody else is answered at all, not even
  with an error. nostrconnect:// binds the site in the pasted URI and
  answers with its secret; permissions the URI asks for are not
  granted. Requests older than 2 minutes, replays and other keys'
  events are ignored. Connections are kept in `bunker.json` (0600) next
  to the keystore; transport keys are stored unencrypted there. They can
  read and answer a site's traffic, not sign as you.
- **Approval:** every request waits in the app (a banner that stays on
  screen, a tab-title count, a tray notification) unless "always" was
  given for that event kind (or nip44/nip04) on that connection; up to 2
  minutes, then refused. A locked key holds even "always" requests
  until unlocked. Kind 3300 is never "always" and carries a warning
  (recovery guardians named). A site's own name (nostrconnect) is marked
  as such. Refused outright: key_revoke, key_successor, grant,
  grant_accept, grant_withdraw, kind 24133.
- **Not used:** go-nostr's DynamicSigner. It doesn't check the connect
  secret, its approval hook can't wait for the user, it forgets the
  secret after connect, and its get_relays would crash (inverted nil
  check). Only its `nip46.Session` encryption is reused.
- **Tests:** `internal/bunker` (connect, secrets, binding, replays,
  approval paths, locked key, refusals, encryption, nostrconnect,
  disconnect), mutation-checked: 11 rules, all caught. The webui test
  drives it through the endpoints.
- **Real client:** nostr-tools 2.26's BunkerSigner, bundled, in Chromium
  against the running app and a local relay. Both connection kinds
  work; approve "always", then the next note signs in about 12 ms
  without asking; a key revocation is refused; nip44 works both ways;
  a rejection reaches the site; while locked, approving is disabled
  until unlock; after disconnecting, the site gets no answer. A site's
  `<b>` shows as text. No page errors.
- **The limit:** the app must be running, online and (to sign)
  unlocked; it still locks after 5 idle minutes.

2026-12-08 — solemn.network's pages sign through the app.
- **How:** `site/signer.js`, one module /attest, /recovery and
  /try-signer share, mounted as a "Who signs" card. "Connect the
  persona app" shows a nostrconnect:// code (relays nos.lol and
  relay.primal.net) to paste into the app's Websites view; "Other ways
  to sign" takes a bunker:// address from the app, or a NIP-07
  extension if one is loaded. The app connection (a transport key for
  this channel only, not the user's key) is kept in localStorage so it
  carries across the pages and reloads; Disconnect forgets it.
  persona-web serves `/signer.js` (no wisp view, it isn't a page).
- **Tested** in Chromium, the site served locally by persona-web,
  against the running app: nostrconnect over the public relays
  (connect, get_public_key, a note signed after "Sign once" and
  verified in the page); the connection restored on /attest after
  navigating, and a rejected kind 3300 reaching the page as an error;
  Disconnect clears it; bunker:// through the app's relay, kept across
  a reload, signs. No page errors (only the site's missing favicon); no
  overflow on a 390 px phone. relay.damus.io answered 503 during the
  first run, so it was swapped for relay.primal.net.
- **"Open in persona":** not built; these pages now get the app's
  signature directly. Left for the user to confirm.
