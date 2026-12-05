# 0005. Three destination kinds: local, git and S3

- **Date:** 2026-12-05
- **Status:** accepted

## Context

Users want backups on a local disk, a NAS, S3 or another git host. A NAS is reachable either as a
mounted folder (SMB or NFS) or over SSH. Every destination is filled from the mirror cache
([0004](0004-run-and-mirror-cache.md)).

## Decision

- **`local`** — a folder of bare repos, which may be a mounted NAS share. Each one is updated with
  `git fetch --prune` from the cache repo, so a destination is always a valid repo you can clone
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
  - The fetch uses forced refspecs for `refs/heads/*`, `refs/tags/*` and `refs/gbu/archive/*`,
    with `--prune`, so a branch deleted upstream leaves `refs/heads/` while its archived copy
    stays. `HEAD` then points at the repo's default branch, or stays as it was when the source
    reported none.
  - A fetch interrupted while it copies objects, which is nearly all of its time, changes no
    ref. git writes refs only once every object is in, and may write them one at a time, so an
    interruption in that last step can leave some refs updated and others not; every one of
    them points at objects that are present, and the next run finishes the job. A git killed
    after ignoring SIGTERM ([0007](0007-running-git.md)) can leave a `.lock` file, which fails
    that repo's later updates at this destination with git's message naming it; gbu doesn't
    delete it, since it can't tell a stale lock from one a person's git holds.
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
`local` and `s3` also get the cache's `HEAD`.

**Renames.** When a repo is renamed upstream, each destination ends with one copy under the new
name. `local` moves the folder. `s3` copies the objects to the new prefix server-side, refs last,
and removes the old prefix only when the new one is complete. `git` pushes to the new URL and
leaves the old target alone, because gbu can't rename or delete a repo on another host; the run
summary names it.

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
  interrupted fetch leaves, stale lock files, symlinks and the mount-point caveat.
