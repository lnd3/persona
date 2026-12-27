# Plan Changelog

Append-only record of all status and priority changes.

Format: `YYYY-MM-DD | ID | old_status → new_status | note`

---

2026-10-01 | A010 | NEW → DEFERRED | wisp analytics integration notes; deferred until persona has a web-facing Go service (site is static HTML) — user decision
2026-10-02 | A011 | NEW → PLANNING | Ship locally built images (docker save|load); never build on bh2 — filed from wisp after the bh2 disk incident (user request)
2026-10-02 | A011 | PLANNING → DONE | Pattern implemented and reconciled across cinder/wisp/persona
2026-10-18 | A008 | PLANNING → DONE | Stage 1 simulated L402 template plus Stage 2 real lnd/aperture/L402 regtest integration, driven end to end
2026-10-19 | A010 | DEFERRED → DONE | persona-web now reports to wisp analytics; live, zero errors since
2026-10-19 | A012 | NEW → PLANNING | Filed NIP-07 browser-extension signer (create/approve/sign, encrypted local storage)
2026-10-22 | A012 | PLANNING → DONE | Stage 1 extension built and verified end to end; later this session: build-info footer added, export-nsec feature added, two real blank-error bugs (WebCrypto OperationError has no .message) found and fixed in both the approval flow and export
2026-10-22 | A013 | NEW → DONE | Go toolchain bumped 1.24 → 1.26.9 for a security fix
2026-10-22 | A014 | NEW → DONE | Public live NIP-07 signer test page (/try-signer), real interop test against the built extension
2026-10-22 | A015 | NEW → DONE | Web-based attestation publisher (/attest) — ordinary attestations need zero extension changes, same NIP-07 + relay-pool pattern as A014
2026-10-22 | A016 | NEW → DONE | Full-history sensitive-information audit (gitleaks + manual Nostr/Bitcoin key checks); real finding (author email) fixed going forward and by rewriting all 92 affected commits via git-filter-repo, force-pushed and verified; SECURITY_AUDIT.md published
2026-10-23 | A017 | NEW → PLANNING | Filed: no identity key revocation mechanism exists anywhere in the project; guardian recovery today only addresses key loss, not theft. Real fork named (reconstruct-same-key vs. revoke-and-migrate), not yet resolved; A002's trust computation will also need to honor revocation
2026-10-23 | A018 | NEW → PLANNING | Filed: whether/how guardian designation, vouching, and share delivery fit the NIP-07 extension vs. a public page. Splits along the custody boundary, not feature lines; real publish-path fork named (give extension network access vs. new page-push plumbing), not yet resolved
2026-10-23 | A018 | PLANNING → IN_PROGRESS | Built and verified the page half (/recovery: designation + vouching + status check); two real logic bugs found and fixed (status-query missing recovery_guardian claims; guardian lookup read event signer instead of the "p" tag subject). Extension-side share generation/delivery still blocked on Option A/B and A017's resolution
2026-12-10 | D004 | NEW → DONE | Compromised since a block: --since-block on revoke/migrate/guardian revoke/grant withdraw, readers honour it, watch suggests the block, release resign (v0.1.9)
2026-12-22 | D005 | NEW → IDEA | Several relays, planned after nos.lol blocked this machine's IP and v0.1.11 couldn't verify
2026-12-23 | D005 | IDEA → DONE | Four default relays chosen by whether they keep old events, PERSONA_RELAYS, relays sync; history copied; v0.1.11 verified; released in v0.1.12
2026-12-24 | A024 | NEW → DONE | persona ots upgrade reports calendar failures and exits non-zero for a proof it couldn't check or publish; for v0.1.13
2026-12-24 | D006 | NEW → IDEA | Own devices share what persona knows locally (records and settings, not keys), over cindertunnel when it's there
2026-12-24 | D006 | IDEA → IN_PROGRESS | Stage 1 started by the user
2026-12-24 | A025 | NEW → DONE | Own devices share records through a file; the watch names the device; only the user's answer clears a warning
2026-12-25 | A026 | NEW → DONE | Own devices share records through cindertunnel (D006 stage 2); not released yet
2026-12-26 | A027 | NEW → DONE | A new device makes its own key and asks another for its grant (D006 stage 3); not released yet
2026-12-26 | D007 | NEW → IDEA | An identity's key can live in a local signer, notevault first; optional, over an open interface; from the user after trying D006 on two computers
2026-12-26 | D007 | IDEA → IN_PROGRESS | notevault's part is in its v0.3.22; the user started persona's
2026-12-26 | A028 | NEW → IN_PROGRESS | persona signs with keys kept in a local signer (D007 stages 2 and 3); built, not committed
2026-12-27 | A028 | IN_PROGRESS → DONE | Keys in notevault work on the user's two computers; v0.1.20
2026-12-27 | A029 | NEW → IN_PROGRESS | One connection per relay; an unanswered query is never "nothing found"; for v0.1.21
