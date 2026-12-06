# 0009. The CLI: three commands, four exit codes, the summary on stdout and the log on stderr

- **Date:** 2026-12-05
- **Status:** accepted; amended by [0020](0020-restore.md) (`gbu restore`)

## Context

Phase 1 ends with a `gbu` that a person runs in a terminal and a scheduler runs unattended
([0002](0002-cli-run-by-os-scheduler.md)). Its output goes to a terminal or to a log file that
launchd or systemd keeps, and a wrapper script or a scheduler may act on its exit code. Each run
needs a per-operation deadline for git ([0007](0007-running-git.md)), and the cache and state
folders hold private repos' contents and names. The CLI parses with `flag`
([0001](0001-go-stdlib-cli.md)).

## Decision

**Commands.** `gbu init [--config <path>]`, `gbu run [--dry-run] [--config <path>]`,
`gbu schedule install|remove|status [--config <path>]` ([0012](0012-schedules.md)),
`gbu auth set <name> --from-command "<command>"` and `gbu auth remove <name>`
([0003](0003-credential-sources.md)), `gbu status [--config <path>]`,
`gbu restore <repo> (--to <path> | --before <date>) [--from <destination>] [--config <path>]`
([0020](0020-restore.md)), `gbu verify [--config <path>]` ([0021](0021-verify.md)), and `gbu version`, declared in one table in `internal/cli` that the usage text is generated from.
No arguments, an unknown command, a bad flag or an extra argument print the usage to stderr.
`-h` and `--help`, for gbu or a command, print it to stdout and exit 0, since the user asked.

- `init` writes the default config file ([0006](0006-config-and-state.md)) to the config path,
  creating its folder with mode 0700 and the file with 0600. It never overwrites a file: the
  error names the path, or says the path is a folder, and the command exits 1. A write that
  fails partway removes the partial file, so the next `init` isn't refused. It prints where it
  wrote and the next commands to run, each on its own line, with a `--config` path
  single-quoted for a shell when it holds anything but letters, digits and `@%+:,./_-`.
- `run` loads the config, prints every config error (`file:line:col: message`, one per line)
  and exits without running when there is any. It starts git, checking its version, and calls
  the run ([0004](0004-run-and-mirror-cache.md)) with the cache in `<data folder>/mirrors` and
  the lock in `<state folder>/run.lock`. `--dry-run` lists what would be backed up and creates
  no folder, cache, lock or destination repo. It checks the config and the sources' listing
  only: it reads no repo and no destination, so a source path that doesn't exist or a missing
  destination root still reports ok, and the advice `init` prints says it lists, not checks.
- A relative `--config` is taken from the working folder and made absolute, so messages name
  the file. The home folder is looked up only by the commands that need a path: with `HOME`
  unset, `version` and the usage still work, and `run` works when `--config` and the `XDG_*`
  variables name every folder.
- `status` loads the config, for the schedule, and reads the run state
  ([0006](0006-config-and-state.md)) without taking the run lock. It prints the last run's
  outcome and times, the last successful run and how long ago it finished, each source that
  failed to list, each repo the run refused, each failed fetch and destination update with when
  it failed (a result stays until the step runs again), and each repo its sources no longer
  list, all named by folder. Its last line starts with `status ok:` or `status failed:` and the
  reasons. It exits 1 when the last run failed or was canceled, when the last successful run
  finished more than twice the schedule's interval ago (an hour, a day or a week), so a
  schedule that stopped firing shows, and when no run is recorded: no state file, which also
  says to run `gbu run` or `gbu schedule install`, or one a run would discard. A state file it
  can't read is an error on stderr, exit 1.
- `version` prints the version `scripts/release` sets with `-ldflags "-X main.version=…"`. A
  `go install` build has none, so it prints the module version from `debug.ReadBuildInfo`, else
  `devel+<revision>` (with `-dirty` for a modified tree), else `devel`.

**Exit codes.**

| Code | Meaning |
|---|---|
| 0 | Everything the command was asked to do was done. |
| 1 | Failed: a source, repo or destination failed, the run was canceled, the config has errors, git is missing or too old, or a folder couldn't be created. For `status`: the last run failed, the last success is stale, or no run is recorded. For `verify`: a copy failed, or no run is recorded. |
| 2 | Usage: an unknown command or flag, or an extra argument. |
| 3 | Another gbu run holds the lock; this one backed up or verified nothing. |

The lock gets its own code because "already running" is the one outcome a wrapper often wants
to treat as success, such as a manual run while the scheduled one is still going.

**Output.** Each stream carries one thing. stdout carries a command's result: the run summary,
the version, `init`'s report, or the usage when asked for with `-h`. stderr carries everything
else: the log, errors that stop a command, and the usage after a mistake.

The run summary goes to stdout as plain text, no color, so it reads the same in a
terminal and in a log: a line per source (how many repos, or its error), a line per repo named
by its folder `<host>/<owner>/<name>.git` (ok with the refs it changed, failed with its error,
or skipped), an indented line per archived ref with the commit it kept, a line per destination
that failed, and a last line that starts with the outcome (`run ok:`, `run failed:` or
`run canceled:`) followed by the totals. Multi-line errors, such as git's stderr, are indented
under their line. The summary is the full record of a failure. A repo is never named by its
clone URL, which may hold a password.

