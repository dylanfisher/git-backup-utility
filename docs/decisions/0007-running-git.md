# 0007. gbu runs the system git, and a token never appears in arguments, URLs or files

- **Date:** 2026-12-05
- **Status:** accepted

## Context

gbu clones, fetches and pushes. A token embedded in a clone URL ends up in `.git/config` on disk,
and one passed as an argument shows up in `ps` output to anyone on the machine.

## Decision

- gbu runs the `git` binary it finds on `PATH`, or the one the config names, and checks for a
  minimum version when it starts. The builder picks that minimum and records it here; it has to
  include the git that ships with macOS 12's command-line tools.
- Every invocation goes through one helper in `internal/lib`. It sets `GIT_TERMINAL_PROMPT=0` (so
  a missing credential fails instead of hanging a scheduled run), `LC_ALL=C` (so output can be
  parsed), and a context deadline per operation. It returns stderr inside the error. A canceled
  context kills the child.
- The user's global and system git config don't apply to anything gbu runs. A `url.insteadOf`
  rule that rewrites https to ssh would otherwise send a fetch around the token, and settings
  such as `fetch.prune` or `transfer.fsckObjects` would change what a backup keeps. The builder
  picks the mechanism the minimum git version supports and records it here. SSH is unaffected:
  `~/.ssh/config` and the agent belong to ssh, not to git's config.
- Credentials reach git through a credential helper that reads the token from an environment
  variable set only on that child process. The helper list is reset first, so the user's own
  helper (the macOS keychain helper, for one) neither answers for gbu nor stores its token.
  Remote URLs stored in repos never contain a token.
- Tests may run the real `git` against repos under `t.TempDir()`. No test touches the network
  (AGENTS.md).

## Alternatives considered

- **go-git** — rejected: a large dependency that lags git on protocol features, LFS and odd server
  behavior, and users already trust their own git.
- **A token in the URL or in `http.extraHeader`** — rejected: one is written to disk, and the other
  is visible in the process list.
- **Honor the user's git config** — rejected: a backup would then fetch differently on each
  machine, and the common https-to-ssh rewrite bypasses the configured credential.

## Consequences

git becomes a runtime requirement, checked by `gbu run` and documented. `git` destinations over
SSH use the user's SSH setup; over HTTPS they need a credential from gbu's config, because the
user's own credential helper isn't consulted.

## Amendments

- 2026-12-05: review before phase 1. gbu's git no longer reads the user's git config, and the
  credential helper list is reset before gbu's helper. The record used to say gbu "behaves like
  the user's own git". Owner: "update based on your recommendation and best judgement".
