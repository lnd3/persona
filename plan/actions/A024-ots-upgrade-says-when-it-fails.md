---
id: A024
title: persona ots upgrade says when a calendar or publish fails, and exits non-zero
status: DONE
design: D002
project: P001
created: 2026-12-24
updated: 2026-12-24
---

## Context

superplan's P017 log, 2026-12-24: hearth v0.1.28's timestamp proof sat
unfinished for 17 hours although all three calendars had it; a manual
`persona ots upgrade --as hearth-builds` fixed it, cause unknown.
Reading the code showed why nothing reported it:

- `ots.Upgrade` dropped every calendar error, so a timeout or a 503
  read as "not in a Bitcoin block yet".
- The command exited 0 even when a proof couldn't be published, so
  hearth-cinderapps' "ots upgrade failed" message never showed.
- Calendars were asked one after another within one time limit, so one
  that hung used up the others' time.

## Decisions made here

- **A 404 is "not yet"**; calendars answer that until a block has the
  stamp. Anything else is a failure.
- **An incomplete proof with any failed calendar is an error**, even if
  the others say "not yet": the one that failed may have finished. A
  proof that one calendar finished is complete, whatever the rest say.
- **Exit code:** still waiting is 0; couldn't check or publish is not.

## Tasks

- [x] `ots.Upgrade`: calendars asked at the same time, failures reported
- [x] `UpgradeDir`: publishing gets its own time limit
- [x] `persona ots upgrade`: non-zero exit when a proof failed
- [x] Tests against fake calendars (waiting, down, hanging, finished)

## Open

- The app's background upgrade (`webui.UpgradeTimestamps`) still ignores
  the errors: it retries on its own, but shows nothing.
- What caused the 17 hours isn't proven. The next failure will say.

## Log

2026-12-24 — Found while checking steering; built on the user's OK. All
tests pass. Not released yet.
