package launchd

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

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

			if err := New(home, uid, r).Install(t.Context(), job(tc.every)); err != nil {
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
func TestInstallUnloadsALoadedAgentFirst(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	r := &commandtest.Runner{Respond: loadedWhen(true)}

	if err := New(home, uid, r).Install(t.Context(), job(core.Daily)); err != nil {
		t.Fatal(err)
	}

	want := []string{
		"launchctl print gui/501/com.github.dylanfisher.gbu",
		"launchctl bootout gui/501/com.github.dylanfisher.gbu",
		"launchctl bootstrap gui/501 " + plistPath(home),
	}
	if !reflect.DeepEqual(r.Lines(), want) {
		t.Errorf("calls = %q, want %q", r.Lines(), want)
	}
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

			err := New(t.TempDir(), uid, r).Install(t.Context(), job(core.Daily))

			if err == nil {
				t.Fatal("Install succeeded, want launchctl's error")
			}
		})
	}
}

func TestRemoveUnloadsAndDeletes(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	r := &commandtest.Runner{Respond: loadedWhen(true)}
	s := New(home, uid, r)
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

	removed, err := New(t.TempDir(), uid, r).Remove(t.Context())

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
	r := &commandtest.Runner{Respond: loadedWhen(true)}
	s := New(home, uid, r)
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
		{"before install", before, core.ScheduleStatus{Active: true, Where: where}},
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
