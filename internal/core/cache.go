package core

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/dylanfisher/git-backup-utility/internal/lib/clock"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

const (
	refsHeads = "refs/heads/"
	refsTags  = "refs/tags/"
	// Staging keeps branches and tags apart, so refs/heads/x and refs/tags/x can both exist.
	stagedHeads = RefsIncoming + "heads/"
	stagedTags  = RefsIncoming + "tags/"
)

// stagingRefspecs fetch the remote's branches and tags into staging, never into the live refs
// (record 0004). The + lets a rewritten ref replace its staged copy; the live copy is archived
// later, in the ref transaction.
var stagingRefspecs = []string{
	"+" + refsHeads + "*:" + stagedHeads + "*",
	"+" + refsTags + "*:" + stagedTags + "*",
}

// cacheInit creates a cache repo as record 0004 asks: no automatic gc, every fetch lands as one
// pack file, and the files ref format.
var cacheInit = git.InitOptions{
	RefFormat: "files",
	Config:    []git.Setting{{Key: "gc.auto", Value: "0"}, {Key: "fetch.unpackLimit", Value: "1"}},
}

// cache fills the mirror cache: one bare repo per backed-up repo (record 0004). It is
// safe for concurrent use on different repos; the run never gives it the same repo twice at
// once.
type cache struct {
	git   *git.Runner
	clock clock.Clock
	// beforeTransaction, when set, runs between listing the refs and the transaction. Only
	// tests set it, to change a ref in between as another process could.
	beforeTransaction func()
}

// applied is what one ref transaction did.
type applied struct {
	archived []ArchivedRef
	changed  int
	// live is the branches and tags after the transaction.
	live map[string]string
}

// update brings the cache repo at gitDir up to date with repo's remote: the staged fetch, the
// ref transaction, then HEAD. It returns repo with DefaultBranch set to the branch HEAD now
// points at, or empty when there is none to point at. After an error, the applied it returns still holds
// whatever a ref transaction changed before the failure.
func (c *cache) update(ctx context.Context, repo Repo, gitDir string) (Repo, applied, error) {
	repo, err := c.stage(ctx, repo, gitDir)
	if err != nil {
		return repo, applied{}, err
	}
	a, err := c.apply(ctx, gitDir)
	if err != nil {
		return repo, a, err
	}
	if repo.DefaultBranch == "" {
		return repo, a, nil
	}
	// A default branch the fetch didn't bring would leave HEAD, and every clone of every copy,
	// pointing at nothing. HEAD stays where it was instead, and destinations leave theirs.
	if _, ok := a.live[refsHeads+repo.DefaultBranch]; !ok {
		repo.DefaultBranch = ""
		return repo, a, nil
	}
	if err := c.git.SetHEAD(ctx, gitDir, refsHeads+repo.DefaultBranch); err != nil {
		return repo, a, err
	}
	return repo, a, nil
}

// stage creates the cache repo at gitDir if it is missing, reads the remote's default branch
// when repo doesn't name one, and fetches the remote's branches and tags into staging. The live
// refs are not touched.
func (c *cache) stage(ctx context.Context, repo Repo, gitDir string) (Repo, error) {
	// Init creates any missing directories above gitDir, the cache root included. On an existing
	// repo it only rewrites the settings, which puts back any that changed.
	if err := c.git.Init(ctx, gitDir, cacheInit); err != nil {
		return repo, err
	}
	if repo.DefaultBranch == "" {
		ref, err := c.git.DefaultBranch(ctx, repo.CloneURL)
		switch {
		case errors.Is(err, git.ErrNoHEAD):
			// An empty repo or a detached HEAD: back it up, and leave HEAD as it is.
		case err != nil:
			return repo, err
		case strings.HasPrefix(ref, refsHeads):
			repo.DefaultBranch = strings.TrimPrefix(ref, refsHeads)
		default:
			// A HEAD outside refs/heads/ names no branch, which is the same as none.
		}
	}
	if err := c.clearStaging(ctx, gitDir); err != nil {
		return repo, err
	}
	return repo, c.git.Fetch(ctx, gitDir, repo.CloneURL, stagingRefspecs, true)
}

// clearStaging deletes every staged ref before a fetch. Fetch is atomic, so a stale staged
// refs/heads/a would fail, on every run, the fetch of an upstream that replaced branch a with
// a/b. Staging means something only right after a fetch that succeeded, so emptying it loses
// nothing: the live refs still hold every commit that matters, and the fetch finds the objects
// it already has.
func (c *cache) clearStaging(ctx context.Context, gitDir string) error {
	staged, err := c.git.ListRefs(ctx, gitDir, RefsIncoming)
	if err != nil {
		return err
	}
	var updates []git.RefUpdate
	for _, ref := range slices.Sorted(maps.Keys(staged)) {
		updates = append(updates, git.RefUpdate{Ref: ref, Old: staged[ref]})
	}
	return c.git.UpdateRefs(ctx, gitDir, updates)
}
