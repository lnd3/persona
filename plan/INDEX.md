# persona Plan Index

*Last updated: 2026-12-27 17:37:23 UTC*

Status: `IDEA` · `PLANNING` · `IN_PROGRESS` · `BLOCKED` · `DONE` · `DEFERRED` · `CANCELLED`

---

## Theses

| ID | Title | Status | Conviction |
| --- | --- | --- | --- |
| [T001](theses/T001-nostr-based-persona-attestation-recovery.md) | A persistent, keypair-anchored persona identity — built on Nostr's existing primitives, with economic sybil-resistance and attestation-based recovery — needs no institutional countersignature | HELD | 6 |

---

## Projects

| ID | Title | Status | Priority | Key Open Work |
| --- | --- | --- | --- | --- |
| [P001](projects/P001-nostr-based-persona-identity-attestation-and-recovery.md) | Nostr-based persona identity, attestation, and recovery | IN_PROGRESS | MEDIUM | TBD |

---

## Designs

| ID | Title | Status | Project | Doc |
| --- | --- | --- | --- | --- |
| [D001](designs/D001-persona-attestation-recovery-protocol.md) | Persona identity protocol — Nostr-based keys, peer attestation, social recovery | DONE | P001 | (link if applicable) |
| [D002](designs/D002-key-revocation-and-migration.md) | Key revocation and migration — self-revocation, guardian-quorum migration, a chain any reader can follow from the old npub | IN_PROGRESS | P001 | (link if applicable) |
| [D003](designs/D003-identities-and-utility-keys.md) | Several identities in one app, and grants - decentralized permission control by two-way attestation (time-limited capabilities, attenuated down a chain, withdrawable) | IN_PROGRESS | P001 | (link if applicable) |
| [D004](designs/D004-compromised-since-a-block.md) | Compromised since a block - a revocation or grant withdrawal that voids a thief's timely claims | DONE | P001 | (link if applicable) |
| [D005](designs/D005-several-relays.md) | Several relays - publish to and read from more than one relay, so one relay going away can't stop persona | DONE | P001 | (link if applicable) |
| [D006](designs/D006-own-devices-share-what-persona-knows.md) | Own devices share what persona knows locally, over cindertunnel when it's there - records and settings, not keys | IN_PROGRESS | P001 | (link if applicable) |
| [D007](designs/D007-keys-kept-in-a-local-signer.md) | An identity's key can live in a local signer (notevault first) - optional, over an open interface | IN_PROGRESS | P001 | (link if applicable) |

---

## Actions

