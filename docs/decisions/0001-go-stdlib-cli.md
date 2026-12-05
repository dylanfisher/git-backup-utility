# 0001. Write gbu in Go with the standard library, following app-conventions where it applies

- **Date:** 2026-12-05
- **Status:** accepted

## Context

gbu is a public, open-source backup CLI for macOS and Linux, including NAS and ARM boxes. Users
install it by downloading a binary or with `go install`, and run it unattended from a scheduler
([0002](0002-cli-run-by-os-scheduler.md)). The owner's other projects follow `../app-conventions`,
the house style for Swift macOS GUI apps.

## Decision

Go, pinned by the `go` and `toolchain` lines in `go.mod`, with no runtime dependencies beyond the
standard library until a backend needs one (asked for first). The CLI parses flags with `flag`.
Dev tools (golangci-lint with gofumpt, deadcode) live in `tools/go.mod` and run through
`go tool -modfile=tools/go.mod`, so the main module stays free of their dependency graph.

Ported from app-conventions: the one-gate `scripts/check` that runs every step and lists every
failure; tier rules checked by `scripts/arch`; no package dependencies without a reason in a
record; settings in a user-editable file under `~/.config/gbu/`; time and the file system
injected in tests; the voice, Conventional Commits and the `commit-msg` hook; one orchestrating
session with builders in worktrees and review scaled to the change. Not ported, because they are
for Swift GUI apps: AppKit, SwiftPM, macOS 14 as the floor, signing and notarization, command
palettes and the rest of `guide/interaction.md`.

## Alternatives considered

- **Rust** — rejected: also a single binary, but slower builds and more ceremony for a tool that
  mostly does I/O and runs `git`.
- **Swift** — rejected: the house language, but Linux builds and distribution are clumsier and
  the open-source CLI audience is small.
- **cobra or kong for the CLI** — rejected: gbu has a handful of subcommands, which `flag` covers.
- **Dev tools in the main `go.mod`** — rejected: golangci-lint pulls in hundreds of modules that
  every `go install` user would then resolve.
- **`.tool-versions` (mise/asdf) for the Go pin** — rejected: Go fetches the `toolchain` version
  itself, so contributors need no version manager.

## Consequences

One static binary per OS and architecture from `GOOS`/`GOARCH`; a Go 1.27 build runs on macOS
12 (checked on the owner's 2015 MacBook Pro). Backends such as S3 need either a dependency or a
hand-written client; that choice gets its own record when S3 is built.

## Amendments

- 2026-12-05: S3 uses aws-sdk-go-v2 ([0008](0008-s3-via-aws-sdk-go-v2.md)). The owner's rule for
  dependencies: "prefer non-third party", meaning a vendor's official SDK or `golang.org/x` over
  a community package.
