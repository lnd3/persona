# Focus

*Rewritten each session. Not append-only — reflects current state only.*
*Overflow background and context → `FOCUS_context.md`. Scratch → `FOCUS_tmp.md`.*

---

## State (2026-12-26)

- **Released: v0.1.12** (published through hearth-cinderapps, live on
  solemn.network). Releases are tag-only: a `RELEASES.md` section, the
  README version, commit, `git tag -a`; the user pushes and
  hearth-cinderapps builds, signs and publishes (README, "Cutting a
  release").
- **Relays ([[D005]], done):** four defaults (nos.lol, relay.primal.net,
  nostr.data.haus, relay.nostr.wirednet.jp), `PERSONA_RELAYS`,
  `persona relays` and `persona relays sync`. History (140 events) was
  copied off nos.lol through a bh2 tunnel on 2026-12-23.
- **nos.lol still blocks this machine's IP** (since 2026-12-22; cause
  not proven, hearth-cinderapps' finish loop the main suspect; superplan
  inbox I053). persona no longer depends on it.
- **v0.1.13 tagged and pushed 2026-12-24:**
  `persona ots upgrade` says when it fails ([[A024]]); switching keys in
  the app no longer shows the last key's grants ([[A023]]).
- **The site** reads the latest version from hearth's catalog every
  10 minutes; no redeploy needed for a release.

---

## Next

0. **[[D006]]:** all three stages are built. Stage 1 ([[A025]]) is in
   v0.1.14; stage 2 ([[A026]]) in v0.1.15, pushed 2026-12-26;
   stage 3 ([[A027]], a new
   device's own key and grant in one step) in v0.1.16, pushed
   2026-12-26.
   Left: the user's test on two computers. It began 2026-12-26 and found
   that "has the latest records" was said without persona there having
   read them: fixed in v0.1.17 ([[A026]] log),
   tagged 2026-12-26, not pushed yet. Open: why persona on
   the second computer isn't answering.
1. **NIP-65 relay lists** ([[D005]] Open): each key publishes its own
   relays; readers fetch a key's events from them. Removes the shared
   default list as a dependency.
2. **[[A023]]** leftovers: the live throwaway chain, k-of-n grantor
   thresholds; a revoke screen in the app (revoking is CLI only).
3. **[[A021]]:** show the creator npub on solemn.network.
4. **[[A017]]:** the real interop test (a revocation on a real relay
   stops a fresh trust computation weighting the key).
5. **[[A019]]:** see the tray and a notification on a real desktop
   (needs the user).
6. **`deploy.yaml`** when superplan sends its suggested file (bridge's
   deploy map, superplan D022).

## Waiting on others

- hearth-cinderapps: two hearth claims wait as `.claim-pending`;
  `release.sh finish` can now send them (installed persona is v0.1.12).

---

## Parked

*(Carried over as it stands when this file is rewritten. Nothing parked.)*
