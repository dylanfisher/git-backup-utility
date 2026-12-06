package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/lib/file"
)

// State is what gbu keeps between runs, as JSON in the state folder (record 0006): the last
// run, and per repo where its cache folder and each destination's copy are, its last results,
// and whether its sources still list it. Run reads and writes it under the run lock. A file that
// doesn't decode into this shape is discarded with a warning; that loses the rename mapping,
// never a backup. A file from a newer gbu is refused instead (record 0022).
type State struct {
	// Version is the shape's version, StateVersion when this gbu writes it.
	Version int `json:"version"`
	// LastRun is the last run that wasn't a dry run; nil before the first.
	LastRun *RunRecord `json:"last_run,omitempty"`
	// LastSuccess is when the last run that didn't fail finished; zero when none has.
	LastSuccess time.Time `json:"last_success,omitzero"`
	// Repos maps each repo's key (Repo.Key) to what gbu knows about it. A repo stays here
	// after its sources stop listing it, flagged by UnlistedSince.
	Repos map[string]*RepoState `json:"repos"`
}

// RunRecord is one run's outcome as the state keeps it.
type RunRecord struct {
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished"`
	// Failed is Summary.Failed: the run was canceled or a step failed.
	Failed   bool `json:"failed"`
	Canceled bool `json:"canceled"`
	// Sources has one entry per source, in config order.
	Sources []SourceRecord `json:"sources"`
	// Refused lists the repos the run listed but didn't back up because they couldn't have a
	// cache folder: a name that makes no valid path, or a clash with an earlier listing. They
	// have no entry in State.Repos of their own.
	Refused []RefusedRepo `json:"refused,omitempty"`
}

// SourceRecord is one source's listing.
type SourceRecord struct {
	Name   string `json:"name"`
	Listed int    `json:"listed"`
	// Error is the listing's error; empty when it listed completely.
	Error string `json:"error,omitempty"`
}

// RefusedRepo is a listed repo the run refused, named as the run summary names it.
type RefusedRepo struct {
	Repo  string `json:"repo"`
	Error string `json:"error"`
}

// Place is where a repo's copy lives: <host>/<owner>/<name>.git under the cache root or a
// destination's root (Repo.Path).
type Place struct {
	Host  string `json:"host"`
	Owner string `json:"owner"`
	Name  string `json:"name"`
}

// placeOf returns where repo's copies go.
func placeOf(r Repo) Place { return Place{Host: r.Host, Owner: r.Owner, Name: r.Name} }

// Label names the repo at p as Repo.Label does.
func (p Place) Label() string { return p.repo("").Label() }

// repo returns the repo with ID id at p, for Path and for Renamer.Rename.
func (p Place) repo(id string) Repo { return Repo{ID: id, Host: p.Host, Owner: p.Owner, Name: p.Name} }

// RepoState is what the state keeps for one repo.
type RepoState struct {
	// ID is Repo.ID; empty for a repo with no stable ID, whose key is its path.
	ID string `json:"id,omitempty"`
	// Place is the repo's cache folder, relative to the cache root, as the run last used it.
	// After a rename that couldn't move the cache, it is still the old one.
	Place
	// Sources names the sources that last listed the repo. It is flagged unlisted only when all of
	// them listed completely and none listed it.
	Sources []string `json:"sources"`
	// Result is the last fetch into the cache. A run that skipped the repo leaves it as it was.
	Result Result `json:"result"`
	// UnlistedSince is when a complete listing first lacked the repo; zero while it is listed.
	// It doesn't say the repo was deleted upstream: a source's filters (owners, globs, forks,
	// archived, private) drop repos too. The backup is kept either way (record 0004).
	UnlistedSince time.Time `json:"unlisted_since,omitzero"`
	// LastRepack is when the run that last repacked the cache repo started; zero before the
	// first repack (record 0004).
	LastRepack time.Time `json:"last_repack,omitzero"`
	// Destinations maps a destination's name to the repo's copy there.
	Destinations map[string]*DestState `json:"destinations,omitempty"`
}

// DestState is what the state keeps for one repo at one destination.
type DestState struct {
	// Place is where the destination last kept the repo's copy, relative to its root. A rename
	// moves the copy from here (Renamer).
	Place
	// Result is the last update. A run that skipped it leaves it as it was.
	Result Result `json:"result"`
	// LastRepack is when the run that last repacked the copy started, at a destination that
	// is a Repacker; zero before the first repack.
	LastRepack time.Time `json:"last_repack,omitzero"`
}

// Result is the outcome of one step, as of the run that last did it.
type Result struct {
	Status Status `json:"status"`
	// Error is the step's error, as the run summary prints it; empty unless Status is failed
	// or absent.
	Error string `json:"error,omitempty"`
	// At is when the run that did the step finished.
	At time.Time `json:"at"`
}

