# 0007. gbu runs the system git, and a token never appears in arguments, URLs or files

- **Date:** 2026-12-05
- **Status:** accepted

## Context

gbu clones, fetches and pushes. A token embedded in a clone URL ends up in `.git/config` on disk,
and one passed as an argument shows up in `ps` output to anyone on the machine.

## Decision

- gbu runs the `git` binary it finds on `PATH`, or the one the config names, and checks for a
  minimum version when it starts. The minimum is **git 2.32.0**, the first with
  `GIT_CONFIG_GLOBAL` (see below). The command-line tools for macOS 12 from Xcode 13.3 on ship
  2.32 or later; the current ones (Xcode 14.2) ship 2.37.1, checked on the owner's macOS 12
  machine. Older Xcode 13 tools may ship 2.30, and gbu asks for an update of the tools there.
- Every invocation goes through one helper in `internal/lib/git`. It sets
  `GIT_TERMINAL_PROMPT=0` (so a missing credential fails instead of hanging a scheduled run),
  `LC_ALL=C` (so output can be parsed), and a context deadline per operation. It returns stderr
  inside the error, with the subcommand but never the arguments or the environment. A canceled
  context sends SIGTERM to git's process group, which reaches the helpers git started
  (`git-remote-https`, `ssh`, `index-pack`) and lets git remove its lock files. A git still
  running 5 seconds later is killed, and so is any helper left in the group once git is gone.
- Arguments from outside, such as a remote URL or a ref name, follow `--end-of-options` (git
  2.24), and a remote that starts with `-` is refused. git's defaults already refuse the `ext::`
  transport, and with the user's config kept out nothing turns it back on, so gbu adds no
  `protocol.*` setting.
- The user's global and system git config don't apply to anything gbu runs. A `url.insteadOf`
  rule that rewrites https to ssh would otherwise send a fetch around the token, and settings
  such as `fetch.prune` or `transfer.fsckObjects` would change what a backup keeps. Each child
  gets `GIT_CONFIG_NOSYSTEM=1` and `GIT_CONFIG_GLOBAL=/dev/null`, which also skips the system
  config of Apple's git (the one that turns on the keychain helper). Every other `GIT_*`
  variable inherited from gbu's environment is removed, since `GIT_CONFIG_PARAMETERS`,
  `GIT_CONFIG_COUNT` or `GIT_DIR` would bring config or a repository in from outside; only
  `GIT_SSH`, `GIT_SSH_COMMAND` and `GIT_SSH_VARIANT` stay, because they belong to the user's ssh
  setup. A child with no repository runs in `/`, so a repository around gbu's working directory
  can't contribute its config. SSH is unaffected: `~/.ssh/config` and the agent belong to ssh,
  not to git's config.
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
- **Keep the user's config out by pointing `HOME` and `XDG_CONFIG_HOME` at an empty directory**,
  which works on gits older than 2.32 — rejected: it also changes `HOME` for everything git
  starts, such as curl's `~/.netrc` lookup and `~` in paths, and it would need a second code
  path by version. Requiring 2.32 costs only users of the oldest Xcode 13 tools an update.
- **SIGKILL on cancel** — rejected: git gets no chance to remove `.lock` files, and a stale ref
  lock fails every later fetch into that repo until someone deletes it.

## Consequences

git becomes a runtime requirement, checked by `gbu run` and documented. `git` destinations over
SSH use the user's SSH setup; over HTTPS they need a credential from gbu's config, because the
user's own credential helper isn't consulted.

## Amendments

- 2026-12-05: review before phase 1. gbu's git no longer reads the user's git config, and the
  credential helper list is reset before gbu's helper. The record used to say gbu "behaves like
  the user's own git". Owner: "update based on your recommendation and best judgement".
- 2026-12-05: step 1b. Set the minimum git to 2.32.0 and the isolation to
  `GIT_CONFIG_NOSYSTEM` plus `GIT_CONFIG_GLOBAL=/dev/null`, with inherited `GIT_*` variables
  removed. Recorded how a cancel stops git's process group and how outside arguments are kept
  from reading as options.
