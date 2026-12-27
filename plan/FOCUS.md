# Focus

*Rewritten each session. Not append-only — reflects current state only.*
*Overflow background and context → `FOCUS_context.md`. Scratch → `FOCUS_tmp.md`.*

---

## State (2026-12-27)

- **Tagged: v0.1.21**; v0.1.20 is the last one published.
  Releases are tag-only: a `RELEASES.md` section, the
  README version, commit, `git tag -a`; the user pushes and
  hearth-cinderapps builds, signs and publishes (README, "Cutting a
  release").
- **Relays ([[D005]], done):** four defaults (nos.lol, relay.primal.net,
  nostr.data.haus, relay.nostr.wirednet.jp), `PERSONA_RELAYS`,
  `persona relays` and `persona relays sync`. History (140 events) was
  copied off nos.lol through a bh2 tunnel on 2026-12-23.
- **nos.lol answers this machine again** (2026-12-27; it blocked the IP
  from 2026-12-22; cause not proven, hearth-cinderapps' finish loop the main suspect; superplan
  inbox I053). persona no longer depends on it.
- **v0.1.13 tagged and pushed 2026-12-24:**
  `persona ots upgrade` says when it fails ([[A024]]); switching keys in
  the app no longer shows the last key's grants ([[A023]]).
- **The site** reads the latest version from hearth's catalog every
  10 minutes; no redeploy needed for a release.

---

## Next

0. **[[D007]]** (the user, 2026-12-26): the same identities on every own
   computer, with the key kept in notevault and persona asking it to
   sign. Optional; persona stays complete without it. notevault's part
   is in its v0.3.22. persona's is built, released and tried on two computers
   ([[A028]], v0.1.18 to v0.1.20). `cinderapps` is moved (2026-12-27). Next: the user moves `main`
   into notevault; build keys stay where builds run.
   notevault v0.3.24 has plain words in its prompt and offers keys in PIN
   folders (I006, I007).
   **[[A029]]** (2026-12-27): one connection per relay, and unanswered
   queries said as such. Tagged v0.1.21; open: a day of use
   with no "refuses queries" in the log, then `persona relays sync`.
   **[[D006]]** is built and released (v0.1.14 to v0.1.17) and works
   between two computers since v0.1.17. It stays, off by default; no new
   features. rbserver1 hasn't confirmed any records.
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
