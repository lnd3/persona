---
id: A028
title: Sign with keys kept in a local signer, notevault first (D007 stages 2 and 3)
status: DONE
design: D007
project: P001
created: 2026-12-26
updated: 2026-12-27
---

## Context

[[D007]]: the user wants the same identities on every own computer
without export and import. notevault built its side the same day (its
A019, v0.3.22; superplan I072 describes the interface). The user:
"yes, start persona's side, stop before committing".

## What it does

- `identity.Persona` signs through `Persona.Sign`, with its own key or a
  `Signer`. What a signer returns is used only if it verifies over
  exactly the event asked for.
- `internal/signer`: the client. Loopback only, no redirects.
- `internal/keyring/insigner.go`: such a key has a folder like any other,
  with `signer-key.json` instead of a keystore. A keystore there wins.
- The app: "Keys in notevault" under ⋮ and on the first page; offered
  keys appear by themselves; "Keep it in notevault…" under More.
- The command line: `persona signer`, `connect`, `disconnect`, `keep`.
- `docs/signer.md`, and recipe 6 in `docs/how-to.md`.

## Decisions made while building

- **Removing persona's copy** needs that key unlocked here and a test
  signature by the signer. The public key remembered beside a keystore
  could be out of date, and then the wrong key would be removed.
- **A grant asked for from another device isn't accepted by itself** for
  such a key: the signer would ask the user again and again.
- **Websites:** persona asks first, since the signer can't name the site.
- **`migrate`** refuses such a key and says how to do it by hand.

## Tasks

- [x] Signing through an interface; the client; the stand-in signer
- [x] The app, the command line, the documents
- [x] Tried against the real notevault in a browser, with test keys
- [x] The user tries it on two real computers
- [x] D007 stage 4: the watch names the device (`/v1/nostr/signed`)

## Log

2026-12-26 — Built, not committed. Run in Chromium against notevault
built from its v0.3.23 source with a throwaway vault, and a local relay:
connect, a key appearing, publishing, a grant refused and then given, a
second persona with the same identity, and `main` moved from persona's
own export. notevault asks about a grant every time and offers no hour.
One key per request means a grant between two own identities in the
signer is two questions, not the one I005 hoped for.

2026-12-26 — The user: "yes, commit, prepare and tag v0.1.18", for the dev
channel. Committed; in v0.1.18.

2026-12-26 — The user: "pushed, start D007 stage 4". Built, not
committed. persona asks the signer about the events it warns about, by
keys the signer offers, at each check and once a minute; the names are
kept in `devices/signer.json`, so they show while it's locked. They only
name: the user's answer clears a warning, as in [[D006]], and an event
nobody names can't be answered away. Tried with two notevaults on one
vault synced through a folder, the second under the host name mini1,
each with its own persona: the grant made on "mini1" was first unnamed,
then named when the vault had synced. The switch that offers a key to
apps syncs too, so it's turned on once.

2026-12-26 — The user: "yes, commit, prepare and tag v0.1.19". Stage 4 is
committed; in v0.1.19. Left: the user's try on two real computers.

2026-12-26 — The user published v0.1.18 publicly, not on the dev channel,
and says it seems to work as the older public release did. v0.1.19 goes
to the dev channel.

2026-12-27 — The user tried v0.1.19 and stopped before signing: keys kept
as extra fields of one notevault entry came in as "test1-test2" and
"persona-test-identitie" (from "Test1 / Test2", "Persona Test Identities
/ Test3"). persona now uses the key's own name, the whole one only if
that's taken, and cuts at 32 characters, not 22. Also
confusing: the prompt in notevault shows the permission's raw name,
org.cinderapps.hearth.software.release, which reads as if it signed for
that organisation. Asked for plain words there, in notevault's I006.

2026-12-27 — The user, on the PC and mini1: "The test worked", and "Once
I got the workflow, it's very intuitive." The test keys are off
persona's list, still in notevault. The name fix is in v0.1.20. Done.

2026-12-27 — The user published v0.1.20 and moved `cinderapps` into
notevault. It worked, but persona didn't say so; and the key wasn't
found while it lay in a folder with a PIN. persona now confirms a key
that came from notevault, and a finished move, in a box that stays until
it's closed. notevault leaves out PIN folders on purpose (its
`NostrKeys`), even while they're open, and tells nobody; persona now
says it where it says a key isn't offered. Tried in Chromium against the
real notevault with a PIN folder. The user: "yes, commit and add the note
to notevault's inbox". Asked there, in its I007: to
offer such keys and ask for the folder's PIN when signing.
