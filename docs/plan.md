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
- **After phase 1:** try it. `go run ./cmd/gbu init`, add a `list` source and a `local`
  destination to the config, `go run ./cmd/gbu run --dry-run`, then `go run ./cmd/gbu run`
  (owner-run: it writes a real backup, AGENTS.md). `./scripts/dev` wraps `op run`, which needs
  the 1Password item that only phase 2 asks for.
- **On mbp2015** (unreachable over ssh during phase 1): confirm `git fetch --atomic` works on its
  git 2.37.1. gbu requires git 2.32 and passes `--atomic` (documented from 2.31) on every fetch.
- **Choices made in phase 1, the owner can overrule** (each is in the record named): git 2.32.0
  minimum, so macOS 12 with Command Line Tools older than Xcode 13.3's must update them (0007); ssh can't
  prompt, so a key with a passphrase needs an agent (0007); a 2-hour deadline per git command and
  exit code 3 for "another run is in progress" (0009); `concurrency` capped at 64, relative paths
  in the config refused (0006); cache and destination folders named `<host>/<owner>/<name>.git`
  with `%2F` for nested paths, so a local path becomes a long folder name (0004).
- **After each phase:** push `main`, so CI runs the gate on Linux. Until the Linux owner check in
  phase 3, CI is the only place the Linux build and tests run.

## Phase 1 — Back up local repos end to end

A walking skeleton with no network: a `list` source of git URLs or paths (gbu's "any git repo"
from day one), the mirror cache, and the `local` destination.

- [x] `bbfc09a` **1a ∥ Core types and fakes.** `internal/core`: `Repo` (stable ID, host, owner, name, clone
      URL, default branch, flags), and the `Source` and `Destination` interfaces, with fakes for
      each in `internal/core/coretest`. `Clock` and its fake go in `internal/lib`, where map.md
      puts the clock. Records: 0002, 0004. Verify: the fakes satisfy the interfaces at compile
      time, and their own behavior has tests.
