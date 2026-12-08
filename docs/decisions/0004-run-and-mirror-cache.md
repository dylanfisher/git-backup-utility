# 0004. A run fetches into a local mirror cache that never loses a ref, then copies to destinations

- **Date:** 2026-12-05
- **Status:** accepted; amended by [0018](0018-git-lfs.md) (LFS objects, and a repo that
  failed only its LFS fetch still goes to destinations)

## Context

A plain mirror (`git clone --mirror`, then `git fetch --prune`) copies upstream exactly, so when
someone force-pushes over history or deletes a branch, the next backup deletes it as well. That
is the loss a backup exists to prevent. gbu also copies each repo to several destinations
([0005](0005-destination-kinds.md)) and should fetch from the source host only once per run.

## Decision

**The cache.** Each repo has a bare repository in the cache, under
`$XDG_DATA_HOME/gbu/mirrors/<host>/<owner>/<name>.git` (default `~/.local/share/gbu/...`), with
`gc.auto=0`, `maintenance.auto=false`, `fetch.unpackLimit=1` and the `files` ref format. The
unpack limit makes every fetch land as one pack file, never as loose objects, so "the new pack
files" is everything a fetch added ([0005](0005-destination-kinds.md) uploads exactly those to
S3). The first two keep git from repacking on its own: newer gits (2.54 here) run `git
maintenance run --auto` after a fetch, which repacks every few fetches whatever `gc.auto`
says. `HEAD` points at the
repo's default branch, so a clone of any copy checks that branch out. The source reports the
default branch, or leaves it empty, and then the run reads it from the remote's `HEAD` during
that repo's fetch, so listing needs no network and one unreachable repo can't fail a source.
When the remote reports none (an empty repo, a detached `HEAD`), or names a branch the fetch
didn't bring, the repo is still backed up, `HEAD` stays where it was, and destinations are told
there is no default branch, so they leave theirs alone too: a `HEAD` naming a missing branch
would leave every clone with nothing checked out.

**Repacking.** Each fetch adds a pack, so the run repacks each cache repo every `repack_days`
days (default 7, from 1 to 365), right after its fetch and before its destinations, so they
take the new pack in the same run.
- The repack is `git repack --geometric=2 -d`: it combines packs until each is at least twice
  the size of the next smaller one, and packs loose objects with them. It rewrites mostly what
  arrived since the last repack, not the whole repo, and keeps the pack count near the
  logarithm of the object count, so `s3` uploads one new small pack and deletes the ones it
  replaced ([0017](0017-s3-object-layout.md)). Every git gbu supports has `--geometric`: it
  arrived in 2.32, the minimum ([0007](0007-running-git.md)), so there is no fallback.
- It never drops an object. A combined pack goes into the new one whole, unreachable objects
  included, so `s3`'s rule of deleting a pack only once the cache holds every object in it
  ([0017](0017-s3-object-layout.md)) always lets old packs go. The cost is that the cache
  keeps the rare unreachable object forever; with every rewritten commit kept by an archive
  ref, there is little of it.
- The state records when each repo's cache was last repacked, as the start time of the run
  that did it ([0006](0006-config-and-state.md)). A run is due when that is at least the
  interval, less an hour, before its own start: the hour keeps a schedule that starts a few
  minutes early from putting a weekly repack off to the eighth day. A repo with no record is
  due, so a lost state means one extra repack, and a new repo's first is free, since one pack
  has nothing to combine. A dry run doesn't repack.
- A repack that fails fails the repo, and the state keeps the old time, so the next run tries
  again. Its destinations are still updated: git writes the new pack before deleting any old
  one, so the cache stays whole.
- `local` copies are repacked the same way, on the same interval, tracked per destination
  ([0005](0005-destination-kinds.md)).

**Naming a `list` repo.** A `list` source has only a URL or a path, so gbu derives
`<host>/<owner>/<name>` from it, the same way on every run:
- The host is the URL's host and port, lowercased, without any `user:password@`. A local path,
  or a `file://` URL with no host, has the host `local`. A host with characters other than
  letters, digits and `.-_:[]` is an error.
