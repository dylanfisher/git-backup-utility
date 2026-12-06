# 0018. Git LFS objects are fetched into the cache and carried to destinations when git-lfs is installed

- **Date:** 2026-12-05
- **Status:** accepted; amends [0004](0004-run-and-mirror-cache.md) (a repo that failed only
  its LFS fetch still goes to destinations), [0005](0005-destination-kinds.md) (each kind
  carries LFS objects) and [0007](0007-running-git.md) (git-lfs runs through the same runner)

## Context

A repo that uses Git LFS keeps large files outside git: its commits hold small pointer files,
and the content lives on the host's LFS server. A plain fetch backs up the pointers only, so a
restore of such a repo has none of its large files. git-lfs is a separate install, and many
machines don't have it (neither of the owner's Macs did when this was built).

## Decision

**Detecting LFS use.** After the ref transaction, the cache reads the `.gitattributes` at the
top of every ref's tree, live refs, staging and archive refs alike, and the repo uses LFS
when any of them sets `filter=lfs` on a path (a comment line doesn't count). One
`git cat-file --batch-check` call looks up `<target>^{tree}:.gitattributes` for each distinct
ref target, and one `--batch` call reads each distinct blob once. A blob over 1 MiB is read as
setting nothing, as git itself ignores huge attribute files, so a repo can't make every run
read a large blob; a real `.gitattributes` is a few lines. This needs no git-lfs, so a machine
without it can still say a repo needs it, and it reads a few small blobs instead of walking
history. It misses a
repo that sets the filter only in a `.gitattributes` below the top folder, or only in commits
no ref points at; such repos are backed up without their LFS objects, as before this record.

**Fetching into the cache.** A repo that uses LFS gets `git lfs fetch --all -- <clone URL>`
against its cache repo, through the run's git runner, with the repo's scoped credential
(record 0007): git-lfs asks git for credentials, and the helper answers only for the clone
URL's scheme and host. A repo's `.lfsconfig` is written by whoever controls the source, and
git-lfs reads it, so each call overrides what it could change (git config wins over
`.lfsconfig`):
- **The endpoint is pinned** to the one git-lfs derives from the remote: `lfs.url` and
  `remote.<remote>.lfsurl`, and for a push `lfs.pushurl` and `remote.<remote>.lfspushurl`
  too. Over http(s) the endpoint is the URL with `.git` added unless it ends so, then
  `/info/lfs`; `git://` reads as https. An ssh, scp-style or `file://` remote is set as its
  own endpoint, and a local path as a `file://` URL. Without the pin, a `.lfsconfig` could
  send a fetch to an ssh host of its choosing with the user's ssh agent, or send a
  destination's push to the source's LFS server or to another repo on the target's host.
- `lfs.fetchinclude` and `lfs.fetchexclude` are set empty, so a `.lfsconfig` can't narrow
  what a backup takes, and `lfs.skipdownloaderrors=false`, so it can't make a fetch with
  missing objects exit 0. Objects land in the cache repo's `lfs/objects`.
The cache never deletes them: no `git lfs prune` runs.

**Without git-lfs.** git answers `'lfs' is not a git command`; the run logs one WARN line for
the repo (`the repo uses Git LFS but git-lfs isn't installed, so its LFS objects aren't backed
up`) and carries on. The repo's status stays ok and the run doesn't fail for it: the history
is backed up, and failing every run on a machine that can't do better would make the exit
code useless.

**A failed LFS fetch fails the repo**, so the summary shows it and the run exits non-zero.
The refs the transaction already applied still go to destinations, unlike a failed git
fetch: they are complete and consistent, and an LFS server that has lost one object (it
happens on long-lived repos) would otherwise hold the repo's whole history back from every
destination on every run. Objects the fetch did bring stay in the cache.

**Destinations**, after the refs, so an LFS failure never holds back the history:
- `local` copies each file under the cache's `lfs/objects` that the copy lacks into the copy's
  `lfs/objects`, written in `lfs/tmp`, synced and renamed into place. This is a plain file
  copy and needs no git-lfs. An object is named by its content's SHA-256, so one the copy has
  is never rewritten, and one the cache no longer has stays. An object the copy has counts
  as present only when it is a plain file of the cache's size; anything else (a truncated
  file, a folder in its place) fails the update with its path, for a person to check. So
  does anything in the cache's store but folders and plain files (a symlink). A copy stops
  between reads when the run is canceled, and each copy first removes the `gbu-*` temporary
  files an interrupted one left in `lfs/tmp`, leaving git-lfs's own files there alone.
