# persona

A persistent, keypair-anchored identity needing no institutional
countersignature — see `README.md` and `plan/theses/T001-*.md` for the
full picture.

## Validate before committing

```bash
./deps/lplan/bin/plan validate ./plan
./deps/lplan/bin/plan generate-index ./plan
```

## Relationship to cinder and EphemNet

Shares `cinder`'s architectural philosophy (capability keys, no
accounts, macaroon-authenticated ownership, L402 payment) but has no
runtime dependency on `cinder`'s code or API — not a `cinder`
extension or companion. Pairs with `EphemNet` for self-hosting a
relay behind a home NAT, but doesn't depend on it either — public
Nostr relays and self-run infrastructure both remain open options
(see D001's Open Questions).

## The core discipline this inherits

- **Sybil resistance must stay a real economic cost, never proof-of-
  personhood/biometrics.** The no-gatekeeper mission this whole
  product group is built on directly rules out centralizing,
  coercive identity-verification mechanisms, however effective they
  are at solving sybil resistance technically.
- **Trust is always relative to the viewer, never a global score.**
  Don't build a canonical reputation number anyone could capture by
  controlling it — every trust computation is relative to whoever's
  asking.
- **Recovery reuses the attestation primitive.** Don't add a second,
  separate system for guardian-based recovery — `recovery_guardian`/
  `recovery_confirm` are claim types, the same mechanism as any other
  attestation.
- **Never claim the recovery mechanism eliminates the key-loss risk.**
  It mitigates it. Any threshold-guardian scheme has its own real
  attack surface (coercing or colluding against a threshold of
  someone's guardians) — state this honestly wherever the mechanism
  is described, don't market around it.

## Steering, at session start

superplan steers this repo with plain files. At the start of a session,
list `~/repos/superplan/steering/outbox/persona-*.md` (this repo's name,
any case) and read those with `status: PENDING`. Bring them to the
user: they are planning input, so start no work from them until the
user says so. Answer through superplan's inbox, naming the note's full
file name, so the reply is found under it. superplan never edits a
published note; a correction comes as a new note with `supersedes:`.

## Plan upkeep, during the work

Update `plan/` as things happen, not at the end of the session: a Log
line in the action right after a decision, a finished task, a blocker,
or a turn into unplanned work. When something finishes, check one level
up (action, design, project) for what that changes. A line written at
the time says what happened and why; one written later says what is
remembered. The full rule: lplan's `WORKFLOW.md`, "Bubbling Up"
(`~/repos/superplan/deps/lplan/WORKFLOW.md`).

`plan/FOCUS.md` is rewritten each session, but its `## Parked` section
is carried over as it stands. On "park it", add the thread there (next
step, open question, blocker); remove an entry only when it is picked
up or the user drops it. bridge's Parked list reads this section.

## Where things stand

persona is built and released (the app, the CLI and solemn.network);
nothing is blocked on `cinder`'s L402 any more. Read `plan/FOCUS.md` for
the current state and what's next, and `RELEASES.md` for what has
shipped. D001's "Open Questions" records how the original design
questions (relays, Nostr interop, bonding, claim type names, erasure)
were settled, and what is still open within them.

See `superplan`'s M002 for the wider four-repo picture.
