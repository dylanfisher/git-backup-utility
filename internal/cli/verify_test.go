package cli

import (
	"bytes"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/config"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
	"github.com/dylanfisher/git-backup-utility/internal/lib/lock"
)

// runVerify runs gbu verify with st's config and state folder.
func (st *statusTest) runVerify(t *testing.T) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	env := map[string]string{"XDG_STATE_HOME": filepath.Join(st.dir, "state"), "XDG_DATA_HOME": filepath.Join(st.dir, "data")}
	code = Main(t.Context(), Options{
		Args:   []string{"verify", "--config", st.config},
		Env:    config.Env{Home: filepath.Join(st.dir, "home"), Getenv: func(k string) string { return env[k] }},
		Stdout: &out, Stderr: &errOut,
		Build: func(config.Config, *git.Runner, *core.Credentials, *slog.Logger) ([]core.Source, []core.Destination) {
			return nil, nil
		},
		Credentials: func(config.Config, config.Env) *core.Credentials { return core.NewCredentials(nil) },
	})
	return code, out.String(), errOut.String()
}

func TestVerifyWithNoRunRecorded(t *testing.T) {
	t.Parallel()
	st := newStatusTest(t, "")
	code, stdout, _ := st.runVerify(t)
	if code != ExitFailed || !strings.HasPrefix(stdout, "verify failed: no run has been recorded") {
		t.Errorf("exit %d, stdout %q; want 1 and no run recorded", code, stdout)
	}
}

// Verify takes the run lock, so it never reads a cache a run is writing.
func TestVerifyWhileARunHoldsTheLock(t *testing.T) {
	t.Parallel()
	st := newStatusTest(t, "")
	st.writeState(t, core.State{LastRun: okRun(), Repos: map[string]*core.RepoState{}})
	l, err := lock.Acquire(filepath.Join(filepath.Dir(st.state), LockFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := l.Release(); err != nil {
			t.Error(err)
		}
	})
	code, _, stderr := st.runVerify(t)
	if code != ExitLocked || !strings.Contains(stderr, "lock") {
		t.Errorf("exit %d, stderr %q; want %d and the lock error", code, stderr, ExitLocked)
	}
}

func TestVerifyText(t *testing.T) {
	t.Parallel()
	r := core.VerifyReport{Repos: []core.RepoCheck{
		{Label: "h/o/a.git", Destinations: []core.DestCheck{{Name: "disk"}, {Name: "nas", Err: errors.New("refs differ:\nrefs/heads/main is x")}}},
		{Label: "h/o/b.git", Cache: errors.New("git fsck: exit status 2")},
	}}
	got, code := verifyText(r)
	want := "h/o/a.git: cache ok\n" +
		"h/o/a.git: destination disk ok\n" +
		"h/o/a.git: destination nas failed: refs differ:\n    refs/heads/main is x\n" +
		"h/o/b.git: cache failed: git fsck: exit status 2\n" +
		"verify failed: 2 of 4 copies failed\n"
	if got != want || code != ExitFailed {
		t.Errorf("verifyText = %d\n%s\nwant 1\n%s", code, got, want)
	}

	got, code = verifyText(core.VerifyReport{Repos: []core.RepoCheck{{Label: "h/o/a.git", Destinations: []core.DestCheck{{Name: "disk"}}}}})
	if code != ExitOK || !strings.HasSuffix(got, "verify ok: 2 copies of 1 repo passed\n") {
		t.Errorf("verifyText = %d\n%s", code, got)
	}

	got, code = verifyText(core.VerifyReport{Canceled: true})
	if code != ExitFailed || !strings.HasSuffix(got, "verify canceled: 0 of 0 copies failed before it stopped\n") {
		t.Errorf("verifyText = %d\n%s", code, got)
	}
}