// Key returns the repo's key in State.Repos: its stable ID when it has one, so a rename keeps
// the key, or else its path, which can't change without becoming another repo. The prefixes
// keep an ID from ever reading as a path.
func (r Repo) Key() (string, error) {
	if r.ID != "" {
		return "id:" + r.ID, nil
	}
	rel, err := r.Path()
	if err != nil {
		return "", err
	}
	return "path:" + rel, nil
}

// StateVersion is the version of State's shape that this gbu reads and writes. From 1.0.0,
// every change to the shape adds one, and ReadState migrates each older version forward
// (record 0022).
const StateVersion = 1

// ErrStateMismatch marks a state file that was read but can't be used: it doesn't decode into
// State, or holds a place that makes no valid path. A run discards such a file.
var ErrStateMismatch = errors.New("the run state doesn't match this gbu")

// ErrStateNewer marks a state file written by a gbu with a later StateVersion. A run refuses
// it and changes nothing: this gbu can't tell what the newer one recorded.
var ErrStateNewer = errors.New("the run state was written by a newer gbu")

// ReadState reads the state file at path and checks it. A missing file is an error wrapping
// fs.ErrNotExist, a file from a newer gbu one wrapping ErrStateNewer, and a file that can't be
// used one wrapping ErrStateMismatch; any other error is the read's.
func ReadState(path string) (*State, error) {
	var raw json.RawMessage
	err := file.ReadJSON(path, &raw)
	if pe := (*fs.PathError)(nil); errors.As(err, &pe) {
		return nil, err
	}
	var st *State
	if err == nil {
		st, err = decodeState(path, raw)
	}
	if err != nil && !errors.Is(err, ErrStateNewer) {
		return nil, fmt.Errorf("%w: %w", ErrStateMismatch, err)
	}
	return st, err
}

