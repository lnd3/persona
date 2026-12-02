# persona signer

A NIP-07 browser-extension signer for persona identities. See
[`plan/actions/A012-nip07-browser-extension-signer.md`](../plan/actions/A012-nip07-browser-extension-signer.md)
for the full scoping and design decisions.

Pages only ever see `window.nostr.getPublicKey()`/`signEvent()`, and
every single call, regardless of origin, opens a real approval popup.
There is no silent auto-approve.

## One key: signing with the persona app (A020)

If the persona desktop app is installed, the popup offers its key ("persona
app") next to any keys kept in the extension. The app holds that key; the
extension never sees it. See
[`plan/actions/A020-extension-app-signing-bridge.md`](../plan/actions/A020-extension-app-signing-bridge.md) for the design.

- The app registers a native messaging host (`network.solemn.persona`)
  for Chrome, Chromium, Brave, Edge and Vivaldi every time it starts
  (`persona bridge register|unregister` by hand). Only this extension's
  ID may start it: the manifest's `key` fixes the ID at
  `flahoompkjacglnpcajdnnhggnmngmmd` for every unpacked install.
- The app has to be unlocked to sign; the popup has a button that opens
  the app to unlock it. The passphrase never passes through the
  extension.
- The app refuses key revocation and successor claims
  (`network.solemn.core.key_revoke`, `key_successor`) for web pages, and
  the popup warns about those and about recovery guardian claims.
- The app lists what it signed, with the site, on its own page.

The extension asks only for the `nativeMessaging` permission for this;
it still has no network access of its own. Keys kept in the extension
work as before.

## Build

```bash
npm install
npm run build      # one-shot build into dist/
npm run watch       # rebuild on change
npm run typecheck
```

## Load it in Chrome/Chromium for real testing

1. `npm install && npm run build`
2. `chrome://extensions` → enable Developer mode → "Load unpacked" →
   select this `extension/` directory.
3. Click the toolbar icon to create or import a persona (via its
   `nsec`) under a passphrase.
4. Any page calling `window.nostr.getPublicKey()`/`signEvent()` will
   trigger a real approval popup.

## Packaging a release

```bash
npm run package     # rebuilds first, then writes release/persona-signer-v<version>.zip
```

The zip contains exactly `manifest.json`, `dist/`, and the two popup
`.html` files — what "Load unpacked" needs, extracted, nothing from
the Go side or the rest of this repo. Used for the interim GitHub
Releases distribution (see A012's own Log) while a real Chrome Web
Store listing / Firefox-signed self-distribution remain unbuilt.

## What's deliberately not here yet

See A012's own Decisions for the full list — Firefox parity, store
distribution, NIP-46 remote-signer support, and the `nip04`/`nip44`/
`getRelays()` NIP-07 extensions are all named out-of-scope for Stage
1, not silently missing.
