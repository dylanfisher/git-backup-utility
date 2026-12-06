# 0005. Three destination kinds: local, git and S3

- **Date:** 2026-12-05
- **Status:** accepted

## Context

Users want backups on a local disk, a NAS, S3 or another git host. A NAS is reachable either as a
mounted folder (SMB or NFS) or over SSH. Every destination is filled from the mirror cache
([0004](0004-run-and-mirror-cache.md)).

## Decision

- **`local`** — a folder of bare repos, which may be a mounted NAS share. Each one is updated with
  `git fetch` from the cache repo, so a destination is always a valid repo you can clone
  from, and an interrupted run leaves it consistent. The root folder must already exist: gbu
  creates repos inside it but never the root, so an unmounted share is an error, not a backup
  written to the local disk under the mount point.
  - A repo lives at `<root>/<host>/<owner>/<name>.git` ([0004](0004-run-and-mirror-cache.md)
    says how a `list` repo is named). gbu creates the folders below the root one level at a
    time, never the root, and runs `git init --bare` on every update: that leaves an existing
    repo's refs alone and repairs one whose first init was interrupted. Each repo uses the
    `files` ref format, so any git gbu supports can read a restored copy, with `gc.auto=0`, so
    git never repacks a copy on a slow share in the middle of a run, and
    `fetch.unpackLimit=1`, so a fetch writes one pack instead of many loose objects.
  - An update runs two fetches. The first adds the cache's new `refs/gbu/archive/*` refs,
    without `+` and without `--prune`. Archive refs are only ever added at a destination, so
    when the cache is lost and rebuilt (a new machine, a deleted data folder) and starts with
    none, the first run doesn't delete the history the destination holds; only a retention
    policy (plan step 5d) will delete them, explicitly. An existing archive ref never changes:
    gbu compares the two lists first, because git moves a ref forward to a descendant commit
    even without `+`, and when the cache holds a different commit under a name the
    destination has, the update fails for that repo and changes nothing.
  - The second fetch brings `refs/heads/*` and `refs/tags/*` into the copy's own staging
    namespace, and a ref transaction then makes the copy's branches and tags match, archiving
    at the destination what it would otherwise drop ([0004](0004-run-and-mirror-cache.md),
    "Archiving at a destination"). A branch deleted upstream leaves `refs/heads/` while an
    archived copy stays. Archives go first so that an update stopped between the two never
    leaves a moved branch without its archive. `HEAD` then points at the repo's default
    branch, or stays as it was when the source reported none.
  - Each fetch runs with `--atomic`, so its ref updates and prunes are one transaction: a fetch
    that fails, is interrupted, or meets a locked ref changes no ref, and the next run does
    the whole update again. A git killed after ignoring SIGTERM ([0007](0007-running-git.md))
    can leave a `.lock` file, which fails that repo's later updates at this destination, with
    no ref changed and git's message naming the file; gbu doesn't delete it, since it can't
    tell a stale lock from one a person's git holds.
  - A default branch the cache doesn't have still becomes `HEAD`. `HEAD` then names a missing
    branch until it arrives, and `git clone` of the copy warns and checks nothing out.
  - Folders under the root that are symlinks are followed: only a person makes them. On
    Linux an unmounted share usually leaves its empty mount point behind, so point the root at
    a folder inside the share rather than at the mount point itself.
- **`git`** — `git push --prune` to a URL built from a template, such as
  `ssh://nas/volume1/backups/{owner}/{name}.git` or a Gitea or GitLab URL. This covers a NAS with
  git over SSH, and other git hosts. In v1 the target repo must already exist, or be creatable
  with `git init --bare` over SSH when the config allows it. A push can't set the target's
  `HEAD`; the step that builds this kind records what restore does about it.
- **`s3`** — any S3-compatible store (AWS, Backblaze B2, Wasabi, MinIO, Cloudflare R2). It holds
  the cache's bare-repo files as objects. Pack files never change once written, so each run
  uploads only the new ones. Refs are one `packed-refs` object, generated from the cache's refs
  and written last with `HEAD`, so the move to the new snapshot is a single write and an
  interrupted upload leaves the previous run's refs pointing at objects that are all present. A
  downloaded prefix is a bare repo.

