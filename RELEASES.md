# persona release notes

Newest first. Each release is installed and updated through hearth.

## v0.1.21 — 2026-12-27

- Fixed: grants could show "not accepted" when a relay had refused to
  answer or didn't answer in time. They now say "couldn't check", and
  the app and the command line name the relays that didn't answer.
  `persona watch` and the check in the app do the same.
- Fixed: persona opened many connections to a relay at once, so some
  relays refused it. It now keeps one per relay, asks at most four
  things at a time, and leaves a relay that refuses alone for a minute.
- Fixed: something you published could be reported as sent when the
  connection dropped before the relay confirmed it. persona now sends
  it again, and says so if that fails too.
- Fixed: a relay hanging up at the wrong moment could crash the app.
- New: the app confirms when a key arrives from notevault, and when an
  identity has been moved there.
- New: keys in a notevault folder with a PIN work here. notevault asks
  for the folder's PIN each time. Needs notevault v0.3.24 or later on
  each computer; older versions don't offer those keys.

## v0.1.20 — 2026-12-27

- New since v0.1.18: when an identity kept in notevault signs something
  on another of your computers, the warning here names that computer and
  asks whether it was you. `persona watch` does the same. Only your
  answer removes a warning. The name can take a minute or more: your
  vault has to sync first.
- Fixed: a grant made on another computer now shows in the grants list
  by itself, without Refresh.
- Fixed: a key kept as an extra field of a notevault entry gets its own
  name here. "Work / Test" comes in as "test", not "work-test", and long
  names are no longer cut short as early. Keys already in your list keep
  their names. To rename one: in notevault, turn off "Apps may ask to
  sign with this key", take the key off the list here, and turn it on
  again.

## v0.1.19 — 2026-12-26

- New: when an identity kept in notevault signs something on another of
  your computers, the warning here names that computer and asks whether
  it was you. `persona watch` does the same. Only your answer removes a
  warning. The name can take a minute or more: your vault has to sync
  first. Needs notevault v0.3.22 or later on both computers.
- Fixed: a grant made on another computer now shows in the grants list
  by itself, without Refresh.
- Good to know: if no computer is named, notevault may not have synced
  yet, or someone else has the key. The how-to guide says what to do.

## v0.1.18 — 2026-12-26

- New: your identities' keys can be kept in notevault instead of in
  persona. Its vault syncs between your computers, so the same
  identities show in persona on each of them, with nothing to export
  or import. persona never gets those keys: it asks notevault to sign,
  and you approve or refuse there. Connect it under "Keys in notevault"
  in the options menu (⋮), or on the first page of a new computer.
  Needs notevault v0.3.22 or later.
- New: "Keep it in notevault…", under More, moves an identity you
  already have. persona's own copy is removed only after notevault has
  signed a test with that key. Back up your vault first: from then on
  the key is only there and in copies you made.
- New: `persona signer connect`, `keep` and `disconnect` do the same
  from the command line.
- New: the interface is open and described in docs/signer.md, so other
  programs can hold keys for persona too.
- Good to know: this is optional, and persona works as before without
  it. Recovery shares, and websites that ask for encryption, still need
  a key kept in persona. With one key on two computers, each still
  warns about grants made on the other.

## v0.1.17 — 2026-12-26

- Fixed: "Your devices" said another computer had this one's latest
  records when only cindertunnel there had received them. Now persona
  on that computer confirms it read them. Until it does, the app says
  so and what to check. Both computers need this version for that.
- Fixed: if the other computer doesn't take the records, you see why.
- Changed: "Share now" sends everything again and asks your other
  computers for theirs, so records you removed on one side come back.

## v0.1.16 — 2026-12-26

- New: a new computer can have its own key and ask the computer that
  holds your identity for a grant, so the identity's key never has to
  be copied. Make a new key and choose one on another device under
  "Under", or use "Ask another device for a grant…" for a key you
  already have.
- New: the request shows up on the other computer, with a notification.
  "Look at the grant…" opens the grant filled in, for you to sign or
  decline. Nothing is signed until you do. Compare the key shown on
  both computers first.
- New: the asking computer finds the grant and accepts it by itself
  once its key is unlocked, but only if it's what was asked for or
  less. Anything more waits for you.
- New: `persona devices ask`, `asks`, `give`, `decline`, `accept` and
  `unask` do the same from the command line.
- New: the how-to guide covers giving a new computer its own key.
- Good to know: requests travel with the records your devices share,
  through cindertunnel or a file. Both computers need this version;
  older ones ignore requests.

## v0.1.15 — 2026-12-26

- New: with cindertunnel on your computers, persona shares its records
  between them by itself. Turn it on under "Your devices" in the
  options menu (⋮) on each computer. One of them hosts the sharing and
  needs a cindertunnel license; the others don't. It's off until you
  turn it on.
- New: a computer that is off gets the records when it's back.
- New: choose keys to leave out, under "Your devices" or with
  `persona devices leave-out`. Their records then stay on this
  computer, and out of the file you save too.
- New: `persona devices share` turns sharing on and off from the
  command line, and says how it's going.
- As before, private keys are never shared, and a warning about a grant
  made elsewhere goes only when you say so on this computer.
- Good to know: only one persona can use a cindertunnel. If you run two
  on one computer (in Windows and in WSL, say), turn sharing on in one
  of them.

## v0.1.14 — 2026-12-24

- New: "Your devices" in the options menu (⋮). Save this computer's
  records to a file and read them on your other computers: which claims
  it signed, your names for keys, and timestamps still waiting. Private
  keys are never in the file, but it shows which keys belong together,
  so keep it private.
