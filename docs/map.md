# Code map

Where things live, and how to find one before you build a second. Read this before creating any
new file.

This file describes **shape, not contents** — conventions and search commands, never an inventory.
An inventory would be a second copy of facts the code already holds, it would rot within a week,
and it would have no error message when it diverged. If you catch yourself listing what exists
here, stop: the grep is the list.

## Find before you create

The single rule that matters. AGENTS.md principles 1–3 (single source of truth, match the
surrounding code, DRY on the third occurrence) all depend on it — none of them can be followed
against a codebase you haven't searched.

| Before adding… | Run |
|---|---|
| any named thing | `rg -i '<name>' --type go` |
| a source, destination or scheduler | `ls internal/adapter/*/` — one package per backend |
| a domain type or interface | `rg '^type <Name>' --type go internal/core/` |
| a helper | `rg '^func [A-Z]' internal/lib/` |
| a config key | `rg '<key>' internal/config/` — config is read in one package only |
| a subcommand or flag | `ls internal/cli/` |
| a change to how something behaves | `rg -il '<topic>' docs/decisions/` — read the record that governs it first |

If a search turns up something close but not identical, that's the second occurrence. Use it or
duplicate it — do not abstract yet (principle 3).

## Tiers

The default vocabulary below is a recommendation, not a mandate. **Rename these to whatever fits
the project** — `modules`, `services`, `packages`, `internal` are all fine. What must not change is
the dependency direction.

| Tier | Path | What belongs here | May import from |
|---|---|---|---|
| **entry** | `cmd/gbu` | `main`: builds the adapters from config and hands them to `cli`. Wiring only, no logic. | anything below |
| **cli** | `internal/cli` | One file per subcommand (`run`, `schedule`, `list`…): parse flags, call core, print. | core, adapter, config, lib |
| **core** | `internal/core` | Domain types and the `Source`, `Destination` and `Scheduler` interfaces, plus the backup run that drives them. No I/O of its own. | lib |
| **adapter** | `internal/adapter` | One package per backend under `source/`, `dest/`, `schedule/`, `secret/` (`source/github`, `dest/s3`, `schedule/launchd`, `secret/keychain`). Implements a core interface. | core, lib — never another adapter |
| **config** | `internal/config` | The one package that reads the config file and environment, and fails on a missing or invalid key. | lib |
| **lib** | `internal/lib` | Project-agnostic helpers: running `git`, the clock, file-system access. Portable as-is. | nothing in this table |

**Dependency direction is one-way: entry → cli → adapter → core → lib.** Never upward, and never
sideways between adapters: `dest/s3` does not import `dest/local`. Something two adapters need goes
in core (if it is domain) or lib (if it is not).

`scripts/arch` enforces this table: it reads every package's imports with `go list` and fails on
any edge the table forbids. That script, not this paragraph, is the rule. Change both together.

## Naming

- Go idiom wins over the generic rules: package names are short, lowercase and singular (`dest`,
  not `destinations`); the package name is not repeated in its identifiers (`s3.Destination`, not
  `s3.S3Destination`).
- An adapter package is named after its backend (`github`, `s3`, `launchd`) and exports the core
  interface it implements by that interface's name.
- One main type per file; the file is named after it in `snake_case.go`.
- Tests sit beside what they test (`foo_test.go`), never in a mirrored tree. Test fakes for a core
  interface live in `internal/core/coretest`.

## Promotion

Things move up a tier deliberately, never by accident:

- **Third occurrence** → extract to the lowest tier that all three callers can reach (principle 3).
- **Two adapters need the same code** → domain logic moves into core, plumbing into lib.
- **A core helper loses its domain knowledge** → it belongs in lib; move it down.
- **A lib helper grows a config read or a domain type** → it was never lib; move it up.

A promotion is its own commit, separate from whatever work revealed it (principle 4).

## Decision records

`docs/decisions/NNNN-slug.md`, copied from `0000-template.md`. Record every choice a reader would
otherwise reopen: an approach, a rejected alternative, and behavior the owner decided (what a run
backs up, what it keeps, when it deletes). Records double as the behavior spec, and a brief quotes
the one that governs its step. Expect about one per feature.

- **Find the governing record before changing a behavior** (the recipe above). A change that
  contradicts one amends it in the same commit.
- **Amend, don't pile up.** A refinement edits the record in place and adds a dated line under
  `## Amendments`. A later record that changes part of an earlier one names it in its own Status,
  and the earlier record's Status says `amended by NNNN` and what. `superseded by` is for a record
  whose decision no longer holds at all.
- **Numbers are taken in order and never reused.** When several agents work at once, the
  orchestrator hands out the numbers ([agent-rules.md](agent-rules.md)); a builder never picks
  its own, or two branches take the same one and one gets renumbered.

## Untracked state — `tmp/`

Git ignores `tmp/`. It holds working state that has to outlive a session but isn't part of the
project: a plan in progress, `tmp/handoff.md`, the owner's screenshots in `tmp/shots/`, and
cloned reference docs in `tmp/docs/` ([reference.md](reference.md)). A session's scratchpad is
wiped when the session ends or crashes; `tmp/` is not. Nothing in the build or tests reads it.

<!-- paths: cmd/gbu internal/cli internal/core internal/adapter internal/config internal/lib -->
<!-- ↑ scripts/check verifies every path above exists. Keep it in sync with the Tiers table;
     a rename that misses this line fails the gate, which is the point. -->
