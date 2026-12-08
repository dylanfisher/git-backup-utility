# 0017. How the `s3` destination lays out, updates and moves a repo

- **Date:** 2026-12-05
- **Status:** accepted

## Context

[0005](0005-destination-kinds.md) says what `s3` holds: the cache's bare-repo files, new packs
only, one generated `packed-refs` and `HEAD` written last, and a rename copied server-side with
the old prefix removed once the copy is complete. [0008](0008-s3-via-aws-sdk-go-v2.md) says how
it talks to the store. Step 4b had to settle which files go up, in what order, what happens to
old objects, and how a rename stopped partway recovers.

## Decision

- **Layout.** A repo lives under `<prefix>/<host>/<owner>/<name>.git/`, the path
  [0004](0004-run-and-mirror-cache.md) gives it, below the optional `prefix`. It holds
  `objects/pack/pack-*.pack` and `.idx`, any loose objects as `objects/xx/…`, `packed-refs`,
  `HEAD`, and the LFS objects as `lfs/objects/<aa>/<bb>/<oid>`, uploaded after `HEAD` by the
  rules of [0018](0018-git-lfs.md). Nothing else: no `config` (git reads a repo without one), no `.rev` or `.bitmap`
  (git works without them), no `refs/` folder, since a bucket has no empty folders. A
  downloaded prefix becomes a repo once `refs/` is created in it; restore (plan step 4c)
  does that.
- **Update order.** Loose objects and packs first, every `.idx` after the packs, then
  `packed-refs`, then `HEAD`. `packed-refs` and `HEAD` are written only when their content
  changed.
- **What counts as already there.** A loose object of the same size is skipped: its name is
  the hash of its content. A pack is skipped only when the bucket's copy has the same size
  and the pack's name is the checksum in its last 20 or 32 bytes, a hash of the whole file;
  every git gbu supports names the packs it writes that way, for fetch and repack alike, so
  the check is a read of a few bytes, with no request. A pack named otherwise could hold
  other bytes under the same name, so it is sent on every update. A pack sent again always
  takes its `.idx` with it, so the bucket never pairs a new pack with an old index. An
  `.idx` whose pack is missing from the cache fails the update: the cache is damaged or in
  the middle of a write.
- **Refs.** `packed-refs` is sorted by name with the `sorted` trait and no peeled lines. It
  holds every ref of the cache but the staging refs, plus the archive refs the bucket holds and
  the cache lacks, plus an archive ref for each other ref of the bucket's that the update
  moves or deletes without keeping the old commit, decided by `core.PlanTarget` as for the
  `git` kind. Its old commits stay reachable because the update never deletes an object. An
  archive ref the bucket holds at another commit fails the update before anything is written.
  An update never drops an archive ref the bucket holds, whatever the cache lacks; only the
  archive retention does ([0004](0004-run-and-mirror-cache.md)), after the update, by writing
  `packed-refs` once more without the expired ones. It first checks that `packed-refs` holds
  each at the object the run listed, and writes nothing otherwise. It deletes no object:
  what only those refs reached stays in its packs, which the cache's repack keeps, so prune
  never finds them deletable.
  `HEAD` is the cache's `HEAD` file, copied as it is.
- **Reading the bucket's `packed-refs`** is strict: each line is a comment, a 40- or 64-digit
  lowercase object ID and a ref under `refs/`, or a peeled `^<oid>` line after a ref. Anything
  else, or a ref listed twice, fails the update before anything is written, because what it
  holds decides which archive refs the bucket keeps.
- **One machine per bucket prefix.** `packed-refs` is written without a conditional write,
  since S3-compatible stores differ in support for one. Two machines updating the same repo
  race: the last writer wins, and archive refs only the loser added drop out of `packed-refs`
  while their objects stay in the bucket. Run gbu against a given bucket and prefix from one
  machine.
- **Deleting what a repack replaced.** After a repack of the cache
  ([0004](0004-run-and-mirror-cache.md)), the bucket holds packs and loose objects the cache no
  longer has. An update deletes them last, after the uploads, `packed-refs`, `HEAD` and the
  LFS objects, and only those whose every object the cache still holds: the update has just
  made sure the bucket holds every file of the cache, so no object leaves the bucket, and refs
  never name a missing object at any point. A pack's objects come from its `.idx` in the
  bucket, read as `gbu verify` reads it ([0021](0021-verify.md)): a version 2 index of a
  SHA-1 or SHA-256 repo whose own checksum is right. They are checked against the cache with
  `git cat-file --batch-check`; a loose object is checked by its name.
  - A pack holding objects the cache lacks stays, as after the cache was lost and rebuilt:
    the bucket's archive refs still reach them. Its `.idx` is downloaded again on every
    update to tell, a cost accepted for the case after a lost cache.
  - A damaged `.idx` (cut short, wrong layout or checksum) of a pack the cache no longer has
    fails every update with an error naming its key, and its pack stays: nothing tells what
    the pack holds. Replacing or deleting that index by hand clears it.
  - A pack without its `.idx` in the bucket stays too; an update writes every `.idx` right
    after the packs, so only a store that lost one leaves that.
  - `cat-file --batch-check` proves the cache has an object, not that its bytes are whole.
    A pack of the cache damaged on disk could let a good bucket pack holding the same objects
    go. Accepted: `gbu verify` runs fsck on the cache, which finds that.
  - A pack is deleted before its `.idx`: stopped between the two, the bucket holds an index
    without its pack, which git ignores, and the next update deletes it. Until then `gbu
    verify` reports that index.
  - Only names gbu writes itself are ever deleted ([0022](0022-stored-shapes.md)):
    `objects/pack/pack-<id>.pack` and `.idx`, where `<id>` is 40 or 64 hex digits as git
    names a pack, and loose objects `objects/xx/<rest>`. Anything else, such as
    `pack-extra.idx`, a `.rev`, or a file outside `objects/` that a newer gbu or a person
    added, stays.
  - A failed delete fails the update, after everything else is written; the LFS upload's
    error, if any, is reported with it.