- `git` runs `git lfs push --all -- <target>` from the cache repo when it has `lfs/objects`,
  with the destination's scoped credential, on every update, since git-lfs asks the server
  which objects it lacks. `lfs.allowincompletepush` is on: an object the cache lacks has
  already failed the cache's fetch loudly, and the push still carries the rest. A failed push
  fails the update. A target with no LFS server, such as a NAS reached over plain ssh without
  `git-lfs-transfer`, fails every update this way while its refs stay current; the fix is
  an LFS-capable target or a `local` destination on the share. Without git-lfs the push is
  skipped without a second warning.
- `s3` uploads each file under the cache's `lfs/objects` that the bucket lacks to the same
  path under the repo's prefix, `lfs/objects/<aa>/<bb>/<oid>`, after `HEAD`, with the same
  single or multipart upload as a pack, so an object appears whole or not at all. It follows
  `local`'s rules: an object the bucket has is never rewritten, one the cache no longer has
  stays, an object in the bucket of another size than the cache's fails the update with its
  key, and so does anything in the cache's store but folders and plain files. A rename copies
  the LFS objects with the rest of the prefix ([0017](0017-s3-object-layout.md)).

**Tests** use a stand-in `git-lfs` script first on `PATH` (`gittest.NewFakeLFS`) to check the
calls, the arguments and that the scoped credential reaches git-lfs, and an empty `PATH`
(`gittest.HideLFS`) for the missing-install path. Tests of a real transfer, over `file://`,
skip with the reason when git-lfs isn't on `PATH`. The fake records the `lfs.*` and
`remote.*` settings it sees, so the pins above are checked without git-lfs.

**Assumptions about git-lfs not yet checked against a real one** (owner check: run the suite
on a machine with git-lfs; neither of the owner's Macs had it when this was built):
- git-lfs takes a URL or a path as the remote of `fetch` and `push`, reads `--` as the end
  of its options, and fetches `--all` in a bare repo with no remote configured.
- git-lfs reads settings from `GIT_CONFIG_COUNT` and `-c` through its own `git config`
  calls, and they win over `.lfsconfig`.
- The derived endpoint matches git-lfs's own for http(s) and `git://` remotes, and an ssh,
  scp-style or `file://` URL in `lfs.url` behaves as the same remote does without it. If
  not, the pin for those kinds should become "derived" while still overriding `.lfsconfig`.
- `file://` remotes work with no LFS server (git-lfs 3's built-in standalone file transfer).
- `git lfs push --all` with `lfs.allowincompletepush=true` exits 0 when objects are missing.

## Alternatives considered

- **`git lfs ls-files --all` to detect LFS use** — rejected: it needs git-lfs, so a machine
  without it couldn't warn, and it walks every commit of every ref on every run.
- **Always run `git lfs fetch --all` when git-lfs is installed** — rejected: it scans the whole
  history of every repo on every run, LFS or not.
- **A failed LFS fetch only warns** — rejected: the backup would read as complete while
  missing files, against "fail loudly".
- **A failed LFS fetch also skips destinations**, as a failed git fetch does — rejected: one
  lost object upstream would freeze every destination's copy of the repo for good.
- **Fail the repo when git-lfs is missing** — rejected: on a machine that can't install it,
  every run would fail, and the owner would learn to ignore the exit code.
- **`git lfs push` before the refs at a `git` destination**, as git-lfs's pre-push hook does —
  rejected: a target without an LFS server would then get no refs at all.

## Consequences

The cache and `local` copies grow by every LFS object any ref has ever pointed at, and keep
them. A repo whose upstream LFS server has lost objects fails on every run until the objects
come back or the owner stops backing it up; the summary names it each time. Restoring from a
`local` copy needs git-lfs on the restoring machine to check the files out; the objects are in
the copy's `lfs/objects`, where git-lfs looks.

## Amendments

- 2026-12-05: step 4b. `s3` carries LFS objects too, by `local`'s rules, uploaded after
  `HEAD`; replaces the note that left `s3` to a later step.
