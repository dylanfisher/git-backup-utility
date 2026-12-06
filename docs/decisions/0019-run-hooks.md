# 0019. A run starts on_success or on_failure, a shell line, with its outcome in GBU_* variables

- **Date:** 2026-12-05
- **Status:** accepted

## Context

A scheduled run happens at 3 a.m. with no one watching, and its summary goes to a log file
([0012](0012-schedules.md)) that nobody reads until something is already lost. The owner wants
to hear about a failure (a macOS notification with `osascript`, a push through an `ntfy` curl)
and to have a dead-man's-switch service such as healthchecks.io notice a schedule that stopped
firing, which only a ping on every successful run can show. gbu shouldn't know any of those
services: each wants a different request, and the user's shell already knows how to make it.
gbu already runs one kind of user-written shell line, the `command` credential
([0003](0003-credential-sources.md)), with a timeout and a process-group kill.

## Decision

**Keys.** Two optional top-level keys, `on_success` and `on_failure`, each one line run by
`/bin/sh -c` as typed, like a `command` credential. An empty or all-space string is an error.

**When.** After `gbu run` finishes, the hook for its outcome runs, once:

- `ok` runs `on_success`; `failed` and `canceled` run `on_failure`. A canceled run failed to
  back everything up (exit 1, [0009](0009-cli-commands-and-exit-codes.md)), and a ping on
  success after a cancel would tell a dead-man's switch that a backup happened.
- A run that stops before it backs anything up, on a credential it can't read, a missing or
  old git, a folder it can't create, or a run state it can't read, runs `on_failure` too: an
  expired token is the failure a notification exists for. Its counts are 0 and `GBU_SUMMARY` is
  `run failed: ` and the first line of the error.
- No hook runs for a config with errors (the hooks can't be trusted to be what the user
  meant), for a run turned away by the lock (exit 3; the run holding it runs the hooks for its
  own outcome), or for `--dry-run`, whatever its outcome: a dry run backs nothing up, and a
  ping from one would report a backup that didn't happen.
- The hook runs after the summary is written to stdout, so a slow hook doesn't hold it back.
- A canceled run's hook runs on a context the cancel doesn't reach, so it still runs. A second
  SIGINT or SIGTERM kills gbu at once, as before, and leaves a running hook to finish alone.
- The same holds for a hook after a run that wasn't canceled: a Ctrl-C while it runs is taken
  by gbu's first-signal handler and doesn't stop the hook, which runs in its own process group
  and so doesn't get the terminal's SIGINT. A second Ctrl-C kills gbu and orphans the hook,
  which the timeout no longer bounds.
- NUL bytes are dropped from the variables' values, since exec refuses an environment that
  holds one and the hook wouldn't start.

**Environment.** The hook gets gbu's environment, without the variables that credentials of
kind `env` read, plus these, all set every time:

| Variable | Value |
|---|---|
| `GBU_OUTCOME` | `ok`, `failed` or `canceled`, the word the summary's last line starts with |
| `GBU_STARTED`, `GBU_FINISHED` | The run's start and end, RFC 3339 |
| `GBU_REPOS` | Repos listed |
| `GBU_REPOS_OK`, `GBU_REPOS_FAILED`, `GBU_REPOS_SKIPPED` | Repos per fetch result; skipped includes a repo absent upstream |
| `GBU_DESTINATIONS_FAILED` | Destination updates that failed |
| `GBU_SOURCES_FAILED` | Sources whose listing failed |
| `GBU_REFS_ARCHIVED` | Refs archived this run |
| `GBU_FAILED_REPOS` | One per line, by folder: each repo whose fetch or a destination update failed. At most 20, then a line `and N more` |
| `GBU_SUMMARY` | The summary's last line, as in `run failed: 12 repos, 11 ok, 1 failed, …, in 3m2s` |

They hold counts, times and repo folders, never a clone URL, a credential or a secret. An `env`
credential's variable is removed because the hook would otherwise inherit the token gbu read
from it. Other variables pass through: a scheduled run has only the PATH and XDG variables
`gbu schedule install` set ([0012](0012-schedules.md)), and a hook needs PATH to find `curl`.

**Running it.** No stdin. Its stdout and stderr both go to gbu's stderr, the log stream: stdout
carries only the summary ([0009](0009-cli-commands-and-exit-codes.md)), and a scheduled run's
stderr reaches `schedule.log` or the journal, where a hook's error is wanted. gbu logs
`run hook` before it starts and, when it exits non-zero, can't start or takes too long, an
ERROR line `hook failed; the run's exit code is unchanged` with the error. The hook runs in its
own process group, through the same `RunInGroup` that git and the `command` credential use; after
60 seconds the group is killed and the error says `timed out after 1m0s`.

**Exit code.** A hook never changes gbu's exit code, in either direction.

## Alternatives considered

- **Built-in notifiers (ntfy, healthchecks.io, macOS notifications)** — rejected: a dependency
  or a client per service, and a config shape per service, for what one curl line does.
- **A `hooks` object, or a list of hooks per outcome** — rejected for now: one line per outcome
  covers the cases the plan names, and `a; b` runs two commands.
- **A hook that runs after every run, whatever the outcome** — rejected as the only option:
  each of the plan's uses wants one outcome, and a single hook would need a `case` on
  `GBU_OUTCOME` in every config. A user who wants it sets both keys to the same line.
- **Canceled runs no hook, or a hook of its own** — rejected: a cancel left the backup
  incomplete, which is what `on_failure` reports, and `GBU_OUTCOME` tells the two apart.
- **Hooks on a dry run, with a `GBU_DRY_RUN` variable** — rejected: every ping and notification
  line would have to check it, and one that forgot would report a backup that didn't happen.
- **A failing hook fails the run (exit 1)** — rejected: the plan requires that a hook doesn't
  hide the backup's own result, and a broken ntfy topic would turn every good backup into a
  failure.
- **The full summary in `GBU_SUMMARY`** — rejected: with hundreds of repos it is too large for
  a notification and can pass the OS limit on a child's environment. The last line has the
  totals; `GBU_FAILED_REPOS` names what failed; the full summary is in the log.
- **The hook's output on stdout, or discarded** — rejected: stdout carries the summary only,
  and discarded output would hide why a hook failed.
- **A config key for the timeout** — deferred, as for git's deadline: a ping takes seconds.
- **Removing every variable from gbu's environment except PATH** — rejected: `osascript`,
  `notify-send` and curl's proxy settings read `HOME`, `DISPLAY`, `DBUS_SESSION_BUS_ADDRESS` or
  `https_proxy`.

## Consequences

A healthchecks.io check pinged by `on_success` alerts when no successful run happens in its
period, which covers a schedule that never fires, a Mac asleep for days, and a run that fails.
A hook that hangs delays gbu's exit by up to a minute; one that fails shows only in the log. A
secret the user exported under another name than an `env` credential's variable still reaches
the hook.