| ID | Title | Status | Design | Open Tasks |
| --- | --- | --- | --- | --- |
| [A001](actions/A001-core-identity-and-attestation-event-layer.md) | Core identity and attestation event layer | DONE | D001 | TBD |
| [A002](actions/A002-relative-trust-computation.md) | Relative trust computation (web-of-trust weighting) | DONE | D001 | TBD |
| [A003](actions/A003-recovery-guardian-attestation-and-sskr-key-splitting.md) | Recovery — guardian attestation and SSKR key splitting | DONE | D001 | TBD |
| [A004](actions/A004-payment-integration-attestation-cost-gateway.md) | Payment integration — attestation-cost gateway (L402/Aperture) | DONE | D001 | TBD |
| [A005](actions/A005-bonding-slashing-dispute-resolution.md) | Bonding/slashing dispute resolution (dispute type 1 only) | DONE | D001 | TBD |
| [A006](actions/A006-bitcoin-escrow-settlement.md) | Bitcoin escrow settlement (script construction, funding, on-chain verification) | PLANNING | D001 | TBD |
| [A007](actions/A007-bitcoin-escrow-security-review.md) | Independent security review of the Bitcoin escrow scripts | PLANNING | D001 | TBD |
| [A008](actions/A008-aperture-l402-integration-template.md) | Aperture/L402 integration template (simulated), plus real Lightning-regtest integration | DONE | D001 | TBD |
| [A009](actions/A009-public-site-deployment-tooling.md) | Public site deployment tooling (solemn.network) | DONE | D001 | TBD |
| [A010](actions/A010-landing-web-server-with-wisp-analytics.md) | Report persona's web traffic to wisp analytics | DONE | D001 | TBD |
| [A011](actions/A011-ship-images-never-build-on-bh2.md) | Ship locally built images; never build on bh2 | DONE | D001 | TBD |
| [A012](actions/A012-nip07-browser-extension-signer.md) | NIP-07 browser-extension signer | DONE | D001 | TBD |
| [A013](actions/A013-go-toolchain-security-bump-1-26.md) | Go toolchain security bump (1.24 -> 1.26.9) | DONE | D001 | TBD |
| [A014](actions/A014-public-live-signer-test-page.md) | Public live NIP-07 signer test page | DONE | D001 | TBD |
| [A015](actions/A015-web-attestation-publisher.md) | Web-based attestation publisher (NIP-07, not extension-specific) | DONE | D001 | TBD |
| [A016](actions/A016-pre-public-release-sensitive-info-audit.md) | Pre-public-release sensitive-information audit | DONE | D001 | TBD |
| [A017](actions/A017-identity-key-revocation.md) | Identity key revocation (stolen-key gap) | IN_PROGRESS | D002 | TBD |
| [A018](actions/A018-recovery-extension-integration.md) | Guardian recovery — extension/page integration | IN_PROGRESS | D001 | TBD |
| [A019](actions/A019-installable-persona-app.md) | Installable persona app (CLI + local UI) distributed through hearth | IN_PROGRESS | D001 | TBD |
| [A020](actions/A020-extension-app-signing-bridge.md) | Extension ↔ installed app signing bridge (one key, not two) | CANCELLED | D001 | TBD |
| [A021](actions/A021-creator-signed-releases-and-release-verification.md) | Creator-signed releases and a release verification procedure (who made it, who reproduced it, is the creator's key still good) | IN_PROGRESS | D001 | TBD |
| [A022](actions/A022-websites-sign-through-the-app.md) | Websites sign through the app - NIP-46 remote signing, and solemn.network's signing steps opened in the app | DONE | D001 | TBD |
| [A023](actions/A023-identities-and-utility-keys.md) | Several identities in the app, and grants - two-way attested, time-limited, withdrawable capabilities (D003) | IN_PROGRESS | D003 | TBD |
| [A024](actions/A024-ots-upgrade-says-when-it-fails.md) | persona ots upgrade says when a calendar or publish fails, and exits non-zero | DONE | D002 | TBD |
| [A025](actions/A025-devices-share-records-through-a-file.md) | Own devices share records through a file, and the watch says which device signed (D006 stage 1) | DONE | D006 | TBD |
| [A026](actions/A026-own-devices-share-through-cindertunnel.md) | Own devices share records through cindertunnel (D006 stage 2) | DONE | D006 | TBD |
| [A027](actions/A027-ask-another-device-for-a-grant.md) | A new device's own key and grant in one step (D006 stage 3) | DONE | D006 | TBD |
| [A028](actions/A028-keys-in-a-local-signer.md) | Sign with keys kept in a local signer, notevault first (D007 stages 2 and 3) | DONE | D007 | TBD |
| [A029](actions/A029-relays-one-connection-and-honest-answers.md) | One connection per relay, and an unanswered query is never "nothing found" | IN_PROGRESS | D005 | TBD |

---

## Inbox

| ID | Title | Status | From | To |
| --- | --- | --- | --- | --- |
| [I001](inbox/I001-ephemnet-go-toolchain-security-bump.md) | EphemNet's Go toolchain security bump (1.24 -> 1.26.9) — persona is pinned to the same EOL version | DONE | EphemNet | persona maintainers |
| [I002](inbox/I002-superplan-todo-installable-app-via-hearth.md) | superplan: build persona as an installable app (CLI + local UI) distributed through hearth; hearth D006 is the first consumer | DONE | superplan | persona maintainers |
| [I003](inbox/I003-superplan-decision-a017-a018-forks.md) | superplan: operator decided A017 (both modes + self-revocation) and A018 (installed app holds the key and publishes) | DONE | superplan | persona maintainers |
| [I004](inbox/I004-superplan-decision-i004-answers-creator-signed-releases.md) | superplan: the user answered hearth I004 — creator field yes, rebuilds name the creator, catalog_sha256 optional; publish rebuild attestations now | DONE | superplan | persona maintainers |