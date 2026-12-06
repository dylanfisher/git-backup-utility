package core

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/lib/clock"
	"github.com/dylanfisher/git-backup-utility/internal/lib/file"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
	"github.com/dylanfisher/git-backup-utility/internal/lib/lock"
)

// RunOptions configures Run. Every field is required unless its comment says otherwise.
type RunOptions struct {
	// Git runs every git command.
	Git *git.Runner
	// CacheRoot is the absolute directory that holds the cache repos (record 0004). It is
	// created if missing.
	CacheRoot string
	// LockPath is the file Run locks so two runs can't overlap. It and its directory are
	// created if missing.
	LockPath string
	// StatePath is the run state's JSON file (State). Run reads it after taking the lock and
	// writes it, whole, before letting the lock go. A dry run neither reads nor writes it.
	StatePath string
	// Sources list the repos to back up. A source may leave Repo.DefaultBranch empty; the run
	// then reads it from the remote.
	Sources []Source
	// Destinations receive every repo from the cache. None is valid: the run fills the cache.
	Destinations []Destination
	// Credentials resolves the credentials repos name in Repo.Auth. Optional when no repo
	// names one; a repo that does fails without it.
	Credentials *Credentials
	// Concurrency is how many repos are fetched and sent to destinations at once. The config
	// limits it to 1–64; Run refuses less than 1.
	Concurrency int
	// RepackInterval is how often each cache repo, and each copy at a destination that is a
	// Repacker, is repacked (record 0004). It must be positive.
	RepackInterval time.Duration
	// Clock dates the archive refs and the summary.
	Clock clock.Clock
	// Log receives a line per repo and per failure. A repo is named by its folder,
	// <host>/<owner>/<name>.git, and a failure by one line of its error (record 0009).
	Log *slog.Logger
	// DryRun lists the sources and reports what the run would fetch and update, as
	// StatusPlanned, without taking the lock, touching the network beyond the listing, or
	// writing anything. Optional.
	DryRun bool
}

// Run backs up every repo the sources list (record 0004). It takes the lock, reads the state,
// lists every source, moves the copies of repos renamed upstream, then works on up to
// Concurrency repos at once: each repo is fetched into the cache,
// its refs are updated in one transaction, and then each destination is updated from the
// cache, one after another. Last it records the run in the state: each repo's results, and
// the repos its sources no longer list, whose backups it keeps.
//
// A failure in one source, repo or destination is recorded in the summary and the run goes on;
// Summary.Failed reports it. A canceled ctx stops the run from starting new work, and Run
// returns, once every git it started has exited, with Summary.Canceled set. The error is only
// for a run that couldn't start: invalid options, a state file it couldn't read, or the lock,
// which is held when the error wraps lock.ErrLocked.
func Run(ctx context.Context, opts RunOptions) (Summary, error) {
	if err := opts.check(); err != nil {
		return Summary{}, err
	}
	if !opts.DryRun {
		l, err := lock.Acquire(opts.LockPath)
		if errors.Is(err, lock.ErrLocked) {
			return Summary{}, fmt.Errorf("another gbu run is in progress: %w", err)
		}
		if err != nil {
			return Summary{}, err
		}
		defer func() {
			if err := l.Release(); err != nil {
				opts.Log.Error("release the run lock", "err", err)
			}
		}()
	}

	var st *State
	if !opts.DryRun {
		var err error
		if st, err = loadState(opts.StatePath, opts.Log); err != nil {
			return Summary{}, err
		}
	}

	s := Summary{Started: opts.Clock.Now(), DryRun: opts.DryRun}
	var queue []int
	s.Sources, s.Repos, queue = opts.list(ctx)
	if opts.DryRun {
		for _, i := range queue {
			s.Repos[i].Status = StatusPlanned
			for d := range s.Repos[i].Destinations {
				s.Repos[i].Destinations[d].Status = StatusPlanned
			}
		}
		s.Finished = opts.Clock.Now()
		return s, nil
	}
	w := worker{opts: opts, cache: &cache{git: opts.Git, clock: opts.Clock, creds: opts.Credentials}}
	kept, stuck, moveSaveErr := w.relocate(ctx, st, s.Repos, queue)
	st.markRepacks(s.Repos, kept, s.Started, opts.RepackInterval)
	w.runAll(ctx, s.Repos, kept)
	s.Canceled = ctx.Err() != nil && unfinished(s, ctx.Err())
	s.Finished = opts.Clock.Now()
	s.StateErr = moveSaveErr // before record, so the state records the run as failed
	st.record(s, queue, stuck)
	s.Unlisted = st.unlisted()
	if err := file.WriteJSON(opts.StatePath, st); err != nil {
		s.StateErr = errors.Join(s.StateErr, fmt.Errorf("save the run state: %w", err))
		opts.Log.Error("save the run state", "err", err)
	}
	return s, nil
}

