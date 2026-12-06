# 0022. After 1.0.0, stored shapes change forward only, and an older gbu refuses a newer one

- **Date:** 2026-12-05
- **Status:** accepted. Amends [0006](0006-config-and-state.md) (the state's `version` field
  and what happens to a state file from a newer gbu).

## Context

Before `1.0.0`, the Pre-release line in AGENTS.md lets gbu change its config and state in any
way and discard a state file that doesn't match. A released gbu can't: a user upgrades and
downgrades between releases, sometimes by accident (two installs on the `PATH`, a schedule that
names an old binary), and runs them against the same files. gbu keeps four kinds of data
between runs:

- the **config**, written by the user ([0006](0006-config-and-state.md));
- the **state file**, written by gbu only ([0006](0006-config-and-state.md));
- each **destination's copy**: a bare repo for `local` and `git`
  ([0005](0005-destination-kinds.md)), a bare repo's files under a prefix for `s3`
  ([0017](0017-s3-object-layout.md)), with LFS objects beside them ([0018](0018-git-lfs.md));
- the **`refs/gbu/` namespaces**: `refs/gbu/incoming/` stages a fetch in the cache, and
  `refs/gbu/archive/<UTC time>/<ref>` keeps what a fetch or an update would drop, in the cache
  and at every destination ([0004](0004-run-and-mirror-cache.md)).

A newer gbu reading an older shape and an older gbu reading a newer one fail differently. The
first knows both shapes and can convert. The second knows only its own, and the dangerous thing
it can do is read the newer shape as damage and write its own over it.

## Decision

Each kind of data says what is versioned and where, what a newer gbu does with an older shape,
what an older gbu does with a newer one, and which tests guard that.

**State file.**

- `state.json` has a top-level `version`, `core.StateVersion`, now `1`. Every write carries it.
  A file with no `version` was written before the field existed, in the version 1 shape, and
  reads as version 1, so a state file from a release before this one keeps loading.
- A **newer** version stops `gbu run` right after it takes the run lock: it fetches nothing,
  writes nothing, and fails with `core.ErrStateNewer`, which names the file, its version
  and the newest this gbu reads, and says to run a gbu at least as new. `gbu status` prints the
  same and exits 1. Moving the file aside lets the older gbu run, at the cost of the rename
  mapping and the unlisted marks; it is the user's choice, never gbu's.
- An **older** version is migrated forward when read: one function per step from version `n` to
  `n+1`, applied in order to the raw JSON, then decoded strictly at the current version. The run
  writes the result at the current version, after which the older gbu refuses the file. None
  exists yet, because version 1 is the first.
- A version below 1, or one that isn't an integer, is a mismatch. A file at a version this gbu
  knows that doesn't decode (a hand edit, damage) is discarded with a warning, as before
  ([0006](0006-config-and-state.md)), both before and after `1.0.0`: refusing it would stop
  every backup over a mapping whose loss costs none.
- `internal/core/testdata/state-shape.txt` pins every JSON key path of `core.State` with its Go
  type, and a test fails when the shape differs. Before `1.0.0`, a change rewrites that file
  and keeps `StateVersion` at 1. From `1.0.0`, any change to it, an added optional key included,
  bumps `StateVersion` and adds the migration: an older gbu reading a newer key it doesn't know
  would otherwise discard the file rather than refuse it.
- `internal/core/testdata/state/<release>.json` holds a state file written by that gbu release,
  with every key set. A test loads every file there, and they are never edited or deleted from
  `1.0.0` on. The commit that bumps `StateVersion` adds the state file of the release before if
  no file there holds that shape yet. `0.1.27.json` is the first.

**Config.**

- No version field. gbu never writes the user's config; `gbu init` only creates a new one.
- An **older** gbu already refuses a newer config loudly: an unknown key, kind or value is an
  error with its line, and gbu doesn't run. Nothing is written, so nothing is lost.
