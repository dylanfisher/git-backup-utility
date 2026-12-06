# 0020. `gbu restore` makes a checked-out repo from one destination, reading it only

- **Date:** 2026-12-05
- **Status:** accepted; amends [0005](0005-destination-kinds.md) (where restore from a `git`
  destination finds the default branch) and [0009](0009-cli-commands-and-exit-codes.md) (an
  eighth command)

## Context

A backup is only as good as the restore that reads it, and the restore is run rarely, by a
person who just lost something, often on a new machine with no cache and no state. Each kind
keeps a repo differently: `local` a bare repo, `git` a repo on another host that gbu can only
push to and fetch from, `s3` the bare repo's files under a prefix with a generated
`packed-refs` and no `refs/` folder ([0017](0017-s3-object-layout.md)). Every copy holds
archive refs under `refs/gbu/archive/<stamp>/<ref>` ([0004](0004-run-and-mirror-cache.md)),
and may hold LFS objects ([0018](0018-git-lfs.md)). The state records where each destination
last kept each repo, which differs from the repo's name after a rename that destination
couldn't follow ([0006](0006-config-and-state.md)).

## Decision

**Command.** `gbu restore <host>/<owner>/<name>.git --to <path> [--from <destination>]
[--config <path>]`, or `--before <date>` instead of `--to` to list archived refs.

- **The repo is named by its folder**, as the run summary and `gbu status` print it; the
  `.git` is optional. Anything but three parts that make a valid folder is a usage error.
  `owner/name` alone is not accepted: two hosts or sources can share it.
- `--to` and `--before` are each required without the other and refused together (exit 2).
  A relative `--to` is from the working folder.
- **The destination.** `--from` names one; a name the config lacks fails with the names it
  has. Without it: the config's only destination, or else the one whose last successful
  update of the repo, by the state, is the latest, the first in config order on a tie. When
  the state has no successful update of the repo at any of them, as on a new machine, restore
  fails and asks for `--from` with the names, rather than guess.
- **The place.** The state's entry for the repo is the one whose cache folder is the name
  given, else one that a destination keeps there. When that entry records a place at the
  chosen destination, restore reads it there, so a repo renamed upstream is found by its new
  name at a destination still holding it under the old one. Without state the name given is
  the place.
- **Config and state.** Restore loads the config, to build the destination with its
  credentials, as `run` does, and stops on its errors. A missing state file is fine; one a
  run would discard is warned about on stderr and ignored. It takes no run lock: it writes
  nothing gbu shares with a run.

**What it makes.** A folder with a `.git` that holds every ref of the copy but staging
(`refs/gbu/incoming/*`, which a copy can hold after an update stopped partway), archive refs
included, and the copy's LFS objects in `.git/lfs/objects`, with a branch checked out:

1. `--to` must be missing or an empty folder; anything else fails (exit 1) and is left as it
   was. A missing one is made, but the folder above it must exist: a mistyped path fails
   instead of growing a tree of folders that a failed restore would leave behind.
2. `.git` is made with `git init --bare`, the `files` ref format, and `core.bare=false`, as
   `git clone` lays out a work tree's repo. No remote is added: the clone URL isn't recorded,
   and the user knows where the repo should push.
