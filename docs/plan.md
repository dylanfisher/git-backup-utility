# Build plan

The work from an empty CLI to a first release of gbu. Agents work through it phase by phase
following [agent-rules.md](agent-rules.md), and stop only where this file says to.

## How to run it

Start a session with **"run the next phase of docs/plan.md"**, or **"run step 2b"** for a single
step. For each phase, the orchestrating session:

1. Reads the phase, the decision records it names, and [map.md](map.md), then hands out the steps.
   Steps marked ∥ in the same phase can be built at the same time; the others wait for the steps
   they name.
2. Briefs a builder per step, reviews where agent-rules says to, merges, and runs the gate.
3. Ticks each step with the sha it merged as, adds the phase's **Result** line (what shipped, the
   test count, anything measured), and adds a dated line to the [log](#log).

**What stops a run:**
- the end of a phase, so the owner can try it and set the next run order;
- a step that needs an owner decision listed under [Waiting on the owner](#waiting-on-the-owner);
- a second review FAIL with the same cause (agent-rules, Orchestrator 5).

Owner checks that need a real machine (running gbu against the real GitHub account, installing a
schedule on mbp2015) don't stop a run. They go under Waiting on the owner, and the run continues
with steps that don't depend on them.

### Run order

Set by the owner on 2026-12-05: phases 1 to 6 in order. The owner left the design to the agent's
judgment ("use your best judgement for the rest"), so records 0004–0008 are accepted, and calls a
builder makes under them follow the "let the run decide" rule in agent-rules.md.

## Waiting on the owner

- **Before the owner check in phase 2:** create the read-only token and the 1Password item that
  `.env.example` names. Steps 2a–2d don't need it; their tests use fakes.

## Phase 1 — Back up local repos end to end

A walking skeleton with no network: a `list` source of git URLs or paths (gbu's "any git repo"
from day one), the mirror cache, and the `local` destination.

- [ ] **1a ∥ Core types and fakes.** `internal/core`: `Repo` (stable ID, host, owner, name, clone
      URL, flags), and the `Source`, `Destination` and `Clock` interfaces. Fakes for each in
      `internal/core/coretest`. Records: 0002, 0004. Verify: the fakes satisfy the interfaces at
      compile time, and their own behavior has tests.
- [ ] **1b ∥ Git runner.** `internal/lib/git`: the one helper that runs git (environment, deadline,
      stderr in errors, version check), plus the operations the cache needs: init a bare repo,
      fetch with refspecs, list refs, update a ref, ancestry check. Records: 0007. Verify: tests
      against real repos in `t.TempDir()`, including an operation that times out.
- [ ] **1c ∥ Config.** `internal/config`: the key table, the comment and trailing-comma scanner,
      validation that reports every error with a line number, XDG paths, the default file
      generated from the table. Keys only for what phase 1 needs: `sources` (kind `list`),
      `destinations` (kind `local`), `concurrency`. Records: 0006. Verify: table-driven tests for
      the scanner, errors with line numbers, and a default file that round-trips through the
      parser.
- [ ] **1d Mirror cache and run engine** (after 1a, 1b). `internal/core`: fetch into the cache with
      archived refs, the run (list, fetch with a concurrency limit, update destinations), per-repo
      error isolation, a run summary, the lock file. Records: 0004. Verify: with coretest fakes and
      real temp repos, a force-push upstream leaves a `refs/gbu/archive/...` ref at the old commit;
      a deleted branch is archived; one repo failing still backs up the others and makes the run
      fail; a second run while the lock is held exits with a message.
- [ ] **1e ∥ `list` source and `local` destination** (after 1a, 1b).
      `internal/adapter/source/list` and `internal/adapter/dest/local`. Records: 0005. Verify: a
      destination repo is clonable and holds the archived refs; an interrupted fetch leaves the
      destination at its previous refs.
- [ ] **1f CLI** (after 1c, 1d, 1e). `internal/cli`: `gbu init`, `gbu run [--dry-run]`,
      `gbu version`, exit codes, `log/slog` to stderr. `cmd/gbu` wiring. Verify: an end-to-end test
      drives `run()` with a config pointing at temp repos and a temp destination, runs it twice
      with a force-push in between, and finds the old commit under the archive ref at the
      destination.

**Gate:** `./scripts/check`, plus the end-to-end test in 1f.
**Result:** —

## Phase 2 — Back up GitHub

- [ ] **2a ∥ Credential sources.** `env`, `file` (refuses a file readable by group or others) and
      `command`, resolved in core through an interface; config keys for named credentials.
      Records: 0003. Verify: a test for each source and each failure (missing variable,
      file too open, command exits non-zero, empty output).
- [ ] **2b ∥ GitHub source.** `internal/adapter/source/github` over `net/http`: `/user/repos` with
      the affiliations the config asks for, pagination by `Link` header, filters (owners, include
      and exclude globs, forks, archived, private), wikis as extra repos, rate limits that wait on
      the injected clock. Records: 0003, 0004. Verify: against an `httptest` server replaying
      recorded-shape responses, never github.com. Token check: the warning 0003 promises when a
      token can write. If GitHub doesn't expose that reliably for fine-grained tokens, amend 0003
      with what can be detected.
- [ ] **2c Authenticated git** (after 2a). Pass the token to git through a credential helper and
      the child's environment. Records: 0007. Verify: after a fetch through a local smart-HTTP test
      server that requires auth, the token is in no `.git/config`, URL or argument list.
- [ ] **2d Renames and deletions** (after 2b). State file under `$XDG_STATE_HOME/gbu/`: repo ID to
      cache path, last result per repo, gone-upstream flags. A renamed repo's cache moves; a
      vanished repo is kept and flagged. Records: 0004, 0006. Verify: tests for a rename, a
      deletion, and a repo that comes back.
- [ ] **Owner check:** `./scripts/dev run --dry-run`, then a real run to a local folder with the
      owner's account. Owner-run, because it reads the real account (AGENTS.md).

**Gate:** `./scripts/check`.
**Result:** —

## Phase 3 — Run unattended

- [ ] **3a ∥ `gbu status`.** Reads the state file: the last run's time and outcome, failing repos
      with their errors, repos gone upstream. Verify: golden-output tests from fixture state.
- [ ] **3b ∥ Schedules.** `gbu schedule install | remove | status`, from `schedule` and `at`.
      Adapters `schedule/launchd` (a plist in `~/Library/LaunchAgents` with
      `StartCalendarInterval`, and a `PATH` that finds git), `schedule/systemd` (a user service and
      timer) and `schedule/cron`. The adapter is picked by OS, and the config can override it.
      Records: 0002, 0006. Verify: the files written into a temp home match golden files, and
      `launchctl`, `systemctl` and `crontab` go through a fake command runner (AGENTS.md).
- [ ] **3c ∥ Keychain.** `gbu auth set <name> --from-command "<cmd>"`, `gbu auth remove`, and the
      `keychain` source. Adapters `secret/keychain` (runs `/usr/bin/security`),
      `secret/secrettool`, and `secret/file` (a `0600` file). Records: 0003. Verify: through a fake
      command runner; the secret never appears in arguments, logs or errors.
- [ ] **3d Failure notice** (after 3a). An `on_failure` command in the config, run with the summary
      in environment variables (enough for `osascript` or an `ntfy` curl). Verify: runs only on a
      failed run, and a failing hook doesn't hide the backup's own exit code.
- [ ] **Owner check on mbp2015:** install the daily schedule, confirm it runs while logged in and
      after waking from sleep. With the destination on a NAS share, check for macOS privacy
      prompts for network or removable volumes.

**Gate:** `./scripts/check`.
**Result:** —

## Phase 4 — Remote destinations and restore

- [ ] **4a ∥ `git` destination.** `internal/adapter/dest/git`: `push --mirror` to a URL template,
      with optional `git init --bare` over SSH. Records: 0005, 0007. Verify: push to a `file://`
      bare repo; the archived refs arrive; a missing target fails with a clear message.
- [ ] **4b ∥ `s3` destination.** `internal/adapter/dest/s3` on aws-sdk-go-v2: sync the cache's
      bare-repo files, new packs only (multipart for large ones), refs last; `endpoint`,
      `path_style` and region for non-AWS stores; static credentials from gbu's sources, or the
      SDK's default chain when the config says so. Adds the SDK modules 0008 names to `go.mod`,
      and updates AGENTS.md's Stack line. Records: 0005, 0008. Verify: against an in-memory S3
      fake on `httptest`; an upload interrupted between packs and refs leaves the previous
      snapshot intact; the configured endpoint and path style reach the fake.
- [ ] **4c Restore** (after 4a, 4b). `gbu restore <repo> --to <path> [--from <destination>]` for
      each kind, plus `--before <date>` to list archived refs. Verify: a round trip per
      destination kind; the restored repo passes `git fsck` and matches the source's refs and
      archive refs.

- [ ] **Owner check:** a backup and restore against a real bucket, AWS and one S3-compatible store
      (B2 or MinIO), to confirm the checksum setting in 0008.

**Gate:** `./scripts/check`, plus the restore round trips.
**Result:** —

## Phase 5 — Integrity and maintenance

- [ ] **5a ∥ `gbu verify`.** `git fsck` on the cache and on `local` destinations; for `s3`, checks
      that every object the refs need is present. Verify: corrupt a temp repo and an S3 fake, and
      expect both to be reported.
- [ ] **5b ∥ Cache repack.** Repack on a configurable interval. S3 sync uploads the new pack,
      updates refs, then deletes the packs nothing references. Records: amends 0004 and 0005.
      Verify: the destination's object count stays bounded over repeated repacks, and `verify`
      passes after each one.
- [ ] **5c ∥ Git LFS.** When `git-lfs` is installed and a repo uses LFS, fetch every LFS object
      into the cache and carry it to destinations. Without `git-lfs`, warn once per repo. Verify:
      skipped (with the reason logged) when `git-lfs` isn't on the test machine.
- [ ] **5d Archive retention** (after 5b). An optional policy for `refs/gbu/archive/*` (for example,
      keep 90 days). The default stays keep-forever. Records: amends 0004. Verify: with the
      injected clock; `--dry-run` lists what would be removed.

**Gate:** `./scripts/check`.
**Result:** —

## Phase 6 — First release

- [ ] **6a ∥ Release build.** `scripts/release`: darwin and linux on amd64 and arm64, version from
      `VERSION` via `-ldflags`, checksums, into `dist/`. The owner tags and publishes. Verify: the
      darwin/amd64 binary runs `gbu version` on mbp2015 (owner check).
- [ ] **6b ∥ Docs.** README usage, a config reference generated from the key table (record 0006),
      recipes: NAS over SMB, Backblaze B2, Gitea, a GitHub Actions workflow, a read-only token.
      Verify: a check step fails when the generated reference is out of date.
- [ ] **Owner:** delete the Pre-release boundary in AGENTS.md, bump to `1.0.0` when ready.

**Gate:** `./scripts/check`.
**Result:** —

## Later

Not planned yet; the owner picks from here.

- GitLab, Bitbucket and Gitea/Forgejo sources.
- Issues, pull requests, releases and their assets (GitHub API metadata, not git data).
- Gists.
- Client-side encryption for `s3` (an open question in 0005).
- A container image for NAS users (0002), and a Homebrew tap.
- SFTP and rsync destinations.

## Log

One line per entry, dated, newest last.

- 2026-12-05: plan written; records 0004–0007 proposed for the owner.
- 2026-12-05: owner chose aws-sdk-go-v2 for S3 ("prefer non-third party") and left the rest to
  the agent's judgment; 0004–0007 accepted, 0008 added. Phase 1 can start.
