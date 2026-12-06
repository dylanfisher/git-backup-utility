# AGENTS.md

Instructions for AI coding agents working in this repo. Humans: see [README.md](README.md).

**Keep this file under 700 words.** Anything longer lives in `docs/` and is linked from here.

## Stack

- **Language:** Go, pinned by the `go` and `toolchain` lines in `go.mod`. Builds `gbu`, one static binary for macOS and Linux
- **Package manager:** Go modules. Dev tools (golangci-lint, deadcode) are pinned in `tools/go.mod`, run as `go tool -modfile=tools/go.mod <tool>`
- **Framework:** none; standard library and `flag` for the CLI. One dependency: AWS SDK for Go v2, only in `internal/adapter/dest/s3` ([0008](docs/decisions/0008-s3-via-aws-sdk-go-v2.md))
- **Test framework:** `go test`
- **Layout:** `cmd/gbu` entry, `internal/` tiers; tests beside the code as `*_test.go` — tiers and search recipes: [docs/map.md](docs/map.md)
- **Version:** [Semantic Versioning](https://semver.org), in `VERSION`. Bump rules: [docs/writing.md](docs/writing.md#versioning)
- **Reference docs:** [docs/reference.md](docs/reference.md) says which local source answers which question. Check it before the web.

## Commands

| Task | Command |
|---|---|
| Install / bootstrap | `./scripts/setup` |
| Run locally | `./scripts/dev` |
| Run tests | `./scripts/test` |
| Run the tests for what you changed | `./scripts/test --changed` |
| Bump the version | `./scripts/version <major\|minor\|patch>` |
| Build release binaries into `dist/` | `./scripts/release` |
| Gate without the tests: seconds | `./scripts/check --static` |
| **Full gate** | `./scripts/check` |

`./scripts/check` is the gate — see Definition of done. Iterate with `./scripts/test --changed`; run `check` once, at the end. Work split across subagents follows [docs/agent-rules.md](docs/agent-rules.md).

**Read narrowly.** Find the spot with `grep -n`, then Read about 60 lines around it (offset/limit). Read a whole file only if it's under ~200 lines.

## Principles

Non-negotiable, regardless of stack. Rationale: [docs/principles.md](docs/principles.md).

1. **Single source of truth.** Every fact — a constant, type, config value, copy string — is defined once and imported. Never re-declare, never re-derive. **Search before you create** — [docs/map.md](docs/map.md) has the recipes.
2. **Match the surrounding code.** Consistency beats personal preference. Read a neighboring file before writing a new one; map.md says which one is the neighbor.
3. **DRY on the third occurrence, not the second.** Premature abstraction costs more than duplication.
4. **Smallest change that solves the problem.** No drive-by refactors, renames, or reformatting outside the task.
5. **Fail loudly.** No empty catches, no silent fallbacks, no defaults that mask a missing value.
6. **Delete, don't comment out.** Git remembers.
7. **No new dependencies without asking first.** Say what it's for and what it replaces. Prefer first-party: the vendor's official SDK, or `golang.org/x`.
8. **Style is the formatter's job.** If a tool enforces it, it does not belong in this file or in review.
9. **Tests are deterministic.** No waiting on real time: inject the clock or wait on a condition. A flaky test gets a hunt for the cause, not a rerun.

## Boundaries

- **Tests are hermetic.** No network, no real GitHub or S3, and no `security`, `launchctl` or `systemctl`: use the fakes in `internal/core/coretest` and files under `t.TempDir()`.
- **Don't touch the owner's system.** Never run `gbu schedule install`, `gbu auth set`, or a backup to a real destination without asking: they change real launchd jobs, keychain entries and backups.
- **Sources are read-only.** No code path writes to or deletes from a source host such as GitHub.
- **`tools/` is dev-only.** Add a dev tool with `go get -tool -modfile=tools/go.mod`; never in the main `go.mod`.
- **Commit locally; never push.** The owner pushes.
- **Every commit bumps the version**, in that same commit — never a separate bump commit. [docs/writing.md](docs/writing.md#versioning) says by how much, and who bumps when subagents build.
- **Pre-release:** breaking changes are fine. gbu's own config and state have one shape — no version fields, migrations, or compatibility shims; state that doesn't match is discarded. Backups are never discarded. Delete this line at the first production release.
- Never write, print, or `op read` a plaintext secret. `.env.example` holds `op://` references; they resolve via `op run` at runtime.

## Definition of done

- `./scripts/check` passes clean.
- New behavior has a test that fails without the change.
- No new dependencies, no new files outside the agreed layout, no TODOs left behind.
- Every choice a reader would otherwise reopen, behavior included, has a record in `docs/decisions/` ([docs/map.md](docs/map.md#decision-records)).
- Comments, docs, and commit messages follow [docs/writing.md](docs/writing.md).
