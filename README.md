# persona

A persistent, keypair-anchored identity that needs no institutional
countersignature — built on Nostr's existing key and event primitives,
with a peer-attestation layer for portable reputation (economic
sybil-resistance via Lightning, not biometrics) and social recovery
for lost or stolen keys (SSKR-based, authorized via the same
attestation primitive that builds reputation).

- **Website:** [solemn.network](https://solemn.network) — what persona
  is, how it works, and the live status of every layer.
- **Source:** [github.com/lnd3/persona](https://github.com/lnd3/persona)
- **Installer:** [hearth](https://hearth.cinderapps.org) — the main
  way to install and update the app.

## Install

persona installs and updates through
[hearth](https://hearth.cinderapps.org), a small installer that checks
signatures on everything before it installs it.

Linux and macOS:

```sh
curl -fsSL https://hearth.cinderapps.org/install.sh | sh
hearth install persona
```

Windows (PowerShell):

```powershell
irm https://hearth.cinderapps.org/install.ps1 | iex
hearth install persona
```

Then open persona from the Start menu or your applications, or run
`persona`. The app opens in your browser, served by itself on your own
machine and reachable only from it, and lives in the tray. Your key is
kept encrypted under a passphrase in a `persona` folder in your user
configuration folder (`~/.config` on Linux, `Library/Application
Support` on macOS, `%AppData%` on Windows); updating or removing the
program never touches it. Already have a Nostr key? Bring it with
`persona init --import`. To back a key up in a vault, "Export as text"
in the app (or `persona keys export LABEL --text`) gives it as text,
still encrypted; "Import" takes it back.

Builds cover nine platforms: Linux (amd64, arm64, arm, 386), macOS
(amd64, arm64) and Windows (amd64, arm64, 386).

## What the app does

Everything in the app is also a command; `persona help` lists them all.
For step-by-step setups (a publisher identity with build keys,
connecting a website, linking a domain, recovering from a stolen
key) see [docs/how-to.md](docs/how-to.md).

- **Your key:** `init`, `whoami`, `sign`, `publish`, `verify` — create
  or import a key and sign, publish and check Nostr events.
- **Several keys (D003):** `keys list|new|export|import`. Keep more
  than one identity (yours, an organisation's) and utility keys for
  machines; every command takes `--as LABEL|NPUB`, and uses the main
  key without it.
- **Grants (D003):** `grant`, `grant accept|withdraw|check|list`. One
  key lets another act for it: named capabilities (a claim type such as
  release signing, or an application's own permission), for at most a
  year, counting only once the grantee accepts, and withdrawable in
  part or whole. A build machine's utility key signs releases with
  `release sign --for CREATOR`, and `release verify` counts them through
  the grant. A stolen grantee key can do what it was granted until the
  grant ends or is withdrawn; keep grants short.
- **Keys kept outside persona (D007), optional:** `signer
  connect|keep`. notevault, or any program that offers the interface in
  [docs/signer.md](docs/signer.md), can hold an identity's key. persona
  asks it to sign and never gets the key.
- **Revocation and migration (D002):** `migrate`, `revoke`,
  `successor accept`, `guardian revoke`, `resolve`, `watch`. Revocation
  claims are Bitcoin-timestamped (`ots stamp`, `ots upgrade`) and have
  a two-week challenge window; conflicts fail closed. While it runs,
  the app watches the relays for anyone trying to revoke your key.
- **Creator-signed releases (A021):** `release sign` signs the hashes
  of a release's files as its creator; `release verify` (and the app's
  "Verify a download" panel) checks downloaded files against that
  signature, the creator key's revocation status, and who else rebuilt
  the release. `attest build` publishes a signed attestation that you
  rebuilt a release from source and got the same hashes. The claim
  names are hearth's, so any app can use them:
  `org.cinderapps.hearth.software.release` and
  `org.cinderapps.hearth.software.build_reproduced`.

The honest limit: a rebuild shows that the files match their published
source, not that the source is safe, and someone who steals a
creator's key can sign releases until the key is revoked. This lowers
the risk of a tampered download; it doesn't remove it.

## Status

The current release is **v0.1.18**. Identity, relative trust, recovery,
revocation, payment (L402) and the desktop app are built and tested.
The app holds several identities and utility keys, gives and checks
grants between them, and signs for websites through NIP-46 remote
signing. New keys are made from your own mouse movement or typing,
mixed with the computer's randomness. The Bitcoin escrow layer is
implemented and proven against a real node, but isn't treated as
mainnet-ready until it clears independent review. See the
[status table](https://solemn.network/#status) for details.

## Building from source

Requires Go 1.26.9 or newer; persona has no cgo.

Since v0.1.6 persona makes keys through
[seedmix](https://github.com/lnd3/seedmix).

```sh
go test ./...
go build ./cmd/persona
```

A build like this (no release version) keeps its keys in
`<config dir>/persona-dev/` and runs its app on port 8098, so it never
touches an installed persona's keys or collides with its app. Point it
elsewhere with `PERSONA_KEYSTORE` or `--keystore`.

Release archives come from `build/build.sh`, which refuses anything but
a clean tree at a `vX.Y.Z` tag (or use `--snapshot`). The builds are
reproducible: the same tagged commit rebuilds to the same bytes with
the same Go version, so anyone can check a release:

```sh
git checkout v0.1.3
build/build.sh /tmp/persona-v0.1.3
persona release verify --creator NPUB --app persona --tag v0.1.3 --dir /tmp/persona-v0.1.3
```

Since v0.1.8 persona's releases are signed by a build key acting for
the cinderapps identity. `build/build.sh` only builds; hearth-cinderapps
hashes, signs and publishes from a fresh clone of the tag.

**Cutting a release:**

1. Add a section to the top of [RELEASES.md](RELEASES.md):
   `## vX.Y.Z — YYYY-MM-DD`, then a few lines for users on what's new,
   what's fixed and anything they must do. It ships inside the release
   and in the app's About, so read it before tagging: no secrets, server
   names, personal details, security-fix details, plans or internal
   references (`go test .` catches the obvious ones).
2. Change the version in the "Status" section.
3. Commit, then `git tag -a vX.Y.Z` and push both; hearth-cinderapps
   does the rest.

## Layout

- `cmd/persona` — the app (CLI, local UI, tray)
- `cmd/persona-web` — serves the solemn.network landing page
- `internal/` — attestation, trust, recovery, revocation, OTS
  timestamps, release and build attestations, escrow, payment, and the
  local UI
- `site/` — solemn.network's pages; `deploy/` — how they're deployed
- `plan/` — design and planning

## Background

Built on the same architectural philosophy as
[cinder](https://cinderapps.org) — capability-based access, no
accounts, macaroon-authenticated ownership, L402/Lightning payment —
without any runtime dependency on cinder's own code. Pairs naturally
with [EphemNet](https://eph.network), which makes self-hosting a
persona relay behind a home NAT concretely possible.

See `plan/theses/T001-*.md` for the full reasoning and
`plan/designs/D001-*.md` for the implementation-direction spec.

Planned with [lplan](https://github.com/lnd3/lplan) — see `plan/README.md`.

See [`SECURITY_AUDIT.md`](SECURITY_AUDIT.md) for the pre-public-release
sensitive-information audit (full git history, not just the current
tree).

## License

MIT — see [LICENSE](LICENSE).
