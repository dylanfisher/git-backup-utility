package core

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/dylanfisher/git-backup-utility/internal/lib/clock"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

const (
	refsAll   = "refs/"
	refsHeads = "refs/heads/"
	refsTags  = "refs/tags/"
)

// stagingRefspecs fetch every ref of the remote into staging, never into the live refs (record
// 0004): refs/<x> lands at refs/gbu/incoming/<x>, so notes and any other namespace come with
// the branches and tags. The + lets a rewritten ref replace its staged copy; the live copy is
// archived later, in the ref transaction. The remote's own refs/gbu/ is left out, since those
// names are gbu's here. Pull request refs are left out unless pulls is set, and then only
// each one's head: the merge ref is GitHub's own trial merge, which it rewrites whenever the
// base branch moves.
func stagingRefspecs(pulls bool) []string {
	specs := []string{"+" + refsAll + "*:" + RefsIncoming + "*", "^" + refsGBU + "*"}
	if pulls {
		return append(specs, "^"+RefsPull+"*/merge")
	}
	return append(specs, "^"+RefsPull+"*")
}

// cacheInit creates a cache repo as record 0004 asks: no automatic gc or maintenance, every
// fetch lands as one pack file, and the files ref format. gc.auto=0 alone isn't enough: newer
// gits run `git maintenance run --auto` after a fetch, which repacks whatever gc.auto says.
// The run repacks on its own interval instead.
var cacheInit = git.InitOptions{
	RefFormat: "files",
	Config: []git.Setting{
		{Key: "gc.auto", Value: "0"}, {Key: "maintenance.auto", Value: configFalse}, {Key: "fetch.unpackLimit", Value: "1"},
	},
}

// configFalse is a boolean git config value of false.
const configFalse = "false"

// cache fills the mirror cache: one bare repo per backed-up repo (record 0004). It is
// safe for concurrent use on different repos; the run never gives it the same repo twice at
// once.
type cache struct {
	git   *git.Runner
	clock clock.Clock
	// creds resolves the credential a repo's Auth names. Nil when the run has none.
	creds *Credentials
	// reuseArchives makes apply skip archiving an old object that an archive ref of the same
	// ref already holds. MirrorRefs sets it: a destination receives the cache's archive refs
	// first, and archiving the same commits again would double them. The cache leaves it off,
	// so its run summary reports every deletion and rewrite.
	reuseArchives bool
	// beforeTransaction, when set, runs between listing the refs and the transaction. Only
	// tests set it, to change a ref in between as another process could.
	beforeTransaction func()
}

// applied is what one ref transaction did.
type applied struct {
	archived []ArchivedRef
	changed  int
	// live is the remote's refs, branches and tags among them, after the transaction.
	live map[string]string
}

