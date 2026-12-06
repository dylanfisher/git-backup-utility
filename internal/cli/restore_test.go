package cli

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/dest/local"
	"github.com/dylanfisher/git-backup-utility/internal/config"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/clock/clocktest"
	"github.com/dylanfisher/git-backup-utility/internal/lib/file"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git/gittest"
)

const (
	restoreRepo = "example.com/me/proj.git"
	archived    = core.RefsArchive + "20261201T000000Z/refs/heads/gone"
)

// restoreTest is a config with local destinations a and b, each under its own root, a cache
// repo with branches trunk (its HEAD) and feature and an archive ref, and gbu's folders.
type restoreTest struct {
	dir, config string
	git         *git.Runner
	cache       string
	roots       map[string]string
	repo        core.Repo
}

func newRestoreTest(t *testing.T, dests ...string) *restoreTest {
	t.Helper()
	dir := t.TempDir()
	rt := &restoreTest{
		dir: dir, config: filepath.Join(dir, "config.json"), git: gittest.Runner(t),
		cache: filepath.Join(t.TempDir(), "cache.git"), roots: map[string]string{},
		repo: core.Repo{Host: "example.com", Owner: "me", Name: "proj", DefaultBranch: "trunk"},
	}
	var entries []string
	for _, name := range dests {
		rt.roots[name] = filepath.Join(dir, "dest-"+name)
		if err := os.Mkdir(rt.roots[name], 0o700); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, `{"kind": "local", "name": "`+name+`", "path": "`+rt.roots[name]+`"}`)
	}
	src := `{"sources": [{"kind": "list", "name": "s", "repos": ["/r"]}], "destinations": [` + strings.Join(entries, ",") + `]}`
	if err := os.WriteFile(rt.config, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	up := gittest.NewRepo(t, rt.git)
	up.Git("symbolic-ref", "HEAD", "refs/heads/trunk")
	old := up.Commit("one")
	up.Git("branch", "feature")
	up.Commit("two")
	if err := rt.git.Init(t.Context(), rt.cache, git.InitOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := rt.git.Fetch(t.Context(), rt.cache, up.Dir, []string{"refs/heads/*:refs/heads/*"}, false); err != nil {
		t.Fatal(err)
	}
	if err := rt.git.UpdateRefs(t.Context(), rt.cache, []git.RefUpdate{{Ref: archived, New: old}}); err != nil {
		t.Fatal(err)
	}
	return rt
}

// backUp updates the copy of rt.repo, or of repo when given, at destination name.
func (rt *restoreTest) backUp(t *testing.T, name string, repo ...core.Repo) {
	t.Helper()
	r := rt.repo
	if len(repo) > 0 {
		r = repo[0]
	}
	d := local.New(name, rt.roots[name], rt.git, clocktest.New(time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)))
	if err := d.Update(t.Context(), r, rt.cache); err != nil {
		t.Fatal(err)
	}
}

// writeState writes s as the state file, at this gbu's state version.
func (rt *restoreTest) writeState(t *testing.T, s core.State) {
	t.Helper()
	s.Version = core.StateVersion
	if err := file.WriteJSON(filepath.Join(rt.dir, "state", "gbu", StateFile), s); err != nil {
		t.Fatal(err)
	}
}

// run runs gbu restore with args and the test's --config.
func (rt *restoreTest) run(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	env := map[string]string{"XDG_STATE_HOME": filepath.Join(rt.dir, "state"), "XDG_DATA_HOME": filepath.Join(rt.dir, "data")}
	code = Main(t.Context(), Options{
		Args:   append(append([]string{"restore"}, args...), "--config", rt.config),
		Env:    config.Env{Home: filepath.Join(rt.dir, "home"), Getenv: func(k string) string { return env[k] }},
		Stdout: &out, Stderr: &errOut,
		Clock:       clocktest.New(statusNow),
		Credentials: func(config.Config, config.Env) *core.Credentials { return core.NewCredentials(nil) },
		Build: func(cfg config.Config, g *git.Runner, _ *core.Credentials, _ *slog.Logger) ([]core.Source, []core.Destination) {
			var dests []core.Destination
			for _, d := range cfg.Destinations {
				dests = append(dests, local.New(d.Name, d.Settings.(config.LocalDestination).Path, g, clocktest.New(statusNow)))
			}
			return nil, dests
		},
	})
	return code, out.String(), errOut.String()
}

