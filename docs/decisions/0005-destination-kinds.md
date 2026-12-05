# 0005. Three destination kinds: local, git and S3

- **Date:** 2026-12-05
- **Status:** proposed

## Context

Users want backups on a local disk, a NAS, S3 or another git host. A NAS is reachable either as a
mounted folder (SMB or NFS) or over SSH. Every destination is filled from the mirror cache
([0004](0004-run-and-mirror-cache.md)).

## Decision

- **`local`** — a folder of bare repos, which may be a mounted NAS share. Each one is updated with
  `git fetch --prune <cache repo> '+refs/*:refs/*'`, so a destination is always a valid repo you
  can clone from, and an interrupted run leaves it consistent.
- **`git`** — `git push --mirror` to a URL built from a template, such as
  `ssh://nas/volume1/backups/{owner}/{name}.git` or a Gitea or GitLab URL. This covers a NAS with
  git over SSH, and other git hosts. In v1 the target repo must already exist, or be creatable
  with `git init --bare` over SSH when the config allows it.
- **`s3`** — any S3-compatible store (AWS, Backblaze B2, Wasabi, MinIO, Cloudflare R2). It holds
  the cache's bare-repo files as objects. Pack files never change once written, so each run
  uploads only the new ones. Refs go up last, so an interrupted upload leaves the previous run's
  refs pointing at objects that are all present. A downloaded prefix is a bare repo.

A destination failing affects only that destination; the others still run.

## Alternatives considered

- **SFTP or rsync destinations** — deferred: a mounted share (`local`) or git over SSH (`git`)
  covers a NAS without a fourth protocol.
- **Tarballs or bundles in S3** — rejected: each run re-uploads everything ([0004](0004-run-and-mirror-cache.md)).
- **Client-side encryption** — not in v1. S3 server-side encryption is a bucket setting. This is
  an open question for the owner (plan, "Later").

## Consequences

`local` and `git` need nothing beyond `git`. `s3` needs a client: either a dependency or a
hand-written request signer, decided with the owner before phase 4. Repacking the cache
replaces pack files, which a later S3 sync then has to re-upload and clean up (plan phase 5).
