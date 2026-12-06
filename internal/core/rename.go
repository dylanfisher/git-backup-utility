package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/dylanfisher/git-backup-utility/internal/lib/file"
)

// relocate follows the repos renamed upstream since the state was written (records 0004,
// 0005): a queued repo whose key the state holds under another place has its cache folder
// moved, then its copy at each destination that last kept it elsewhere. It runs before any
// fetch, one move at a time, so no worker writes to a folder another repo is moving out of.
//
// A move whose new place is taken fails that repo, or that repo at that destination, loudly
// and changes nothing; so does a repo whose new place is the old place of a move that failed,
// since that folder still holds the other repo. A repo that fails in the cache is not fetched
// and goes to no destination.
//
// The state is written after each move, so a run that dies partway still knows where every
// moved copy is; otherwise, after a chain of renames, the next run would find both the old
// and the new place of a repo taken and fail it every time. relocate returns the queue without
// the repos it failed, the keys of repos whose cache stayed at its old place, and the first
// error writing the state.
func (w worker) relocate(ctx context.Context, st *State, repos []RepoResult, queue []int) ([]int, map[string]bool, error) {
	stuck := map[string]bool{}
	failed := map[int]bool{}
	var saveErr error
	save := func() {
		if err := file.WriteJSON(w.opts.StatePath, st); err != nil && saveErr == nil {
			saveErr = fmt.Errorf("save the run state after a move: %w", err)
			w.opts.Log.Error("save the run state after a move", "err", err)
		}
	}
	w.relocateCache(ctx, st, repos, queue, stuck, failed, save)
	var kept []int
	for _, i := range queue {
		if !failed[i] {
			kept = append(kept, i)
		}
	}
	for d := range w.opts.Destinations {
		w.relocateDest(ctx, st, repos, kept, d, save)
	}
	return kept, stuck, saveErr
}

// relocateCache moves the cache folders of renamed repos, recording each repo it fails in
// failed and each whose folder didn't move in stuck, and calls save after each move.
func (w worker) relocateCache(ctx context.Context, st *State, repos []RepoResult, queue []int, stuck map[string]bool, failed map[int]bool, save func()) {
	type move struct {
		i        int
		key      string
		from, to string // relative to the cache root: Label is Path for a queued repo
	}
	var moves []move
	for _, i := range queue {
		key, from, ok := renamed(st, repos[i].Repo, func(e *RepoState) Place { return e.Place })
		if ok {
			moves = append(moves, move{i: i, key: key, from: from.Label(), to: repos[i].Repo.Label()})
		}
	}
	root := w.opts.CacheRoot
	errs := movePasses(ctx, len(moves), func(n int) error {
		m := moves[n]
		err := file.Move(filepath.Join(root, m.from), filepath.Join(root, m.to))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil // no cache yet, as after a lost cache: the fetch makes a new one
		case err == nil:
			repos[m.i].MovedFrom = m.from
			st.Repos[m.key].Place = placeOf(repos[m.i].Repo)
			save()
			w.opts.Log.Info("renamed upstream, moved the cache", "repo", m.to, "from", m.from)
		}
		return err
	})
	blocked := map[string]string{}
	for n, err := range errs {
		m := moves[n]
		stuck[m.key] = true
		if ctx.Err() != nil {
			continue // not tried: the cancel skips the repo, and its cache stays where it is
		}
		blocked[strings.ToLower(m.from)] = m.to
		w.failRepo(repos, m.i, failed, fmt.Errorf("renamed upstream from %s, but its cache "+
			"folder can't move there, so nothing was changed: %w", m.from, err))
	}
	for _, i := range queue {
		if other, ok := blocked[strings.ToLower(repos[i].Repo.Label())]; ok && !failed[i] {
			w.failRepo(repos, i, failed, fmt.Errorf("its cache folder still holds %s, renamed "+
				"upstream, whose move failed", other))
		}
	}
}

// failRepo fails a repo that relocate won't back up this run.
func (w worker) failRepo(repos []RepoResult, i int, failed map[int]bool, err error) {
	r := &repos[i]
	failed[i] = true
	r.Status, r.Err = StatusFailed, err
	w.opts.Log.Error("rename", "repo", r.Repo.Label(), "err", logLine(err))
}