func (rt *restoreTest) head(t *testing.T, dir string) string {
	t.Helper()
	out, err := rt.git.Run(t.Context(), git.Cmd{Dir: dir, Args: []string{"symbolic-ref", "--short", "HEAD"}})
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func TestRestoreUsage(t *testing.T) {
	t.Parallel()
	rt := newRestoreTest(t, "a")
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--to", "/x"}, "restore needs a repo"},
		{[]string{"example.com/proj.git", "--to", "/x"}, "<host>/<owner>/<name>.git"},
		{[]string{"example.com/me/..", "--to", "/x"}, "relative directory"},
		{[]string{restoreRepo}, "needs --to"},
		{[]string{restoreRepo, "--to", "/x", "--before", "2026-12-01"}, "can't be used together"},
		{[]string{restoreRepo, "--before", "yesterday"}, "--before"},
		{[]string{restoreRepo, "--before", "2026-13-01"}, "want YYYY-MM-DD"},
	} {
		code, stdout, stderr := rt.run(t, c.args...)
		if code != ExitUsage || stdout != "" || !strings.Contains(stderr, c.want) || !strings.Contains(stderr, "usage: gbu restore") {
			t.Errorf("%q: exit %d, stdout %q, stderr %q; want exit 2 and %q", c.args, code, stdout, stderr, c.want)
		}
	}
}

// With one destination and no state, restore uses it and checks out its HEAD.
func TestRestoreFromTheOnlyDestination(t *testing.T) {
	t.Parallel()
	rt := newRestoreTest(t, "a")
	rt.backUp(t, "a")
	to := filepath.Join(t.TempDir(), "proj")
	code, stdout, stderr := rt.run(t, restoreRepo, "--to", to)
	if code != ExitOK {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	for _, want := range []string{"Restored " + restoreRepo + " from a into " + to, "Checked out trunk."} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout = %q, want %q", stdout, want)
		}
	}
	if head := rt.head(t, to); head != "trunk" {
		t.Errorf("HEAD = %s", head)
	}
}

