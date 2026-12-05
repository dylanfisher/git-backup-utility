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
- Each key is declared once in `internal/config`, with its name, type, default and description.
  `gbu init` writes a commented default file from that table, and the config reference in the
  docs is generated from it too.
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
