# How to

Six common tasks. Each works in the app or from the command line;
`persona help` lists every command.

## 1. A publisher identity with one build key per product

One identity (say `cinderapps`) is the publisher everyone trusts. Each
product gets a build key that may only release that product, for a
limited time. If a build key leaks, withdraw its grant; the identity
and the other products are unaffected.

**In the app:** "New identity" → `cinderapps`, then under it
"New key under cinderapps" once per product: name it (e.g.
`persona-builds`), fill in the product after "Sign releases of app",
pick how long. The grant is signed and accepted in the same step.

**From the command line:**

```sh
persona keys new cinderapps
for app in persona hearth wisp; do
  persona keys new "$app-builds"
  persona grant --as cinderapps --to "$app-builds" \
    --can "org.cinderapps.hearth.software.release:app=$app" \
    --days 90 --label "$app release builds" --publish
done
```

**On a build machine**, copy only the build key there, never the
identity:

```sh
persona keys export persona-builds --out persona-builds.age   # on your machine
persona keys import persona-builds.age --label persona-builds   # on the build machine
persona release sign --as persona-builds --for CINDERAPPS_NPUB \
  --app persona --tag v1.2.3 --commit SHA --dir ./dist --publish
```

To carry it through a vault instead of a file, `--text` prints the
export as text (still encrypted) and `persona keys import - --label
persona-builds --passphrase-file PATH` reads it pasted on stdin.

