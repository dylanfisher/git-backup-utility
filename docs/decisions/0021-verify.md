# 0021. `gbu verify`: what it checks per copy, and what it leaves unread

- **Date:** 2026-12-05
- **Status:** accepted

## Context

A backup nobody has checked may not restore. Plan step 5a asks for a command that runs
`git fsck` on the cache and on `local` destinations, checks that an `s3` copy holds every object
its refs need, and compares every destination's refs with the cache's, `git` targets included.
The three kinds give gbu different access ([0005](0005-destination-kinds.md)): a `local` copy is
a whole repo on a disk gbu reads, a `git` target answers only `ls-remote` and pushes, and an `s3`
copy is objects laid out as [0017](0017-s3-object-layout.md) says, where reading a pack means
downloading it. Step 5b, cache repack, will call verify in its tests.

## Decision

**Command.** `gbu verify [--config <path>]` loads the config, takes the run lock, reads the run
state, and checks every repo the state records, one at a time, using the state's places: the
cache folder, and the place each destination last kept the repo, or the repo's own place for a
destination that never held it. An optional repo absent upstream (`absent`) has no copies and is
left out. Verify writes nothing to the cache, a destination or a source.

**Cache.** `git fsck --full --no-dangling`. Dangling objects are normal in a cache: staging and
archiving leave them. fsck's stdout (missing objects, broken links) and stderr go into the
report, each line once. A repo the state records with no cache folder fails. Without
`--strict`, fsck still treats some flaws of old upstream history as errors, such as a commit
with a bad timezone (`badTimezone`); a repo that has one fails verify every time, at the cache
and at each `local` copy. There is no opt-out for now.

**Refs, every kind** (`core.CompareRefs`). Every ref outside `refs/gbu/` (branches, tags,
notes, the rest) must match the cache's exactly;
every archive ref of the cache must be at the destination at the same object; archive refs only
the destination holds pass, since a rebuilt cache lacks them and an update adds some at the
destination alone. Staging is left out, and at a `git` target so is `refs/pull/*` on both
sides, which a push never carries ([0005](0005-destination-kinds.md)). At most 10 differences
are named, then a count of the rest. Not compared: `HEAD` and so the default branch.

**`local`.** The same fsck as the cache, plus the ref comparison. A missing root or copy fails.

**`git`.** The ref comparison only, from `ls-remote` with the destination's credential
([0007](0007-running-git.md)). It never creates a target, even with `init`. Whether the target
holds the objects is its host's job: gbu can't read them without a fetch.

**`s3`, without downloading a pack.**

- The prefix must hold `HEAD` (the mark of a whole copy in 0017) and `packed-refs`, which is
  parsed as strictly as an update does and compared with the cache's refs.
- Verify downloads whole only `packed-refs` and the indexes, and refuses either above a limit,
  by the listed size and again while reading: 64 MiB for `packed-refs` (about 700,000 refs)
  and 512 MiB for an index (about 19 million objects at 28 bytes each in a SHA-1 repo, twice
  the Linux kernel's). One over the limit is a problem for that copy.
- Every `objects/pack/pack-*.idx` is downloaded and must be a version 2 index whose layout fits
  and whose trailing checksum matches its content (SHA-1 or SHA-256, whichever fits). Its pack
  must be there, and its last 20 or 32 bytes, read with one ranged GET, must be the pack
  checksum the index names. This catches a missing, truncated or replaced pack. An index or
  pack the store won't serve, such as an empty pack whose ranged read gets 416, is a problem
  naming its key, and the rest of the repo is still checked.
- Every object a `packed-refs` ref names, and every object the cache reaches from those refs
  (`git rev-list --objects`, read as it streams, each ID looked up as it arrives), must be
  listed in a good index or be a loose object. A ref whose
  object the cache lacks, such as an archive ref only the bucket holds, is checked at its tip
  only. A pack without an index counts for nothing, and isn't a problem by itself: an
  interrupted update leaves one.

**Output and exit codes**, as for `gbu status` ([0009](0009-cli-commands-and-exit-codes.md)).
stdout gets a line per copy, `<repo>: cache ok`, `<repo>: destination <name> ok` or `… failed:`
with the problems indented below, and a last line that starts with `verify ok:`,
`verify failed:` or `verify canceled:`. A repo whose check a cancel cut short is left out of
the report. The log on stderr has a line per repo. Exit 0 when every
copy passed; 1 when any failed, the run was canceled, no run is recorded, or the state can't be
used; 3 when a run holds the lock; 2 for usage.

**API.** `core.Verifier`, an optional interface beside `Renamer`, with
`Verify(ctx, repo, cachePath) error`: nil when the copy passed, otherwise an error naming every
problem. All three kinds implement it; `gbu verify` fails a destination that doesn't.
`core.Verify` drives it.

## Alternatives considered

- **Downloading every s3 pack and running fsck on it** — rejected: it costs the whole backup in
  egress and time on every verify. The store checksums objects at rest; what goes wrong between
  gbu and the store is a missing, cut-short or mismatched object, which the index and trailer
  checks find.
- **Only checking that each ref's tip is in an index** — rejected: a lost older pack leaves the
  tips in place and the history behind them gone. Following the refs through the cache costs one
  local `rev-list` and catches it.
- **Comparing the bucket's pack sizes with the cache's** — rejected: after a repack (step 5b)
  the cache no longer has the bucket's packs, and the trailer read checks the same thing
  without the cache.
- **Exact ref equality, archive refs included** — rejected: every destination may hold archive
  refs the cache lacks, and that is correct ([0004](0004-run-and-mirror-cache.md)).
- **`fsck --strict`** — rejected: upstream history often has old objects that strict mode flags,
  such as zero-padded file modes, which no backup can fix.
- **Listing the sources to find the repos** — rejected: it needs the network and the hosts'
  credentials, and a repo the sources no longer list still has backups worth checking. The state
  records what gbu backed up and where.
- **Running without the lock** — rejected: a run fetching into the cache would make fsck and the
  ref comparison report changes in progress.
- **Checking repos in parallel** — deferred: one at a time is simple, and verify isn't
  scheduled. `concurrency` can apply later if a large bucket makes it slow.
- **Adding `Verify` to `core.Destination`** — rejected for now: an optional interface, as
  `Renamer` is, leaves every test fake of a destination unchanged.

## Consequences

`gbu verify` tells a person whether each copy would restore, short of reading s3 pack contents
and `git` target objects. LFS objects aren't checked at any destination. s3 verify downloads
every index, a few percent of the repo's size. It keeps only the sorted ID tables of a repo's
good indexes, 20 or 32 bytes per object, and looks each reachable object up by binary search:
about 20 MB for a million objects, plus one index while it is read, at most 512 MiB. A destination that missed the
last run fails verify until the next run updates it, which is the truth about that copy.

## Amendments

- 2026-12-07: review against ghorg. Verify compares every ref but staging, since a backup now
  takes every ref ([0004](0004-run-and-mirror-cache.md)); a `git` target's `refs/pull/*` is
  left out.
