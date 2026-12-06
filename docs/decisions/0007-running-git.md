# 0007. gbu runs the system git, and a token never appears in arguments, URLs or files

- **Date:** 2026-12-05
- **Status:** accepted; amended by [0018](0018-git-lfs.md) (git-lfs runs through the runner)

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
  inside the error, with the subcommand but never the arguments or the environment.
- Each git starts in a session of its own (`setsid`), so it leads a process group that holds the
  helpers it starts (`git-remote-https`, `ssh`, `index-pack`). A canceled context sends SIGTERM
  to that group, which lets git remove its lock files. A git still running 5 seconds later is
  killed, and so is any helper left in the group once git is gone. The session has no
  controlling terminal, so ssh can't prompt for a host key or a passphrase: it fails with its
  own message instead of stopping the run until the deadline. A user whose ssh key needs a
  passphrase must load it into an agent; gbu doesn't set `GIT_SSH_COMMAND`, which would
  override the user's.
- Only the transports gbu uses run: `GIT_ALLOW_PROTOCOL=file:git:http:https:ssh`. That refuses
  `ext::`, `fd::` and any `git-remote-<name>` found on `PATH`. A source may still fetch over
  `git` or `http`, but a `git` destination pushes only over `ssh`, `https` and `file`
  ([0005](0005-destination-kinds.md)): a push over `http` would send its credential in
  cleartext.
- Arguments from outside, such as a remote URL or a ref name, follow `--end-of-options` (git
  2.24), and a remote that starts with `-` is refused. Repository paths and local remotes must
  be absolute: git runs in `/`, so a relative path would point somewhere else without an error.
  A ref transaction accepts only names under `refs/` with no NUL byte, so it can't move the
  branch `HEAD` points at or add a command to the `-z` stream.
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
  not to git's config. With the global config off, `safe.directory` can't be set either, so a
  fetch from a local repository owned by another user fails with git's "dubious ownership"
  error.
- Credentials reach git through a credential helper that reads the token from an environment
  variable set only on that child process. The helper list is reset first, so the user's own
  helper (the macOS keychain helper, for one) neither answers for gbu nor stores its token.
  Remote URLs stored in repos never contain a token. In detail: `Runner.WithCredential` in
  `internal/lib/git` returns a runner whose every git gets `-c credential.helper=` (an empty
  value empties the list, including helpers from the repository's own config) and then
  `-c credential.<scheme>://<host>.helper=<helper>`, and the username and password in two
  environment variables. The helper is a shell snippet that answers only `get`, printing the
  two variables, so the arguments hold the snippet, never the secret. The helper is scoped to
  one scheme and host, so git doesn't call it for any other, a redirect's target included. A
  username or password holding a line break or NUL, which git's credential protocol can't
  carry, is refused. Fetch, `ls-remote` and push all go through the same runner.
  - The host must be letters, digits, `.` and `-`, or a bracketed IPv6 address, with an
    optional port. git splits `-c` at the first `=`, and Go's URL parser accepts `=`, `$`, `!`
    and `*` in a host, so `https://github.com.helper=!cmd` would otherwise set a helper of its
    own for github.com; `*` is a wildcard in git's URL matching. `WithCredential` checks this
    itself, whatever its caller checked.
  - The scheme must be https. Plain http is accepted only to this machine (`localhost` or a
    loopback address), where the secret crosses no network: that is where the test servers
    run. The cache checks the same before resolving the secret.
  - The two variables are in the environment of git and of every process it starts:
    `git-remote-https`, the helper, an ssh or proxy command. Processes of the same user can
    read a process's environment (`ps eww` on macOS, `/proc/<pid>/environ` on Linux); other
    users can't. That is the same boundary as the user's own files, which hold the cache.
- Which repo gets which credential: `core.Repo.Auth` names a credential and the username to
  send, never the secret, since the summary and log lines print repos. The cache resolves the
  name through the run's `Credentials` when it fetches, and scopes it to the clone URL's
  scheme and host. A source sets `Auth` only on repos whose clone URL is on a host it trusts
  with the credential: a `github` source on every repo, because it already refuses clone URLs
  off its git host ([0011](0011-github-source.md)). A `list` source sets none, so its repos
  fetch without a token (public https repos, or ssh with the user's keys); a `credential` key
  for list sources can come when someone needs one. A repo whose credential can't be resolved,
  or whose clone URL isn't https (or http to this machine), fails on its own before git runs.
  A `git` destination names its own credential for an https target
  ([0005](0005-destination-kinds.md)), and goes through the same step,
  `core.Credentials.Git`, for its ref listing and pushes.
- git-lfs runs as `git lfs`, through the same runner, so it gets the same environment,
  deadline and process group, and the scoped credential: git-lfs asks git for credentials,
  and git passes the `-c` helper settings and the two variables on to it
  ([0018](0018-git-lfs.md)). Settings for one LFS call go in `GIT_CONFIG_COUNT` variables,
  which git passes on the same way.
- The one command gbu runs on another host, the `git` destination's `git init --bare`
  ([0005](0005-destination-kinds.md)), runs through git too: `ls-remote --upload-pack=<cmd>`,
  which git starts over ssh, or locally for `file://`, with the repo path appended in git's
  own quoting. The command is a fixed `sh -c` script that reads the path as `$2`, so the path
  is never parsed by a shell, and the `HEAD` it sets is the only value gbu quotes itself, in
  single quotes. The init takes the user's ssh setup, the deadline and the process group of
  any other git call, works for `file://` in tests, and needs no ssh invocation of gbu's own.
  The target needs `git` and `sh` on the ssh login's `PATH`, which `git-upload-pack` needs
  already. A path git sends as `~/x` is made relative to the login's home folder, since
  `git init` doesn't expand `~`.
- Tests may run the real `git` against repos under `t.TempDir()`. No test touches the network
  (AGENTS.md). An ssh test sets `GIT_SSH_COMMAND` to a stand-in script that runs the remote
  command locally.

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
- **The token resolved by the source and carried on `Repo`, or a per-repo token func** —
  rejected: a `Repo` is printed in the summary and in tests' failure messages, and a closure
  or value there would be one `%+v` from a log line.
- **An unscoped helper that checks the host itself** — rejected: git's own
  `credential.<url>.*` matching does it, and a test shows git then sends nothing to another
  host or a redirect's target.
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
- 2026-12-05: step 1b review. git runs in its own session, so ssh can't stop a run with a
  prompt; transports are limited with `GIT_ALLOW_PROTOCOL`; paths must be absolute and ref
  transactions stay under `refs/`; noted the `safe.directory` consequence.
- 2026-12-05: step 2c. Settled the helper's form (reset, then one helper scoped to the clone
  URL's scheme and host, values in the child's environment) and how a repo names its
  credential (`Repo.Auth`, resolved at fetch time). List sources send no credential. Known
  limit: when a `list` source and a `github` source list the same clone URL, the first listed
  wins, so a list source named first fetches that repo without the token.
- 2026-12-05: step 2c security review. `WithCredential` checks the host's characters and
  requires https, or http to this machine only; the cache requires the same. Noted who can
  read the variables. A `git` destination sends its own credential to an https target the
  same way.
- 2026-12-05: step 4a. The `git` destination's `git init --bare` on the target runs as
  `ls-remote`'s upload-pack command, a fixed script that takes the path from git's quoting.
- 2026-12-05: step 4a review. A `git` destination refuses `http://` targets.
- 2026-12-05: step 5c. git-lfs runs through the runner, with the scoped credential
  ([0018](0018-git-lfs.md)).