- A **newer** gbu reads every older config of the same major version unchanged: within a major
  version a key or kind is only ever added, optional, with a default that keeps the old
  behavior. Removing, renaming or narrowing a key, or changing what a value means, is a major
  version, and that release's error for the old key names its replacement.
- `internal/config/testdata/<release>.json` is a config for that release that sets every key and
  uses every kind, and a test loads every file there. A release that adds a key adds a file.
  `0.1.27.json` is the first.

**Destination copies (`local`, `git`, `s3`) and the cache.**

- No marker object or file. A copy is a bare repo, or a bare repo's files plus `lfs/objects/`,
  and git reads it without gbu. gbu's own additions are the layout under the root
  (`<host>/<owner>/<name>.git`) and the archive refs.
- Within a major version the layout changes only by adding paths that an older gbu of that
  major version leaves alone. A path never changes meaning.
- An older gbu never deletes what it didn't write: deleting old packs (plan step 5b) and
  archive refs (step 5d) touches only the pack, index, loose-object and archive-ref names it
  writes itself, so whatever a newer 1.x added survives. An `s3` rename already copies every
  object under the prefix.
- An incompatible layout is a major version, and it goes to a new place under the destination's
  root that the old layout's paths can't produce ([0004](0004-run-and-mirror-cache.md) has the
  path rules). The older gbu never writes into it, and the new gbu leaves the old copies where
  they are: backups are never discarded. The release that needs it decides the name and how the
  first run carries each repo across.
- The cache is gbu's to rebuild ([0004](0004-run-and-mirror-cache.md)). A change to its layout
  follows the state, which maps each repo to its cache folder.

**`refs/gbu/` namespaces.**

- `refs/gbu/incoming/` and `refs/gbu/archive/` keep their names and meaning within a major
  version, and so does the archive ref's name, `refs/gbu/archive/<YYYYMMDDTHHMMSSZ>/<ref>`,
  which retention (plan step 5d) parses.
- A new kind of gbu ref takes a new name under `refs/gbu/`, never a retired one. Within a major
  version it stays in the cache: `local` and `git` copy named namespaces only, but an `s3`
  update writes the bucket's `packed-refs` from the cache's refs and would drop a namespace an
  older gbu doesn't know ([0017](0017-s3-object-layout.md)). Carrying a new namespace to
  destinations is a major version.

**Before and at `1.0.0`.** Until the owner deletes the Pre-release line, the state version stays
1, a state file that doesn't match is discarded, and a breaking change to the state or the
config may replace that kind's files under testdata in the same commit. At `1.0.0` the owner, or
the release commit, checks in `internal/core/testdata/state/1.0.0.json` (written by 1.0.0, every
key set) and `internal/config/testdata/1.0.0.json`, and the rules above hold from then on.

## Alternatives considered

- **A `version` field in the config** — rejected: the user writes the config, so they would
  have to keep the number right, and strict keys already make an older gbu refuse a newer
  config with the line at fault.
- **A layout marker object at each destination's root** (`gbu-layout.json`) — rejected for
  now: it protects only once every older gbu checks it, costs a request per destination per
  run, and adds an object no git reads. Putting an incompatible layout in a new place gives an
  older gbu nothing to damage without one.
- **Refusing a state file that doesn't decode at a known version** — rejected: it would stop
  every backup until the user deleted the file, to protect a mapping that costs no backup to
  lose.
- **Discarding a state file from a newer gbu, as before** — rejected: the next run would write
  the older shape over it and lose what the newer gbu recorded, and the user would not know.
- **Treating a missing `version` as a mismatch** — rejected: every state file written before
  this record would be discarded on the first run after the upgrade, and the fixture from the
  release before couldn't load.

## Consequences

A downgrade after an upgrade that changed the state stops `gbu run` and `gbu status` with a
message that says why, until the user upgrades again or moves the state file aside. Every
change to `core.State` shows up as a diff of `state-shape.txt`, so a parallel branch that adds a
field (plan step 5b's repack time, say) rewrites that file at merge. Adding a config key costs a
line in a testdata file per release; removing one is visible as a failing test.
