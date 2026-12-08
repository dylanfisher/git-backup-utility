// Package git is the destination of kind "git": a repo on another git host or a NAS that gbu
// pushes to, at a URL built from a template (record 0005).
package git

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/clock"
	libgit "github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

var (
	_ core.Destination   = (*Destination)(nil)
	_ core.Renamer       = (*Destination)(nil)
	_ core.Verifier      = (*Destination)(nil)
	_ core.ArchivePruner = (*Destination)(nil)
)

// archiveRefspec pushes archive refs without "+" and without prune: an archive ref is only
// ever added, so one the cache has lost, as a rebuilt cache has, stays at the target.
const archiveRefspec = core.RefsArchive + "*:" + core.RefsArchive + "*"

// batchSize is how many refspecs one fetch or push takes. A refspec naming an archive ref is
// about 150 bytes, so a batch stays near 100 KB, well under the argument limit of macOS (1 MB,
// environment included) and Linux (2 MB), however many refs a rebuilt cache leaves to archive.
const batchSize = 500

// Destination pushes each repo to its own target repo. It is safe for concurrent use on
// different repos.
type Destination struct {
	name string
	url  libgit.RemoteTemplate
	init bool
	// auth names the credential sent to an https target's host; creds resolves it.
	auth  core.Auth
	creds *core.Credentials
	git   *libgit.Runner
	clock clock.Clock
	// batch is how many refspecs one git call takes; batchSize outside tests.
	batch int

	mu sync.Mutex
	// claimed maps each target this run pushed to, in lower case, to the repo that did.
	claimed map[string]string
}

// New returns a destination called name that pushes each repo to the remote url gives for it.
// With init, a missing target is created with `git init --bare` over ssh, or for a file://
// URL. A non-zero auth names the credential, resolved through creds, that every git call
// sends to an https target's host (record 0007). clk dates the archive refs it makes at a
// target.
func New(name string, url libgit.RemoteTemplate, init bool, auth core.Auth, creds *core.Credentials, runner *libgit.Runner, clk clock.Clock) *Destination {
	return &Destination{
		name: name, url: url, init: init, auth: auth, creds: creds, git: runner, clock: clk,
		batch: batchSize, claimed: map[string]string{},
	}
}

// Name returns the destination's name from the config.
func (d *Destination) Name() string { return d.name }

// Rename follows a repo renamed upstream (record 0005). gbu can't rename or delete a repo on
// another host, so it touches neither target: it returns from's target, without userinfo, as
// the copy left behind, and the next Update pushes to to's. When both names give one target,
// or from's name gives none, there is no old copy of its own, and the error wraps
// fs.ErrNotExist.
func (d *Destination) Rename(_ context.Context, from, to core.Repo) (string, error) {
	old, err := d.remote(from)
	if err != nil {
		return "", fmt.Errorf("git destination %s: %s never had a target: %w: %w", d.name, from.Label(), err, fs.ErrNotExist)
	}
	now, err := d.remote(to)
	if err != nil {
		return "", fmt.Errorf("git destination %s: %w", d.name, err)
	}
	if old == now {
		return "", fmt.Errorf("git destination %s: %s keeps its target: %w", d.name, to.Label(), fs.ErrNotExist)
	}
	return libgit.WithoutUserinfo(old), nil
}

// Update brings repo's target up to date with the cache repo at cachePath. The target must
// exist, unless the destination was made with init. It first adds the cache's archive refs
// the target lacks, and fails if the target holds a different commit under the name of one,
// since an archive ref never changes. Along with them it adds an archive ref for each of the
// target's branches and tags that the last push would delete or move without keeping the old
// object, so the target never drops a commit even when the cache was lost and rebuilt (record
// 0004). These go in batches of refspecs, each one atomic push. Only after every batch landed
// does a last push make the target's branches and tags match the cache's, pruning the rest. A push can't set the target's HEAD; with init, the init
// points it at repo.DefaultBranch on every update, unless that is empty. Last, the cache's
// LFS objects, if it has any, go to the target's LFS server with git lfs push --all.
func (d *Destination) Update(ctx context.Context, repo core.Repo, cachePath string) error {
	remote, err := d.remote(repo)
	if err != nil {
		return fmt.Errorf("git destination %s: %w", d.name, err)
	}
	shown := libgit.WithoutUserinfo(remote)
	if err := d.claim(remote, repo); err != nil {
		return fmt.Errorf("git destination %s: %s: %w", d.name, shown, err)
	}
	if err := d.update(ctx, repo, remote, cachePath); err != nil {
		return fmt.Errorf("git destination %s: %s: %w", d.name, shown, err)
	}
	return nil
}