- [x] `cf8b2e4` **1b ∥ Git runner.** `internal/lib/git`: the one helper that runs git (environment, the
      user's git config kept out, deadline, stderr in errors, version check), plus the operations
      the cache needs: init a bare repo with the settings it is given, fetch with refspecs, list
      refs, a ref transaction (`update-ref --stdin`), set `HEAD`, read a remote's default branch,
      ancestry check. A canceled context kills the child. Records: 0004, 0007. Verify: tests
      against real repos in `t.TempDir()`, including an operation that times out, and a
      `url.insteadOf` rule in a stand-in global config that doesn't change where a fetch goes.
- [x] `6f7b861` **1c ∥ Config.** `internal/config`: the key table, the comment and trailing-comma scanner,
      validation that reports every error with a line number, XDG paths, the default file
      generated from the table. Keys only for what phase 1 needs: `sources` (kind `list`),
      `destinations` (kind `local`), `concurrency`. The table is split into one file per source
      kind, destination kind or feature, because six later steps add keys at the same time and
      would otherwise all edit one file. Records: 0006. Verify: table-driven tests for
      the scanner, errors with line numbers, and a default file that round-trips through the
      parser.
- [x] `41dddaf` **1d Mirror cache and run engine** (after 1a, 1b). `internal/core`: the staged fetch and the
      one ref transaction that archives and updates, `HEAD` set to the default branch, the run
      (list, fetch with a concurrency limit, update destinations), per-repo error isolation, a run
      summary, the `flock` lock, and a canceled context stopping the run. Records: 0004. Verify:
      with coretest fakes and real temp repos, a force-push upstream leaves a
      `refs/gbu/archive/...` ref at the old commit; a deleted branch is archived; a run that fails
      between the fetch and the ref transaction loses nothing, and the next run archives the old
      commit; one repo failing still backs up the others and makes the run fail; a second run
      while the lock is held exits with a message; a lock file left behind by a dead process
      doesn't block the next run.
- [x] `04c0410` **1e ∥ `list` source and `local` destination** (after 1a, 1b).
      `internal/adapter/source/list` (the default branch comes from the remote's `HEAD`) and
      `internal/adapter/dest/local`. Records: 0004, 0005. Verify: a destination repo is clonable,
      checks out the source's default branch, and holds the archived refs but nothing under
      `refs/gbu/incoming/`; an interrupted fetch leaves the destination at its previous refs; a
      destination root that doesn't exist is an error, and nothing is created in its place.
- [x] `9fdc754` **1f CLI** (after 1c, 1d, 1e). `internal/cli`: `gbu init`, `gbu run [--dry-run]`,
      `gbu version`, exit codes, `log/slog` to stderr, SIGINT and SIGTERM canceling the run's
      context. `cmd/gbu` wiring. Verify: an end-to-end test
      drives `run()` with a config pointing at temp repos and a temp destination, runs it twice
      with a force-push in between, and finds the old commit under the archive ref at the
      destination. This step deletes `scripts/surface-pending`: until `main` reaches the
      phase's packages, the gate's deadcode step would fail every earlier step.

**Gate:** `./scripts/check`, plus the end-to-end test in 1f.
**Result:** 2026-12-05, version 0.1.10. `gbu init`, `gbu run [--dry-run]` and `gbu version` back up a
`list` of git URLs or paths to a `local` folder through the mirror cache; a force-push or a deleted
branch leaves the old commit under `refs/gbu/archive/` in the cache and at the destination. 150
test functions, gate clean with the strict `surface` step. Every step was reviewed; 1b failed its
first review (`DefaultBranch` on a clone with a detached `HEAD`) and passed the second. New record:
0009; 0004–0007 amended by the steps.

## Phase 2 — Back up GitHub

Carried from phase 1's reviews, for the briefs of the steps that touch them:
- Config's `boolean` type and `values.has` were deleted in 1f because nothing used them; the step
  that needs one adds it back (2a or 2b).
- A repo's `DefaultBranch` from a host API reaches `SetHEAD` only if the fetch brought that
  branch; 2b's source reports the short name.

- [x] `45dd611` **2a ∥ Credential sources.** `env`, `file` (refuses a file readable by group or others) and
      `command`, resolved in core through an interface; config keys for named credentials.
      Records: 0003. Verify: a test for each source and each failure (missing variable,
      file too open, command exits non-zero, empty output).
- [x] `5fb224c` **2b ∥ GitHub source.** `internal/adapter/source/github` over `net/http`: `/user/repos` with
      the affiliations the config asks for, pagination by `Link` header, filters (owners, include
      and exclude globs, forks, archived, private), the default branch of each repo, wikis as
      extra repos, rate limits that wait on the injected clock. GitHub reports `has_wiki` for
      wikis nobody has written, and cloning one fails: that is a skipped wiki, not a failed repo.
      Records: 0003, 0004. Verify: against an `httptest` server replaying recorded-shape
      responses, never github.com. Token checks: the warning 0003 promises when a token can
      write (if GitHub doesn't expose that reliably for fine-grained tokens, amend 0003 with what
      can be detected); a warning when the token expires within 14 days, from the expiry header
      GitHub sends; and a 401 reported as "token rejected or expired", naming the credential.
- [x] `24f8715` **2c Authenticated git** (after 2a). Pass the token to git through a credential helper and
      the child's environment, with the helper list reset first. Records: 0007. Verify: after a
      fetch through a local smart-HTTP test server that requires auth, the token is in no
      `.git/config`, URL or argument list, and a helper named in a stand-in global config is
      never called.
- [x] `bc19213` **2d Renames and deletions** (after 2b). State file under `$XDG_STATE_HOME/gbu/`: repo ID to
      cache path and to the path each destination last used, last result per repo and per
      destination, gone-upstream flags. A renamed repo's cache moves, and so does its folder in
      a `local` destination; a vanished repo is kept and flagged. A source that fails to list
      flags nothing as gone. Records: 0004, 0005, 0006. Verify: tests for a rename (one copy at
      the destination afterwards, under the new name), a deletion, a repo that comes back, and a
      listing error.
- [ ] **Owner check:** `./scripts/dev run --dry-run`, then a real run to a local folder with the
      owner's account. Owner-run, because it reads the real account (AGENTS.md). Confirm a wiki
      clones with the fine-grained token; if it can't, amend 0003's token advice.

**Gate:** `./scripts/check`.
**Result:** built and merged (2a `45dd611`, 2b `5fb224c`, 2c `24f8715`, 2d `bc19213`); the owner's real run is still to do.

## Phase 3 — Run unattended

- [x] `8aa6b62` **3a ∥ `gbu status`.** Reads the state file: the last run's time and outcome, failing repos
      with their errors, repos gone upstream. It flags a last successful run older than twice the
      schedule's interval and exits non-zero for it, so a schedule that stopped firing is visible.
      Verify: golden-output tests from fixture state, with the injected clock for the stale case.
- [x] `3d51144` **3b ∥ Schedules.** `gbu schedule install | remove | status`, from `schedule` and `at`.
      Adapters `schedule/launchd` (a plist in `~/Library/LaunchAgents` with
      `StartCalendarInterval`, and a `PATH` that finds git), `schedule/systemd` (a user service and
      timer) and `schedule/cron`. The adapter is picked by OS, and the config can override it.
      Records: 0002, 0006. Verify: the files written into a temp home match golden files, and
      `launchctl`, `systemctl` and `crontab` go through a fake command runner (AGENTS.md).
- [x] `a20bbdb` **3c ∥ Keychain.** `gbu auth set <name> --from-command "<cmd>"`, `gbu auth remove`, and the
      `keychain` source. Adapters `secret/keychain` (runs `/usr/bin/security`),
      `secret/secrettool`, and `secret/file` (a `0600` file). The secret goes to the store on the
      child's stdin: `security add-generic-password -w <secret>` would show it in `ps`.
      Records: 0003. Verify: through a fake command runner; the secret never appears in
      arguments, logs or errors.
- [x] `eba6d5f` **3d Run hooks** (after 3a). `on_failure` and `on_success` commands in the config, run with
      the summary in environment variables (enough for `osascript`, an `ntfy` curl, or a ping to
      a dead-man's-switch service such as healthchecks.io, which is what catches a schedule that
      never fires). Records: a new one, numbered by the orchestrator. Verify: each runs only on
      its outcome, and a failing hook doesn't hide the backup's own exit code.
- [ ] **Owner check on mbp2015:** seed the keychain with `gbu auth set` from `op read`, and confirm
      no secret shows in `ps` while it runs. Install the daily schedule, confirm it runs while
      logged in and after waking from sleep, and that the scheduled run reads the keychain
      without a prompt. With the destination on a NAS share, check for macOS privacy prompts for
      network or removable volumes, and that a run with the share unmounted fails.
- [ ] **Owner check on Linux** (a VM or a container with systemd is enough): the timer fires,
      and `secret-tool` or the `0600` file serves the token. If the owner has no Linux machine
      to try, the README says the Linux schedule and keyring are covered by tests only.

**Gate:** `./scripts/check`.
**Result:** built and merged (3a `8aa6b62`, 3b `3d51144`, 3c `a20bbdb`, 3d `eba6d5f`); the owner
  checks on mbp2015 and Linux are still to do.

## Phase 4 — Remote destinations and restore

- [x] `508bd90` **4a ∥ `git` destination.** `internal/adapter/dest/git`: `push --prune` with explicit
      refspecs to a URL template, with optional `git init --bare` over SSH. A renamed repo pushes
      to its new URL, and the old target is left alone and reported. Records: 0005, 0007. Verify:
      push to a `file://` bare repo; the archived refs arrive and `refs/gbu/incoming/` doesn't; a
      branch deleted upstream is gone at the target and present under the archive; a missing
      target fails with a clear message.
- [x] `977d435` **4b ∥ `s3` destination.** `internal/adapter/dest/s3` on aws-sdk-go-v2: sync the cache's
      bare-repo files, new packs only (multipart for large ones), then one generated
      `packed-refs` object and `HEAD`, written last; a renamed repo is copied to its new prefix
      server-side, and the old prefix is removed once the new one is complete; `endpoint`,
      `path_style` and region for non-AWS stores; static credentials from gbu's sources, or the
      SDK's default chain when the config says so. Adds the SDK modules 0008 names to `go.mod`,
      and updates AGENTS.md's Stack line. Records: 0005, 0008. Verify: against an in-memory S3
      fake on `httptest`; an upload interrupted between packs and refs leaves the previous
      snapshot intact; a rename interrupted mid-copy leaves the old prefix whole; the configured
      endpoint and path style reach the fake.
- [x] `07fabb1` **4c Restore** (after 4a, 4b). `gbu restore <repo> --to <path> [--from <destination>]` for
      each kind, plus `--before <date>` to list archived refs. Verify: a round trip per
      destination kind; the restored repo passes `git fsck`, matches the source's refs and
      archive refs, and has the source's default branch checked out.

- [ ] **Owner check:** a backup and restore against a real bucket, AWS and one S3-compatible store
      (B2 or MinIO), to confirm the checksum setting in 0008.

**Gate:** `./scripts/check`, plus the restore round trips.
**Result:** built and merged (4a `508bd90`, 4b `977d435`, 4c `07fabb1`); restore round trips pass
  for local, git and the S3 fake; the real-bucket check is still to do.

## Phase 5 — Integrity and maintenance

- [x] `3031beb` **5a ∥ `gbu verify`.** `git fsck` on the cache and on `local` destinations; for `s3`, checks
      that every object the refs need is present; for every kind, including `git`, compares the
      destination's refs with the cache's. Verify: corrupt a temp repo and an S3 fake, move a ref
      at a `git` target, and expect all three to be reported.
- [x] `063b39c` **5b ∥ Cache repack.** Repack on a configurable interval, with `git repack --geometric`
      where the git version has it, so a repack rewrites the small packs and S3 doesn't take the
      whole repo again. S3 sync uploads the new pack,
      updates refs, then deletes the packs nothing references. Records: amends 0004 and 0005.
      Verify: the destination's object count stays bounded over repeated repacks, and `verify`
      passes after each one.
- [x] `8ced574` **5c ∥ Git LFS.** When `git-lfs` is installed and a repo uses LFS, fetch every LFS object
      into the cache and carry it to destinations. Without `git-lfs`, warn once per repo. Verify:
      skipped (with the reason logged) when `git-lfs` isn't on the test machine.
- [x] `19f365c` **5d Archive retention** (after 5b). An optional policy for `refs/gbu/archive/*` (for example,
      keep 90 days). The default stays keep-forever. Records: amends 0004. Verify: with the
      injected clock; `--dry-run` lists what would be removed.

**Gate:** `./scripts/check`.
**Result:** built and merged (5a `3031beb`, 5b `063b39c`, 5c `8ced574`, 5d `19f365c`); real git-lfs,
  real buckets and old-git repacks are owner checks.

## Phase 6 — First release

- [x] `6717204` **6a ∥ Release build.** `scripts/release`: darwin and linux on amd64 and arm64, version from
      `VERSION` via `-ldflags`, checksums, into `dist/`. A `go install` build has no `-ldflags`,
      so `gbu version` falls back to the module version from `debug.ReadBuildInfo`. The owner
      tags and publishes. Verify: the darwin/amd64 binary runs `gbu version` on mbp2015 (owner
      check).
- [x] `08d3fbf` **6b ∥ Docs.** README usage, a config reference generated from the key table (record 0006),
      recipes: NAS over SMB, Backblaze B2, Gitea, a GitHub Actions workflow, a read-only token, a
      dead-man's-switch ping, and installing the unsigned macOS binary past Gatekeeper.
      Verify: a check step fails when the generated reference is out of date.
- [x] `d036840` **6c ∥ Stored shapes after 1.0.** The Pre-release boundary lets gbu discard state that
      doesn't match; a released gbu can't. Decide and record how the config, the state file, the
      S3 layout and the `refs/gbu/` namespaces change after `1.0.0` (a version field in the
      state, at least), and build what that record needs. Records: a new one, numbered by the
      orchestrator. Verify: a state file from the release before loads.
- [ ] **Owner, before `1.0.0`:** two weeks of scheduled runs on the machine that will keep the
      backups, with `gbu status` clean; one restore drill per destination kind in use, into an
      empty folder, checked by hand.
- [ ] **Owner:** delete the Pre-release boundary in AGENTS.md, bump to `1.0.0` when ready.

**Gate:** `./scripts/check`.
**Result:** built and merged (6a `6717204`, 6b `08d3fbf`, 6c `d036840`); the two weeks of
  scheduled runs, restore drills and the 1.0.0 bump are the owner's.

## Later

Not planned yet; the owner picks from here.

- GitLab, Bitbucket and Gitea/Forgejo sources.
- Issues, pull requests, releases and their assets (GitHub API metadata, not git data).
- Gists.
- Client-side encryption for `s3` (an open question in 0005).
- A container image for NAS users (0002), and a Homebrew tap.
- SFTP and rsync destinations.
- A cache on a case-insensitive disk (the macOS default) can't hold two refs that differ only in
  case: that repo's fetch fails on every run (0004, open item). The `reftable` format would fix it.

## Log

One line per entry, dated, newest last.

- 2026-12-05: plan written; records 0004–0007 proposed for the owner.
- 2026-12-05: owner chose aws-sdk-go-v2 for S3 ("prefer non-third party") and left the rest to
  the agent's judgment; 0004–0007 accepted, 0008 added. Phase 1 can start.
- 2026-12-05: plan reviewed before kickoff; owner: "update based on your recommendation and best
  judgement". 0003–0007 amended (staged fetch, `flock`, `HEAD`, git config kept out, destination
  rules), steps gained the matching checks, phase 6 gained 6c and a soak before `1.0.0`.
- 2026-12-05: phase 1 started. The gate's `surface` step fails code `main` doesn't reach yet, which
  is every step before 1f. Owner chose "Pending list": `scripts/surface-pending` excuses those
  paths until 1f deletes it.
- 2026-12-05: owner, mid-run: "use best judgement moving forward, fully autonomous. dont prompt the
  human". Choices from then on are in the records and under Waiting on the owner.
- 2026-12-05: phase 1 done, 1a–1f merged, `scripts/surface-pending` deleted in 1f. Fetches are
  atomic and a `local` destination never prunes or rewrites archive refs (both from reviews).
- 2026-12-05: review findings not fixed: git's stdout and stderr are buffered without a bound (no
  practical failure shown); folder names differing only in Unicode normalization can share a
  folder on APFS (needs golang.org/x/text); a URL with and without its default port is backed up
  twice; removing a half-written `gbu init` file has no test (needs a seam over file writes).