- New: a warning about a grant made elsewhere now names the device that
  says it made it, and asks whether it was you. The warning goes only
  when you say so on this computer.
- New: `persona devices` does the same on the command line, and
  `persona watch` names the device.
- New: timestamps another computer left waiting are finished here after
  a day, so they aren't lost with that computer.
- New: the how-to guide covers using persona on two computers.

## v0.1.13 — 2026-12-24

- Fixed: switching between keys in the app no longer shows the last
  key's grants and events under the new key's name while the relays
  answer. You see what was last known for that key, or that it's being
  fetched.
- Fixed: `persona ots upgrade` now says when a timestamp calendar
  couldn't be reached, instead of saying the timestamp isn't in a
  Bitcoin block yet.
- Changed: `persona ots upgrade` ends with an error when a timestamp
  couldn't be checked or published. One that is only waiting for a
  block is still not an error.
- Fixed: one slow timestamp calendar no longer holds up the others.

## v0.1.12 — 2026-12-23

- New: persona uses several Nostr relays instead of one, so a single
  relay going down or turning you away no longer stops it. Reads
  combine what every relay has; a publish counts when one relay takes
  it, with a warning if only one did.
- New: `persona relays` lists the relays in use and checks each.
  `persona relays sync` copies your claims and their Bitcoin proofs to
  the relays that lack them.
- New: choose the relays with the `PERSONA_RELAYS` setting (or
  `--relay`).
- Fixed: a relay that doesn't answer now costs a few seconds once,
  instead of slowing every request.
- Fixed: when no relay can be reached, persona says so, instead of
  reporting that nothing was found.

## v0.1.11 — 2026-12-21

- New: an options menu (⋮) at the top of the app, with "About
  persona": the version you're running and these release notes.
- New: the release notes also come with every download, next to the
  program.

## v0.1.10 — 2026-12-12

- New: where a key sits among your keys now comes only from the grants
  it holds. A key is shown once, under the key it acts for, with any
  other keys it also acts for named on the same line. Any key can sit
  under another, an identity included.
- New: `persona keys list` shows your keys as that same tree
  (`--local` lists them without asking the relays).
- New: when checking a release, rebuilds are grouped by the identity
  each rebuilder answers to.
- New: "New key under …" in the app, and a choice of where a new key
  goes, replace picking a kind of key.
- Fixed: on a computer with keys but no main key, commands now say so
  and name the keys to pick with `--as`, instead of saying there are
  no keys.
- Fixed: importing a key can no longer give it the wrong kind.

## v0.1.9 — 2026-12-11

- New: if a key is stolen, you can mark it compromised from a Bitcoin
  block on (`--since-block`). Everything it signed from that block on
  stops counting, your own claims included.
- New: `persona watch` lists what your keys signed on other computers
  and suggests that block. In the app, "Withdraw since a block…" does
  the same for a grant you gave.
- New: `persona release resign` signs releases again with a new key.
- New: export a key as text to keep in a password vault, still
  encrypted, and import it again, from the app or the command line.
- Changed: builds made from source without a version keep their keys
  in a separate `persona-dev` folder, apart from your real keys.
- Changed: a damaged key file now says it's damaged rather than that
  the passphrase is wrong.

## v0.1.8 — 2026-12-09

- New: actions a locked key would sign show as unavailable until you
  unlock it; unlocking shows its progress.
- New: a how-to guide: a publisher identity with build keys, connecting
  a website, linking a domain.
- Changed: persona now builds entirely from public source code, so
  anyone can rebuild and check a release.

## v0.1.7 — 2026-12-08

- New: the app is organised around your tree of keys: which key acts
  for which, with the key you're acting as always shown at the top.
- New: one dialog makes a key and its grant together.
- New: every signature names the key that makes it.

## v0.1.6 — 2026-12-08

Tagged but never published; its changes reached users in v0.1.7.

- New: several identities and keys in one app, each with its own
  passphrase if you like.
- New: grants: one key can let another act for it, for named purposes
  and a limited time, and withdraw that later.
- New: websites can ask the app to sign (remote signing), approved in
  the app, so your key never enters the browser.
- New: new keys are made from your own mouse movement or typing, mixed
  with the computer's randomness.
- New: when checking a release you can ask for signatures from several
  creators.

## v0.1.5 — 2026-12-03

- Removed: the browser extension bridge added in v0.1.4. The app
  removes its registration from your browsers when it starts.
- New: release files name where their source code is.

## v0.1.4 — 2026-12-02

- New: the persona browser extension could sign with the app's key.
  (Withdrawn in v0.1.5.)

## v0.1.3 — 2026-12-02

- New: creators can sign their releases (`persona release sign`), and
  anyone can check a download (`persona release verify`, or "Verify a
  download" in the app). A check can show that files match what was
  signed; it can't show that the source is safe.

## v0.1.2 — 2026-12-01

- New: `persona attest build` can name a release's creator and hash a
  folder of rebuilt files.

## v0.1.1 — 2026-12-01

- Changed: claim names now start with `network.solemn.core.`. Claims
  made with v0.1.0 use the old names.

## v0.1.0 — 2026-12-01

The first release.

- A key of your own as your identity: sign and verify claims about
  people and things.
- Trust worked out from your own point of view, never as one global
  score.
- Recovery through guardians you choose, and key revocation and moving
  to a new key, ordered by Bitcoin timestamps.
- A local app in your browser with a tray icon, and a watch that warns
  you about claims made about your key that you didn't make.