// decodeState decodes the JSON of the state file at path by the version it names, and checks
// it. A file with no version was written before the field existed, in the version 1 shape.
func decodeState(path string, raw json.RawMessage) (*State, error) {
	var head struct {
		Version *int `json:"version"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	version := 1
	if head.Version != nil {
		version = *head.Version
	}
	switch {
	case version > StateVersion:
		return nil, fmt.Errorf("%w: %s has state version %d, and this gbu reads up to %d; "+
			"run a gbu at least as new as the one that wrote it", ErrStateNewer, path, version, StateVersion)
	case version < 1:
		return nil, fmt.Errorf("%s: state version %d doesn't exist", path, version)
	}
	var st State
	if err := file.DecodeJSON(raw, &st); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	st.Version = StateVersion
	if err := st.check(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &st, nil
}

// emptyState is the state before the first run.
func emptyState() *State { return &State{Version: StateVersion, Repos: map[string]*RepoState{}} }

// loadState reads the state file at path. A missing file is an empty state. A file that
// doesn't match (ErrStateMismatch) is discarded with a warning on log and read as empty:
// losing it costs only the rename mapping and the unlisted flags, never a backup. Any other
// error, a file from a newer gbu (ErrStateNewer) included, is returned, since writing over a
// file this gbu couldn't read could hide why.
func loadState(path string, log *slog.Logger) (*State, error) {
	st, err := ReadState(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return emptyState(), nil
	case errors.Is(err, ErrStateMismatch):
		log.Warn("run state doesn't match this gbu; discarded, backups are kept", "path", path, "err", err)
		return emptyState(), nil
	case err != nil:
		return nil, fmt.Errorf("read the run state: %w", err)
	}
	return st, nil
}

// check fails on a state that decoded but can't be used: an empty entry or a place that makes
// no valid path, which a rename would otherwise move from.
func (st *State) check() error {
	if st.Repos == nil {
		st.Repos = map[string]*RepoState{}
	}
	for _, key := range slices.Sorted(maps.Keys(st.Repos)) {
		r := st.Repos[key]
		if r == nil {
			return fmt.Errorf("repo %s has no entry", key)
		}
		if _, err := r.repo(r.ID).Path(); err != nil {
			return fmt.Errorf("repo %s: %w", key, err)
		}
		for name, d := range r.Destinations {
			if d == nil {
				return fmt.Errorf("repo %s at %s has no entry", key, name)
			}
			if _, err := d.repo(r.ID).Path(); err != nil {
				return fmt.Errorf("repo %s at %s: %w", key, name, err)
			}
		}
	}
	return nil
}

// record writes the run summary s into the state: each backed-up repo's place, sources and
// results, the unlisted flags, and the run itself. queued holds the indexes of s.Repos the run
// tried to back up; the others were refused. stuck holds the keys of repos whose cache couldn't
// move, which keep their old place.
//
// A repo that isn't listed is flagged unlisted only when every source that last listed it listed
// completely this run; a source that failed, even after returning some repos, or that left the
// config, flags nothing (record 0004). A listed repo clears its flag.
func (st *State) record(s Summary, queued []int, stuck map[string]bool) {
	listed := map[string]bool{}
	isQueued := map[int]bool{}
	for _, i := range queued {
		isQueued[i] = true
	}
	run := &RunRecord{Started: s.Started, Finished: s.Finished, Failed: s.Failed(), Canceled: s.Canceled}
	for i, r := range s.Repos {
		key, kerr := r.Repo.Key()
		if kerr == nil {
			listed[key] = true
		}
		if !isQueued[i] {
			run.Refused = append(run.Refused, RefusedRepo{Repo: r.Repo.Label(), Error: errText(r.Err)})
			continue
		}
		st.recordRepo(key, r, stuck[key], s.Started, s.Finished)
	}
	complete := map[string]bool{}
	for _, src := range s.Sources {
		run.Sources = append(run.Sources, SourceRecord{Name: src.Name, Listed: src.Listed, Error: errText(src.Err)})
		complete[src.Name] = src.Err == nil
	}
	for key, r := range st.Repos {
		switch {
		case listed[key]:
			r.UnlistedSince = time.Time{}
		case r.UnlistedSince.IsZero() && len(r.Sources) > 0 && allIn(r.Sources, complete):
			r.UnlistedSince = s.Started
		}
	}
	st.LastRun = run
	if !run.Failed {
		st.LastSuccess = s.Finished
	}
}

// recordRepo writes one backed-up repo's outcome. A step the run skipped keeps its last
// result. The cache place follows the listing unless stuck; a destination's place follows it
// once the run tried an update there, since the update may have written there. A repack is
// dated by started, the time the next run compares with its own start (markRepacks).
func (st *State) recordRepo(key string, r RepoResult, stuck bool, started, at time.Time) {
	e := st.Repos[key]
	if e == nil {
		e = &RepoState{Place: placeOf(r.Repo)}
		st.Repos[key] = e
	}
	e.ID, e.Sources = r.Repo.ID, slices.Clone(r.Sources)
	if !stuck {
		e.Place = placeOf(r.Repo)
	}
	if r.Status != StatusSkipped {
		e.Result = Result{Status: r.Status, Error: errText(r.Err), At: at}
	}
	if r.repacked {
		e.LastRepack = started
	}
	for _, d := range r.Destinations {
		if d.Status == StatusSkipped {
			continue
		}
		if e.Destinations == nil {
			e.Destinations = map[string]*DestState{}
		}
		ds := e.Destinations[d.Name]
		if ds == nil && d.renameFailed {
			continue // the destination never held this repo, and still doesn't
		}
		if ds == nil {
			ds = &DestState{}
			e.Destinations[d.Name] = ds
		}
		if !d.renameFailed {
			ds.Place = placeOf(r.Repo)
		}
		ds.Result = Result{Status: d.Status, Error: errText(d.Err), At: at}
		if d.repacked {
			ds.LastRepack = started
		}
	}
}

// repackSlack is how much earlier than a whole interval after the last repack a run may
// repack again, so a schedule that starts a few minutes early on some days doesn't put a
// weekly repack off to the eighth day.
const repackSlack = time.Hour

// markRepacks marks each queued repo of repos whose cache repo is due for a repack at now,
// and each of its destinations whose copy is: never repacked, or last repacked at least
// interval, less repackSlack, before now. A repo the state doesn't know yet is due, which
// on its first fetch costs nothing, since a single pack is already as small as it gets.
func (st *State) markRepacks(repos []RepoResult, queued []int, now time.Time, interval time.Duration) {
	due := func(last time.Time) bool { return last.IsZero() || !now.Before(last.Add(interval-repackSlack)) }
	for _, i := range queued {
		r := &repos[i]
		var e *RepoState
		if key, err := r.Repo.Key(); err == nil {
			e = st.Repos[key]
		}
		if e == nil {
			e = &RepoState{}
		}
		r.repack = due(e.LastRepack)
		for d := range r.Destinations {
			var last time.Time
			if ds := e.Destinations[r.Destinations[d].Name]; ds != nil {
				last = ds.LastRepack
			}
			r.Destinations[d].repack = due(last)
		}
	}
}

// unlisted returns the labels of the repos flagged unlisted, by their cache folder, sorted.
func (st *State) unlisted() []string {
	var labels []string
	for _, r := range st.Repos {
		if !r.UnlistedSince.IsZero() {
			labels = append(labels, r.repo(r.ID).Label())
		}
	}
	slices.Sort(labels)
	return labels
}

// allIn reports whether every name is true in set.
func allIn(names []string, set map[string]bool) bool {
	for _, n := range names {
		if !set[n] {
			return false
		}
	}
	return true
}

// errText returns err's message, or "" for nil.
func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
