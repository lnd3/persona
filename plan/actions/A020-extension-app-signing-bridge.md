---
id: A020
title: Extension ↔ installed app signing bridge (one key, not two)
status: PLANNING
design: D001
project: P001
depends:
  - persona:A019
created: 2026-12-01
updated: 2026-12-01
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
  - Leaning native messaging for the stronger caller identity — not
    decided until A019 exists and the install path is concrete.
- **Fallback while the app is absent:** the extension's own keystore
  (A012) keeps working; migrating an existing extension key into the
  app is part of this action.

## Tasks

- [ ] Pick native messaging vs. loopback pairing (write up why)
- [ ] App side: host/endpoint exposing `getPublicKey`, `signEvent`,
      `nip44` only, with the app's UI confirming as A012's popup does
- [ ] Extension side: route NIP-07 calls to the app when paired
- [ ] Key migration: extension key → app keystore, then extension
      stops holding it
- [ ] Real browser test (Chromium, as A012 Stage 1 was verified)

## Log

2026-12-01 — Filed from [[I003]]. Depends on [[A019]]'s skeleton.