func (o RunOptions) check() error {
	switch {
	case o.Git == nil, o.Clock == nil, o.Log == nil:
		return errors.New("run: Git, Clock and Log are required")
	case !filepath.IsAbs(o.CacheRoot):
		return fmt.Errorf("run: cache root %q must be an absolute path", o.CacheRoot)
	case o.LockPath == "", o.StatePath == "":
		return errors.New("run: lock path and state path are required")
	case o.Concurrency < 1:
		return fmt.Errorf("run: concurrency must be at least 1, got %d", o.Concurrency)
	case o.RepackInterval <= 0:
		return fmt.Errorf("run: repack interval must be positive, got %v", o.RepackInterval)
	}
	return nil
}

// list asks every source for its repos and returns one result per listing, each with a
// skipped entry per destination, plus the indexes of the results to back up. A repo whose
// Path fails is a failed result that isn't queued. A repo listed again with the same path and
// clone URL adds its source's name to the first result and is otherwise dropped. One whose
// path matches an earlier one only when letter case is ignored, or whose clone URL differs, is
// a failed result that isn't queued. So no two workers ever fetch into one cache repo.
func (o RunOptions) list(ctx context.Context) ([]SourceResult, []RepoResult, []int) {
	sources := make([]SourceResult, len(o.Sources))
	var repos []RepoResult
	var queue []int
	seen := map[string]int{}
	for si, src := range o.Sources {
		listed, err := src.List(ctx)
		sources[si] = SourceResult{Name: src.Name(), Listed: len(listed), Err: err}
		if err != nil {
			o.Log.Error("list repos", "source", src.Name(), "err", logLine(err))
		}
		for _, repo := range listed {
			res := RepoResult{Repo: repo, Sources: []string{src.Name()}, Status: StatusSkipped}
			for _, d := range o.Destinations {
				res.Destinations = append(res.Destinations, DestResult{Name: d.Name(), Status: StatusSkipped})
			}
			rel, err := repo.Path()
			if err != nil {
				res.Status, res.Err = StatusFailed, err
				o.Log.Error("repo", "source", src.Name(), "err", logLine(err))
				repos = append(repos, res)
				continue
			}
			res.CachePath = filepath.Join(o.CacheRoot, rel)
			// Lowercased, because a case-insensitive disk (the macOS default) holds paths that
			// differ only in case in one folder, and two fetches into it would collide.
			key := strings.ToLower(res.CachePath)
			if i, ok := seen[key]; ok {
				first := &repos[i]
				if res.CachePath == first.CachePath && repo.CloneURL == first.Repo.CloneURL {
					if !slices.Contains(first.Sources, src.Name()) {
						first.Sources = append(first.Sources, src.Name())
					}
					continue
				}
				res.Status, res.Err = StatusFailed, fmt.Errorf(
					"%s from %s clashes with %s from %s, listed first: both back up to one cache folder (letter case aside), so only the first is backed up",
					rel, git.WithoutUserinfo(repo.CloneURL), first.CachePath, git.WithoutUserinfo(first.Repo.CloneURL))
				o.Log.Error("repo", "repo", rel, "source", src.Name(), "err", logLine(res.Err))
				repos = append(repos, res)
				continue
			}
			seen[key] = len(repos)
			queue = append(queue, len(repos))
			repos = append(repos, res)
		}
	}
	return sources, repos, queue
}

// unfinished reports whether the cancel, cause, cut any step of s short: a step that never
// started, or one that failed with cause.
func unfinished(s Summary, cause error) bool {
	for _, src := range s.Sources {
		if errors.Is(src.Err, cause) {
			return true
		}
	}
	for _, r := range s.Repos {
		if r.Status == StatusSkipped || errors.Is(r.Err, cause) {
			return true
		}
		for _, d := range r.Destinations {
			// A destination of a failed repo is skipped by design, not by the cancel.
			if (r.Status == StatusOK && d.Status == StatusSkipped) || errors.Is(d.Err, cause) {
				return true
			}
		}
	}
	return false
}

// worker backs up queued repos, writing each one's outcome into its own result.
type worker struct {
	opts  RunOptions
	cache *cache
}