Progress and diagnostics go to stderr through `log/slog`'s text handler, at level Info: a line
per repo fetched and a line per failure, each with a timestamp, which a scheduled run's log
needs. A log line names a repo by its folder, as the summary does, and a failure by one line of
its error only: the first, except that git's stderr is cut to its last `fatal:` or `error:`
line when it has one, because `git fetch` writes `From <url>` before the cause. So git's
multi-line stderr stays out of the log and each failure is written in full once, in the
summary. Errors that stop a command before or instead of the run (config, git, lock) go to stderr
too, prefixed `gbu:`. There is no `--verbose` or `--quiet` yet: nothing logs below Info, and the
Info lines are one per repo.

**Signals.** SIGINT and SIGTERM cancel the run's context. The first restores the default
handling, so a second signal kills gbu at once. After the first, gbu waits for its git
children: each gets SIGTERM, and one that ignores it is killed 5 seconds later
([0007](0007-running-git.md)), so a canceled run can take that long to exit.

**git's deadline.** Each git command gets 2 hours. That covers a first clone of a repo of
several gigabytes over a slow link, and still stops a hung fetch before it blocks the next
daily run. It is a constant, not a config key, until someone needs another value.

**Folders.** Before a run, gbu creates the data folder, the cache folder inside it, and the
state folder with mode 0700: the cache holds the contents of private repos. A folder that
already exists keeps its mode, since the user may have chosen it.

**Wiring.** `cmd/gbu` holds `main` and the switch from each config settings type to its adapter,
which it hands to `internal/cli` as a function; everything else, including starting git, is in
`cli`. A settings type with no adapter panics: it is a kind added to config without its
backend.

## Alternatives considered

- **A code for config errors** (sysexits' 78) — rejected: a broken config and a failed backup
  need the same response, a person reading the output, and both leave nothing backed up this
  run.
- **A code for a canceled run** (130, as restic and shells use for SIGINT) — rejected for now:
  a canceled run failed to back up everything, and the summary says it was canceled.
- **restic's and borg's finer codes** (repository missing, wrong password, partial backup) —
  not needed yet: gbu has no password, and a partial run is a failed run
  ([0004](0004-run-and-mirror-cache.md)).
- **The summary on stderr with the log** — rejected: stdout carries the result, so
  `gbu run > last-run.txt` keeps only the summary.
- **`status` exits 0 with no run recorded** — rejected: a schedule that never fired leaves no
  state file, and that is the case `status` exists to show. A fresh install fails `status`
  until its first run, which is true: nothing is backed up yet.
- **A code of its own for a stale last success** — rejected: like a failed run, it needs a
  person to look, and the last line says which it is.
- **Once the schedule's interval as the stale limit** — rejected: a scheduled run that starts a
  little late, or a Mac asleep at the hour, would flag a schedule that works. Twice allows one
  missed run.
- **`status` without the config** — rejected: the interval comes from `schedule`. A config with
  errors stops `status` as it stops `run`.
- **JSON output** — deferred: nothing reads it yet; a `--json` flag can come with a consumer.
- **A config key for git's deadline** — deferred: one more key to document for a value nobody
  has asked to change.
- **No deadline** — rejected: a fetch stuck on a dead connection would block every later
  scheduled run behind the lock.
- **Chmod existing folders to 0700** — rejected: it would undo a mode the user set on purpose.
- **The adapter switch in `cli`** — rejected: map.md gives `cmd/gbu` the job of building
  adapters, and keeping it there lets a test hand `cli` other sources.

## Consequences

A wrapper script can tell success, failure, a bad command line and "already running" apart. A
repo larger than about two hours of download fails its first fetch on every run until the
deadline becomes configurable. Adding a source or destination kind means a case in `cmd/gbu`'s
switch; a missing one panics on the first run that uses it, which a test of the kind catches.

## Amendments

- 2026-12-05: phase 1 code review. A failure's log line carries git's last `fatal:` or `error:`
  line instead of its first, which for `git fetch` is always `From <url>`.
- 2026-12-05: phase 1 code review. `init` prints each next command on its own line, quoted for a
  shell, so it can be copied as it is.
- 2026-12-05: step 3b. A fourth command, `gbu schedule install | remove | status`, whose
  `status` exits 1 when the entry is missing, out of date or not active
  ([0012](0012-schedules.md)).
- 2026-12-05: step 3c. A fifth command, `gbu auth set | remove`, which stores a credential in
  the OS credential store or removes it ([0003](0003-credential-sources.md)). The name comes
  right after the action, before the flags. A missing action or name, a name a store can't
  hold, `set` without `--from-command`, or `--from-command` with `remove` is a usage error
  (exit 2); a failing command or store, or removing a name nothing is stored under, exits 1.
  `set` prints where it stored the credential on stdout, never the secret. `set` replaces every
  other copy and `remove` deletes every copy, on Linux in both the files and the Secret
  Service; a copy that can't be removed fails the command after the rest are tried.
- 2026-12-05: step 3a. A sixth command, `gbu status`, which reports the run state and exits 1
  for a failed or canceled last run, a last success older than twice the schedule's interval,
  or no recorded run. The exit 1 row of the table covers these.
- 2026-12-05: step 3d. After a run, `gbu run` starts the `on_success` or `on_failure` hook
  ([0019](0019-run-hooks.md)). Its output goes to stderr with the log, and it never changes the
  exit code.
- 2026-12-05: step 5a. A seventh command, `gbu verify`, which takes the run lock, checks the
  cache and every destination's copy of each repo the state records, and exits 1 when a copy
  fails or no run is recorded, 3 when a run holds the lock ([0021](0021-verify.md)).
- 2026-12-05: step 4c. An eighth command, `gbu restore`, which makes a checked-out repo from
  one destination or lists a repo's archive refs before a date, and exits 1 when the restore
  is refused, fails or lacks LFS objects ([0020](0020-restore.md)).