A key's place comes from its grants, not from how it was made:
`persona keys list` (and the app's tree) shows each key under the key
it holds its oldest live grant from, and names any other grantors
beside it. Any key can sit under another, an identity included.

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

## 4. A key was stolen

Mark the key compromised since the Bitcoin block the theft started.
Everything the key signed from that block on stops counting, **your
own claims included**, so sign again what you want kept.

**Find the block:** `persona watch` lists claims made with your keys
that this computer didn't sign, with their blocks, and suggests one.
In the app, "Withdraw since a block…" on a grant does the same for
that grant's key.

**A build key** (a utility key under a grant). As the identity that
gave the grant:

    persona grant withdraw --as cinderapps --id GRANT-ID --since-block N --publish

Then give a new build key a new grant (recipe 1) and sign again the
releases you want kept:

    persona release resign --as persona-builds-2 --for CINDERAPPS-NPUB \
      --from OLD-BUILD-NPUB --app persona --tag v0.1.7 --tag v0.1.8 --publish

Only the identity above can void a build key's past: a thief holding
the build key can give the grant up, but not void your releases.

**An identity key:**

    persona migrate --since-block N
    persona release resign --from OLD-NPUB --app APP --tag TAG ... --publish

Someone holding the stolen identity key can do the same (even "since
block 1", voiding everything it ever signed). That forges nothing, but
blocks your releases until you sign them again. `persona watch` (and
the app, hourly) tells you about revocations you didn't make.

`release resign` copies only releases this computer signed; sign any
other with `persona release sign --dir` from its release folder.
Readers on persona v0.1.8 or older still see the revocation, but
count from the revocation's block, not the one you name.

## 5. persona on two computers

To have the same identities on both without copying keys by hand, see
recipe 6. This one is about what persona knows only on one computer.

When the same key is on two computers, each one warns about grants the
other made: it can't tell them from a thief's. Give each computer the
other's records, and the warning says which device made the grant.

On the laptop:

    persona devices name laptop
    persona devices export --out laptop.json

On the desktop:

    persona devices import laptop.json

In the app: ⋮, "Your devices". Do the same the other way round, and
again whenever you like; reading a file twice does no harm.

The desktop now says "laptop says it signed this" and asks whether it
was you. **Another device's word never removes a warning, only your
answer does,** because the other device may be the one that was hacked.
On the command line:

    persona watch
    persona devices mine EVENT-ID        # or: not-mine

The file has no private keys. It does say which keys belong together,
so keep it private; `--key LABEL` shares only the keys you name. It
also carries timestamps still waiting for Bitcoin, so they aren't lost
with the computer that made them: the other device's app finishes them
after a day (`persona devices upgrade` does it now).

**With cindertunnel** on both computers they do this by themselves.
Both must be in cindertunnel's My devices, and one hosts the sharing:
that one needs a cindertunnel license, the others don't. In ⋮, "Your
devices", tick "Host the sharing on this computer" on that one and
choose "Turn on"; then turn it on on the others. Allow persona in
cindertunnel, under Apps, each time. Or:

    persona devices share on --host      # on the one with the license
    persona devices share on             # on the others
    persona devices share                # share now, and say how it goes

The app shares every minute while it runs, and a computer that's off
gets the records when it's back. "Has this device's latest records"
means persona there confirmed it. "Hasn't confirmed" means they reached
cindertunnel on that computer but not persona: open persona there, look
under "Your devices" that sharing is on, and see that it's up to date.
"Share now" sends everything again and asks the others for theirs, also
when you removed the records on one side. To keep a key out of it, and out of
the file, untick it there or run `persona devices leave-out LABEL`.
Only one persona can use a cindertunnel: two on the same computer (in
Windows and in WSL, say) would take each other's records.

### A new computer gets its own key

Don't copy your identity's key to a new computer. Give that computer a
key of its own and a grant: if it's lost, you withdraw one grant instead
of replacing the identity.

Once the new computer has the other one's records (above), it can ask
for the grant itself:

1. **On the new computer:** "New identity", and under "Under" pick the
   identity on the other device. Say what the new key may do, and make
   it. For a key that's there already: "Ask another device for a
   grant…", below the grants it holds.
2. **On the computer with the identity:** the request appears at the
   top. Check that the key is the one shown on the new computer, choose
   "Look at the grant…", and sign it. You can give less than was asked.
3. The new computer finds the grant and accepts it by itself, once its
   key is unlocked. If the grant gives more than was asked for, it
   leaves that to you.

With cindertunnel the request goes by itself; otherwise save the new
computer's records and read them on the other one. The grant comes back
over the relays. **Decline a request you didn't just make:** the
computer it came from may be in someone else's hands.

On a build machine, without the app:

    persona keys new persona-builds --utility
    persona devices ask persona-builds --from cinderapps \
      --can org.cinderapps.hearth.software.release:app=persona
    persona devices export --out builds.json

On the computer with the identity:

    persona devices import builds.json
    persona devices asks
    persona devices give ID

And back on the build machine: `persona devices accept`.

## 6. The same identities on every computer, with notevault

notevault can hold your identities' keys. Its vault syncs between your
computers, so each persona there shows the same identities. persona
never gets those keys: it asks notevault to sign, and you answer in
notevault. You need notevault v0.3.22 or later. persona works fully
without it.

**On each computer, once:** ⋮, "Keys in notevault", Connect, and allow
persona in notevault. (`persona signer connect` does the same.) On a new
computer, choose "Use keys in notevault" instead of creating a key.

**A new identity:** in notevault, add a "Nostr key", leave the key empty
to make one, and turn on "Apps may ask to sign with this key". It shows
up in persona within seconds.

**An identity you have in persona:** open it, More, "Keep it in
notevault…". You export it as text, bring that into notevault, and offer
it to apps there. Until you take the last step it's in both. The last
step has notevault sign a test and then removes persona's own copy from
that computer. (`persona signer keep LABEL`.)

**Good to know:**
- **Back up the vault first.** After the last step the key is only
  there, and in the copies you made.
- **In a folder with its own PIN,** notevault asks for that PIN at every
  signature. That needs notevault v0.3.24 or later; an older one doesn't
  offer such keys. A PIN folder inside another one isn't offered.
- Names stay per computer. If the name is taken, the key gets
  "-notevault" added; your first key's name, "main", is never reused.
- Locking persona doesn't lock notevault, nor the other way round.
- A grant to another of your own identities in notevault is two
  questions there: one key grants, the other accepts.
- For a website, persona asks first, because only persona knows which
  site it is; then notevault asks, unless you set a rule there.
- With one key on two computers, each still warns about grants made on
  the other. The warning names the computer notevault signed it on, once
  the vault has synced, and asks whether it was you. Only your answer
  removes it. If no computer is named, be more careful: notevault may
  not have synced yet, or someone else has the key (recipe 4).
- Keep build keys in persona: builds run with nobody there to answer.
- If a computer is stolen, removing it from the vault stops what comes
  later. It doesn't take back a key it already has (recipe 4).

Another program can take notevault's place: [signer.md](signer.md)
describes the interface.