// A folder that holds anything is refused, exit 1, and left alone.
func TestRestoreRefusesAFolderInUse(t *testing.T) {
	t.Parallel()
	rt := newRestoreTest(t, "a")
	rt.backUp(t, "a")
	to := t.TempDir()
	if err := os.WriteFile(filepath.Join(to, "notes"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := rt.run(t, restoreRepo, "--to", to)
	if code != ExitFailed || !strings.Contains(stderr, "is not empty") {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
	if b, err := os.ReadFile(filepath.Join(to, "notes")); err != nil || string(b) != "mine" {
		t.Errorf("notes = %q, %v", b, err)
	}
}

// With several destinations, restore takes the one whose last successful update of the repo
// is the latest; with no state it asks for --from.
func TestRestorePicksTheLatestDestination(t *testing.T) {
	t.Parallel()
	rt := newRestoreTest(t, "a", "b")
	rt.backUp(t, "b")
	to := filepath.Join(t.TempDir(), "proj")
	code, _, stderr := rt.run(t, restoreRepo, "--to", to)
	if code != ExitFailed || !strings.Contains(stderr, "--from: a, b") {
		t.Errorf("without state: exit %d, stderr %q", code, stderr)
	}

	place := core.Place{Host: "example.com", Owner: "me", Name: "proj"}
	early, late := time.Date(2026, 12, 4, 3, 0, 0, 0, time.UTC), time.Date(2026, 12, 5, 3, 0, 0, 0, time.UTC)
	rt.writeState(t, core.State{Repos: map[string]*core.RepoState{"path:" + restoreRepo: {
		Place: place,
		Destinations: map[string]*core.DestState{
			"a": {Place: place, Result: core.Result{Status: core.StatusOK, At: early}},
			"b": {Place: place, Result: core.Result{Status: core.StatusOK, At: late}},
		},
	}}})
	code, stdout, stderr := rt.run(t, restoreRepo, "--to", to)
	if code != ExitOK || !strings.Contains(stdout, "from b into") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}

	code, _, stderr = rt.run(t, restoreRepo, "--to", filepath.Join(t.TempDir(), "x"), "--from", "c")
	if code != ExitFailed || !strings.Contains(stderr, `no destination "c"`) {
		t.Errorf("--from c: exit %d, stderr %q", code, stderr)
	}
}

// A destination whose rename failed still keeps the copy under the old name, which the state
// records; restore finds it by the repo's new name.
func TestRestoreFollowsTheStateToAnOldName(t *testing.T) {
	t.Parallel()
	rt := newRestoreTest(t, "a")
	old := rt.repo
	old.Name = "old-name"
	rt.backUp(t, "a", old)
	rt.writeState(t, core.State{Repos: map[string]*core.RepoState{"id:7": {
		ID: "7", Place: core.Place{Host: "example.com", Owner: "me", Name: "proj"},
		Destinations: map[string]*core.DestState{"a": {
			Place:  core.Place{Host: "example.com", Owner: "me", Name: "old-name"},
			Result: core.Result{Status: core.StatusFailed, At: statusNow},
		}},
	}}})
	to := filepath.Join(t.TempDir(), "proj")
	code, stdout, stderr := rt.run(t, restoreRepo, "--to", to)
	if code != ExitOK || !strings.Contains(stdout, "Restored example.com/me/old-name.git from a") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
}

// The cache's HEAD, the default branch the last run recorded, wins over the copy's.
func TestRestoreChecksOutTheCachesDefaultBranch(t *testing.T) {
	t.Parallel()
	rt := newRestoreTest(t, "a")
	rt.backUp(t, "a")
	cache := filepath.Join(rt.dir, "data", "gbu", "mirrors", restoreRepo)
	if err := os.MkdirAll(filepath.Dir(cache), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(rt.cache, cache); err != nil {
		t.Fatal(err)
	}
	if err := rt.git.SetHEAD(t.Context(), cache, "refs/heads/feature"); err != nil {
		t.Fatal(err)
	}
	to := filepath.Join(t.TempDir(), "proj")
	code, stdout, stderr := rt.run(t, restoreRepo, "--to", to)
	if code != ExitOK || rt.head(t, to) != "feature" {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
}

// --before lists the archive refs made before the date and writes nothing.
func TestRestoreListsArchivedRefs(t *testing.T) {
	t.Parallel()
	rt := newRestoreTest(t, "a")
	rt.backUp(t, "a")
	oid := strings.Fields(rt.out(t, "rev-parse", archived))[0]
	code, stdout, stderr := rt.run(t, restoreRepo, "--before", "2026-12-02")
	want := oid + " " + archived + "\n1 archived ref before 2026-12-02 in " + restoreRepo + " at a."
	if code != ExitOK || !strings.HasPrefix(stdout, want) {
		t.Errorf("exit %d\nstdout:\n%s\nwant prefix:\n%s\nstderr:\n%s", code, stdout, want, stderr)
	}
	// The archive ref was made at 2026-12-01T00:00:00Z: a bare date is midnight UTC, so that
	// day doesn't list it, and a time in another zone compares as the instant it names.
	for before, n := range map[string]string{
		"2026-12-01":                "0 archived refs",
		"2026-12-01T00:00:00Z":      "0 archived refs",
		"2026-11-30T19:00:01-05:00": "1 archived ref",
	} {
		code, stdout, _ = rt.run(t, restoreRepo, "--before", before)
		if code != ExitOK || !strings.Contains(stdout, n+" before "+before+" ") {
			t.Errorf("--before %s: exit %d, stdout %q, want %q", before, code, stdout, n)
		}
	}
}

// LFS objects that can't be restored fail the command, exit 1, with the history restored and
// checked out.
func TestRestoreWithoutTheLFSObjectsFails(t *testing.T) {
	t.Parallel()
	rt := newRestoreTest(t, "a")
	rt.backUp(t, "a")
	lfs := filepath.Join(rt.roots["a"], restoreRepo, "lfs", "objects")
	if err := os.MkdirAll(lfs, 0o700); err != nil {
		t.Fatal(err)
	}
	// local copies plain files only; a symlink in the store fails the LFS copy.
	if err := os.Symlink("/nowhere", filepath.Join(lfs, "link")); err != nil {
		t.Fatal(err)
	}
	to := filepath.Join(t.TempDir(), "proj")
	code, stdout, stderr := rt.run(t, restoreRepo, "--to", to)
	if code != ExitFailed || !strings.Contains(stdout, "Checked out trunk.") ||
		!strings.Contains(stderr, "the history is restored, but") || !strings.Contains(stderr, "LFS") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if head := rt.head(t, to); head != "trunk" {
		t.Errorf("HEAD = %s", head)
	}
}

func (rt *restoreTest) out(t *testing.T, args ...string) string {
	t.Helper()
	out, err := rt.git.Run(t.Context(), git.Cmd{GitDir: rt.cache, Args: args})
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}