- 2026-12-05: owner ran `/code-review` on phase 1. Doc findings fixed in the same commit (the
  try-it commands, the Command Line Tools version, the README status). Code findings are listed
  under Phase 2, not fixed.
- 2026-12-05: owner asked why the code review's findings weren't fixed; all seven are now fixed
  and merged (`3315367` the `local` destination, and the merge after it the rest). Left as known
  limits: a destination's own archive and a later cache archive for the same ref in the same
  second with a different commit make the archive fetch refuse (needs a lost cache and a clock
  that repeats); a failed git command with no `fatal:` or `error:` line logs git's first line
  without stripping userinfo.
- 2026-12-05: owner: "lets build out all remaining phases, included the github and s3 work, so
  that we can do it properly". Phases 2 to 6 run without the end-of-phase stops; owner checks go
  under Waiting on the owner. 3b started early, beside 2a and 2b.
- 2026-12-05: 2a merged after review (PASS); fixed from it: a secret printed by fmt of a struct
  holding one, no timeout on a credential command, a FIFO hanging the file source, a command's
  children outliving it.
- 2026-12-05: 2b merged after review (PASS); fixed from it: a repeated next link looping forever, a
  huge `Retry-After` wrapping past the one-hour guard, redirects off GitHub's host, clone URLs on
  other hosts. 2b also fixed the `TestRunTimesOut` flake.
