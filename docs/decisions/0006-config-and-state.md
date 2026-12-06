# 0006. Config is commented JSON under ~/.config/gbu, with every key declared once

- **Date:** 2026-12-05
- **Status:** accepted; amended by `0022-stored-shapes.md` (the state's `version`, and a state
  file from a newer gbu)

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
  - A leading UTF-8 byte order mark is skipped, and columns on the first line count from the
    character after it, as an editor shows them.
  - Integers take plain integer syntax only: `1.0`, `1e2` and a fraction are errors, so a value
    means what it looks like.
  - A string that is empty or only spaces counts as empty, and a required string can't be.
- Each key is declared once in `internal/config`, with its name, type, default and description.
  `gbu init` writes a commented default file from that table, and the config reference in the
  docs is generated from it too.
  - The reference is `docs/config.md`. A test in `internal/config` renders it from the table
    and fails when the file differs, so the gate catches a key changed without the docs;
    `go test ./internal/config -run TestConfigReferenceIsCurrent -update` rewrites it. The
    renderer lives in the test, not in gbu: no command needs it, and the gate fails on code
    that `main` can't reach. A `gbu` flag or a `go generate` program was rejected for the same
    reason, and because the repo's other generated files (the launchd and systemd units) are
    golden files under `-update` already.
  - The table is split into one file per feature or kind (`concurrency.go`, `source_list.go`,
    `dest_local.go`), each registering itself from `init`. A new kind adds one file; a new
    top-level key adds one file and one field to `Config`. Keys and kinds are listed in name
    order wherever they appear.
  - `sources` and `destinations` are lists of objects, each with a `kind` and a `name`. Names
    are unique within each list, because logs, the run summary and the run state refer to an
    entry by name. Both lists are required and must not be empty: a config that backs up
    nothing, or to nowhere, is a mistake.
  - `concurrency` defaults to 4 and runs from 1 to 64. The run sizes its pool of git processes
    from it; past 64 the network limits a run anyway, and the cap stops a typo such as 4000
    from opening thousands of connections to one host.
  - `repack_days` defaults to 7 and runs from 1 to 365: how many days pass between repacks of
    each cache repo and each `local` copy ([0004](0004-run-and-mirror-cache.md)).
  - `archive_days` has no default and runs from 7 to 36500: how many days archive refs are
    kept, in the cache and at every destination ([0004](0004-run-and-mirror-cache.md),
    Archive retention). Absent keeps them forever. Zero is refused rather than read as
    forever, so a value always means a retention; the floor of a week stops a value meant in
    months or years from removing a force-push's history before anyone looks. It is one
    top-level key, not a per-destination one, so every place keeps the same archive refs.
  - An optional key that is absent and has no default reads as its type's zero value. The
    default file shows such a key commented out.
  - Paths in the config (a `local` destination's `path`, a path in a `list` source's `repos`)
    must be absolute or start with `~/`. A relative path is an error, because a scheduled run
    starts in a folder the user didn't choose. `~user/` isn't supported. A `repos` entry is a
    URL when git would read it as one (a scheme and `://`, or a colon with no slash before
    it, as in `git@host:path`, or `:path`, which git reads as an empty host), and a path
    otherwise, so `/srv/a:b` is a path. A URL is kept as written, since git decides what it
    means; a path is cleaned (`/a/b/` becomes `/a/b`).
  - A `repos` entry starting with `-` is an error, whatever follows, because git would read it
    as an option such as `--upload-pack`.
  - A scp-style entry with no host (`:path`, `user@:path`) is an error: git would run ssh with
    an empty host, and the `list` source can't name the repo, so every run would fail it.
  - A kind may check a rule across its keys, reported at the entry: a `git` destination's
    `init` needs an `ssh` or `file` URL. Its `url` is checked when the file loads
    ([0005](0005-destination-kinds.md) has the rules), so a bad template fails every run
    before it starts rather than one repo at a time.
  - The default file can't name the user's repos or folder, so it holds an empty `sources` and
    `destinations` with one commented-out example entry per kind, and each key's description
    above it. It parses, and fails validation only on the two empty lists, whose errors say to
    add one. Uncommenting the examples gives a file that validates; tests check both.
- The data folder is `$XDG_DATA_HOME/gbu/` (default `~/.local/share/gbu/`) and holds the mirror
  cache ([0004](0004-run-and-mirror-cache.md)). An `XDG_*` variable set to a relative path is
  ignored, as the XDG spec requires.
