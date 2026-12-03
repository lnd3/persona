---
id: A020
title: Extension ↔ installed app signing bridge (one key, not two)
status: CANCELLED
design: D001
project: P001
depends:
  - persona:A019
created: 2026-12-01
updated: 2026-12-03
---

## Context

Operator decision via [[I003]] (2026-12-01): the installed app
([[A019]]) holds the raw key; the NIP-07 extension ([[A012]]) stays
network-free and asks the app to sign. One key, not two.

## Decisions made here

- **A012's custody boundary is the invariant:** no page ever sees raw
  key material, and the extension still gets no general network
  permission.
- **The real fork, persona's to design:**
  - **Native messaging** (`chrome.runtime.connectNative` /
    Firefox's equivalent): the browser launches/talks to a host the
    app registers. No open port, browser-enforced caller identity
    (extension ID allowlist in the host manifest). Cost: per-browser,
    per-OS manifest installation, which hearth's installer would have
    to do.
  - **Loopback endpoint with a pairing step:** the app listens on
    127.0.0.1, the extension pairs once (user confirms a code in the
    app's UI) and holds a pairing secret. Simpler to install, but any
    local process can knock on the port, so the pairing and per-request
    auth carry the whole security weight.
  - **Decided 2026-12-02: native messaging.** See "How the bridge
    works" below.
- **Why native messaging (2026-12-02):**
  - **It keeps A012's invariant.** The extension only gains the
    `nativeMessaging` permission. A loopback bridge would need a
    `http://127.0.0.1/*` host permission, which is network access.
  - **The browser checks the caller.** Only an extension ID listed in
    the host manifest can start the host. A loopback port answers any
    local process, so a pairing secret would carry all the weight.
  - **No new trust boundary.** The host talks to the running app
    through the owner file `persona open|quit` already use (`ui.json`,
    readable only by this user, the same as the keystore). Anything
    running as the user can already read the keystore file, so neither
    option protects against same-user malware; the bridge doesn't claim
    to.
  - **The install cost is small.** The app writes the host manifest
    itself on every start: per-user browser folders on Linux and macOS,
    `HKCU` registry keys on Windows, no admin rights and nothing for
    hearth to do. The path in the manifest is the running executable,
    so it follows hearth updates (hearth restarts the app on update).
- **How the bridge works:**
  - The host is the same `persona` binary. The browser starts it with
    the extension's origin as its first argument
    (`chrome-extension://ID/`), and it speaks the native messaging
    framing (4-byte length, JSON) on stdin and stdout.
  - Requests: `state` (is the app running and unlocked, which key),
    `getPublicKey`, `signEvent`, and `open` (a one-time launch link
    the extension opens in a tab, so the user can unlock).
  - **The extension's approval popup still confirms every request**
    (A012's rule: no silent signing). The app has to be unlocked; the
    passphrase is never sent through the bridge.
  - **The app refuses `network.solemn.core.key_revoke` and
    `key_successor` claims from the bridge.** No website needs them,
    and one misclick in a popup would give the identity away. The app's
    own UI and the CLI still sign them. Recovery guardian claims stay
    allowed (solemn.network/recovery uses them), and the popup warns.
  - The app lists what it signed through the bridge, with the origin.
  - If the app isn't running, the popup says to start it. The host
    doesn't start the app itself (a browser-launched child process is
    killed with the host on some platforms).
- **Stable extension ID:** the manifest gets a `key`, so an unpacked
  install has the same ID everywhere and the host manifest can list it.
  A store listing gets its own ID, added to the list then.
- **Fallback while the app is absent:** the extension's own keystore
  (A012) keeps working; migrating an existing extension key into the
  app is part of this action.

## Tasks

- [x] Pick native messaging vs. loopback pairing (write up why)
- [x] App side: host exposing `getPublicKey` and `signEvent` (`nip44`
      once the extension has it), the extension's popup confirming as
      in A012; the app refuses key-lifecycle claims and lists what it
      signed
- [x] Extension side: route NIP-07 calls to the app when it's there
- [ ] Key migration: extension key → app keystore, then extension
      stops holding it
- [x] Real browser test (Chromium, as A012 Stage 1 was verified)
- [ ] Ship: the next app release (the host) and an extension release
      (v0.3.0 zip) together; check on Windows and macOS (registry and
      per-user manifest paths are only cross-compiled so far)
- [ ] Firefox: `allowed_extensions` in its own manifest, once A012's
      Firefox port exists

## Log

2026-12-01 — Filed from [[I003]]. Depends on [[A019]]'s skeleton.

2026-12-02 — **Decided native messaging and built the bridge.** Decision and
reasons are above.
- **App (Go):**
  - `internal/bridge` holds the framing (4-byte length + JSON, 1 MiB
    cap), the host loop and the refusal of `key_revoke` and
    `key_successor` claims.
  - It also writes the manifest: per-user browser folders on Linux and
    macOS, and only for browsers that are installed; `HKCU` keys on
    Windows.
  - `persona` started with a `chrome-extension://` origin runs the host.
    The host reaches the app through owner-key endpoints
    `/owner/bridge/state|sign`, which refuse any request with an Origin.
  - The app registers the host on every start (`PERSONA_NO_BRIDGE=1`
    skips it) and lists what it signed, with the site, on its page.
  - `persona bridge register|unregister`.
- **Extension (v0.3.0):**
  - the `nativeMessaging` permission, and a manifest `key` for the
    stable ID `flahoompkjacglnpcajdnnhggnmngmmd` (the RSA private key is
    kept outside the repo, in `~/.config/persona-extension-key/` on the
    build machine);
  - the popup offers "persona app" with its lock state and an "Open
    persona to unlock" button;
  - it warns on revocation, successor and guardian claims;
  - the toolbar popup shows the app's status.
  - **Fixed on the way:** the approval popup put page-supplied event
    content into `innerHTML` unescaped (markup injection into the popup,
    though no script, given the extension's CSP). Everything a page
    supplies is escaped now.
- **Tests:**
  - framing, the host loop, refusals, origins and manifest folders;
  - a full-chain test: framed request → host → owner HTTP → a real
    listening app → signed event that verifies; locked, no key, refused,
    and Origin-carrying requests rejected;
  - mutation-checked (dropping the refusal or the no-Origin rule fails
    tests).
- **Real Chromium** (Playwright, headless, unpacked extension,
  throwaway key, host manifest in the profile):
  - the extension loads with the stable ID;
  - app locked → clear error; unlocked in the app → approve signs with
    the app's key, and the signature verifies;
  - getPublicKey returns the app's key;
  - a key_revoke claim is warned and refused by the app;
  - a guardian claim is warned;
  - the app's page lists the signature with the site;
  - no page errors.
  - A real popup bug (it cleared its own error after a failed approve)
    was found and fixed.

2026-12-03 — **Cancelled: the browser extension is discontinued** (the
user). It was never part of what hearth installs, only an unpacked zip
loaded by hand. Websites will reach the app's key through NIP-46
remote signing instead, and solemn.network's own signing steps will
open in the app ([[A022]]).
- v0.1.4 shipped the native messaging host and registered it in
  browsers on every start. v0.1.5 removes the host, the `bridge`
  command and the app's bridge endpoints, and **unregisters on every
  start** (`internal/bridge` now only does that), so machines that ran
  v0.1.4 are left clean.
- The refusal of key-lifecycle claims for websites (`key_revoke`,
  `key_successor`) carries over to [[A022]].
- `extension/` is removed from the repository (git history keeps it).
  The `extension-v0.3.0` tag stays; it was never released.