// relocateDest moves the copies at destination d of the queued repos it last kept under
// another place, and calls save after each move. A destination that isn't a Renamer keeps the
// old copy, reported as left.
func (w worker) relocateDest(ctx context.Context, st *State, repos []RepoResult, queue []int, d int, save func()) {
	dest := w.opts.Destinations[d]
	type move struct {
		i        int
		key      string
		from, to Repo
	}
	var moves []move
	for _, i := range queue {
		key, from, ok := renamed(st, repos[i].Repo, func(e *RepoState) Place {
			if ds := e.Destinations[dest.Name()]; ds != nil {
				return ds.Place
			}
			return placeOf(repos[i].Repo)
		})
		if ok {
			moves = append(moves, move{i: i, key: key, from: from, to: repos[i].Repo})
		}
	}
	renamer, ok := dest.(Renamer)
	if !ok {
		for _, m := range moves {
			repos[m.i].Destinations[d].Left = m.from.Label()
		}
		return
	}
	errs := movePasses(ctx, len(moves), func(n int) error {
		m := moves[n]
		dr := &repos[m.i].Destinations[d]
		left, err := renamer.Rename(ctx, m.from, m.to)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil // no copy there: Update makes one
		case err != nil:
			return err
		case left != "":
			dr.Left = left
		default:
			dr.MovedFrom = m.from.Label()
		}
		// The copy is at its new place whatever the run does next.
		st.Repos[m.key].Destinations[dest.Name()].Place = placeOf(m.to)
		save()
		w.opts.Log.Info("renamed upstream, moved the copy", "repo", m.to.Label(),
			"destination", dest.Name(), "from", m.from.Label(), "left", left)
		return nil
	})
	blocked := map[string]string{}
	for n, err := range errs {
		m := moves[n]
		if ctx.Err() != nil {
			continue
		}
		blocked[strings.ToLower(m.from.Label())] = m.to.Label()
		w.failDest(&repos[m.i], d, fmt.Errorf("renamed upstream from %s, but its copy can't "+
			"move, so nothing was changed there: %w", m.from.Label(), err))
	}
	for _, i := range queue {
		dr := &repos[i].Destinations[d]
		if other, ok := blocked[strings.ToLower(repos[i].Repo.Label())]; ok && dr.Status != StatusFailed {
			w.failDest(&repos[i], d, fmt.Errorf("its place still holds %s, renamed upstream, "+
				"whose move failed", other))
		}
	}
}

// failDest fails a repo at destination d before its update, which then doesn't run.
func (w worker) failDest(r *RepoResult, d int, err error) {
	dr := &r.Destinations[d]
	dr.Status, dr.Err, dr.renameFailed = StatusFailed, err, true
	w.opts.Log.Error("rename", "repo", r.Repo.Label(), "destination", dr.Name, "err", logLine(err))
}

// renamed reports whether the state holds repo under a place other than the one it is listed
// at now, as place reads it from the repo's entry. It returns the repo's key and the repo at
// that old place, whose path State.check made sure of.
func renamed(st *State, repo Repo, place func(*RepoState) Place) (string, Repo, bool) {
	key, err := repo.Key()
	if err != nil {
		return "", Repo{}, false // a queued repo has a valid path, so this can't happen
	}
	e := st.Repos[key]
	if e == nil {
		return "", Repo{}, false
	}
	old := place(e)
	if old == placeOf(repo) {
		return "", Repo{}, false
	}
	return key, old.repo(e.ID), true
}

// movePasses tries moves 0 to n-1 with try, in order, and returns the error of each move that
// didn't go through. A move whose new place is taken (fs.ErrExist) may be waiting for a later
// one, as in a chain of renames (b to c, then a to b), so it is tried again after any pass in
// which another move went through. After ctx is canceled no move starts; those left return
// ctx's error.
func movePasses(ctx context.Context, n int, try func(int) error) map[int]error {
	errs := map[int]error{}
	pending := make([]int, n)
	for i := range pending {
		pending[i] = i
	}
	for progress := true; progress && len(pending) > 0; {
		progress = false
		var again []int
		for _, i := range pending {
			if err := ctx.Err(); err != nil {
				errs[i] = err
				continue
			}
			err := try(i)
			switch {
			case err == nil:
				delete(errs, i)
				progress = true
			case errors.Is(err, fs.ErrExist):
				errs[i] = err
				again = append(again, i)
			default:
				errs[i] = err
			}
		}
		pending = again
	}
	return errs
}