- The path is split on `/`. A URL's segments are percent-decoded first, as git decodes them; a
  scp-style path (`git@host:path`) and a local path are taken as written. Empty segments are
  skipped, a last segment of exactly `.git` (a work tree's git folder) is dropped, and a `.` or
  `..` segment is an error. A query or fragment is ignored.
- The name is the last segment without one `.git` suffix. The owner is the segments before it,
  joined with `%2F`, as GitLab's API writes a nested group; with none, the owner is `_`.
- In the owner and the name, `%`, `\`, control characters (bytes below 0x20, and 0x7f), a
  leading or trailing space and a trailing dot are written as `%` and two hex digits (`%25`,
  `%5C`, `%0A`, `%20`, `%2E`). A name of `.` or `..` is an error. Encoding `%` itself means two
  different paths never share a folder. Spaces and dots at the edges are encoded rather than
  refused, because Windows and SMB shares drop them from a name, which would merge two repos
  on a NAS. Case is kept, except in the host.
- Two entries of one source that name the same folder, ignoring case, fail the listing and the
  error names both. That catches one repo listed twice (`https://github.com/me/a.git` and
  `git@github.com:me/a`) and two that a case-insensitive disk would merge.
- An entry that can't be named, or the later of two that name one folder, is left out of the
  listing and fails it; the other entries are still listed and backed up, the earlier of the
  two included, as a run keeps the first of two listings of one cache folder.

| Entry | Folder |
|---|---|
| `https://github.com/me/a.git`, `git@github.com:me/a` | `github.com/me/a.git` |
| `ssh://git@host:2222/me/a.git` | `host:2222/me/a.git` |
| `https://gitlab.com/g/sub/proj.git` | `gitlab.com/g%2Fsub/proj.git` |
| `https://host/a.git` | `host/_/a.git` |
| `https://host/me/my%20repo` | `host/me/my repo.git` |
| `https://host/me./a%0A` | `host/me%2E/a%0A.git` |
| `/Users/me/code/notes`, `/Users/me/code/notes/.git` | `local/Users%2Fme%2Fcode/notes.git` |
| `file:///srv/git/a.git` | `local/srv%2Fgit/a.git` |

**Which refs.** A backup takes every ref the remote lists, not only branches and tags:
`refs/notes/*` (git notes) and any namespace someone pushed, as `git clone --mirror` does. A
backup that took only branches and tags would restore without them and say nothing. The live
refs of a cache repo are every ref outside `refs/gbu/`. Two namespaces are left out:
- The remote's own `refs/gbu/*`, as when the remote is itself a gbu copy: those names are gbu's
  in the cache, and a remote must not write staging or archive refs here.
