# 0002. gbu is a CLI that runs once and exits; the OS scheduler runs it

- **Date:** 2026-12-05
- **Status:** accepted; amended by `0012-schedules.md` (how `gbu schedule` writes the entry, and
  where launchd and cron put the logs)

## Context

gbu backs up git repositories, GitHub first, to destinations the user configures (local disk, a
NAS, S3, another git host), on a schedule that defaults to daily. It is for the owner first, and
for anyone who installs it from the public repo.

## Decision

`gbu run` performs one backup and exits. Scheduling belongs to the OS: launchd on macOS, systemd
timers or cron on Linux. `gbu schedule install` writes that entry for the user, daily unless the
config says otherwise.

## Alternatives considered

- **A long-running daemon or container with its own scheduler** — deferred, not rejected: a
  container image is a packaging of `gbu run` for NAS users, and can come later without changing
  the core.
- **A macOS menu-bar app** — rejected: macOS only, much more work (UI, signing, notarization),
  and a smaller audience. A thin frontend over the CLI stays possible.
- **GitHub Actions as the runner** — rejected as the main mode: it can't reach local disks or a
  NAS, and backing up GitHub from GitHub is circular. It may appear as a recipe in the docs.

## Consequences

No resident process; the OS handles missed runs after sleep, and keeps the logs where gbu tells
it to ([0012](0012-schedules.md)). The scheduler
code is an adapter per OS (`internal/adapter/schedule/`). Every run starts cold, so anything
gbu needs between runs is kept in a state file.

## Amendments

- 2026-12-05: step 3b. launchd and cron keep no logs of their own, so gbu points them at
  `schedule.log` in the state folder; systemd keeps them in the journal
  ([0012](0012-schedules.md)).
