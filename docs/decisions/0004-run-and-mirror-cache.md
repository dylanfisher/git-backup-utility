# 0004. A run fetches into a local mirror cache that never loses a ref, then copies to destinations

- **Date:** 2026-12-05
- **Status:** proposed

## Context

A plain mirror (`git clone --mirror`, then `git fetch --prune`) copies upstream exactly, so when
someone force-pushes over history or deletes a branch, the next backup deletes it as well. That
is the loss a backup exists to prevent. gbu also copies each repo to several destinations
([0005](0005-destination-kinds.md)) and should fetch from the source host only once per run.

## Decision

**The cache.** Each repo has a bare repository in the cache, under
`$XDG_DATA_HOME/gbu/mirrors/<host>/<owner>/<name>.git` (default `~/.local/share/gbu/...`), with
`gc.auto=0`. It fetches `refs/heads/*` and `refs/tags/*` with `--prune`. GitHub's `refs/pull/*`
is left out unless the config asks for it.

**Archived refs.** gbu reads the refs before each fetch and compares them after. A ref that was
deleted, or moved to a commit that doesn't contain its old one, is kept as
`refs/gbu/archive/<UTC timestamp>/<original ref>`, pointing at the old commit. This namespace is
outside the fetch refspecs, so `--prune` never touches it, and git stores each object only once,
so keeping history costs only the commits that would otherwise be lost. Archived refs are kept
forever until a retention policy exists (plan phase 5).

**A run** lists the repos from every source, fetches each into the cache (four at a time by
default), then brings each destination up to date from the cache.
- One repo failing doesn't stop the run. Every failure goes in the run summary, and gbu exits
  non-zero if any repo or destination failed.
- A lock file stops two runs from overlapping. The second one exits with a message.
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

## Consequences

The cache takes up local disk roughly equal to every repo's full history. Destinations receive
the archived refs as ordinary refs, so every copy keeps rewritten history too. Restoring a branch
as it was before a force-push is `git branch <name> refs/gbu/archive/<when>/refs/heads/<name>`.