- `refs/pull/*`, where GitHub keeps each pull request's commits, unless the repo asks for it
  (`core.Repo.Pulls`, the `github` source's `pulls` key, [0011](0011-github-source.md)): a
  busy repo has thousands, most of them already merged into a branch. With it on, only
  `refs/pull/<n>/head` is taken. `refs/pull/<n>/merge` is GitHub's trial merge, which it
  rewrites whenever the base branch moves, so every run would archive it again. A repo that
  stops asking keeps the pull refs it has, untouched: they are no longer fetched, which is
  not the same as deleted upstream.

**Staged fetch.** A fetch never writes the live refs. It fetches `refs/*` with `--prune` into
a staging namespace, `refs/<x>` to `refs/gbu/incoming/<x>`, with negative refspecs for the
namespaces left out (git 2.29; the minimum is 2.32), so a branch and a tag may share a name. Staging is
emptied before each fetch: the fetch is atomic, so a stale staged `refs/heads/a` would fail,
on every run, the fetch of an upstream that replaced branch `a` with `a/b`. gbu then compares
staging with the live refs and applies the difference in one `git update-ref --stdin`
transaction, which takes effect in full or not at all. Every update and delete names the old
object and every create requires the ref to be absent, so a ref someone else changed meanwhile
fails the transaction instead of being lost. A run that dies before the transaction leaves the
live refs where they were, and the next run does the comparison again; one that dies after it
leaves staging equal to the live refs, and the next run changes nothing. The comparison runs
only after a fetch that succeeded: staging after a failed fetch may lack refs, which would read
as deleted upstream. An upstream that really has no refs left archives them all.

git can't delete `refs/heads/a` and create `refs/heads/a/b` (or the reverse) in one
transaction, so such creates go in a second transaction right after the first. A crash between
the two loses nothing: the first already archived what it deleted, and the next run makes the
creates again.

**Archived refs.** In that transaction, a ref that was deleted, or moved to a commit that doesn't
contain its old one, is kept as `refs/gbu/archive/<UTC timestamp>/<original ref>`, pointing at
the old commit. git stores each object only once, so keeping history costs only the commits that
would otherwise be lost.
- The timestamp reads `20261205T090000Z`: a valid ref component that sorts by time as text. Each
  transaction archives into a directory no earlier one used: a second one in the same second
  takes `20261205T090000Z-001`, then `-002`. So no archive ref can collide with an older one,
  by name or as a file where git needs a directory. The suffix is three digits; past 999 in
  one second it grows to four (`-1000`), which stays unique but sorts before `-999`. That takes
  a thousand archiving runs of one repo within one second.
- Only a fast-forward (`merge-base --is-ancestor`) counts as keeping the old commit, of a
  branch or of any other ref that isn't a tag: notes and pull request heads grow by
  fast-forward too. A moved tag is always archived: its old target may be a tag object, a tree
  or a blob, which no ancestry check covers. A ref whose ancestry can't be checked counts as
  rewritten. An extra
  archive ref costs nothing; a missing one is the loss gbu exists to prevent. Archived refs are
  kept forever unless the config sets a retention (below). Destinations receive every ref
  except staging.

**Archive retention.** By default archive refs are kept forever. The config's `archive_days`
([0006](0006-config-and-state.md)) turns on a retention: each run removes the archive refs
dated more than that many days before the run started, from the cache and from every
destination. It deletes backup history, so its rules lean toward keeping:
- The cutoff is the run's start, from the run's clock, less `archive_days` × 24 hours. A ref
  is removed only when its date is strictly before the cutoff; one dated at the cutoff or
  later stays.
- The date is the one in the ref's name, in UTC, never a commit or file date. Only a name
  exactly as gbu writes it is removed: `refs/gbu/archive/<YYYYMMDDTHHMMSSZ>[-NNN]/<ref>`, with
  a timestamp that reads back the same, a same-second suffix of three or more digits, and a
  ref outside `refs/gbu/` (`refs/heads/…`, `refs/tags/…`, `refs/notes/…`) as `<ref>`. Any other name under
  `refs/gbu/archive/` stays, with a warning in the log naming how many and the first. Nothing
  outside `refs/gbu/archive/` is ever removed, so branches, tags and `refs/pull/*` are safe.
- Every archive ref older than the cutoff goes, even the only one left of a deleted branch.
  Keeping the newest archive ref of each original ref was rejected (below).
- The cache goes first, right after its fetch and the LFS fetch, in one ref transaction that
  names each ref's object, so all go or none does. Each destination follows, after its
  update and before its repack ([0005](0005-destination-kinds.md) says how each kind
  removes them, through `core.ArchivePruner`). Each place removes what its own refs hold, so
  a destination's archive refs that the cache never had, as after a lost cache, or that the
  destination made itself, expire by the same rule.
- A removal from the cache that fails fails the repo; its destinations are still updated but
  remove nothing in that run, so no destination lacks an archive ref the cache still holds
  (verify would report it, [0021](0021-verify.md)), and the next run tries again. A removal
  at a destination that fails fails that destination only.
- A repo the run doesn't back up (a failed fetch, an absent optional repo, a repo its sources
  no longer list) has nothing removed anywhere: its archive refs wait for a run that backs
  it up.
- With no retention set, no code path removes an archive ref: a destination keeps every
  archive ref the cache lacks, as before.
- The run summary says how many archive refs each place lost, the log has a line per place
  that lost any, and the summary's last line totals them.
- `--dry-run` with a retention set reads the archive refs of the cache, when it holds the
  repo, and of each destination's copy, and lists per repo and per place every archive ref
  the run would remove. It removes nothing and writes nothing, but it does read each
  destination (`git ls-remote` for `git`, `packed-refs` for `s3`), the one exception to the
  dry run touching no remote beyond the listing. A copy or target that doesn't exist yet has
  nothing to remove; any other error reading it fails that destination in the dry run.
- Space is not reclaimed. The objects only removed archive refs reached stay: the cache's and
  `local`'s repack keeps unreachable objects, and `s3` deletes only packs whose every object
  the cache holds, which it still does ([0017](0017-s3-object-layout.md)). A `git` target's
  host may collect them in its own gc. Reclaiming the space needs a repack that drops
  unreachable objects in the cache and at `local`, and a rule for `s3`'s old packs, which is
  left for a later step.

