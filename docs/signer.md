# The signer interface

persona can sign with a key it doesn't have, by asking another program
on the same computer. This page describes that interface. It is open:
any program may offer it. notevault (v0.3.22 and later) is the first
that does. persona is complete without one.

The rule behind it: **persona never gets the key.** The signer shows
the user what is asked, in its own window, and returns signatures.

## Calls

Every call is an HTTP `POST` with a JSON body to an address on this
computer. persona uses `http://127.0.0.1:8095` unless told otherwise
(`PERSONA_SIGNER`), refuses any address that isn't loopback, and
follows no redirects. It sends no `Origin` or `Sec-Fetch-*` header; a
signer should refuse requests that carry one, since browsers add them.

### Ask for access, once: `/v1/apps/request`

    {"name": "persona", "scope": "nostr"}

The signer asks the user, and answers when they have:

    {"token": "…", "app": "…"}

persona sends the token from then on as `Authorization: Bearer …`. It
should be good for the calls below and nothing else. persona waits a
little over 5 minutes.

### List the keys: `/v1/nostr/keys`

    {}

    {"keys": [{"pubkey": "<64 hex>", "name": "<the user's name for it>"}]}

When one entry holds several keys, name each `ENTRY / KEY`: persona then
calls it KEY, or uses the whole name if KEY is taken.

Only keys the user chose to offer to apps, and never a private key. It
must not ask the user: persona calls it every 10 seconds, so new keys
show up by themselves.

### Sign: `/v1/nostr/sign`

    {"pubkey": "<64 hex>", "events": [
      {"kind": 1, "created_at": 1700000000, "content": "…", "tags": []}]}

One to three unsigned Nostr events. The signer sets the public key and
works out each id itself ([NIP-01](https://github.com/nostr-protocol/nips/blob/master/01.md)),
so what the user sees is what gets signed, and signs all or none:

    {"events": [<the signed events, in the same order>]}

persona waits a little over 2 minutes. It uses a signature only if it
verifies, for the key it named, over exactly the event it asked for.

### Which computer signed: `/v1/nostr/signed`

Optional, for a signer whose keys are on several computers. When an
event by one of these keys wasn't made on this computer, persona warns.
It asks here which computer signed it, and says so in the warning. The
answer never removes a warning; only the user's does.

    {"pubkey": "<64 hex>", "ids": ["<event id>", …]}

    {"signed": [{"id": "…", "pubkey": "…", "at": <ms>, "device": "…",
      "device_name": "…", "this": true}]}

`ids` holds up to 500 events. Leave out those you don't know. `this` is
true for the computer that is asked. It must not ask the user: persona
calls it when it checks for warnings, and about once a minute while it
shows any. A signer without this call answers 404.

## Answers

An error has a JSON body, `{"error": "<words for the user>"}`.

| Code | Meaning | What persona does |
|---|---|---|
| 200 | done | |
| 400 | the request is wrong | shows the error |
| 401 | no access: no token, a wrong or revoked one | says to connect again |
| 403 | refused, by the user or a rule of theirs | says so; doesn't retry |
| 404 | no such key is offered | says to offer it |
| 408 | nobody answered in time | offers to try again |
| 409 | the key changed meanwhile | offers to try again |
| 423 | the signer is locked | says to unlock it |
| 429 | too many programs are waiting | says to answer them |

## What should always be asked about

A signer may let the user allow some kinds of event without asking.
These shouldn't be among them. They decide who may act for an identity,
or recover or replace it. All but the last are kind 3300, told apart by
the whole `claim_type` tag:

- `network.solemn.core.grant`, `…grant_accept`, `…grant_withdraw`
- `network.solemn.core.key_revoke`, `…key_successor`
- `network.solemn.core.recovery_guardian`, `…recovery_confirm`
- recovery shares: kind 3301

## What it doesn't do

- **Encrypt or decrypt.** Recovery shares, and websites that ask for
  encryption, need a key kept in persona.
- **Protect against malware running as you.** Such a program can ask in
  persona's name. The signer's window is the defence: read what it
  shows.