- 2026-12-05: 3b merged after review (PASS); fixed from it: a control character in a path could add
  a crontab entry or unit directive, and `schedule status` blamed the config for a shell's PATH.
  Follow-up for 3c: the `command` credential source runs `os/exec` itself, not `lib/command`.
- 2026-12-05: fixed the `gatedDest` panic: the test helper closed its channel twice when updates
  overlapped (20 runs failed reliably before, 1000 passed after). Product code was not at fault.
- 2026-12-05: 4a merged after review (PASS); fixed from it: archive refspecs now go in batches of
  500 so a rebuilt cache can't overflow the argument limit, and `http://` targets are refused.
- 2026-12-05: 2c merged after security review (PASS); fixed from it: a host holding `=` or `*`
  could inject a credential helper, plain http now carries a token only to loopback, and errors
  drop userinfo. 2c also gave the `git` destination an optional `credential` for https pushes.
- 2026-12-05: 3c merged after security review (PASS); fixed from it: `auth remove` left a stale
  copy in a store read later, a long name could split `security -i`'s line, the file store accepted
  a folder or file others could swap, and keychain secrets that wouldn't read back are refused.
  Without a session bus, Linux now stores and reads files only.
- 2026-12-05: 2d merged after review (PASS); fixed from it: a new repo blocked at a destination
  wrote a state the next run discarded, a stray `}` passed the strict read, the state is now saved
  after each move so a crashed chain self-heals, and "gone upstream" became "no longer listed".
  The git destination's rename moved to `core.Renamer`; 4a's `Target`/`LeftBehind` are gone.
