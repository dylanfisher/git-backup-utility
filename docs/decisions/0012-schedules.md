# 0012. gbu schedule writes one OS scheduler entry that runs gbu run with the install's config

- **Date:** 2026-12-05
- **Status:** accepted

## Context

gbu runs once and exits, and the OS scheduler runs it ([0002](0002-cli-run-by-os-scheduler.md)):
launchd on macOS, a systemd user timer or cron on Linux. The config holds the schedule as a preset
and a time ([0006](0006-config-and-state.md)). A scheduled run starts with almost no
environment: launchd and cron give it a PATH of `/usr/bin:/bin`, which on a Mac with Homebrew git
finds Apple's git or none, and none of the shell's `XDG_*` variables. Its output goes nowhere a
user would look unless gbu says where. Tests can't run `launchctl`, `systemctl` or `crontab`
(AGENTS.md).

## Decision

**Commands.** `gbu schedule install | remove | status [--config <path>]`. Each loads the config,
picks the scheduler, and acts on gbu's one entry for the user.

- `install` writes the entry and has the scheduler load it, replacing any entry gbu wrote before,
  then checks with `status` that the scheduler has it active, and fails if not. It prints the
  schedule, the entry and the log.
- `remove` unloads and deletes the entry. With none installed it says so and exits 0.
- `status` reads back the installed job and prints whether the entry is installed and active,
  with the entry and the log. Each entry holds a job record: the job as base64 JSON in a comment
  (in the plist, the service's first line, the crontab marker line), so `status` can tell what
  was installed without parsing three formats, and from any shell. It exits 1, with the
  `install` command to run, when the entry is missing, edited since gbu wrote it, not active,
  runs a gbu binary that no longer exists, or differs in what the config decides: the schedule
  and `at`, or the config path. It exits 0 when only what the shell decides differs (the PATH,
  the XDG variables and so the log file, the gbu binary's path) and adds a note naming each
  difference, because `status` is often run from another shell than `install` (an IDE, cron,
  before `brew shellenv`), and the installed entry still runs as installed.

**Config keys.** `schedule` is `hourly`, `daily` or `weekly`, default `daily`. `at` is `HH:MM`,
24-hour local time, two digits each, default `03:00`; an hourly schedule uses only its minutes.
Weekly runs on Sunday. `scheduler` is `launchd`, `systemd` or `cron`; unset, gbu picks launchd
on macOS and systemd on Linux, and on any other OS asks for the key.

**The job.** The entry runs `<gbu> run --config <config>`, both absolute: `<gbu>` is
`os.Executable()` and `<config>` the config path the install used. `install` refuses a gbu under
a `go-build` folder, since `go run` deletes its binary on exit. It also refuses a control
character in any argument, variable or the log path: a newline ends a crontab line and starts
a new unit file directive, so a config path holding one could add an entry of its own. The check
is one function in the CLI, run before anything is written, rather than one escape per adapter
that each has to get right. The entry sets `PATH` to the
installing shell's PATH, with relative and repeated entries dropped, and `install` fails if no
`git` is on it: the scheduled run then finds the same git, and the same tools a credential
command uses. Each of `XDG_CONFIG_HOME`, `XDG_DATA_HOME` and `XDG_STATE_HOME` that is set to an
absolute path is passed too, so the scheduled run uses the same folders. Nothing else from the
shell is passed: a credential must come from a file, a command or the keychain, not from a
variable exported in the shell ([0003](0003-credential-sources.md)).

**Logs.** launchd and cron append the run's stdout and stderr to `schedule.log` in the state
folder (`~/.local/state/gbu/schedule.log` by default), which `install` creates with mode 0700,
since the log names private repos. systemd sends them to the journal, read with
`journalctl --user -u gbu.service`. `status` prints which.

**Adapters** (`internal/adapter/schedule/`), each running its command through a
`command.Runner`:

- `launchd` writes `~/Library/LaunchAgents/com.github.dylanfisher.gbu.plist` (mode 0644, which
  launchd requires) with `ProgramArguments`, `EnvironmentVariables`, `StartCalendarInterval`
  and the log as `StandardOutPath` and `StandardErrorPath`. It loads it with
  `launchctl bootstrap gui/<uid>`, after `launchctl bootout` if `launchctl print` finds it
  loaded; `print` exiting 113 means not loaded. `bootout` can return before launchd has
  unloaded the agent, and `bootstrap` then fails with "Input/output error", so `install` checks
  `print` every 200 ms, up to 25 times, through an injected clock, and fails if it is still
  loaded. launchd runs a time missed during sleep once, at
  wake.
- `systemd` writes `gbu.service` (`Type=oneshot`, the variables as `Environment=`) and
  `gbu.timer` (`OnCalendar`, `Persistent=true`, so a time missed while off runs at the next
  boot) to `~/.config/systemd/user`, fixed rather than from `XDG_CONFIG_HOME`, since systemd
  reads its own environment. Then `daemon-reload`, `enable` and `restart` of the timer, so a
  running timer takes a changed schedule. `systemctl is-active` exiting 3 or 4 means not
  active; any other failure, such as no user bus, is an error. A user timer runs only while the
  user's systemd instance does: logged in, or always after `loginctl enable-linger`. So
  `install` and `status` ask `loginctl show-user <uid> --property=Linger` and, unless it says
  `yes`, add a note with the command; when loginctl fails, the note carries its error instead of
  failing the command over a hint.
- `cron` keeps the user's crontab and adds one line under a marker comment, which `install`
  replaces and `remove` deletes. The variables go before the command, every word is
  single-quoted, `%` is escaped, and the output is appended to the log. `crontab -l` failing
  with "no crontab" is an empty table.

## Alternatives considered

- **A fixed PATH such as `/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin`** — rejected: it
  guesses where git and a credential command live, and differs from what `gbu run` saw in the
  shell. The install's PATH is the one the user has already tried.
- **Resolving symlinks in the gbu path** — rejected: Homebrew links `bin/gbu` to a versioned
  Cellar path, which an upgrade deletes. The path gbu was started by survives upgrades.
- **Logs in `~/Library/Logs` on macOS** — rejected for the same reason 0006 keeps the config in
  `~/.config`: one layout on both systems. The XDG spec puts logs in the state folder.
- **A log file for systemd too** — rejected: the journal is where Linux users look, and it
  rotates.
- **Picking cron on Linux when `systemctl` is missing** — rejected: the choice would depend on the
  machine instead of the config. `status` and `install` report systemctl's error, and the
  `scheduler` key picks cron.
- **`status` comparing the entry with the one this shell would install** — rejected: a status
  from a shell with another PATH reported "not as the config says" and exited 1, blaming the
  config for a difference in the shell.
- **The installed job in a state file** — rejected: a shell with another `XDG_STATE_HOME` wouldn't
  find it, and it could disagree with the entry. The record in the entry can't.
- **A weekday key for weekly** — deferred until someone needs a day other than Sunday.

## Consequences

Changing `schedule`, `at` or `scheduler` needs `gbu schedule install` again, and `status` says so.
Moving gbu or the config breaks the schedule until the next install. `schedule.log` grows with
every run and isn't rotated yet; a daily run of a few hundred repos adds a few megabytes a year. A user on Linux
who logs out loses scheduled runs until they enable lingering. The tests check the written files
against golden files and the scheduler commands through a fake runner, so whether launchd,
systemd and cron accept them is an owner check by hand.
