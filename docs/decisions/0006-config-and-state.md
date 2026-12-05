# 0006. Config is commented JSON under ~/.config/gbu, with every key declared once

- **Date:** 2026-12-05
- **Status:** accepted

## Context

gbu reads one user-edited file that lists sources, destinations, credentials
([0003](0003-credential-sources.md)) and the schedule ([0002](0002-cli-run-by-os-scheduler.md)).
app-conventions keeps settings in `~/.config/<app>/config.json`, allows comments and trailing
commas, and declares each key once, generating both the parser and the default file from it.
gbu has no dependencies ([0001](0001-go-stdlib-cli.md)), and the standard library parses JSON but
not TOML or YAML.

## Decision

- The config is `$XDG_CONFIG_HOME/gbu/config.json` (default `~/.config/gbu/config.json`) on macOS
  and Linux. `--config <path>` overrides it.
- Comments (`//`) and trailing commas are allowed. A small scanner strips them before
  `encoding/json` reads the file. Unknown keys are an error, and so is any invalid value: gbu
  reports every error with its line number and doesn't run.
  - The scanner replaces comments and trailing commas with spaces and keeps newlines, so every
    line and column in an error is the one in the file as written. `/* */` comments are an
    error that says to use `//`. A comma counts as trailing only after a value, so `[,]` is
    still invalid JSON.
  - A JSON syntax error stops parsing, so only the first is reported. Every problem in the
    values is reported together: unknown or repeated key, wrong type, missing required key,
    value out of range, unknown kind, name used twice.
  - A missing config file is an error that names the path and suggests `gbu init`.
- Each key is declared once in `internal/config`, with its name, type, default and description.
  `gbu init` writes a commented default file from that table, and the config reference in the
  docs is generated from it too.
  - The table is split into one file per feature or kind (`concurrency.go`, `source_list.go`,
    `dest_local.go`), each registering itself from `init`. A new kind adds one file; a new
    top-level key adds one file and one field to `Config`. Keys and kinds are listed in name
    order wherever they appear.
  - `sources` and `destinations` are lists of objects, each with a `kind` and a `name`. Names
    are unique within each list, because logs, the run summary and the run state refer to an
    entry by name. Both lists are required and must not be empty: a config that backs up
    nothing, or to nowhere, is a mistake. `concurrency` defaults to 4 and must be at least 1.
  - Paths in the config (a `local` destination's `path`, a path in a `list` source's `repos`)
    must be absolute or start with `~/`. A relative path is an error, because a scheduled run
    starts in a folder the user didn't choose. `~user/` isn't supported. A `repos` entry is a
    URL when git would read it as one (it has `://`, or a colon before any slash, as in
    `git@host:path`), and a path otherwise.
  - The default file can't name the user's repos or folder, so it holds an empty `sources` and
    `destinations` with one commented-out example entry per kind, and each key's description
    above it. It parses, and fails validation only on the two empty lists, whose errors say to
    add one. Uncommenting the examples gives a file that validates; tests check both.
- The data folder is `$XDG_DATA_HOME/gbu/` (default `~/.local/share/gbu/`) and holds the mirror
  cache ([0004](0004-run-and-mirror-cache.md)). An `XDG_*` variable set to a relative path is
  ignored, as the XDG spec requires.
- The schedule is a preset plus a time: `"schedule": "daily"` (also `hourly` or `weekly`), and
  `"at": "03:00"` in local time. Every scheduler can express that.
- Run state (the last run, each repo's result per destination, repos gone upstream, and the
  mapping from a repo's ID to its cache path and to the path each destination last used) is JSON
  under `$XDG_STATE_HOME/gbu/` (default `~/.local/state/gbu/`). gbu writes it and never asks the
  user to edit it.

## Alternatives considered

- **TOML or YAML** — rejected for v1: friendlier to write, but each needs a parser dependency.
- **Cron expressions for the schedule** — deferred: launchd can't express steps or ranges without
  expanding them into many entries. A preset plus a time covers "daily at 3".
- **macOS `~/Library/Application Support`** — rejected: gbu is a cross-platform CLI, and the
  house style already uses `~/.config` on macOS.

## Consequences

Configs can be copied between machines and kept in a dotfiles repo, because they hold no secrets.
Adding a key means one entry in the table; the parser, the default file and the docs follow it.

## Amendments

- 2026-12-05: the state also records, per destination, each repo's last path and result, so a
  rename can move the copy at the destination ([0005](0005-destination-kinds.md)).
- 2026-12-05: step 1c settled how the scanner, errors, key table, paths and default file work
  (the sub-points under Decision), and where the data folder is.
