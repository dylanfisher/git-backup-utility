# 0004. A run fetches into a local mirror cache that never loses a ref, then copies to destinations

- **Date:** 2026-12-05
- **Status:** accepted

## Context

A plain mirror (`git clone --mirror`, then `git fetch --prune`) copies upstream exactly, so when
someone force-pushes over history or deletes a branch, the next backup deletes it as well. That
is the loss a backup exists to prevent. gbu also copies each repo to several destinations
([0005](0005-destination-kinds.md)) and should fetch from the source host only once per run.

## Decision

**The cache.** Each repo has a bare repository in the cache, under
`$XDG_DATA_HOME/gbu/mirrors/<host>/<owner>/<name>.git` (default `~/.local/share/gbu/...`), with
`gc.auto=0`, `fetch.unpackLimit=1` and the `files` ref format. The unpack limit makes every fetch
land as one pack file, never as loose objects, so "the new pack files" is everything a fetch
added ([0005](0005-destination-kinds.md) uploads exactly those to S3). `HEAD` points at the
repo's default branch, which the source reports, so a clone of any copy checks that branch out.
GitHub's `refs/pull/*` is left out unless the config asks for it.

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

**Staged fetch.** A fetch never writes the live refs. It fetches `refs/heads/*` and
`refs/tags/*` with `--prune` into a staging namespace, `refs/gbu/incoming/*`. gbu then compares
staging with the live refs and applies the difference in one `git update-ref --stdin`
transaction, which takes effect in full or not at all. A run that dies before the transaction
leaves the live refs where they were, and the next run does the comparison again.

**Archived refs.** In that transaction, a ref that was deleted, or moved to a commit that doesn't
contain its old one, is kept as `refs/gbu/archive/<UTC timestamp>/<original ref>`, pointing at
the old commit. git stores each object only once, so keeping history costs only the commits that
would otherwise be lost. Archived refs are kept forever until a retention policy exists (plan
phase 5). Destinations receive every ref except staging.

**A run** lists the repos from every source, fetches each into the cache (four at a time by
default), then brings each destination up to date from the cache.
- One repo failing doesn't stop the run. Every failure goes in the run summary, and gbu exits
  non-zero if any repo or destination failed.
- A lock stops two runs from overlapping: an OS file lock (`flock`) on a file in the state
  directory. The second run exits with a message. The OS drops the lock when the process ends,
  however it ends, so a crash or a power cut can't block later runs.
- SIGINT and SIGTERM cancel the run. gbu kills its git children and records the repos that
  finished.
- A source that fails to list its repos fails the run for that source and marks nothing as gone.
- A repo that disappears upstream keeps its backup forever, marked "gone upstream" in the state.
- Repos are identified by the host's stable ID where it has one (GitHub does), so a rename moves
  the cache directory instead of starting a second copy.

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

## Consequences

The cache takes up local disk roughly equal to every repo's full history. Destinations receive
the archived refs as ordinary refs, so every copy keeps rewritten history too. Restoring a branch
as it was before a force-push is `git branch <name> refs/gbu/archive/<when>/refs/heads/<name>`.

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