3. The destination copies the backup in (`core.Restorer`):
   - `local` fetches every ref but staging from the copy, then copies its `lfs/objects`.
   - `git` fetches every ref but staging from the target, with the destination's credential,
     never creating a target, `init` or not. When the restored refs use LFS (0018's check), it
     runs `git lfs fetch --all` against the target, with the endpoint pinned as 0018 pins it.
   - `s3` reads `HEAD` (a prefix without it holds no complete copy, 0017), then
     `packed-refs`, then lists the prefix, downloads the objects, writes the refs, and
     downloads the LFS objects. The refs are read before the listing because an update writes
     them last, so every object they need is listed even while an update runs. Every key must
     be one gbu writes (a pack or index, a loose object, `packed-refs`, `HEAD` or an LFS
     object), checked before any download, because each key becomes a path under `.git`.
     An LFS key's two folders must be the first four hex digits of its name. Each download
     must be the size the listing gave and is read no further than one byte past it, and
     `HEAD` and `packed-refs` are read up to 64 MiB, the limit `gbu verify` reads
     `packed-refs` to ([0021](0021-verify.md)), so a damaged or hostile store can't fill
     the disk or memory. The refs go in through one `git update-ref --stdin` transaction, not
     a copied `packed-refs`, so git refuses a ref name it wouldn't accept (`refs/heads/a/../b`)
     and a ref to an object the bucket lacks, and the restore fails. Each LFS object must hash
     to its name; one that doesn't is removed and reported as an LFS object not restored.
4. `git fsck` checks the result.
5. The branch checked out is the default branch the last run recorded on this machine, the
   cache's `HEAD`, when the copy has it; else the branch the copy's `HEAD` names, when the
   copy has it; else none, and the output names the copy's branches. This is 0005's rule for
   a `git` target, whose `HEAD` may be stale or the host's choice, applied to every kind; for
   `local` and `s3` the copy's `HEAD` follows the cache's anyway.

A failure before the check, or a cancel before it passes, removes what restore wrote: the
folder it made, or only the `.git` it made in the empty folder it was given, so anything
someone else put there meanwhile stays, and the next try isn't refused. A repo that fails the
check stays, and the error says where, for a person to look at. So does one whose checkout
fails after the check: the error says the work tree is partial and to run `git reset --hard`
there, and missing LFS objects are still reported.

**LFS.** A restore whose history is complete but whose LFS objects aren't, because git-lfs is
missing for a `git` destination or a download failed, still checks out the branch, prints the
usual report, then the LFS error, and exits 1: a restore that lacks content is not one that did
everything it was asked. The checked-out files of an LFS repo are pointer files either way,
since gbu's git runs without the user's global config, where git-lfs registers its filter;
`git lfs install --local` and `git lfs checkout` in the restored repo replace them from
`.git/lfs/objects`.

**`--before <date>`** lists the repo's archive refs at the destination made before the date,
read from the archive directory's timestamp: one line per ref, `<object> <archive ref>`,
oldest first, then a line with the count and how to bring one back
(`git branch <name> <archive ref>` in a restored repo). The date is `YYYY-MM-DD`, read as
midnight UTC, the zone archive refs are named in, or an RFC 3339 time. It reads the copy's refs
only (`ls-remote`, `for-each-ref`, or `packed-refs`), never the objects, and writes nothing. An
archive ref whose directory isn't a timestamp gbu writes fails it.

**Output.** stdout says what was restored, from where, into which folder, and which branch is
checked out. Exit codes are 0009's: 0 restored in full or listed, 1 failed or incomplete, 2
usage.

## Alternatives considered

- **`git clone --mirror` then convert** — rejected: it carries staging refs, works for `local`
  and `git` only, and `clone` refuses a folder gbu has already checked is empty.
- **A bare restore** — rejected: the person restoring wants files to work with; a bare copy is
  what the `local` destination already is.
- **Restoring into a non-empty folder, or over an existing repo** — rejected: restore must
  never mix a backup with files it didn't write, or overwrite work that may be the only other
  copy.
- **Picking the first destination in config order** — rejected: it may be one that has been
  failing for weeks; the state knows which copy is freshest.
- **Recording the default branch in the state** — rejected for now: the cache's `HEAD` already
  holds it on the machine that ran the backup, and adding it to the state touches the run.
  Without a cache, the copy's `HEAD` is the best record there is.
- **Skipping `git fsck`** — rejected: an `s3` restore assembles a repo from raw files that no
  git process checked on the way in, and a backup that fails to restore should say so while the
  person is still looking, not on the first checkout of an old branch. It costs minutes on a
  large repo, on a command run rarely.
- **Taking the run lock** — rejected: restore writes nothing a run reads, and a person
  restoring on the machine whose scheduled run is in progress shouldn't have to wait or get
  exit 3.
- **`--before` restoring the repo as it was at a date** — rejected for now: branches and tags
  have no history in gbu beyond the archive refs, so "the repo at a date" can't be rebuilt
  exactly. Listing the archive refs, which are what changed, answers "what did this branch
  point at before it was rewritten" without pretending to more.

## Consequences

A restore needs only git, and the config's credentials for the destination it reads. A restore
on a new machine with several destinations needs `--from`. A large repo's restore runs a full
`git fsck`, which can take minutes. A `git` target without an LFS server makes every restore
of an LFS repo exit 1 after restoring the history, as it makes every update fail (0018).
Restored LFS repos need `git lfs checkout` before their large files appear.

## Amendments

- 2026-12-05: step 4c review. The folder above `--to` must exist; a failed restore removes only
  what it wrote, also on a cancel during the check; a failed checkout is reported as a partial
  work tree. `s3` bounds every read, writes the refs through `update-ref` so git checks their
  names, and checks each LFS object's folders and hash.
