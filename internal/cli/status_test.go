package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/config"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/clock/clocktest"
	"github.com/dylanfisher/git-backup-utility/internal/lib/file"
)

// statusNow is the injected clock's time in the status tests.
var statusNow = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

// statusTest is a config file and a state folder for gbu status.
type statusTest struct {
	dir, config, state string
}

// newStatusTest writes a valid config file with extra top-level keys, such as
// `"schedule": "hourly",`, and no state file.
func newStatusTest(t *testing.T, extra string) *statusTest {
	t.Helper()
	dir := t.TempDir()
	st := &statusTest{dir: dir, config: filepath.Join(dir, "config.json"), state: filepath.Join(dir, "state", "gbu", StateFile)}
	src := `{` + extra + `"sources": [{"kind": "list", "name": "s", "repos": ["/r"]}],
		"destinations": [{"kind": "local", "name": "d", "path": "/d"}]}`
	if err := os.WriteFile(st.config, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	return st
}

// writeState writes s as the state file, at this gbu's state version.
func (st *statusTest) writeState(t *testing.T, s core.State) {
	t.Helper()
	s.Version = core.StateVersion
	if err := file.WriteJSON(st.state, s); err != nil {
		t.Fatal(err)
	}
}

// run runs gbu status with args and the test's --config, at now.
func (st *statusTest) run(t *testing.T, now time.Time, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	env := map[string]string{"XDG_STATE_HOME": filepath.Join(st.dir, "state")}
	code = Main(t.Context(), Options{
		Args:   append(append([]string{"status"}, args...), "--config", st.config),
		Env:    config.Env{Home: filepath.Join(st.dir, "home"), Getenv: func(k string) string { return env[k] }},
		Stdout: &out, Stderr: &errOut,
		Clock: clocktest.New(now),
	})
	return code, out.String(), errOut.String()
}

// okRun is a run that succeeded at 03:00 on the day of statusNow.
func okRun() *core.RunRecord {
	return &core.RunRecord{
		Started:  time.Date(2026, 12, 5, 3, 0, 0, 0, time.UTC),
		Finished: time.Date(2026, 12, 5, 3, 1, 10, 0, time.UTC),
		Sources:  []core.SourceRecord{{Name: "s", Listed: 2}},
	}
}

func TestStatusOK(t *testing.T) {
	t.Parallel()
	st := newStatusTest(t, "")
	run := okRun()
	at := run.Finished
	st.writeState(t, core.State{LastRun: run, LastSuccess: run.Finished, Repos: map[string]*core.RepoState{
		"id:1": {
			ID: "1", Place: core.Place{Host: "github.com", Owner: "o", Name: "a"}, Sources: []string{"s"},
			Result:       core.Result{Status: core.StatusOK, At: at},
			Destinations: map[string]*core.DestState{"d": {Place: core.Place{Host: "github.com", Owner: "o", Name: "a"}, Result: core.Result{Status: core.StatusOK, At: at}}},
		},
		"id:2": {
			ID: "2", Place: core.Place{Host: "github.com", Owner: "o", Name: "old"}, Sources: []string{"s"},
			Result: core.Result{Status: core.StatusOK, At: at.Add(-72 * time.Hour)}, UnlistedSince: time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC),
		},
	}})

	code, stdout, stderr := st.run(t, statusNow)

	want := `last run: ok, started 2026-12-05T03:00:00Z, finished 2026-12-05T03:01:10Z
last successful run: finished 2026-12-05T03:01:10Z, 8 hours ago
github.com/o/old.git: no longer listed by its sources since 2026-12-02T03:00:00Z, backup kept
status ok: the last run succeeded 8 hours ago
`
	if code != ExitOK || stdout != want || stderr != "" {
		t.Errorf("status = %d\nstdout:\n%s\nwant:\n%s\nstderr:\n%s", code, stdout, want, stderr)
	}
}