**Archiving at a destination.** A destination never drops a commit one of its own refs pointed
at. Archive refs exist only where they were made, so a cache that was lost and rebuilt while
upstream force-pushed, deleted a branch or moved a tag holds no archive of the old commit, and
a destination that copied the cache's branches with a forced, pruning fetch would drop it. A
destination that is a git repo (`local`) therefore updates its refs outside `refs/gbu/` the way the
cache does, with the same code (`core.MirrorRefs`): it empties its own staging, fetches the
cache's refs into it, pull request heads included, and applies the difference in one transaction, or two for a
name that becomes a directory. A ref it deletes or moves without keeping the old object gets an
archive ref at the destination, named as above, dated by the destination's clock, in a
timestamp directory no archive ref at the destination uses yet. The cache's archive refs
arrive first, in a fetch that never prunes or rewrites, so an old object that an archive ref
of the same original ref already holds is not archived again. Staging is emptied once more
after the transaction, so a copy carries no `refs/gbu/incoming/` refs. A `git` destination,
which gbu can only push to, reaches the same result from a listing of the target's refs: it
pushes the archive refs first, then the other refs ([0005](0005-destination-kinds.md)).
The cache archives every
deletion and rewrite even when an archive ref already holds the object, so its run summary
reports each one.

**A run** lists the repos from every source, fetches each into the cache (four at a time by
default), then brings each destination up to date from the cache.
- Each repo is handled start to finish by one worker: the fetch, the ref transaction, `HEAD`,
  then each destination in turn. Up to the concurrency limit of repos are in flight at once, so
  a destination receives several repos at the same time but never a repo mid-transaction, and
  destinations start filling while other repos still fetch.
- Repos are matched by cache path. A repo that two sources list, or one source lists twice,
  with the same path and clone URL is fetched once, and the summary names every source that
  listed it. A later listing whose path matches an earlier one but whose clone URL differs, or
  whose path differs only in letter case (one folder on a case-insensitive disk, the macOS
  default), is a conflict: the first listing is backed up, the later one fails with an error
  naming both URLs without their userinfo, and the run exits non-zero.
- A repo that uses Git LFS has its LFS objects fetched into the cache after the ref
  transaction ([0018](0018-git-lfs.md)). A failed LFS fetch fails the repo, but its
  destinations are still updated: the refs are complete, and a lost object upstream would
  otherwise hold the repo back for good.
- A repo whose fetch or ref transaction failed isn't sent to destinations in that run. The cache
  then holds nothing a destination lacks from the last run that reached it, and a cache that
  was lost and recreated is never pushed over a full destination.
- `--dry-run` lists the sources and reports what would be fetched and updated. It takes no lock,
  reads no remote beyond the listing, and writes nothing. With an archive retention set it
  also reads each destination's refs to list what it would remove (Archive retention, above).
