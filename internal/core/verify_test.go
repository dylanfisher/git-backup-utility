package core_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
)

const (
	oidA = "1111111111111111111111111111111111111111"
	oidB = "2222222222222222222222222222222222222222"
)

func TestCompareRefs(t *testing.T) {
	t.Parallel()
	archive := core.RefsArchive + "20260101T000000Z/refs/heads/old"
	cache := map[string]string{
		"refs/heads/main":                oidA,
		"refs/tags/v1":                   oidB,
		archive:                          oidB,
		core.RefsIncoming + "heads/main": oidB,
	}
	tests := []struct {
		name string
		dest map[string]string
		want []string // substrings of the error; none means no error
	}{
		{"same", map[string]string{"refs/heads/main": oidA, "refs/tags/v1": oidB, archive: oidB}, nil},
		{"an extra archive ref and a staging ref are fine", map[string]string{
			"refs/heads/main": oidA, "refs/tags/v1": oidB, archive: oidB,
			core.RefsArchive + "20261205T090000Z/refs/heads/x": oidA, core.RefsIncoming + "heads/x": oidA,
		}, nil},
		{
			"notes the cache lacks",
			map[string]string{"refs/heads/main": oidA, "refs/tags/v1": oidB, archive: oidB, "refs/notes/commits": oidA},
			[]string{"refs/notes/commits is here but not in the cache"},
		},
		{
			"a moved branch",
			map[string]string{"refs/heads/main": oidB, "refs/tags/v1": oidB, archive: oidB},
			[]string{"refs/heads/main is " + oidB + " here but " + oidA + " in the cache"},
		},
		{
			"a missing tag and archive ref",
			map[string]string{"refs/heads/main": oidA},
			[]string{"refs/tags/v1 is missing", archive + " is missing"},
		},
		{
			"a branch the cache lacks",
			map[string]string{"refs/heads/main": oidA, "refs/heads/gone": oidA, "refs/tags/v1": oidB, archive: oidB},
			[]string{"refs/heads/gone is here but not in the cache"},
		},
		{
			"a rewritten archive ref",
			map[string]string{"refs/heads/main": oidA, "refs/tags/v1": oidB, archive: oidA},
			[]string{archive + " is " + oidA + " here but " + oidB + " in the cache"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := core.CompareRefs(cache, tt.dest)
			if len(tt.want) == 0 {
				if err != nil {
					t.Fatalf("CompareRefs = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("CompareRefs = nil, want %q", tt.want)
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("CompareRefs = %q, want it to hold %q", err, w)
				}
			}
		})
	}
}

// Many differences are cut to a few lines and a count.
func TestCompareRefsCutsALongList(t *testing.T) {
	t.Parallel()
	cache := map[string]string{}
	for _, c := range "abcdefghijklmnopqrst" {
		cache["refs/tags/"+string(c)] = oidA
	}
	err := core.CompareRefs(cache, map[string]string{})
	if err == nil || strings.Count(err.Error(), "\n") != 11 || !strings.Contains(err.Error(), "and 10 more") {
		t.Errorf("CompareRefs = %q, want 10 lines and a count of the rest", err)
	}
}

// verifier is a destination that can verify, and fails with err for every repo.
type verifier struct {
	*coretest.Destination
	err   error
	calls []string
}

func (v *verifier) Verify(_ context.Context, repo core.Repo, cachePath string) error {
	v.calls = append(v.calls, repo.Label()+" "+cachePath)
	return v.err
}

// Verify checks the cache with fsck and each destination's copy with its Verify, reports a
// destination that can't verify, and checks each copy at the place the state records.
func TestVerifyReportsTheCacheAndEachDestination(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if err := os.WriteFile(filepath.Join(f.up.Dir, "a.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.up.Git("add", "a.txt")
	f.up.Commit("one")
	f.run()
	st, err := core.ReadState(f.state)
	if err != nil {
		t.Fatal(err)
	}
	good := &verifier{Destination: coretest.NewDestination("good")}
	bad := &verifier{Destination: coretest.NewDestination("bad"), err: errors.New("refs/heads/main moved")}
	opts := core.VerifyOptions{
		Git: f.git, CacheRoot: f.root, State: st,
		Destinations: []core.Destination{good, bad, f.dst},
	}

	r := core.Verify(t.Context(), opts)
	if len(r.Repos) != 1 || r.Repos[0].Cache != nil {
		t.Fatalf("report = %+v, want one repo whose cache passes", r)
	}
	got := r.Repos[0]
	if got.Label != "example.com/o/up.git" {
		t.Errorf("label = %q", got.Label)
	}
	wantCall := "example.com/o/up.git " + f.cacheDir()
	if len(good.calls) != 1 || good.calls[0] != wantCall {
		t.Errorf("Verify calls = %v, want [%s]", good.calls, wantCall)
	}
	errs := map[string]error{}
	for _, d := range got.Destinations {
		errs[d.Name] = d.Err
	}
	if len(errs) != 3 || errs["good"] != nil || errs["bad"] == nil || errs["dst"] == nil {
		t.Errorf("destinations = %v, want good to pass and bad and dst to fail", errs)
	}
	if !r.Failed() {
		t.Error("Failed() = false with two destinations failing")
	}

	// Corrupt the cache's one pack: fsck must report it.
	packs, err := filepath.Glob(filepath.Join(f.cacheDir(), "objects", "pack", "*.pack"))
	if err != nil || len(packs) == 0 {
		t.Fatalf("no pack in the cache: %v", err)
	}
	// git writes packs read-only.
	if err := os.Chmod(packs[0], 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(packs[0], 40); err != nil {
		t.Fatal(err)
	}
	opts.Destinations = []core.Destination{good}
	r = core.Verify(t.Context(), opts)
	if r.Repos[0].Cache == nil || !r.Failed() {
		t.Errorf("report = %+v, want the cache's fsck to fail", r)
	}
}

// A repo the state records with no cache copy fails, and an optional repo that doesn't exist
// upstream is left out.
func TestVerifyReportsAMissingCache(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	st := &core.State{Repos: map[string]*core.RepoState{
		"path:example.com/o/up.git":   {Place: core.Place{Host: "example.com", Owner: "o", Name: "up"}, Result: core.Result{Status: core.StatusOK}},
		"path:example.com/o/wiki.git": {Place: core.Place{Host: "example.com", Owner: "o", Name: "wiki"}, Result: core.Result{Status: core.StatusAbsent}},
	}}
	r := core.Verify(t.Context(), core.VerifyOptions{Git: f.git, CacheRoot: f.root, State: st})
	if len(r.Repos) != 1 || r.Repos[0].Cache == nil || !strings.Contains(r.Repos[0].Cache.Error(), "no copy") {
		t.Errorf("report = %+v, want up.git alone, with no copy in the cache", r)
	}
}

// A canceled context stops before the next repo, and the report says so.
func TestVerifyStopsWhenCanceled(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	f.run()
	st, err := core.ReadState(f.state)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r := core.Verify(ctx, core.VerifyOptions{Git: f.git, CacheRoot: f.root, State: st})
	if !r.Canceled || len(r.Repos) != 0 || !r.Failed() {
		t.Errorf("report = %+v, want canceled with no repo checked", r)
	}
}

// cancelingVerifier cancels the verify's context while it checks a repo, as a signal can.
type cancelingVerifier struct {
	*coretest.Destination
	cancel context.CancelFunc
}

func (v cancelingVerifier) Verify(context.Context, core.Repo, string) error {
	v.cancel()
	return context.Canceled
}

// A cancel in the middle of the last repo marks the report canceled and drops that repo's
// partial result, so a check that didn't finish never reads as done.
func TestVerifyCanceledMidRepo(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	f.run()
	st, err := core.ReadState(f.state)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	d := cancelingVerifier{Destination: coretest.NewDestination("d"), cancel: cancel}
	r := core.Verify(ctx, core.VerifyOptions{Git: f.git, CacheRoot: f.root, State: st, Destinations: []core.Destination{d}})
	if !r.Canceled || len(r.Repos) != 0 {
		t.Errorf("report = %+v, want canceled with no repo", r)
	}
}
