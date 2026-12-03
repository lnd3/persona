# Focus

*Rewritten each session. Not append-only — reflects current state only.*
*Overflow background and context → `FOCUS_context.md`. Scratch → `FOCUS_tmp.md`.*

---

## Active

**Cleanup (2026-12-03):** the browser extension is discontinued
([[A012]], [[A020]] cancelled). v0.1.5 removes A020's native messaging
host and unregisters what v0.1.4 wrote, and `release.json` carries
`source`. Site and README no longer offer the extension.

---

## Next

1. **[[D003]] / [[A023]]** several identities in the app, and utility
   keys (the identity tree). Four decisions in D003 wait on the user;
   cinderapps' creator identity (superplan N001) waits on this.
2. **[[A022]]** websites sign through the app: NIP-46 remote signer,
   and "Open in persona" for solemn.network's signing steps.
3. **[[A021]]** dogfood: sign persona's releases with a delegated
   build key once A023 lands; `creator` in `release.json`.
4. **[[A019]]:** see the tray and a notification on a real desktop
   (needs the user; WSL has no tray host).
5. **[[A018]]**'s share flows inside the app.