- 2026-12-05: 3a merged after the orchestrator's read of the diff. Status exits 1 with no recorded
  run, a failed or canceled last run, or a success older than twice the schedule's interval.
- 2026-12-05: 6a merged after the orchestrator's read of the diff: `scripts/release` builds four
  stripped binaries and checksums into `dist/`; `gbu version` falls back to the module version,
  then `devel+<rev>`.
- 2026-12-05: 5c merged after review (PASS with fixes): the LFS endpoint is pinned on fetch and
  push so a repo's `.lfsconfig` can't redirect it, download errors fail the fetch, `.gitattributes`
  reads cap at 1 MiB, and an existing destination object must be a regular file of the right size.
  Real git-lfs behavior is unchecked here; record 0018 lists the owner checks.
- 2026-12-05: 3d merged after review (PASS): `on_success`/`on_failure` hooks run after `gbu run`
  with `GBU_*` variables (NUL bytes dropped), never receive a secret, and never change the exit
  code. The process-group run moved to lib/command. Record 0019 notes Ctrl-C during a hook.
- 2026-12-05: 4b merged after review (PASS with fixes): HEAD marks a complete copy so a stopped
  rename recovers, a pack is skipped only when its name matches its checksum and its size matches
  (its `.idx` always follows it), `packed-refs` is parsed strictly, and the part size grows past
  640 GB. s3 also carries LFS objects (amends 0018). Record 0017 notes one machine per bucket and
  the cleartext risk of an http endpoint. Dependencies: aws-sdk-go-v2 core, `config` and
  `service/s3`; `feature/s3/manager` is deprecated, so multipart is hand-written.
