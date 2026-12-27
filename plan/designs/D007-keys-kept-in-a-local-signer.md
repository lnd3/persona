---
id: D007
title: An identity's key can live in a local signer (notevault first) - optional, over an open interface
status: IN_PROGRESS
project: P001
created: 2026-12-26
updated: 2026-12-26
description: "The user wants the same identities usable on every own computer without export and import. Instead of persona syncing private keys, a key can live in a separate signer on the computer, notevault first: its vault already syncs encrypted between devices. persona lists the signer's keys next to its own and asks it to sign; it never gets the key. persona is MIT open source and stays complete without any signer."
---

## Problem

The user, 2026-12-26: "The idea I had was to be able to share identities
across owned devices and use them transparently on both machines so I
don't need to export/import new identities."

[[D006]] doesn't do that. It shares records, and gives each device its
own key and a grant. Trying it on two computers showed that this isn't
what the user expected or wants day to day.

Then: "We could use notevault for storage though", and: "persona is open
source now under mit license, so it still has to work without notevault,
but I would definitely use it only with notevault for sharing since this
method seems to be an alternative approach which is arguably worse."

## Rules

1. **persona is complete without a signer.** Making, unlocking, using,
   exporting and importing keys stays as it is. With no signer on the
   computer nothing is missing, broken or advertised at every turn.
2. **An open interface, not notevault's.** The interface is documented
   in this repo, so anyone can write a signer. persona imports no
   notevault code: notevault's repo is private, and a public MIT program
   must build from public sources.
3. **persona never receives a key from a signer,** only public keys and
   signatures.
4. **persona checks what comes back:** the event is the one it asked
   for, unchanged, and the signature verifies for the key it named.
5. **No second key sync.** persona doesn't get its own way of copying
   private keys between devices.

## Proposal

### 1. In persona

- **Each identity says where its key lives:** in persona (as now) or in
  the signer. The user chooses per identity.
- **The signer's identities show up by themselves,** once persona is
  allowed there. On a second computer with the same vault that is the
  only step: allow persona once.
- **"Keep in notevault"** on an existing identity: the user moves the
  key with the existing encrypted text export, or a direct hand-over if
  the signer offers one. The local file is removed only after the signer
  has signed a test message with that key, and only on the user's word.
- **Unlocking is the signer's.** While it's locked, the identity shows
  "Unlock notevault". persona never sees or asks for that passphrase.
- **Local state stays local:** the watch list and timestamp proofs of a
  signer's key live in persona's folder, as for any other key, but with
  no keystore beside them.
- **Two keys with one name** (`main` on both computers): the public key
  tells them apart, and the signer's gets the signer's name added.
- **The command line** does the same with `--as`. It waits for the
  answer in the signer's window and says so.

### 2. The interface

HTTP on this computer only, with a token the user grants in the signer.
notevault already gives quorumwallet access this way (`/v1/apps/request`,
its A015), so this replaces the socket and pipe in its draft D007.

| Call | Answer |
|---|---|
| ask for access (name, scope) | a token, once the user allows it |
| list keys | public key and name of each key offered to apps |
| sign (public key, unsigned event) | the signed event, or refused / locked / no answer |

- The signer computes the event id itself, so what the user sees is
  what gets signed.
- It names no other operation. NIP-44 (encrypt, decrypt) comes later;
  until then **recovery shares and websites that ask for encryption need
  a key kept in persona**, and the app says so.

### 3. What asks for approval

The signer decides, and shows it in its own window. Recommended, from
notevault's D007: grants, withdrawals, revocations and key moves ask
every time; ordinary attestations at most an hour; website logins may be
always allowed.

A grant is up to three signatures in persona (grant, acceptance, and a
withdrawal of what it replaces), so the signer should be able to show a
short batch as one question. To settle with notevault.

### 4. What stays in persona

**Build and agent keys** stay local files: builds run unattended, on
machines with no vault. The signer is for identities a person uses.

## What it protects, and what it doesn't

- The key is no longer in persona's memory or folder, so a flaw in
  persona can't leak it.
- **A stolen computer is still a risk** if someone gets into the vault
  there. Removing it from the vault stops later syncing; it doesn't take
  back keys it already has. Then the identity must be replaced
  ([[D002]], [[D004]]).
- One device can't be cut off alone, since all use the same key. Whoever
  wants that uses a key per device and a grant ([[D006]] stage 3).
- Malware running as the user can ask the signer in persona's name. The
  signer's own window for weighty requests is the defence.

## What happens to D006

- The code stays, off by default: it serves people without notevault,
  and those who want one key per device. No new features there.
- **The watch still matters.** With one key on two computers, each
  persona sees the other's grants as made elsewhere. Without D006 sharing
  the warning can't name the device. See Open.

## Alternatives considered

- **persona syncs its own encrypted keystores** over cindertunnel.
  Suggested first, dropped: it duplicates what notevault does, without
  its device removal, and widens what persona has to get right.
- **notevault only stores the file and gives it back to persona.** Less
  work, but the key ends up in two programs, and notevault's D007 rejects
  handing out secrets it stores for apps.
- **Sign over NIP-46 on another computer.** The key stays on one
  machine, but that machine must be on and unlocked.

## Open

1. **Naming the device in the watch.** Approved by the user 2026-12-26: the signer keeps, per
   device, the ids of events it signed, synced with the vault, and
   persona may read them. [[D006]]'s rule stands: that names the device,
   and only the user's answer clears the warning.
2. **Batches** (section 3).
3. **NIP-44**, and with it recovery shares.
4. **Finding the signer:** notevault's address by default, a setting for
   another one.

## Stages

Each waits for the user's go-ahead.

1. notevault: Nostr keys in the vault, the three calls (its D007).
2. persona: a signer behind the places that sign today (`identity.Persona`
   is passed by value with its private key; it becomes an interface),
   with a stand-in signer in the tests. No visible change.
3. persona: the signer's identities in the app and on the command line,
   "Keep in notevault", the interface documented in `docs/`.
4. The watch names the device (Open 1).

## Log

2026-12-26 — Written after the user tried [[D006]] on two computers and
found it isn't what they meant. Design only. Read against notevault's
D007 (a draft from 2026-12-07, waiting on the user) and its app access
code; nothing tried yet.

2026-12-26 — notevault has started (its A019) and accepted the HTTP
interface and batches of up to three events. The user approved Open 1.
Sent through notevault's I005, with the exact claim types that must ask
every time: its D007 named `delegation` and `revocation`, which
persona's events don't use, so they would have been allowed for an hour.

2026-12-26 — notevault's part is built and tagged (v0.3.22). The user
started persona's: stages 2 and 3 are built in [[A028]], not committed.
Batches (Open 2) turned out narrower than hoped: a request names one
key, so a grant and its acceptance by another own key are two questions.

2026-12-26 — v0.1.18 has stages 2 and 3. Stage 4 (Open 1) is built in
[[A028]], not committed. The stages are then all built; batches and
NIP-44 stay open.

2026-12-27 — Stages 2 to 4 work on the user's two computers (v0.1.19;
[[A028]] done). Open: batches and NIP-44. Next, the user's own
identities move into notevault; build keys stay where the builds run.