// update brings the cache repo at gitDir up to date with repo's remote: the staged fetch, the
// ref transaction, then HEAD. It returns repo with DefaultBranch set to the branch HEAD now
// points at, or empty when there is none to point at. After an error, the applied it returns still holds
// whatever a ref transaction changed before the failure.
func (c *cache) update(ctx context.Context, repo Repo, gitDir string) (Repo, applied, error) {
	c, err := c.withAuth(ctx, repo)
	if err != nil {
		return repo, applied{}, err
	}
	repo, err = c.stage(ctx, repo, gitDir)
	if err != nil {
		return repo, applied{}, err
	}
	a, err := c.apply(ctx, gitDir, repo.Pulls)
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

// fetchLFS fetches every LFS object of repo into the cache repo at gitDir, from the clone URL
// and with the repo's credential, when the repo uses Git LFS (record 0004). It reports noLFS,
// and fetches nothing, when the repo uses LFS but git-lfs isn't installed.
func (c *cache) fetchLFS(ctx context.Context, repo Repo, gitDir string) (noLFS bool, err error) {
	uses, err := c.git.UsesLFS(ctx, gitDir)
	if err != nil || !uses {
		return false, err
	}
	c, err = c.withAuth(ctx, repo)
	if err != nil {
		return false, err
	}
	err = c.git.LFSFetchAll(ctx, gitDir, repo.CloneURL)
	switch {
	case errors.Is(err, git.ErrNoLFS):
		return true, nil
	case err != nil:
		return false, fmt.Errorf("fetch LFS objects: %w", err)
	}
	return false, nil
}

// withAuth returns c when repo names no credential, and otherwise a copy of c whose git sends
// the credential's value to the clone URL's scheme and host, and nowhere else (record 0007).
// The value is resolved here, at fetch time, so it never sits in a Repo.
func (c *cache) withAuth(ctx context.Context, repo Repo) (*cache, error) {
	if repo.Auth == (Auth{}) {
		return c, nil
	}
	g, err := c.creds.Git(ctx, c.git, repo.Auth, repo.CloneURL)
	if err != nil {
		return nil, err
	}
	authed := *c
	authed.git = g
	return &authed, nil
}

// stage reads the remote's default branch when repo doesn't name one or is optional, creates
// the cache repo at gitDir if it is missing, and fetches the remote's refs into staging. The live refs are not touched. The remote is read before the cache repo is made,
// so an optional repo whose remote has none (an error wrapping git.ErrNotFound) leaves no
// empty cache repo behind.
func (c *cache) stage(ctx context.Context, repo Repo, gitDir string) (Repo, error) {
	if repo.DefaultBranch == "" || repo.Optional {
		ref, err := c.git.DefaultBranch(ctx, repo.CloneURL)
		switch {
		case errors.Is(err, git.ErrNoHEAD):
			// An empty repo or a detached HEAD: back it up, and leave HEAD as it is.
		case err != nil:
			return repo, err
		case repo.DefaultBranch != "":
			// An optional repo that names its default branch was read only to see that it exists.
		case strings.HasPrefix(ref, refsHeads):
			repo.DefaultBranch = strings.TrimPrefix(ref, refsHeads)
		default:
			// A HEAD outside refs/heads/ names no branch, which is the same as none.
		}
	}
	// Init creates any missing directories above gitDir, the cache root included. On an existing
	// repo it only rewrites the settings, which puts back any that changed.
	if err := c.git.Init(ctx, gitDir, cacheInit); err != nil {
		return repo, err
	}
	return repo, c.fetchStaged(ctx, gitDir, repo.CloneURL, repo.Pulls)
}

// fetchStaged empties staging and fetches remote's refs into it, pull request heads among
// them only with pulls.
func (c *cache) fetchStaged(ctx context.Context, gitDir, remote string, pulls bool) error {
	if err := c.clearStaging(ctx, gitDir); err != nil {
		return err
	}
	return c.git.Fetch(ctx, gitDir, remote, stagingRefspecs(pulls), true)
}

// MirrorRefs makes the refs of the bare repo at gitDir, all but those under refs/gbu/, match
// those of remote, the pull request heads it holds included, the
// way the cache follows its remote (record 0004): a staged fetch, then one ref transaction (two
// when a new name clashes with a deleted one) that archives under refs/gbu/archive/, dated by
// clk, every ref it deletes or moves without keeping the old object, unless an archive ref
// of that ref already holds the object. Staging is emptied again afterwards, so the repo
// carries no refs/gbu/incoming/ refs. A destination that is a git repo updates its copy from
// the cache with it, so it never drops a commit one of its own refs pointed at, even one the
// cache never archived because the cache was lost and rebuilt in between.
func MirrorRefs(ctx context.Context, g *git.Runner, clk clock.Clock, gitDir, remote string) error {
	c := &cache{git: g, clock: clk, reuseArchives: true}
	if err := c.fetchStaged(ctx, gitDir, remote, true); err != nil {
		return err
	}
	if _, err := c.apply(ctx, gitDir, true); err != nil {
		return err
	}
	return c.clearStaging(ctx, gitDir)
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