**Which refs.** Every kind carries branches, tags and `refs/gbu/archive/*`, and never the staging
namespace `refs/gbu/incoming/*` ([0004](0004-run-and-mirror-cache.md)). `local` and `git` name
those namespaces in explicit refspecs. `refs/pull/*`, when the config fetches it, goes to `local`
and `s3`; hosts such as GitHub and Gitea refuse pushes to it, so the `git` kind leaves it out.
`local` and `s3` also get the cache's `HEAD`. Archive refs are only ever added at a destination:
one the cache no longer has stays, and one the cache holds at a different commit fails that
repo's update rather than being overwritten. Deleting them is the job of a retention policy
(plan step 5d).

**Renames.** When a repo is renamed upstream, each destination ends with one copy under the new
name. `local` moves the folder. `s3` copies the objects to the new prefix server-side, refs last,
and removes the old prefix only when the new one is complete. `git` pushes to the new URL and
leaves the old target alone, because gbu can't rename or delete a repo on another host; the run
summary names it.

The state records where each destination last kept each repo ([0006](0006-config-and-state.md)).
When that differs from where the repo belongs now, the run calls the destination's
`core.Renamer.Rename(from, to)` before its update, after moving the cache
([0004](0004-run-and-mirror-cache.md)). Rename returns what it left in place, if anything, for
the summary: `git` returns the old URL without its userinfo and moves nothing. No old copy is
`fs.ErrNotExist`, and the update then makes a new one. A new place that is taken is
`fs.ErrExist`: the repo fails at that destination with nothing changed, its update doesn't run,
the state keeps the old place, and the next run tries again; any other error does the same. An
error must leave one whole copy at one place or the other. A destination that isn't a `Renamer`
keeps its old copy, and the summary names it. `local` creates the folders above the new place
below the root, never the root, and leaves the folders the old copy emptied.

A destination failing affects only that destination; the others still run.

## Alternatives considered

- **SFTP or rsync destinations** — deferred: a mounted share (`local`) or git over SSH (`git`)
  covers a NAS without a fourth protocol.
- **Tarballs or bundles in S3** — rejected: each run re-uploads everything ([0004](0004-run-and-mirror-cache.md)).
- **Client-side encryption** — not in v1. S3 server-side encryption is a bucket setting. This is
  an open question for the owner (plan, "Later").
- **`git push --mirror` and `+refs/*:refs/*`** — rejected: both carry the staging refs, and
  `--mirror` fails against hosts that refuse `refs/pull/*`.
- **Copying the cache's ref files to S3 one by one** — rejected: an upload interrupted partway
  leaves refs from two runs side by side, and the layout would depend on git's ref storage.
- **Creating a missing `local` root** — rejected: with a NAS share unmounted, the backup lands on
  the local disk and the run reports success.

## Consequences

`local` and `git` need nothing beyond `git`. `s3` uses the AWS SDK for Go v2
([0008](0008-s3-via-aws-sdk-go-v2.md)). Repacking the cache
replaces pack files, which a later S3 sync then has to re-upload and clean up (plan phase 5).

## Amendments

- 2026-12-05: review before phase 1. Named the refs each kind carries, replacing
  `+refs/*:refs/*` and `push --mirror`; the `local` root must exist; S3 refs are one generated
  `packed-refs` object; added the rename rule per kind. Owner: "update based on your
  recommendation and best judgement".
- 2026-12-05: step 1e. Recorded how `local` lays out, creates and configures its repos, what an
  interrupted fetch leaves, stale lock files, symlinks and the mount-point caveat. Fetches are
  atomic, so an interrupted or lock-blocked update changes no ref.
- 2026-12-05: step 1e review. `local` adds archive refs in a fetch of their own, first, never
  pruning or rewriting them, so a rebuilt cache can't delete the destination's history. A
  default branch the cache lacks still becomes `HEAD`.
- 2026-12-05: phase 1 code review. `local` brings branches and tags into staging and applies
  them in a ref transaction that archives what it would drop, as recorded in 0004, instead of
  a forced, pruning fetch.
- 2026-12-05: step 2d. How a run asks a destination to follow a rename (`core.Renamer`), what
  its errors mean, and what happens at a destination without it.