- 2026-12-05: 5a merged after review (PASS with fixes): s3 verify streams `rev-list` against the
  indexes' sorted ID tables (about 20 MB per million objects), caps `.idx` at 512 MiB and
  `packed-refs` at 64 MiB, reports one unreadable pack or index as a problem and goes on, and a
  cancel mid-repo is reported as canceled. Record 0021.
- 2026-12-05: 6c merged after the orchestrator's read of the diff (record 0022): state.json has a
  `version` (a file without one reads as 1), a newer one is refused without writing, the state's
  shape is pinned in testdata, and config and state fixtures from 0.1.27 must keep loading. The
  config stays unversioned and additive within a major; layouts and `refs/gbu/` names are frozen
  within a major, and an older gbu deletes only names it writes.
- 2026-12-05: 4c merged after review (PASS with fixes): `gbu restore` needs `--to`'s parent to
  exist and a failed restore removes only what it wrote; s3 downloads stop at the listed size,
  refs go in through one `update-ref --stdin` so git checks their names, and LFS objects are
  hashed against their names. Record 0020.
- 2026-12-05: 5b merged after review (PASS with fixes; no data-loss path found): `git repack
  --geometric=2 -d` every `repack_days` (default 7) on the cache and `local` copies, with
  `maintenance.auto=false` since git 2.54 repacks after fetch despite `gc.auto=0`. s3 deletes a
  pack or loose object, after refs and HEAD, only when the cache holds every object in it and only
  names gbu writes; the pack goes before its `.idx`, and verify flags a leftover `.idx` until the
  next update.
- 2026-12-05: 6b merged after the orchestrator's read: `docs/config.md` is generated from the key
  table by a golden-file test (`go test ./internal/config -run TestConfigReferenceIsCurrent
  -update`), `docs/recipes.md` holds the seven recipes, and the README covers usage and release
  binaries. Facts the builder couldn't confirm from code are owner checks (Gatekeeper on current
  macOS, B2 lifecycle naming, Gitea push-to-create, Actions versions).
- 2026-12-05: 5d merged after review (PASS, no fixes): `archive_days` (7 to 36500, absent keeps
  forever) removes archive refs whose name dates before the run start less the days, from the
  cache first and then each destination that updated; names gbu didn't write are kept with a
  warning. `--dry-run` lists removals per place and reads destinations to do so. Disk space isn't
  reclaimed. Phases 3 to 6 are built; owner checks remain.
