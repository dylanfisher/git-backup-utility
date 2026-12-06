# git-backup-utility

Back up your git repositories (GitHub first) to local disk, a NAS, S3, or another git host, on a
schedule. The `gbu` command runs one backup and exits; your OS scheduler runs it daily by default.

**Status: pre-release.** `gbu init`, `gbu run` and `gbu version` work, for a list of git URLs or paths
backed up to a local folder or pushed to another git host. Nothing here is ready to trust with your backups yet.

## How it will work

- `gbu run` mirrors every repo your token can see to each configured destination, then exits.
- `gbu schedule install` adds a launchd job (macOS) or a systemd timer or cron entry (Linux).
  Daily by default; the config sets the schedule.
- Credentials are never stored in the config. Each one names a source: a command such as
  `gh auth token`, an environment variable, a file, or the OS keychain. `gbu auth set` copies a
  secret into the keychain once (from 1Password, for example), so scheduled runs never prompt.
  [docs/decisions/0003](docs/decisions/0003-credential-sources.md) has the details.

Why it's a CLI driven by the OS scheduler rather than a daemon or an app:
[docs/decisions/0002](docs/decisions/0002-cli-run-by-os-scheduler.md).

## Install

```sh
go install github.com/dylanfisher/git-backup-utility/cmd/gbu@latest
```

Prebuilt binaries for macOS and Linux will come with the first release.

## Development

You need Go 1.21 or later. The `toolchain` line in `go.mod` fetches the pinned version.

| Task | Command |
|---|---|
| Install dependencies, dev tools and git hooks | `./scripts/setup` |
| Run gbu from source, with secrets from 1Password | `./scripts/dev <args>` |
| Run the tests | `./scripts/test` |
| Run only the tests affected by your changes | `./scripts/test --changed` |
| Run the full gate: format, lint, vet, tier rules, duplicates, dead code, tests | `./scripts/check` |

[AGENTS.md](AGENTS.md) holds the rules for working in this repo, for people and coding agents
alike. [docs/map.md](docs/map.md) explains where code lives, and [docs/decisions/](docs/decisions/)
records why things are the way they are. Commit messages follow
[docs/writing.md](docs/writing.md).

## License

[MIT](LICENSE)
