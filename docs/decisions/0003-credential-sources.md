# 0003. Credentials come from a named source; `gbu auth set` seeds the keychain once

- **Date:** 2026-12-05
- **Status:** accepted

## Context

gbu runs unattended from a scheduler ([0002](0002-cli-run-by-os-scheduler.md)) and needs a GitHub
token, and later destination credentials such as S3 keys. The owner keeps secrets in 1Password
and wants to approve access once, not on every run. Calling `op read` from a 3 a.m. job fails or
prompts when 1Password is locked. restic and borg take secrets from an env var, a file or a
password command; gh and git's credential helpers use the OS keyring.

## Decision

Each credential in the config names one source:

- `command` — run a command and read the secret from its stdout (`gh auth token`, `pass`,
  `op read` with a service account). This is the general mechanism.
- `env` — read an environment variable.
- `file` — read a file, which must not be readable by group or others.
- `keychain` — read the OS credential store.

`gbu auth set <name> --from-command "<cmd>"` runs the command once (for example `op read`, which
the owner approves with Touch ID) and stores the result in the OS credential store; the `keychain`
source reads it from then on. On macOS gbu calls `/usr/bin/security`, so Keychain's access list
names `security` rather than gbu, and an upgraded gbu binary doesn't trigger a new prompt. On
Linux it calls `secret-tool` when a Secret Service is running, and otherwise writes a `0600` file
under `~/.config/gbu/secrets/`. Both the command and keychain sources ship in v1. The secret
reaches the store on the child's stdin, never as an argument, where `ps` would show it.