- A source may mark a repo optional: one the host lists before it exists, such as a GitHub
  wiki nobody has written a page in, which GitHub reports as `has_wiki` and which fails to
  clone. The run reads an optional repo's remote before it makes a cache repo for it. When git
  says the remote has no repository there (an HTTP 404, or a path that "does not appear to be
  a git repository"), the repo is reported as absent and skipped, with no cache repo made and
  nothing sent to destinations, and the run doesn't fail. Any other failure fails it as usual.
  GitHub answers 404 for a repo the credential can't read too, so a wiki the token can't
  reach is skipped the same way, every run, and the summary says so.
- One repo failing doesn't stop the run. Every failure goes in the run summary, and gbu exits
  non-zero if any repo or destination failed.
- A lock stops two runs from overlapping: an OS file lock (`flock`) on a file in the state
  directory. The second run exits with a message. The OS drops the lock when the process ends,
  however it ends, so a crash or a power cut can't block later runs. The lock file stays on
  disk after a run: deleting it would let a run that opened it just before lock a file the next
  run can't see. A panic in a source or destination ends the process, and the OS drops the lock
  with it.
- SIGINT and SIGTERM cancel the run. gbu starts no new repo or destination, kills its git
  children, and records the repos that finished; the rest are marked skipped, or failed if they
  were in flight. A run canceled with any step unfinished counts as canceled and fails, even
  when no single step failed; a cancel that lands after every step finished changes nothing.
- A source that fails to list its repos fails the run for that source and marks nothing as
  unlisted.
  Repos it returned alongside the error are still backed up.
- A repo its sources stop listing keeps its backup forever, marked "no longer listed by its
  sources" in the state ([0006](0006-config-and-state.md)) with the time a listing first lacked
  it. The mark doesn't say the repo was deleted upstream: a source's filters (owners, include
  and exclude globs, forks, archived, private) drop a repo from a complete listing too, so gbu
  can't tell the two apart. It is marked only when every source that last listed it listed
  completely in this run: a source that failed, even after returning some repos, or that was
  taken out of the config, marks none of its repos. A repo listed again loses the mark.
- Repos are identified by the host's stable ID where it has one (GitHub does), so a rename moves
  the cache directory instead of starting a second copy. A repo with no ID (a `list` repo) is
  identified by its folder, which can't change without naming another repo.
  - Moves happen after the listing and before any fetch, one at a time, so no worker fetches
    into a folder another repo is leaving. The cache folder moves first, then the copy at each
    destination ([0005](0005-destination-kinds.md), Renames).
  - A move whose new folder is taken fails that repo loudly and changes nothing: no move, no
    fetch, no destination, and the state keeps the old folder, so the next run tries again. A
    move waiting on another, as in a chain (`b` to `c`, then `a` to `b`), is retried after any
    move goes through, so a chain completes in one run. A repo whose new folder is the old
    folder of a move that failed fails too, since that folder still holds the other repo.
  - A rename that changes only letter case moves the folder on a case-insensitive disk too.
  - An old folder that is missing, as after a lost cache, means nothing to move: the fetch
    makes a new one.
  - The state is written after each move, so a run that dies partway still knows where every
    moved folder is. Without that, a run that died after both moves of a chain would leave the
    state naming the old folders, and the next run would find `b`'s old and new folders both
    taken and fail it every time. A run that dies between a move and its write finds the old
    folder missing next time and goes on as above. Telling whose repo a taken folder holds
    from its contents was rejected: two repos can share every commit, as a fork does.
  - A lost or discarded state loses the mapping, so a repo renamed since starts a second copy
    under its new name. Both copies are kept.
  - The folders a move leaves empty stay.

## Alternatives considered

- **Plain `--mirror` with `--prune`** — rejected: it deletes rewritten history on the next run.
- **Fetch without `--prune`** — rejected: deleted branches stay looking live, and a force-push
  still replaces the old commit.
- **A `git bundle` per run** — rejected as the storage format: a full bundle every day costs the
  whole repo each time, and incremental bundles make restoring depend on a chain.
- **Fetch from the host once per destination** — rejected: N times the API and network load,
  and destinations could end up with different snapshots of the same run.
- **Fetch into the live refs, comparing a list read before with the refs after** — rejected: the
  list exists only in memory, so a run killed between the fetch and the archive step leaves the
  old commits with no ref, and a later repack deletes them.
- **A lock file whose existence is the lock** — rejected: a crashed run leaves it behind, and
  every scheduled run after that exits without backing anything up.
- **Retention that keeps the newest archive ref of each original ref** — rejected: each place
  holds a different set of archive refs (a destination keeps ones a lost cache never had, and
  makes its own), so "the newest" differs between them. The cache would keep a ref a
  destination drops, which verify reports as missing and the next update copies back. It
  would also keep one archive per branch ever rewritten forever, which a retention is meant
  to cap. A plain age rule gives every place the same answer for the same ref.
- **A retention per destination** — rejected for now: one shorter than the cache's would see
  the cache copy the removed refs back on the next update; a longer one is a key that can be
  added later without breaking a config. One top-level key covers both.
- **Dating an archive ref by its commit or a file's time** — rejected: a commit's date is
  when it was written, not when it was archived, and ref files move with a repack or a copy.
  The name is the one date every kind of copy carries.

## Consequences

The cache takes up local disk roughly equal to every repo's full history. Destinations receive
the archived refs as ordinary refs, so every copy keeps rewritten history too. Restoring a branch
as it was before a force-push is `git branch <name> refs/gbu/archive/<when>/refs/heads/<name>`.

Open: on a case-insensitive disk (the macOS default), a remote with two refs that differ only
in letter case, such as `refs/heads/Fix` and `refs/heads/fix`, fails its fetch on every run.
The failure is loud, in the summary and the exit code, but that repo is not backed up until
the cache moves to a case-sensitive volume. It is a limit of the `files` ref format, which
stores each ref as a file.

## Amendments

- 2026-12-05: review before phase 1. The fetch is staged and applied in one ref transaction (it
  used to compare refs held in memory, which lost commits in a crash). The lock is `flock`, not a
  file's existence. Added the cache settings `fetch.unpackLimit=1` and the `files` ref format,
  `HEAD` following the default branch, signal handling, and the rule for a source that fails to
  list. Owner: "update based on your recommendation and best judgement".
- 2026-12-05: step 1e. Added how a `list` source names a repo from its URL or path. A `list`
  repo's default branch comes from the remote's `HEAD`, read by the cache when it fetches, not
  by the source, so one unreachable repo fails only itself.
- 2026-12-05: step 1e review. Control characters, edge spaces and a trailing dot in a `list`
  repo's owner or name are percent-encoded, so they never reach a folder name.
- 2026-12-05: step 1d. A source may leave the default branch empty, and the run reads it from
  the remote; a missing default branch leaves `HEAD` alone. Settled the staging layout, the
  archive timestamp and its same-second suffix, tags always archived when they move, the second
  transaction for a branch replaced by a directory, one worker per repo from fetch to
  destinations, duplicate repos fetched once, destinations skipped after a failed fetch, the
  dry run, and the lock file left on disk.
- 2026-12-05: step 1d review. Staging is emptied before each fetch, now that fetches are
  atomic. A run canceled with work unfinished fails. A listing that clashes with an earlier one
  at the same cache path, by clone URL or by letter case only, fails instead of being dropped.
  Noted what happens past 999 archives in one second, that a panic drops the lock, and the open
  item for refs that differ only in case on a case-insensitive disk.
- 2026-12-05: phase 1 code review. A destination archives what it would drop, instead of
  copying branches and tags with a forced, pruning fetch: that fetch lost the old commit when
  the cache was lost and rebuilt in between, and failed on every run once a branch became a
  directory or the reverse.
- 2026-12-05: phase 1 code review. A `list` entry that can't be named, or that names an earlier
  entry's folder, no longer takes the source's other entries down with it.
- 2026-12-05: step 2b. A repo a source marks optional, such as a GitHub wiki with no pages,
  is skipped as absent when its remote has no repository there, instead of failing the run.
- 2026-12-05: step 4a. A `git` destination archives at the target what its pruning push would
  drop, deciding from a listing of the target's refs.
- 2026-12-05: step 2d. How renames move the cache (before any fetch, one at a time, a taken
  folder failing the repo, chains, the state written after each move, a lost state), and when
  a repo is marked as no longer listed: only when every source that last listed it listed
  completely. Review: "gone upstream" became "no longer listed by its sources", since a
  source's filters drop repos too.
- 2026-12-05: step 5c. A repo that uses Git LFS has its LFS objects fetched into the cache;
  a failed LFS fetch fails the repo but still updates its destinations ([0018](0018-git-lfs.md)).
- 2026-12-05: step 5b. The cache turns off `maintenance.auto` as well as `gc.auto`, since newer
  gits repack after a fetch anyway, and the run repacks each cache repo and each `local` copy
  with `git repack --geometric=2 -d` every `repack_days` days, keeping every object.
- 2026-12-05: step 5d. Archive retention: with `archive_days` set, a run removes the archive
  refs dated before its start less that many days, from the cache and then each destination,
  only names gbu writes, every expired one even the last of a branch; a failed removal in the
  cache holds back the destinations' removals; `--dry-run` reads each destination to list
  what would go; space is not reclaimed. The default stays keep-forever.
- 2026-12-07: review against ghorg. A backup takes every ref of the remote, not only branches
  and tags, so notes and other namespaces are no longer missed; the remote's `refs/gbu/*` and,
  unless asked for, `refs/pull/*` are left out, and `refs/pull/<n>/merge` always. A
  fast-forward of any ref but a tag archives nothing. Archive retention removes the archive
  of any ref outside `refs/gbu/`. The record used to say `refs/pull/*` followed a config key
  that didn't exist.
