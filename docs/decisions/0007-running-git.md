# 0007. gbu runs the system git, and a token never appears in arguments, URLs or files

- **Date:** 2026-12-05
- **Status:** proposed

## Context

gbu clones, fetches and pushes. A token embedded in a clone URL ends up in `.git/config` on disk,
and one passed as an argument shows up in `ps` output to anyone on the machine.

## Decision

- gbu runs the `git` binary it finds on `PATH`, or the one the config names, and checks for a
  minimum version when it starts. The builder picks that minimum and records it here; it has to
  include the git that ships with macOS 12's command-line tools.
- Every invocation goes through one helper in `internal/lib`. It sets `GIT_TERMINAL_PROMPT=0` (so
  a missing credential fails instead of hanging a scheduled run), `LC_ALL=C` (so output can be
  parsed), and a context deadline per operation. It returns stderr inside the error.
- Credentials reach git through a credential helper that reads the token from an environment
  variable set only on that child process. Remote URLs stored in repos never contain a token.
- Tests may run the real `git` against repos under `t.TempDir()`. No test touches the network
  (AGENTS.md).

## Alternatives considered

- **go-git** — rejected: a large dependency that lags git on protocol features, LFS and odd server
  behavior, and users already trust their own git.
- **A token in the URL or in `http.extraHeader`** — rejected: one is written to disk, and the other
  is visible in the process list.

## Consequences

git becomes a runtime requirement, checked by `gbu run` and documented. gbu behaves like the
user's own git, including their SSH setup for `git` destinations.