func (d *Destination) update(ctx context.Context, repo core.Repo, remote, cachePath string) error {
	g, err := d.creds.Git(ctx, d.git, d.auth, remote)
	if err != nil {
		return err
	}
	opts := libgit.RemoteRefsOptions{InitBare: d.init}
	if d.init && repo.DefaultBranch != "" {
		opts.HEAD = "refs/heads/" + repo.DefaultBranch
	}
	target, err := g.RemoteRefs(ctx, remote, opts)
	switch {
	case err != nil && ctx.Err() != nil:
		return err
	case err != nil && d.init:
		return fmt.Errorf("can't create or read the target: %w", err)
	case err != nil:
		return fmt.Errorf("can't read the target; it must already exist, or set \"init\" to "+
			"create it over ssh: %w", err)
	}
	plan, err := core.PlanTarget(ctx, g, d.clock, cachePath, target, false)
	if err != nil {
		return err
	}
	var archives []string
	if plan.NewArchives {
		archives = append(archives, archiveRefspec)
	}
	if len(plan.Archived) > 0 {
		// A cache that was lost and rebuilt lacks these objects. A fetch with no destination
		// ref adds them to the cache's object store and changes none of its refs.
		lost := make([]string, len(plan.Archived))
		for i, a := range plan.Archived {
			lost[i] = a.Ref
			archives = append(archives, a.Object+":"+a.Archive)
		}
		err := d.batches(lost, func(specs []string) error {
			return g.Fetch(ctx, cachePath, remote, specs, false)
		})
		if err != nil {
			return err
		}
	}
	// Archives go first, every batch of them, so a run stopped before the last never leaves a
	// moved branch without its archive. A batch that landed before a failure is reused by the
	// next update: PlanTarget skips an object an archive ref of the same ref already holds.
	err = d.batches(archives, func(specs []string) error {
		return g.Push(ctx, cachePath, remote, specs, false)
	})
	if err != nil {
		return err
	}
	if plan.Mirror {
		if err := g.Push(ctx, cachePath, remote, core.TargetRefspecs, true); err != nil {
			return err
		}
	}
	return pushLFS(ctx, g, cachePath, remote)
}

// Verify compares the refs of repo's target with the cache's at cachePath (record 0021),
// reading them with git ls-remote and the destination's credential. git can't check the
// objects of a repo it can only push to, so the target's own host answers for those. It never
// creates a target, even with init: a missing one is a problem.
func (d *Destination) Verify(ctx context.Context, repo core.Repo, cachePath string) error {
	remote, err := d.remote(repo)
	if err != nil {
		return fmt.Errorf("git destination %s: %w", d.name, err)
	}
	if err := d.verify(ctx, remote, cachePath); err != nil {
		return fmt.Errorf("git destination %s: %s: %w", d.name, libgit.WithoutUserinfo(remote), err)
	}
	return nil
}

func (d *Destination) verify(ctx context.Context, remote, cachePath string) error {
	g, err := d.creds.Git(ctx, d.git, d.auth, remote)
	if err != nil {
		return err
	}
	target, err := g.RemoteRefs(ctx, remote, libgit.RemoteRefsOptions{})
	if err != nil {
		return fmt.Errorf("can't read the target: %w", err)
	}
	cache, err := d.git.ListRefs(ctx, cachePath, "")
	if err != nil {
		return err
	}
	// A push never carries pull request refs (core.TargetRefspecs), so neither side's count.
	return core.CompareRefs(core.WithoutPulls(cache), core.WithoutPulls(target))
}

// RemoveArchives deletes archives at repo's target for the archive retention (record 0004),
// with pushes of deletions from the cache repo at cachePath, in batches of refspecs, each one
// atomic push. A run stopped between batches leaves the rest for the next run. The pushes
// check no lease: an archive ref never changes once written.
func (d *Destination) RemoveArchives(ctx context.Context, repo core.Repo, cachePath string, archives []core.ArchivedRef) error {
	specs := make([]string, len(archives))
	for i, a := range archives {
		if !strings.HasPrefix(a.Archive, core.RefsArchive) {
			return fmt.Errorf("git destination %s: %s is not an archive ref", d.name, a.Archive)
		}
		specs[i] = ":" + a.Archive
	}
	remote, g, err := d.target(ctx, repo)
	if err != nil {
		return err
	}
	err = d.batches(specs, func(batch []string) error {
		return g.Push(ctx, cachePath, remote, batch, false)
	})
	if err != nil {
		return fmt.Errorf("git destination %s: %s: %w", d.name, libgit.WithoutUserinfo(remote), err)
	}
	return nil
}

// pushLFS pushes the cache's LFS objects to remote's LFS server with g, on every update, since
// git-lfs asks the server which objects it lacks. It runs after the refs, so a target with no
// LFS server, as a NAS over ssh often is, still gets every ref and fails loudly here (record
// 0018). A cache with no LFS objects pushes nothing, and so does a machine without git-lfs:
// the run has already warned that the repo's LFS objects aren't backed up.
func pushLFS(ctx context.Context, g *libgit.Runner, cachePath, remote string) error {
	if _, err := os.Stat(libgit.LFSObjects(cachePath)); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	switch err := g.LFSPushAll(ctx, cachePath, remote); {
	case errors.Is(err, libgit.ErrNoLFS):
		return nil
	case err != nil:
		return fmt.Errorf("push LFS objects: %w", err)
	}
	return nil
}

// batches calls f with specs in order, at most d.batch at a time, and stops at the first error.
func (d *Destination) batches(specs []string, f func([]string) error) error {
	for batch := range slices.Chunk(specs, d.batch) {
		if err := f(batch); err != nil {
			return err
		}
	}
	return nil
}

func (d *Destination) remote(repo core.Repo) (string, error) {
	return d.url.Expand(repo.Host, repo.Owner, repo.Name)
}

// claim records that repo pushes to remote in this run, and fails if another repo already did:
// the second push would prune the first repo's branches. Hosts compare names without regard
// to case, and so do the disks of most NASes, so the check does too.
func (d *Destination) claim(remote string, repo core.Repo) error {
	who := repo.Host + "/" + repo.Owner + "/" + repo.Name
	key := strings.ToLower(remote)
	d.mu.Lock()
	defer d.mu.Unlock()
	if prev, ok := d.claimed[key]; ok && prev != who {
		return fmt.Errorf("%s and %s both push to this target; add %s to the url so each "+
			"repo has its own", prev, who, libgit.PlaceholderHost)
	}
	d.claimed[key] = who
	return nil
}
