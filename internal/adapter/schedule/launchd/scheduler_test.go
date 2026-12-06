package launchd

import (
	"context"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/command/commandtest"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

const uid = 501

// job returns a job for every. Its paths hold characters XML escapes.
func job(every core.Every) core.Job {
	return core.Job{
		Every: every, Hour: 3, Minute: 7,
		Args:    []string{"/opt/gbu & co/gbu", "run", "--config", "/Users/u/.config/gbu/<config>.json"},
		Env:     []string{"PATH=/opt/homebrew/bin:/usr/bin:/bin", "XDG_STATE_HOME=/Users/u/state"},
		LogFile: "/Users/u/state/gbu/schedule.log",
	}
}

// golden compares got with testdata/name, or rewrites the file under -update.
func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("%s differs from %s; run go test -update if the change is intended\ngot:\n%s", name, path, got)
	}
}

// loadedWhen returns a Respond for the fake runner in which launchctl print finds the agent
// when loaded is set, and every other call succeeds.
func loadedWhen(loaded bool) func(commandtest.Call) ([]byte, error) {
	return func(c commandtest.Call) ([]byte, error) {
		if c.Args[1] == "print" && !loaded {
			return nil, commandtest.Exit(c, notLoaded, "Could not find service")
		}
		return nil, nil
	}
}

func plistPath(home string) string {
	return filepath.Join(home, "Library", "LaunchAgents", "com.github.dylanfisher.gbu.plist")
}

func TestInstallWritesThePlistAndLoadsIt(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		every  core.Every
		golden string
	}{
		{core.Hourly, "hourly.plist"},
		{core.Daily, "daily.plist"},
		{core.Weekly, "weekly.plist"},
	} {
		t.Run(tc.golden, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			r := &commandtest.Runner{Respond: loadedWhen(false)}

			if err := New(home, uid, r, &instantClock{}).Install(t.Context(), job(tc.every)); err != nil {
				t.Fatal(err)
			}

			got, err := os.ReadFile(plistPath(home))
			if err != nil {
				t.Fatal(err)
			}
			golden(t, tc.golden, got)
			want := []string{
				"launchctl print gui/501/com.github.dylanfisher.gbu",
				"launchctl bootstrap gui/501 " + plistPath(home),
			}
			if !reflect.DeepEqual(r.Lines(), want) {
				t.Errorf("calls = %q, want %q", r.Lines(), want)
			}
		})
	}
}

// launchctl bootstrap refuses a label that is already loaded, so a reinstall unloads first.
// bootout can return before launchd has unloaded the agent, and bootstrap then fails with
// "Input/output error", so Install waits for print to report it gone.
func TestInstallUnloadsALoadedAgentFirst(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	r := agent(true, 2)
	clk := &instantClock{}

	if err := New(home, uid, r, clk).Install(t.Context(), job(core.Daily)); err != nil {
		t.Fatal(err)
	}

	printCall := "launchctl print gui/501/com.github.dylanfisher.gbu"
	want := []string{
		printCall,
		"launchctl bootout gui/501/com.github.dylanfisher.gbu",
		printCall, printCall, printCall,
		"launchctl bootstrap gui/501 " + plistPath(home),
	}
	if !reflect.DeepEqual(r.Lines(), want) {
		t.Errorf("calls = %q, want %q", r.Lines(), want)
	}
	if got := clk.count(); got != 2 {
		t.Errorf("waits = %d, want one before each print that still found the agent", got)
	}
}

// An agent that never unloads fails Install after a bounded number of checks.
func TestInstallGivesUpOnAnAgentThatStaysLoaded(t *testing.T) {
	t.Parallel()
	r := agent(true, 1000)

	err := New(t.TempDir(), uid, r, &instantClock{}).Install(t.Context(), job(core.Daily))

	if err == nil || !strings.Contains(err.Error(), "still loaded") {
		t.Fatalf("Install error = %v, want that the agent is still loaded", err)
	}
	for _, l := range r.Lines() {
		if strings.Contains(l, "bootstrap") {
			t.Errorf("calls = %q, want no bootstrap", r.Lines())
		}
	}
}