The docs recommend a read-only, fine-grained GitHub token with an expiry. gbu warns when the
token it is given can write, and when it expires within 14 days. A token the host rejects is
reported as rejected or expired, with the credential's name.
- "Can write" is detectable only for classic and OAuth tokens (such as `gh auth token`'s),
  whose scopes GitHub lists in `X-OAuth-Scopes`: any scope but the `read:` ones, `user:email`
  and `offline_access` grants some write access. Classic tokens need `repo`, a write scope, to
  read private repos, so they always get the warning. A fine-grained token gets no scopes
  header, and no header or read-only endpoint reports what it may write
  (`X-Accepted-GitHub-Permissions` says what an endpoint needs, not what the token has), so a
  fine-grained token gets no write warning. Finding out would take a write attempt, which gbu
  never makes against a source.
- The expiry comes from `GitHub-Authentication-Token-Expiration`, which GitHub sends for a
  token that expires and omits for one that doesn't. GitHub doesn't document its format; gbu
  reads `2006-01-02 15:04:05 UTC` and `... -0700`, and warns, quoting it, when it can't.
  [0011](0011-github-source.md) has the details.

## Alternatives considered

- **Only `env`/`file`/`command`, keychain later** — rejected: the seed-once flow is the friendliest
  path for most users, and it is small because it shells out.
- **A keyring library such as go-keyring** — rejected: a dependency for what two commands do, and
  linking Keychain directly ties access to gbu's own code signature, which changes on every update.
- **Plaintext token in the config file** — rejected as a default: the `file` source covers headless
  machines while keeping the secret out of a file people copy and share.

## Consequences

The config holds references, never secrets, so it is safe to share. Tests use a fake credential
store; they never call `security` or `secret-tool` (AGENTS.md). During development, `./scripts/dev`
supplies `GITHUB_TOKEN` through `op run`, and the `env` source reads it.

## Amendments

- 2026-12-05: the secret goes to `security` and `secret-tool` on stdin, because
  `security add-generic-password -w <secret>` puts it in the process list. Fakes can't prove
  this, so the phase 3 owner check watches `ps` on a real Mac; if `security` offers no route
  that keeps the secret out of its arguments, the builder amends this record with what it does
  instead. Added the expiry warning: the docs recommend tokens that expire, and an expired token
  otherwise shows up as a failed 3 a.m. run.
- 2026-12-05: how the first three sources behave (step 2a). Credentials are a top-level
  `credentials` list, optional, each entry a `kind` (`env`, `file`, `command`) and a `name`
  unique among credentials that a source's config refers to. `command` is one line run by
  `/bin/sh -c`, so pipes and quoting work as typed; an error quotes the first line of its
  stderr, never stdout. A command that runs longer than 60 seconds fails with "timed out", so
  an approval no one gives at 3 a.m. can't hold a run, which hasn't taken the run lock yet,
  forever. The command runs in its own process group, and a timeout or cancel kills the whole
  group, not just the shell. `file` refuses a file with any group or other *read* bit; write
  bits alone are allowed. The mode is checked on the opened file, a symlink's target being the
  file checked, and anything that isn't a regular file, a FIFO included, is refused. Every source drops trailing line breaks, and an empty value is an
  error. `gbu run` reads every credential before anything else, `--dry-run` included, so a
  dry run may prompt (1Password asking for Touch ID, say), and stops on the first that fails,
  so a broken one is one clear error instead of a failure per repo; each is read once per run
  and the value kept, so a command runs once.
- 2026-12-05: step 2b. Settled what "can write" can detect: classic and OAuth tokens' scopes,
  and nothing for fine-grained tokens, which GitHub doesn't expose. Settled the expiry header.
- 2026-12-05: step 3c, the keychain source and `gbu auth`.
  - **How the secret reaches `security`.** `add-generic-password` takes the password only as
    `-w <secret>`, which `ps` shows, or, with `-w` last, from a prompt that reads the terminal,
    not stdin. `security -i` (interactive mode, in `man security`) reads commands from stdin,
    so gbu runs `/usr/bin/security -i` and writes one line to it:
    `add-generic-password -U -s gbu -a <name> -X <hex>`. The process list shows only
    `security -i`. `-X` takes the password as hex, so no byte of it needs quoting on that line,
    and `-U` replaces an item that exists. Probed read-only on macOS 26: interactive mode exits
    with the failing command's code (44 for an item not found), prints no prompt when stdin
    isn't a terminal, and its errors name the command, not its arguments. It reads lines of at
    most 4095 bytes and runs the rest of a longer line as a command of its own, whose error
    quotes that rest, so gbu refuses a secret over 1024 bytes, and any line of 4000 bytes or
    more, before running `security`. It also refuses a secret holding a control character or
    invalid UTF-8: `security -w` prints such a password as hex, so it wouldn't read back as
    stored. An error whose text holds the secret, plain or hex, is replaced by one with the
    exit code only. Reads are `security find-generic-password -s gbu -a <name> -w`; removes are
    `delete-generic-password`.
  - **Items and names.** Every item has service `gbu` and the credential's name as its account
    (`secret-tool` gets the same pair as attributes, and the label `gbu <name>`). A stored
    credential's name is at most 128 letters, digits, `.`, `_` and `-`, starting with a letter
    or digit, so it is safe as a word on `security`'s line and as a file name, and never reads
    as a flag. Every store method checks it, not only `gbu auth`.
  - **Access from a scheduled run.** gbu passes neither `-A` (any app reads the item without
    asking) nor `-T`. By default the item trusts the app that created it, `security`, and gbu
    reads through `security` too, so the launchd job reads it with no prompt while other apps
    still need approval, and an upgraded gbu needs no new approval. The job runs in the user's
    session; a locked login keychain fails the read loudly. Each call to `security` or
    `secret-tool` times out after 60 seconds, as a credential command does, so an approval
    dialog no one answers at 3 a.m. fails the run instead of holding it.
  - **Linux.** `secret-tool store` reads the secret from stdin when stdin isn't a terminal.
    `secret-tool lookup` exiting 1 with nothing on stderr means not stored; with a message, it
    is an error. `clear` succeeds whether or not an item matched, so `remove` looks the item
    up first. When `secret-tool` is on `PATH` and `DBUS_SESSION_BUS_ADDRESS` is set, gbu
    writes to the Secret Service, reads the files first and then the Secret Service, and
    removes a name from both. Otherwise the store is `~/.config/gbu/secrets/<name>` alone:
    without the bus `secret-tool` can't reach the Secret Service, so a cron run, which gets no
    bus variable ([0012](0012-schedules.md)), finds only secrets stored as files. Storing a
    secret removes every other copy, since one read earlier would hide it and one read later
    would come back when it is removed; if a copy can't be removed, `gbu auth set` fails and
    says so. A copy left in the Secret Service by a store made without the bus stays until a
    `gbu auth set` or `remove` with the bus. Other systems have no store; a keychain
    credential there fails with that error.
  - **The secrets folder.** `$XDG_CONFIG_HOME` is honored; the folder is made 0700 and each
    file 0600, written to a temporary file and renamed. The folder must be a real folder, not a
    symlink, owned by the user and not writable by group or others; a file must be a regular
    file owned by the user that group and others can neither read nor write. Anything else is
    refused with the path and the `chmod` that fixes it, on write, read and remove alike,
    since any of those would let another user swap a secret. The `file` credential kind keeps
    its looser rule, read bits only: the user wrote that file, not gbu.
  - **`gbu auth`.** `gbu auth set <name> --from-command "<cmd>"` reads the command as a
    credential of kind `command` is (60-second timeout, process-group kill, trailing line
    breaks dropped, empty refused, errors quote stderr only), then stores it, and prints only
    where it stored it. It doesn't need the config: the name is checked, not looked up, so the
    secret can be stored before the config refers to it. `gbu auth remove <name>` fails (exit
    1) when nothing is stored under the name. No `--from-stdin`: gbu's commands take no stdin
    yet, and `--from-command "cat <file>"` or a password manager's CLI covers the cases it
    would. Two limits the owner should know: the command's text is an argument to
    `/bin/sh -c`, so `ps` shows it (it names where the secret is, such as an `op://`
    reference, never the secret, unless typed into it); and a command that echoes the secret
    on stderr when it fails puts it in gbu's error, which quotes stderr's first line, up to
    200 bytes.
