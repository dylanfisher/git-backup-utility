package cli

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/config"
	"github.com/dylanfisher/git-backup-utility/internal/core"
)

func TestHookEnvOfAFailedRun(t *testing.T) {
	t.Parallel()
	s := core.Summary{
		Started:  t0,
		Finished: t0.Add(90 * time.Second),
		Sources:  []core.SourceResult{{Name: "mine", Listed: 4}, {Name: "gh", Err: errors.New("list: 503")}},
		Repos: []core.RepoResult{
			{Repo: repo("a"), Status: core.StatusOK, Archived: []core.ArchivedRef{{Ref: "refs/heads/x"}}, Destinations: []core.DestResult{
				{Name: "disk", Status: core.StatusOK}, {Name: "nas", Status: core.StatusFailed, Err: errors.New("push")},
			}},
			{Repo: repo("b"), Status: core.StatusFailed, Err: errors.New("fetch")},
			{Repo: repo("c"), Status: core.StatusOK},
			{Repo: repo("d"), Status: core.StatusSkipped},
		},
	}

	got := runHookEnv(s)

	want := []string{
		"GBU_OUTCOME=failed",
		"GBU_STARTED=2026-12-05T09:00:00Z",
		"GBU_FINISHED=2026-12-05T09:01:30Z",
		"GBU_REPOS=4",
		"GBU_REPOS_OK=2",
		"GBU_REPOS_FAILED=1",
		"GBU_REPOS_SKIPPED=1",
		"GBU_DESTINATIONS_FAILED=1",
		"GBU_SOURCES_FAILED=1",
		"GBU_REFS_ARCHIVED=1",
		"GBU_FAILED_REPOS=github.com/me/a.git\ngithub.com/me/b.git",
		"GBU_SUMMARY=run failed: 4 repos, 2 ok, 1 failed, 1 skipped, 1 destination update failed, 1 source failed to list, 1 ref archived, in 1m30s",
	}
	if !slices.Equal(got, want) {
		t.Errorf("env =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if strings.Contains(strings.Join(got, "\n"), "secret") {
		t.Errorf("env holds a clone URL's password:\n%s", strings.Join(got, "\n"))
	}
}

func TestHookEnvOfACanceledRun(t *testing.T) {
	t.Parallel()
	got := runHookEnv(core.Summary{Started: t0, Finished: t0, Canceled: true})

	if !slices.Contains(got, "GBU_OUTCOME=canceled") || !slices.Contains(got, "GBU_FAILED_REPOS=") {
		t.Errorf("env = %q, want the canceled outcome and no failed repos", got)
	}
}

func TestHookEnvListsAtMostTwentyFailedRepos(t *testing.T) {
	t.Parallel()
	s := core.Summary{Started: t0, Finished: t0}
	for i := range 23 {
		s.Repos = append(s.Repos, core.RepoResult{Repo: repo(fmt.Sprint(i)), Status: core.StatusFailed})
	}

	got := runHookEnv(s)

	i := slices.IndexFunc(got, func(kv string) bool { return strings.HasPrefix(kv, "GBU_FAILED_REPOS=") })
	lines := strings.Split(strings.TrimPrefix(got[i], "GBU_FAILED_REPOS="), "\n")
	if len(lines) != maxHookRepos+1 || lines[0] != "github.com/me/0.git" || lines[maxHookRepos] != "and 3 more" {
		t.Errorf("GBU_FAILED_REPOS has %d lines, first %q, last %q; want %d names and %q",
			len(lines), lines[0], lines[len(lines)-1], maxHookRepos, "and 3 more")
	}
}

func TestHookEnvOfARunThatStoppedEarly(t *testing.T) {
	t.Parallel()
	err := errors.New(`credential "gh": command "op read x" failed: exit status 1: not signed in` + "\nsecond line")

	got := stoppedHookEnv(t0, t0.Add(time.Second), err)

	for _, want := range []string{
		"GBU_OUTCOME=failed",
		"GBU_FINISHED=2026-12-05T09:00:01Z",
		"GBU_REPOS=0",
		"GBU_FAILED_REPOS=",
		`GBU_SUMMARY=run failed: credential "gh": command "op read x" failed: exit status 1: not signed in`,
	} {
		if !slices.Contains(got, want) {
			t.Errorf("env = %q, want it to hold %q", got, want)
		}
	}
}

// exec refuses an environment holding a NUL byte, which would keep the hook from starting.
func TestHookEnvHoldsNoNULByte(t *testing.T) {
	t.Parallel()
	failed := core.Summary{Started: t0, Finished: t0, Repos: []core.RepoResult{
		{Repo: core.Repo{Host: "h", Owner: "o", Name: "a\x00b"}, Status: core.StatusFailed},
	}}
	for name, env := range map[string][]string{
		"stopped": stoppedHookEnv(t0, t0, errors.New("bad\x00value")),
		"run":     runHookEnv(failed),
	} {
		for _, kv := range env {
			if strings.Contains(kv, "\x00") {
				t.Errorf("%s: %q holds a NUL byte", name, kv)
			}
		}
	}
}

func TestHookIsPickedByOutcome(t *testing.T) {
	t.Parallel()
	hooks := config.Hooks{OnFailure: "f", OnSuccess: "s"}
	for outcome, want := range map[string]string{outcomeOK: "s", outcomeFailed: "f", outcomeCanceled: "f"} {
		if h, ok := pickHook(hooks, outcome); !ok || h.command != want {
			t.Errorf("pickHook(%s) = %+v, %v; want %q", outcome, h, ok, want)
		}
	}
	if h, ok := pickHook(config.Hooks{OnFailure: "f"}, outcomeOK); ok {
		t.Errorf("pickHook with no on_success = %+v, want none", h)
	}
}

// The hook gets gbu's environment and the GBU_* variables, without the variables that
// credentials of kind env read, and its output goes to the log stream.
func TestHookRunsWithTheRunsEnvironment(t *testing.T) {
	t.Setenv("GBU_TEST_TOKEN", "tok-123")
	t.Setenv("GBU_TEST_KEPT", "kept")
	out := filepath.Join(t.TempDir(), "env")
	h := hook{name: "on_success", command: "env > " + out + "; echo said hello", timeout: time.Minute}
	cfg := config.Config{Credentials: []config.Credential{{Name: "gh", Settings: config.EnvCredential{Variable: "GBU_TEST_TOKEN"}}}}
	var stderr bytes.Buffer

	h.run(t.Context(), hookEnv(cfg, []string{"GBU_OUTCOME=ok"}), &stderr, slog.New(slog.NewTextHandler(&stderr, nil)))

	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	env := strings.Split(string(b), "\n")
	if !slices.Contains(env, "GBU_OUTCOME=ok") || !slices.Contains(env, "GBU_TEST_KEPT=kept") {
		t.Errorf("hook env lacks GBU_OUTCOME or gbu's own variables:\n%s", b)
	}
	if strings.Contains(string(b), "tok-123") {
		t.Errorf("hook env holds an env credential's secret:\n%s", b)
	}
	if !strings.Contains(stderr.String(), "said hello") {
		t.Errorf("stderr lacks the hook's output:\n%s", stderr.String())
	}
}

func TestFailingHookIsLogged(t *testing.T) {
	t.Parallel()
	h := hook{name: "on_failure", command: "echo oops >&2; exit 3", timeout: time.Minute}
	var stderr bytes.Buffer

	h.run(t.Context(), nil, &stderr, slog.New(slog.NewTextHandler(&stderr, nil)))

	for _, want := range []string{"oops", "level=ERROR", "hook=on_failure", "exit status 3"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr lacks %q:\n%s", want, stderr.String())
		}
	}
}

func TestHungHookTimesOut(t *testing.T) {
	t.Parallel()
	h := hook{name: "on_success", command: "sleep 30 & wait", timeout: 50 * time.Millisecond}
	var stderr bytes.Buffer

	start := time.Now()
	h.run(t.Context(), nil, &stderr, slog.New(slog.NewTextHandler(&stderr, nil)))

	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("hook took %v after a 50ms timeout", took)
	}
	if !strings.Contains(stderr.String(), "timed out after 50ms") {
		t.Errorf("stderr lacks the timeout:\n%s", stderr.String())
	}
}
