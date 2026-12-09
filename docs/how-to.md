# How to

Three common setups. Each works in the app or from the command line;
`persona help` lists every command.

## 1. A publisher identity with one build key per product

One identity (say `cinderapps`) is the publisher everyone trusts. Each
product gets a utility key that may only release that product, for a
limited time. If a build key leaks, withdraw its grant; the identity
and the other products are unaffected.

**In the app:** "New identity" → `cinderapps`, then under it
"Utility key under cinderapps" once per product: name it (e.g.
`persona-builds`), fill in the product after "Sign releases of app",
pick how long. The grant is signed and accepted in the same step.

**From the command line:**

```sh
persona keys new cinderapps
for app in persona hearth wisp; do
  persona keys new "$app-builds" --utility
  persona grant --as cinderapps --to "$app-builds" \
    --can "org.cinderapps.hearth.software.release:app=$app" \
    --days 90 --label "$app release builds" --publish
done
```

**On a build machine**, copy only the build key there, never the
identity:

```sh
persona keys export persona-builds --out persona-builds.age   # on your machine
persona keys import persona-builds.age --label persona-builds --utility   # on the build machine
persona release sign --as persona-builds --for CINDERAPPS_NPUB \
  --app persona --tag v1.2.3 --commit SHA --dir ./dist --publish
```

Readers check it with `persona release verify --creator CINDERAPPS_NPUB ...`;
the build key counts through its grant. Add `--need 2` to ask for two
different keys' signatures (for example, a second machine that rebuilt
it).

**Good to know:**
- Give the identity its own passphrase. One passphrase opens every key
  that uses it, so a shared one unlocks the identity whenever a build
  key is unlocked.
- Grants last at most a year. Renew before they end: give a new grant,
  and the old one runs out by itself.
- `persona grant withdraw --as cinderapps --id GRANT-ID --publish`
  (or Withdraw in the app) stops a key at once.

## 2. Connect a website

The website asks the app to sign; the key never leaves the app, and the
app asks you before each signature. The app must be running and online.

- **The site shows a `nostrconnect://` code** (solemn.network's pages
  do): in the app open Websites, choose who to sign as, paste the code,
  Connect.
- **The site asks for a `bunker://` address:** in the app open
  Websites, "Make a bunker address", and paste it into the site. Treat
  it like a one-time password until the site has used it.

Remove a site under Websites to cut it off. Connecting proves nothing
about the site to anyone: the app only knows the name the site (or you)
gave it.

## 3. Link a domain to an identity (NIP-05)

This shows publicly that `cinderapps.org` and the `cinderapps` key
belong together, and Nostr clients then show the key as
`cinderapps.org`. It needs both sides:

1. **On the domain**, serve `https://cinderapps.org/.well-known/nostr.json`
   (with the header `Access-Control-Allow-Origin: *`):

   ```json
   {"names": {"_": "CINDERAPPS_HEX_PUBKEY"}}
   ```

   `persona keys list --json` shows each key's hex public key.

2. **From the key**, publish its profile naming the domain:

   ```sh
   echo '{"kind":0,"content":"{\"name\":\"cinderapps\",\"nip05\":\"_@cinderapps.org\"}"}' \
     | persona publish --as cinderapps
   ```

   A profile replaces the previous one, so include every field you
   want kept (`name`, `about`, `picture`, ...).

Only the domain's owner can do step 1 and only the key's holder can do
step 2, which is what makes the link believable.
