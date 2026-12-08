# 0005. Three destination kinds: local, git and S3

- **Date:** 2026-12-05
- **Status:** accepted; amended by [0017](0017-s3-object-layout.md) (the `s3` layout, update
  order and rename), [0018](0018-git-lfs.md) (each kind carries LFS objects) and
  [0020](0020-restore.md) (where restore from `git` finds the default branch)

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
    `files` ref format, so any git gbu supports can read a restored copy, with `gc.auto=0`
    and `maintenance.auto=false`, so git never repacks a copy on a slow share in the middle
    of a run, and `fetch.unpackLimit=1`, so a fetch writes one pack instead of many loose
    objects.
  - So each update adds a pack, and nothing else would ever combine them: git's own gc and
    maintenance are off. The run therefore repacks each copy after its update with the
    cache's `git repack --geometric=2 -d`, on the cache's interval, tracked per destination
    in the state (`core.Repacker`, [0004](0004-run-and-mirror-cache.md)). A geometric repack
    rewrites mostly the small recent packs, so a share sees about one run's worth of writes.
    A failed repack fails the repo at that destination and is tried again on the next run;
    the copy stays whole, since git writes the new pack before deleting the old ones.
  - An update runs two fetches. The first adds the cache's new `refs/gbu/archive/*` refs,
    without `+` and without `--prune`. Archive refs are only ever added at a destination, so
    when the cache is lost and rebuilt (a new machine, a deleted data folder) and starts with
    none, the first run doesn't delete the history the destination holds; only the archive
    retention deletes them, explicitly (Which refs, below). An existing archive ref never changes:
    gbu compares the two lists first, because git moves a ref forward to a descendant commit
    even without `+`, and when the cache holds a different commit under a name the
    destination has, the update fails for that repo and changes nothing.
  - The second fetch brings every other ref of the cache outside `refs/gbu/` into the copy's
    own staging namespace, and a ref transaction then makes the copy's refs match, archiving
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
  - The `url` template takes `{owner}` and `{name}`, both required, and `{host}`, only in the
    path, so a value can never change the host. The schemes are `ssh`, `https` and `file`, or
    a scp-style `host:path`; `git://` has no authentication, `http://` would send the push
    and its credential in cleartext, and a plain path is written as `file://`. In a URL each
    value is percent-encoded, since git decodes a URL's path, so a literal `%` stays a `%`; in
    a `host:path` it goes in as written. A value that is empty, `.` or `..`, holds a slash,
    backslash or control character, or starts with `-` (an option) or `~` (a home folder)
    fails that repo. So a nested group's owner (`g/sub`) is refused for the `git` kind for
    now; GitLab sources are on the plan's Later list.
  - Two repos that expand to one target in a run, as two hosts' `me/a` do without `{host}`,
    fail the second: its pruning push would delete the first one's branches. Targets compare
    without regard to case, as hosts and most NAS disks do.
  - An update lists the target's refs with `ls-remote`, and a missing target fails with a
    message that says it must exist or that `init` creates it. It then pushes in two steps,
    each push `--atomic`. The first adds, without `+` and without `--prune`, the cache's archive
    refs the target lacks, and an archive ref at the target for each of its other refs
    that the second push would delete or move without keeping the old object (only a
    fast-forward of a ref that isn't a tag keeps it), unless an archive ref of that ref at the target or in
    the cache already holds the object. This is [0004](0004-run-and-mirror-cache.md)'s
    "Archiving at a destination" for a repo gbu can only push to; it decides with
    `core.PlanTarget`, the cache's rules, and names the directory with the destination's clock
    in a timestamp no archive ref at the target or in the cache uses. A cache that was lost
    and rebuilt lacks those old objects, so they are fetched from the target first, into no
    ref: the cache gets the objects and no ref changes. The fetch and the first step pass one
    refspec per ref, so they go in batches of 500, each its own atomic push, well under the
    argument limit however many refs a first update after a rebuild archives. A run stopped
    between batches leaves the archive refs it added, and the next update reuses them, since
    they already hold those objects. The second push, `refs/*` without `refs/gbu/*` and `refs/pull/*`, with
    `+` and `--prune`, runs only after every batch landed. A target whose refs already match
    gets no push.
    An archive ref the target holds at a different commit than the cache fails the update
    before any push, as at `local`.
  - The pushes check no lease: a person pushing to the target between the listing and the
    push can lose that commit. The target is gbu's copy, and a lease per ref would put every
    ref name on the command line.
  - With `init` (only for an `ssh` or `file` URL, where git can run a command on the target's
    side), the listing creates the target and points its `HEAD` at the repo's default branch,
    on every update, so `HEAD` follows the source and an interrupted first init is repaired.
    How it runs is in [0007](0007-running-git.md). Without `init`, `HEAD` is whatever the
    host or the person who created the target set.
  - Restore from a `git` destination ([0020](0020-restore.md)) checks out the default
    branch the last run recorded for the repo, the cache's `HEAD`, when the target has it,
    since the target's `HEAD` may be stale or the host's choice; with no cache, as on a new
    machine, it uses the target's `HEAD` when that names a branch the target has, and
    otherwise checks nothing out and names the branches.
  - An `https` target that needs a login takes a `credential` key, the name of one of the
    config's credentials, and a `username` key, default `x-access-token` (GitHub accepts any
    username with a token; Gitea wants the account's name). Every git call for the target,
    reading its refs and each push, sends it through record 0007's helper, scoped to the URL's
    scheme and host; it is resolved when the destination updates, like a source's token.
    Config refuses `credential` on an `ssh`, scp-style or `file` URL, where ssh keys or the
    file system decide access. Without it, a push that needs a login fails with git's
    "terminal prompts disabled", since the user's own credential helper isn't consulted.
- **`s3`** — any S3-compatible store (AWS, Backblaze B2, Wasabi, MinIO, Cloudflare R2). It holds
  the cache's bare-repo files as objects. Pack files never change once written, so each run
  uploads only the new ones. Refs are one `packed-refs` object, generated from the cache's refs
  and written last with `HEAD`, so the move to the new snapshot is a single write and an
  interrupted upload leaves the previous run's refs pointing at objects that are all present. A
  downloaded prefix is a bare repo. After a repack of the cache, an update deletes the packs it
  replaced, last, and only those whose objects the cache still holds
  ([0017](0017-s3-object-layout.md)).

**Which refs.** Every kind carries every ref of the cache (branches, tags, notes, any other
namespace, and `refs/gbu/archive/*`), and never the staging namespace `refs/gbu/incoming/*`
([0004](0004-run-and-mirror-cache.md)). `local` and `git` fetch and push `refs/*` with negative
refspecs for `refs/gbu/*`, which goes by its own rules. `refs/pull/*`, when the source fetches
it, goes to `local` and `s3`; hosts such as GitHub and Gitea refuse pushes to it, and one
refused ref fails an atomic push, so the `git` kind leaves it out with a negative refspec: it
neither pushes the cache's pull refs nor prunes or archives the target's own. A host that
refuses another namespace the source has, as some do for their merge request refs, fails
the push the same way, loudly; no such case is handled yet.
`local` and `s3` also get the cache's `HEAD`. Archive refs are only ever added at a destination:
one the cache no longer has stays, and one the cache holds at a different commit fails that
repo's update rather than being overwritten. Only the archive retention deletes them
([0004](0004-run-and-mirror-cache.md)), never an update, and only when the config sets
`archive_days`. Each kind is a `core.ArchivePruner`: the run reads the copy's refs with the
restore listing (`Refs`, [0020](0020-restore.md)), picks the expired archive refs, and has
the kind remove exactly those, after its update:
- `local` deletes them in one ref transaction that names each one's object, so all go or
  none does.
- `git` pushes their deletions (`:<ref>`) from the cache repo, in the batches of 500 its
  archive pushes use, each one atomic; a run stopped between batches leaves the rest to the
  next run. The pushes check no lease, since an archive ref never changes. A target that
  refuses deletions (`receive.denyDeletes`) fails that destination every run until the
  retention is turned off or the host allows it.
- `s3` writes `packed-refs` once more without them, after checking that it holds each one at
  the object the run listed ([0017](0017-s3-object-layout.md)).
No kind deletes an object for it. A dry run reads the refs and removes nothing.

**Renames.** When a repo is renamed upstream, each destination ends with one copy under the new
name. `local` moves the folder. `s3` copies the objects to the new prefix server-side, refs last,
and removes the old prefix only when the new one is complete. `git` pushes to the new URL and
leaves the old target alone, because gbu can't rename or delete a repo on another host; the run
summary names it.

The state records where each destination last kept each repo ([0006](0006-config-and-state.md)).
When that differs from where the repo belongs now, the run calls the destination's
`core.Renamer.Rename(from, to)` before its update, after moving the cache
([0004](0004-run-and-mirror-cache.md)). Rename returns what it left in place, if anything, for
the summary: `git` returns the old target's URL without its userinfo and touches neither
target. No old copy of its own is `fs.ErrNotExist`, and the update then makes or reuses one:
for `git` that is an old name the template can't take (it never had a target), or a template
that gives both names one target, such as one without `{host}` after a host change. A new
place that is taken is `fs.ErrExist`: the repo fails at that destination with nothing changed,
its update doesn't run, the state keeps the old place, and the next run tries again; any other
error does the same. An
error must leave one whole copy at one place or the other. A destination that isn't a `Renamer`
keeps its old copy, and the summary names it. `local` creates the folders above the new place
below the root, never the root, and leaves the folders the old copy emptied.

**LFS objects.** After the refs, `local` copies the cache's `lfs/objects` files the copy lacks,
and `git` runs `git lfs push --all` to the target; `s3` is to upload them as it uploads packs
([0018](0018-git-lfs.md)).

A destination failing affects only that destination; the others still run.

## Alternatives considered

- **SFTP or rsync destinations** — deferred: a mounted share (`local`) or git over SSH (`git`)
  covers a NAS without a fourth protocol.
- **Tarballs or bundles in S3** — rejected: each run re-uploads everything ([0004](0004-run-and-mirror-cache.md)).
- **Client-side encryption** — not in v1. S3 server-side encryption is a bucket setting. This is
  an open question for the owner (plan, "Later").
- **`git push --mirror`, and `+refs/*:refs/*` on its own** — rejected: both carry the staging
  refs, and fail against hosts that refuse `refs/pull/*`. `+refs/*:refs/*` with negative
  refspecs for those namespaces is what the `git` kind pushes.
- **Copying the cache's ref files to S3 one by one** — rejected: an upload interrupted partway
  leaves refs from two runs side by side, and the layout would depend on git's ref storage.
- **Creating a missing `local` root** — rejected: with a NAS share unmounted, the backup lands on
  the local disk and the run reports success.

## Consequences

`local` and `git` need nothing beyond `git`. `s3` uses the AWS SDK for Go v2
([0008](0008-s3-via-aws-sdk-go-v2.md)). Repacking the cache
replaces pack files, which the next `s3` update uploads and then deletes the old ones of
([0017](0017-s3-object-layout.md)), so it needs `s3:DeleteObject`.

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
- 2026-12-05: step 4a. Recorded the `git` kind: the template's placeholders and value rules,
  one target per repo, the listing and two atomic pushes that archive at the target what the
  pruning push drops, no leases, `init` through the listing with `HEAD` on every update, what
  restore checks out, `https` waiting on 2c, and the rename hooks.
- 2026-12-05: step 4a review. `http://` targets are refused; the archive refspecs go in
  batches; a nested group's owner is refused for the `git` kind.
- 2026-12-05: step 2c. An `https` `git` target takes `credential` and `username`, sent
  through 0007's helper for its ref listing and pushes.
- 2026-12-05: step 2d. How a run asks a destination to follow a rename (`core.Renamer`), what
  its errors mean, and what happens at a destination without it. The `git` destination
  implements it, replacing 4a's `Target` and `LeftBehind`, which nothing called.
- 2026-12-05: step 4b. The `s3` kind's object layout, update order, archive refs, multipart
  uploads and how a stopped rename recovers are in [0017](0017-s3-object-layout.md).
- 2026-12-05: step 5c. `local` and `git` carry the cache's LFS objects, after the refs
  ([0018](0018-git-lfs.md)); `s3` is left to step 4b or a follow-up.
- 2026-12-05: step 4c. Restore from a `git` destination reads the default branch from the
  cache's `HEAD`, which the run keeps, rather than from the state, which doesn't record it
  ([0020](0020-restore.md)).
- 2026-12-05: step 5b. `local` copies also turn off `maintenance.auto`, and the run repacks
  them on the cache's interval (`core.Repacker`).
- 2026-12-05: step 5b. `s3` deletes the packs a repack of the cache replaced, after the refs
  ([0017](0017-s3-object-layout.md)).
- 2026-12-05: step 5d. How each kind removes the archive refs the retention expires
  (`core.ArchivePruner`); an update still never removes one.
- 2026-12-07: review against ghorg. Every kind carries every ref of the cache but staging, not
  only branches and tags; the `git` kind pushes `refs/*` with negative refspecs for `refs/gbu/*`
  and `refs/pull/*`.