func TestStatusFailedRun(t *testing.T) {
	t.Parallel()
	st := newStatusTest(t, "")
	run := okRun()
	run.Failed = true
	run.Sources = []core.SourceRecord{{Name: "s", Listed: 3}, {Name: "gh", Listed: 1, Error: "list repos: 502 Bad Gateway"}}
	run.Refused = []core.RefusedRepo{{Repo: `"github.com/o/.."`, Error: "name is a relative directory"}}
	at, before := run.Finished, run.Finished.Add(-24*time.Hour)
	st.writeState(t, core.State{LastRun: run, LastSuccess: before, Repos: map[string]*core.RepoState{
		"id:1": {
			ID: "1", Place: core.Place{Host: "github.com", Owner: "o", Name: "b"}, Sources: []string{"s"},
			Result: core.Result{Status: core.StatusOK, At: at},
			Destinations: map[string]*core.DestState{
				"z": {Place: core.Place{Host: "github.com", Owner: "o", Name: "b"}, Result: core.Result{Status: core.StatusFailed, Error: "no space left on device", At: at}},
				"d": {Place: core.Place{Host: "github.com", Owner: "o", Name: "b"}, Result: core.Result{Status: core.StatusOK, At: at}},
			},
		},
		"id:2": {
			ID: "2", Place: core.Place{Host: "github.com", Owner: "o", Name: "a"}, Sources: []string{"s"},
			Result: core.Result{Status: core.StatusFailed, Error: "git fetch: exit status 128\nfatal: could not read from remote", At: at},
		},
		"id:3": {
			ID: "3", Place: core.Place{Host: "github.com", Owner: "o", Name: "c"}, Sources: []string{"s"},
			Result: core.Result{Status: core.StatusOK, At: at},
		},
	}})

	code, stdout, stderr := st.run(t, statusNow)

	want := `last run: failed, started 2026-12-05T03:00:00Z, finished 2026-12-05T03:01:10Z
last successful run: finished 2026-12-04T03:01:10Z, 32 hours ago
source gh: failed after 1 repo: list repos: 502 Bad Gateway
"github.com/o/..": refused: name is a relative directory
github.com/o/a.git: failed at 2026-12-05T03:01:10Z: git fetch: exit status 128
    fatal: could not read from remote
github.com/o/b.git: destination z failed at 2026-12-05T03:01:10Z: no space left on device
status failed: the last run failed
`
	if code != ExitFailed || stdout != want || stderr != "" {
		t.Errorf("status = %d\nstdout:\n%s\nwant:\n%s\nstderr:\n%s", code, stdout, want, stderr)
	}
}

// A canceled run that no run has ever succeeded before.
func TestStatusCanceledRunNeverSucceeded(t *testing.T) {
	t.Parallel()
	st := newStatusTest(t, "")
	run := okRun()
	run.Failed, run.Canceled = true, true
	st.writeState(t, core.State{LastRun: run, Repos: map[string]*core.RepoState{}})

	code, stdout, _ := st.run(t, statusNow)

	want := `last run: canceled, started 2026-12-05T03:00:00Z, finished 2026-12-05T03:01:10Z
last successful run: none
status failed: the last run was canceled
`
	if code != ExitFailed || stdout != want {
		t.Errorf("status = %d\nstdout:\n%s\nwant:\n%s", code, stdout, want)
	}
}

// A last success older than twice the schedule's interval fails, so a schedule that stopped
// firing shows; one just within it doesn't.
func TestStatusStale(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, extra string
		after       time.Duration // from the last success to now
		want        string
		code        int
	}{
		{"daily within", "", 47 * time.Hour, "status ok: the last run succeeded 47 hours ago\n", ExitOK},
		{
			"daily stale", "", 49 * time.Hour,
			"status failed: no run has succeeded in 2 days, over twice the daily schedule's interval; " +
				"check that the schedule runs with \"gbu schedule status\"\n", ExitFailed,
		},
		{
			"hourly stale", `"schedule": "hourly",`, 3 * time.Hour,
			"status failed: no run has succeeded in 3 hours, over twice the hourly schedule's interval; " +
				"check that the schedule runs with \"gbu schedule status\"\n", ExitFailed,
		},
		{"weekly within", `"schedule": "weekly",`, 13 * 24 * time.Hour, "status ok: the last run succeeded 13 days ago\n", ExitOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			st := newStatusTest(t, tt.extra)
			run := okRun()
			st.writeState(t, core.State{LastRun: run, LastSuccess: run.Finished, Repos: map[string]*core.RepoState{}})

			code, stdout, _ := st.run(t, run.Finished.Add(tt.after))

			if code != tt.code || !bytes.HasSuffix([]byte(stdout), []byte("\n"+tt.want)) {
				t.Errorf("status = %d, want %d\nstdout:\n%s\nwant it to end with:\n%s", code, tt.code, stdout, tt.want)
			}
		})
	}
}

