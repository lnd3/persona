---
id: A029
title: One connection per relay, and an unanswered query is never "nothing found"
status: IN_PROGRESS
design: D005
project: P001
created: 2026-12-27
updated: 2026-12-27
---

## Context

superplan passed on (persona-info-20261227T100000Z) that every grant in
the app on the user's main computer showed "not accepted". All the live
grants are accepted on the relays. The app's log there had
relay.nostr.wirednet.jp refusing persona for "repeated reconnects
(60/60 in 60s)" and "accumulated processing cost".

## What was wrong

- With no connection open, every lookup opened its own: 18 at once made
  18. It may have played a part in nos.lol's block ([[D005]]); not proven.
- go-nostr's `QuerySync` returns no error for a query that was refused,
  cut off or not answered in time. persona took that for "nothing
  there": "not accepted", and in the worst case a watch that found
  "nothing unexpected" without an answer from any relay.
- go-nostr's `Publish` returns no error when the connection drops before
  the relay's OK, so persona counted it as sent.
- Its connection code races with itself when a relay hangs up (found by
  the race detector), and could crash the app.
- The app asked for the same grantor's claims once per key, and the
  watch asked key by key within one 20 s limit.

## What it does now

- `internal/relays/link.go`: a small connection of our own, in place of
  go-nostr's. `conn.go`: one per relay, shared; at most 4 queries at
  once on each; a relay that refuses or goes silent isn't asked again
  for a minute; an old connection that died is replaced at once.
- A query ends well only with the relay's EOSE.
- `relays.Track` names the relays that didn't answer. The app shows
  "couldn't check" instead of "not accepted" then, and it and the
  command line name the relays; the watch does too.
- `grant.Once`: each lookup once per request, side by side.

go-nostr's connection is still used for websites' signing requests
(`internal/webui/sites.go`) and in `internal/attestation` and
`internal/trust`.

## Tasks

- [x] Connection, queries, publishing; the app, watch and command line
- [x] Tests against a relay that refuses, hangs up, goes silent
- [x] Live: 17 keys' grants in 6.5 s, all four relays answering
- [ ] The user runs it for a day: no "refuses queries" in `persona.log`

## Log

2026-12-27 — The user: "yes, do all three, stop before committing" (this,
and the smaller parts below). Built, then committed and tagged v0.1.21
on the user's word the same day.

Also done with it: the "not in a folder with a PIN" texts are gone, since
notevault v0.3.24 offers such keys ([[A028]]; tried against it in a
browser: a wrong PIN, then the right one); a test holds the JSON that
hearth reads from `persona grant check`; lplan is at 0c12b70.

2026-12-27 — Published; running on the user's main computer since 17:48.
Grants show accepted, no refusals in the log by 18:23. After the user's
`relays sync`, nos.lol still lacks four events (the tradeflow-builds grant,
its acceptance, and two more, probably their Bitcoin proofs); the other
three relays lack nothing. The sync had run in WSL,
whose keyring lacks `cinderapps` and `tradeflow-builds`: its 26 copies
were kept. The user's sync on
Windows then copied the last four.