// runAll backs up the repos at the queued indexes, up to Concurrency at once, and returns once
// every one it started has finished. After ctx is canceled no new repo starts.
func (w worker) runAll(ctx context.Context, repos []RepoResult, queue []int) {
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range min(w.opts.Concurrency, len(queue)) {
		wg.Go(func() {
			for i := range jobs {
				w.backup(ctx, &repos[i])
			}
		})
	}
feed:
	for _, i := range queue {
		select {
		case jobs <- i:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()
}

// backup fetches one repo into the cache, its LFS objects included, and, when the fetch and
// the ref transaction succeeded, updates each destination from it. Destinations of a repo
// whose fetch failed are skipped: the cache holds nothing they lack from the last run that
// reached them. A failed LFS fetch fails the repo, but destinations are still updated.
func (w worker) backup(ctx context.Context, res *RepoResult) {
	if ctx.Err() != nil {
		return
	}
	// Named by its folder, as the summary names it, rather than by the long cache path.
	rel := strings.TrimPrefix(res.CachePath, filepath.Clean(w.opts.CacheRoot)+string(filepath.Separator))
	log := w.opts.Log.With("repo", rel)
	repo, a, err := w.cache.update(ctx, res.Repo, res.CachePath)
	// A failure after a ref transaction took effect still reports what it changed and archived.
	res.Repo, res.Archived, res.Changed = repo, a.archived, a.changed
	if repo.Optional && errors.Is(err, git.ErrNotFound) {
		res.Status, res.Err = StatusAbsent, err
		log.Info("absent upstream, skipped", "err", logLine(err))
		return
	}
	if err != nil {
		res.Status, res.Err = StatusFailed, err
		log.Error("fetch", "err", logLine(err), "changed", a.changed, "archived", len(a.archived))
		return
	}
	res.Status = StatusOK
	log.Info("fetched", "changed", a.changed, "archived", len(a.archived))
	// An LFS failure fails the repo but still lets destinations take the refs just applied:
	// they are complete and consistent, and an LFS server that lost an object would
	// otherwise hold the whole repo back on every run (record 0004).
	switch noLFS, err := w.cache.fetchLFS(ctx, repo, res.CachePath); {
	case err != nil:
		res.Status, res.Err = StatusFailed, err
		log.Error("fetch LFS objects", "err", logLine(err))
	case noLFS:
		log.Warn("the repo uses Git LFS but git-lfs isn't installed, so its LFS objects aren't backed up")
	}
	// Before the destinations, so they take the new pack in this run, and s3 can delete the
	// packs it replaced. A failed repack leaves the old packs whole, so the destinations are
	// still updated.
	if res.repack {
		if err := w.opts.Git.Repack(ctx, res.CachePath); err != nil {
			res.Status, res.Err = StatusFailed, errors.Join(res.Err, fmt.Errorf("repack the cache: %w", err))
			log.Error("repack the cache", "err", logLine(err))
		} else {
			res.repacked = true
			log.Info("repacked the cache")
		}
	}
	for i, d := range w.opts.Destinations {
		if ctx.Err() != nil {
			return
		}
		dr := &res.Destinations[i]
		if dr.Status == StatusFailed {
			continue // its rename failed, and the copy stays as it was
		}
		if err := d.Update(ctx, repo, res.CachePath); err != nil {
			dr.Status, dr.Err = StatusFailed, err
			log.Error("update destination", "destination", d.Name(), "err", logLine(err))
			continue
		}
		if rp, ok := d.(Repacker); ok && dr.repack {
			if err := rp.Repack(ctx, repo); err != nil {
				dr.Status, dr.Err = StatusFailed, fmt.Errorf("repack: %w", err)
				log.Error("repack at destination", "destination", d.Name(), "err", logLine(err))
				continue
			}
			dr.repacked = true
		}
		dr.Status = StatusOK
	}
}

// logLine returns err's message as one line for the log, without git's multi-line stderr; the
// run summary carries the whole message. It is the first line, except that a git error's stderr
// is replaced by its last "fatal:" or "error:" line when it has one: git fetch writes
// "From <url>" first, and the cause after it. The cause can quote the remote as given,
// password included, so it goes through WithoutUserinfo.
func logLine(err error) string {
	msg := err.Error()
	var ge *git.Error
	if errors.As(err, &ge) && ge.Stderr != "" {
		if i := strings.Index(msg, ge.Stderr); i >= 0 {
			if cause := lastCause(ge.Stderr); cause != "" {
				return msg[:i] + git.WithoutUserinfo(cause)
			}
		}
	}
	line, _, _ := strings.Cut(msg, "\n")
	return line
}

// lastCause returns the last line of git's stderr that starts with "fatal:" or "error:", or ""
// if none does.
func lastCause(stderr string) string {
	lines := strings.Split(stderr, "\n")
	for _, l := range slices.Backward(lines) {
		if strings.HasPrefix(l, "fatal:") || strings.HasPrefix(l, "error:") {
			return l
		}
	}
	return ""
}