// A failed run and a stale success are both named.
func TestStatusFailedAndStale(t *testing.T) {
	t.Parallel()
	st := newStatusTest(t, "")
	run := okRun()
	run.Failed = true
	st.writeState(t, core.State{LastRun: run, LastSuccess: run.Finished.Add(-72 * time.Hour), Repos: map[string]*core.RepoState{}})

	code, stdout, _ := st.run(t, statusNow)

	want := "last run: failed, started 2026-12-05T03:00:00Z, finished 2026-12-05T03:01:10Z\n" +
		"last successful run: finished 2026-12-02T03:01:10Z, 3 days ago\n" +
		"status failed: the last run failed; no run has succeeded in 3 days, over twice the daily schedule's interval; " +
		"check that the schedule runs with \"gbu schedule status\"\n"
	if code != ExitFailed || stdout != want {
		t.Errorf("status = %d\nstdout:\n%s\nwant:\n%s", code, stdout, want)
	}
}

func TestStatusNoRunRecorded(t *testing.T) {
	t.Parallel()
	st := newStatusTest(t, "")

	code, stdout, stderr := st.run(t, statusNow)

	want := "status failed: no run has been recorded in " + st.state + `; run "gbu run" or install the schedule with "gbu schedule install"` + "\n"
	if code != ExitFailed || stdout != want || stderr != "" {
		t.Errorf("status = %d\nstdout:\n%s\nwant:\n%s\nstderr:\n%s", code, stdout, want, stderr)
	}
}

func TestStatusStateMismatch(t *testing.T) {
	t.Parallel()
	st := newStatusTest(t, "")
	if err := os.MkdirAll(filepath.Dir(st.state), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(st.state, []byte(`{"version": 1, "extra": 2}`), 0o600); err != nil {
		t.Fatal(err)
	}

	code, stdout, _ := st.run(t, statusNow)

	want := "status failed: the run state doesn't match this gbu: " + st.state + `: json: unknown field "extra"; ` +
		"the next run starts over and keeps the backups\n"
	if code != ExitFailed || stdout != want {
		t.Errorf("status = %d\nstdout:\n%s\nwant:\n%s", code, stdout, want)
	}
}

// A state file from a newer gbu isn't one the next run starts over from: the run refuses it.
func TestStatusStateFromANewerGbu(t *testing.T) {
	t.Parallel()
	st := newStatusTest(t, "")
	if err := os.MkdirAll(filepath.Dir(st.state), 0o700); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"version": %d, "repos": {}}`, core.StateVersion+1)
	if err := os.WriteFile(st.state, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	code, stdout, _ := st.run(t, statusNow)

	want := fmt.Sprintf("status failed: the run state was written by a newer gbu: %s has state version %d, "+
		"and this gbu reads up to %d; run a gbu at least as new as the one that wrote it\n",
		st.state, core.StateVersion+1, core.StateVersion)
	if code != ExitFailed || stdout != want {
		t.Errorf("status = %d\nstdout:\n%s\nwant:\n%s", code, stdout, want)
	}
}

func TestStatusUnreadableState(t *testing.T) {
	t.Parallel()
	st := newStatusTest(t, "")
	if err := os.MkdirAll(st.state, 0o700); err != nil { // a folder where the file belongs
		t.Fatal(err)
	}

	code, stdout, stderr := st.run(t, statusNow)

	if want := "gbu: read the run state: read " + st.state + ": is a directory\n"; code != ExitFailed || stdout != "" || stderr != want {
		t.Errorf("status = %d\nstdout:\n%s\nstderr:\n%s\nwant stderr:\n%s", code, stdout, stderr, want)
	}
}

func TestStatusUsage(t *testing.T) {
	t.Parallel()
	st := newStatusTest(t, "")

	code, stdout, stderr := st.run(t, statusNow, "extra")

	if want := "gbu: unexpected argument \"extra\"\nusage: gbu status [--config <path>]\n"; code != ExitUsage || stdout != "" || !bytes.HasPrefix([]byte(stderr), []byte(want)) {
		t.Errorf("status extra = %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
}
