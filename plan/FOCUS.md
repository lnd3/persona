# Focus

*Rewritten each session. Not append-only — reflects current state only.*
*Overflow background and context → `FOCUS_context.md`. Scratch → `FOCUS_tmp.md`.*

---

## Active

[[A019]]: the desktop app is published through hearth, v0.1.0–v0.1.3
(CLI, local UI, tray, revocation watch). [[A021]] shipped in v0.1.3:
`persona release sign|verify`, the app's "Verify a download" panel, and
the "Verified downloads" section on solemn.network.

---

## Next

1. **[[A020]]** extension ↔ app bridge: native messaging, built and
   checked in real Chromium. Left: ship it (next app release plus the
   extension v0.3.0 zip), check it on Windows and macOS, and migrate a
   key from the extension into the app. After that, **[[A018]]**'s share
   flows inside the app.
2. **[[A021]]** dogfood: sign persona's own releases with the user's key
   (`persona release sign --dir ~/hearth-release/builds/persona-vX`),
   and publish the creator npub. hearth builds its install-time display
   (D006 §5).
3. **[[A019]]:** see the tray and a notification on a real desktop
   (needs the user; WSL has no tray host).