- The schedule is a preset plus a time: `"schedule": "daily"` (also `hourly` or `weekly`), and
  `"at": "03:00"` in local time. Every scheduler can express that. Both have those defaults;
  `at` is two-digit 24-hour `HH:MM`, weekly runs on Sunday, and an optional `"scheduler"`
  (`launchd`, `systemd` or `cron`) overrides the one picked by OS ([0012](0012-schedules.md)).
- `on_success` and `on_failure` are optional top-level strings, each a line for `/bin/sh -c`
  that `gbu run` starts after a run with that outcome ([0019](0019-run-hooks.md)). Unset, no
  hook runs; an empty string is an error. Their examples in the default file ping
  healthchecks.io and post the summary to ntfy.
- Run state (the last run, each repo's result per destination, repos no longer listed, and the
  mapping from a repo's ID to its cache path and to the path each destination last used) is JSON
  under `$XDG_STATE_HOME/gbu/` (default `~/.local/state/gbu/`). gbu writes it and never asks the
  user to edit it.
  - The file is `state.json` (`core.State`), next to the lock file. A run reads it after
    taking the lock and writes it whole before letting the lock go, and after each rename move
    ([0004](0004-run-and-mirror-cache.md)), through a temporary file that is synced and renamed
    over it, `0600`, so a crash leaves the old state or the new one.
    A dry run neither reads nor writes it.
  - It holds the last run (times, outcome, each source's listing, and the listed repos the run
    refused for a bad name or a clash), when the last run that didn't fail finished, and per
    repo: its key (`id:<ID>`, or `path:<host>/<owner>/<name>.git` for a repo with no ID), its
    cache folder relative to the cache root, the sources that last listed it, its last fetch
    result, since when its sources no longer list it (`unlisted_since`), when its cache was
    last repacked (`last_repack`, [0004](0004-run-and-mirror-cache.md)), and per destination
    that has held it, its place relative to the destination's root, its last update result
    and, at `local`, when its copy was last repacked.
    A step a run skipped keeps its last result.
    Places are relative, so moving the data folder starts new caches rather than moving them.
  - A file that doesn't decode into that shape (bad JSON, an unknown key, a place that makes
    no valid path) is discarded with a warning and the run goes on as on a first run: it costs
    the rename mapping and the unlisted marks, never a backup. A file that can't be read at all
    stops the run, since writing over it could hide why. Failing to write it fails the run.
  - It starts with a `version`. A file from a newer gbu stops the run and is left as it is;
    one from an older gbu is migrated forward ([0022](0022-stored-shapes.md)).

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
- 2026-12-05: after review of step 1c: byte order mark, plain integer syntax, empty strings,
  the `concurrency` cap, optional keys, URLs kept as written, and the leading `-` rule.
- 2026-12-05: step 1f. Removed the table's way to tell an absent optional key from one set to
  its zero value, and its boolean type: no key used them, and the gate fails on unused code.
  The key that first needs either adds it back.
- 2026-12-05: phase 1 code review. A `repos` entry is a URL or a path by git's own rule, which
  config, the `list` source, the run and the git runner now share: a leading colon is scp-style
  with an empty host, and a `://` after a slash, or after a scheme git doesn't accept, doesn't
  make a URL. A scp-style entry with no host is an error.
- 2026-12-05: step 3b. The `schedule`, `at` and `scheduler` keys: defaults, the HH:MM format,
  weekly on Sunday, and the scheduler picked by OS ([0012](0012-schedules.md)).
- 2026-12-05: step 4a. The `git` destination's `init` is a boolean, and a kind can check a
  rule across its keys.
- 2026-12-05: step 2d. The state file's name, contents, atomic write, and what happens to one
  that doesn't match or can't be read. Review: written after each rename move too, and
  `unlisted_since` instead of a gone-upstream mark.
- 2026-12-05: step 3d. The `on_success` and `on_failure` keys ([0019](0019-run-hooks.md)).
- 2026-12-05: step 6c. The state's `version`, and what a newer or an older one does
  ([0022](0022-stored-shapes.md)).
- 2026-12-05: step 5b. The state records when each cache repo and each `local` copy was last
  repacked, and the `repack_days` key ([0004](0004-run-and-mirror-cache.md)).
- 2026-12-05: step 6b. Where the generated config reference lives, and how the gate keeps it
  current.
- 2026-12-05: step 5d. The optional `archive_days` key, 7 to 36500, absent keeping archive
  refs forever.
