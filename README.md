# git-backup-utility

Back up your git repositories (GitHub first) to local disk, a NAS, S3, or another git host, on a
schedule. The `gbu` command runs one backup and exits; your OS scheduler runs it daily by default.

**Status: pre-release.** Every planned feature of the first release is built: GitHub and
list sources, local, git and S3 destinations, schedules, hooks, Git LFS, verify and restore.
Before `1.0.0` the owner still has to run it on a schedule for two weeks and restore from each
kind of destination by hand. Until then, keep another backup.

## How it works

- `gbu run` mirrors every repo your sources list into a cache, brings each destination up to
  date from it, then exits. A branch that is deleted or force-pushed upstream is kept as an
  archived ref, forever unless the config's `archive_days` sets how long.
- `gbu schedule install` adds a launchd job (macOS) or a systemd timer or cron entry (Linux).
  Daily by default; the config sets the schedule.
- Credentials are never stored in the config. Each one names a source: a command such as
  `gh auth token`, an environment variable, a file, or the OS keychain. `gbu auth set` copies a
  secret into the keychain once (from 1Password, for example), so scheduled runs never prompt.
  [docs/decisions/0003](docs/decisions/0003-credential-sources.md) has the details.

Why it's a CLI driven by the OS scheduler rather than a daemon or an app:
[docs/decisions/0002](docs/decisions/0002-cli-run-by-os-scheduler.md).

## Install

With Go installed:

```sh
go install github.com/dylanfisher/git-backup-utility/cmd/gbu@latest
```

Or download a release binary, `gbu-<os>-<arch>` for darwin or linux on amd64 or arm64, and check
it against `checksums.txt`. The macOS binaries are unsigned; [the Gatekeeper
recipe](docs/recipes.md#the-macos-binary-and-gatekeeper) shows how to run one.

gbu needs `git` on the `PATH`. To back up Git LFS objects, install `git-lfs` too; without it,
gbu backs up a repo that uses LFS without its LFS objects, and logs a warning.

## Usage

1. `gbu init` writes a commented config file to `~/.config/gbu/config.json`. Uncomment and edit
   at least one source and one destination. [docs/config.md](docs/config.md) describes every
   key.
2. If a credential is of kind `keychain`, store its secret once:
   `gbu auth set github --from-command "op read op://Private/gbu-github/token"`.
3. `gbu run --dry-run` lists what would be backed up, and writes nothing. With `archive_days`
   set, it also lists each archived ref a run would remove, and where.
4. `gbu run` backs everything up once. The summary goes to stdout and the log to stderr.
5. `gbu schedule install` has the OS run `gbu run` on the config's schedule.
   `gbu schedule status` checks the entry and `gbu schedule remove` deletes it.

Then, from time to time:

| Command | What it does |
|---|---|
| `gbu status` | The last run, what failed, and whether the last success is recent enough |
| `gbu verify` | Checks the cache and every destination's copy of each repo |
| `gbu restore <host>/<owner>/<name>.git --to <folder>` | Restores a repo into an empty folder, from the destination that last backed it up or the one `--from` names |
| `gbu restore <host>/<owner>/<name>.git --before <date>` | Lists the archived refs made before a date |
| `gbu auth remove <name>` | Removes a stored secret |
| `gbu version` | Prints the version |

The commands that read the config take `--config <path>` to use another file, and every command
takes `-h` for its flags.
The exit code is 0 when everything worked, 1 when something failed, 2 for a usage mistake, and 3
when another run holds the lock. [docs/decisions/0009](docs/decisions/0009-cli-commands-and-exit-codes.md)
has the details.

[docs/recipes.md](docs/recipes.md) covers a read-only GitHub token, a NAS over SMB, Backblaze
B2, Gitea, a dead-man's-switch ping, GitHub Actions, and the macOS binary.

## Development

You need Go 1.21 or later. The `toolchain` line in `go.mod` fetches the pinned version.

| Task | Command |
|---|---|
| Install dependencies, dev tools and git hooks | `./scripts/setup` |
| Run gbu from source, with secrets from 1Password | `./scripts/dev <args>` |
| Run the tests | `./scripts/test` |
| Run only the tests affected by your changes | `./scripts/test --changed` |
| Run the full gate: format, lint, vet, tier rules, duplicates, dead code, tests | `./scripts/check` |
| Rewrite [docs/config.md](docs/config.md) after changing a config key | `go test ./internal/config -run TestConfigReferenceIsCurrent -update` |

[AGENTS.md](AGENTS.md) holds the rules for working in this repo, for people and coding agents
alike. [docs/map.md](docs/map.md) explains where code lives, and [docs/decisions/](docs/decisions/)
records why things are the way they are. Commit messages follow
[docs/writing.md](docs/writing.md).

## License

[MIT](LICENSE)