// agent is launchd behind a fake runner. bootstrap loads the agent, failing as launchd does if
// it is loaded already, and bootout unloads it only after lag more prints have still found it,
// as a real bootout can finish after it returns.
func agent(loaded bool, lag int) *commandtest.Runner {
	var mu sync.Mutex
	pending := -1
	r := &commandtest.Runner{}
	r.Respond = func(c commandtest.Call) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		switch c.Args[1] {
		case "bootstrap":
			if loaded {
				return nil, commandtest.Exit(c, 5, "Bootstrap failed: 5: Input/output error")
			}
			loaded = true
		case "bootout":
			pending = lag
		case "print":
			switch {
			case pending == 0:
				loaded, pending = false, -1
			case pending > 0:
				pending--
			}
			if !loaded {
				return nil, commandtest.Exit(c, notLoaded, "Could not find service")
			}
		}
		return nil, nil
	}
	return r
}

// instantClock is a clock.Clock whose Sleep returns at once and is counted.
type instantClock struct {
	mu     sync.Mutex
	sleeps int
}

func (*instantClock) Now() time.Time { return time.Time{} }

func (c *instantClock) Sleep(ctx context.Context, _ time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sleeps++
	return ctx.Err()
}

func (c *instantClock) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sleeps
}

func TestInstallFailsWhenLaunchctlFails(t *testing.T) {
	t.Parallel()
	for _, step := range []string{"print", "bootstrap"} {
		t.Run(step, func(t *testing.T) {
			t.Parallel()
			r := &commandtest.Runner{Respond: func(c commandtest.Call) ([]byte, error) {
				switch c.Args[1] {
				case step:
					return nil, commandtest.Exit(c, 5, "Input/output error")
				case "print":
					return nil, commandtest.Exit(c, notLoaded, "")
				}
				return nil, nil
			}}

			err := New(t.TempDir(), uid, r, &instantClock{}).Install(t.Context(), job(core.Daily))

			if err == nil {
				t.Fatal("Install succeeded, want launchctl's error")
			}
		})
	}
}

func TestRemoveUnloadsAndDeletes(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	r := agent(false, 0)
	s := New(home, uid, r, &instantClock{})
	if err := s.Install(t.Context(), job(core.Daily)); err != nil {
		t.Fatal(err)
	}

	removed, err := s.Remove(t.Context())

	if err != nil || !removed {
		t.Fatalf("Remove = %v, %v; want true, nil", removed, err)
	}
	if _, err := os.Stat(plistPath(home)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Stat(plist) = %v, want it gone", err)
	}
	if got := r.Lines()[len(r.Lines())-1]; got != "launchctl bootout gui/501/com.github.dylanfisher.gbu" {
		t.Errorf("last call = %q, want bootout", got)
	}
}

func TestRemoveWithNothingInstalled(t *testing.T) {
	t.Parallel()
	r := &commandtest.Runner{Respond: loadedWhen(false)}

	removed, err := New(t.TempDir(), uid, r, &instantClock{}).Remove(t.Context())

	if err != nil || removed {
		t.Errorf("Remove = %v, %v; want false, nil", removed, err)
	}
	if len(r.Lines()) != 1 {
		t.Errorf("calls = %q, want only the print", r.Lines())
	}
}

// Status reads the installed job back from the plist's record. A plist edited by hand isn't
// intact, since what runs is no longer what gbu wrote.
func TestStatus(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	r := agent(false, 0)
	s := New(home, uid, r, &instantClock{})
	ctx := t.Context()

	before, err := s.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Install(ctx, job(core.Daily)); err != nil {
		t.Fatal(err)
	}
	installed, err := s.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	replaceIn(t, plistPath(home), "<integer>3</integer>", "<integer>4</integer>")
	edited, err := s.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}

	where := plistPath(home)
	want := job(core.Daily)
	for _, tc := range []struct {
		name      string
		got, want core.ScheduleStatus
	}{
		{"before install", before, core.ScheduleStatus{Where: where}},
		{"installed", installed, core.ScheduleStatus{Installed: true, Intact: true, Job: want, Active: true, Where: where, Log: want.LogFile}},
		{"edited by hand", edited, core.ScheduleStatus{Installed: true, Active: true, Where: where}},
	} {
		if !reflect.DeepEqual(tc.got, tc.want) {
			t.Errorf("%s: Status =\n%+v\nwant\n%+v", tc.name, tc.got, tc.want)
		}
	}
}

// replaceIn edits the file at path as a user would by hand.
func replaceIn(t *testing.T, path, old, replacement string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), old) {
		t.Fatalf("%s lacks %q", path, old)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(b), old, replacement, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}