- **Large files** go up as multipart uploads, each part read from its own section of the
  file. A part is 64 MiB, or for a file over 625 GiB the smallest whole number of MiB that
  fits it in S3's 10,000 parts. A failed part or completion aborts the upload, so no partial
  object appears under the pack's name. A run killed outright leaves its parts in the bucket
  until a lifecycle rule removes them.
- **Rename.** A prefix holds a copy when it has `HEAD`: an update and a copy write it last,
  and a delete removes it first. A rename copies every object of the old prefix with
  CopyObject, `packed-refs` then `HEAD` last, then deletes the old prefix, `HEAD` and
  `packed-refs` first, one DeleteObject each. Stopped while copying, at any point before
  `HEAD`, the old prefix is whole and the new one has no `HEAD`; the next rename copies every
  object again over it. Stopped while deleting, the new prefix is whole and the old one has
  no `HEAD`; the next rename finishes the delete. Nothing at the old prefix, or objects
  without `HEAD` at both, is `fs.ErrNotExist`; a new prefix with `HEAD` already is
  `fs.ErrExist`, and nothing changes.
- **Plain `http://` endpoints** are allowed, for a MinIO on the local network. SigV4 never
  sends the secret key, but the access key ID, the repos' names and their contents cross the
  network in cleartext, and a captured request can be replayed within the signature's
  validity window. Use `https://` for anything off the local network.
- **Credentials** are resolved once, on the first request, so a missing credential fails the
  update with its own name before any request is sent. Only the default chain reads the SDK's
  environment variables and `~/.aws` files.

## Alternatives considered

- **Refusing any object under the new prefix (`fs.ErrExist`)** — rejected: a copy stopped
  partway would block the rename forever, since every later run would find its objects.
- **Deleting the old prefix's objects before its refs** — rejected: a delete stopped partway
  would leave refs pointing at objects that are gone, and the prefix would still look like a
  copy, so the next rename would refuse with `fs.ErrExist`.
- **`packed-refs` as the mark of a whole copy** — rejected: it is written before `HEAD` and
  deleted after it, so a copy stopped between the two, or a delete stopped between them,
  would leave both prefixes looking whole and wedge every later rename on `fs.ErrExist`.
- **Comparing the bucket's ETag or a stored SHA-256 with the local file** — rejected: an ETag
  is the MD5 only for single-part uploads without KMS encryption, and stores differ; a stored
  hash needs a HeadObject per pack on every update, and either way every local pack would be
  read in full on every run. The pack's own trailing checksum answers the same question from
  a few bytes.
- **DeleteObjects in batches** — rejected for now: the call needs a checksum header, which is
  where S3-compatible stores differ ([0008](0008-s3-via-aws-sdk-go-v2.md)). A repo has few
  objects, since the cache stores each fetch as one pack.
- **Deleting every pack the cache no longer has, by name** — rejected: after the cache was
  lost and rebuilt, the bucket's old packs hold the only copies of what its archive refs
  reach, and the cache never had their names.
- **Walking what the bucket's refs reach before deleting** — rejected: it needs the objects
  themselves, a download of the whole repo. Checking that the cache holds every object of a
  pack needs only the pack's index, and keeps objects no ref reaches too.
- **Uploading `config`, `.rev` and `.bitmap`** — rejected: git doesn't need them, and fewer
  objects make an update and a rename cheaper.

## Consequences

The bucket's object count follows the cache's pack count, which a geometric repack keeps near
the logarithm of the repo's object count. Deleting needs `s3:DeleteObject`: a key without
it, or a bucket with Object Lock in compliance mode, fails every update after a repack until
the policy allows the delete. A versioned bucket keeps each deleted pack as a noncurrent
version until a lifecycle rule expires it. A restore that lists the prefix while an update
deletes may find a pack gone and has to start again. CopyObject copies at most 5 GB,
so renaming a repo with a larger pack fails, with the old prefix left whole; UploadPartCopy
would lift that if it ever matters. The checksum setting and a rename still need a real AWS
bucket and a B2 or MinIO one, as an owner check.

## Amendments

- 2026-12-05: step 5b. An update deletes, last, the packs and loose objects a repack of the
  cache replaced, only when the cache holds every object in them, a pack before its index.
- 2026-12-05: step 5b review. The index is read with verify's parser, not `git show-index`;
  a damaged index fails the update naming its key; recorded the re-downloaded indexes, what
  `cat-file` proves, and what verify reports after a stopped delete.
- 2026-12-05: step 5d. The archive retention removes expired archive refs from
  `packed-refs`, after the update, and deletes no object.
- 2026-12-05: merge with step 6c. Prune deletes only the names gbu writes itself, as
  [0022](0022-stored-shapes.md) asks of an older gbu.
- 2026-12-07: review against ghorg. `packed-refs` gets an archive ref for any ref the update
  moves or deletes, not only a branch or tag, since the cache now holds every ref
  ([0004](0004-run-and-mirror-cache.md)).
