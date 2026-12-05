package systemd

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/command/commandtest"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// job returns a job for every. Its paths hold characters systemd gives a meaning to.
func job(every core.Every) core.Job {
	return core.Job{
		Every: every, Hour: 3, Minute: 7,
		Args:    []string{"/home/u/my bin/gbu", "run", "--config", `/home/u/100%/$HOME/"q"\.json`},
		Env:     []string{"PATH=/home/u/my bin:/usr/bin:/bin", "XDG_STATE_HOME=/home/u/state"},
		LogFile: "/home/u/state/gbu/schedule.log",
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

func read(t *testing.T, home, unit string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(home, ".config", "systemd", "user", unit))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// inactive answers systemctl is-active as for a timer that isn't running.
func inactive(c commandtest.Call) ([]byte, error) {
	if c.Args[2] == "is-active" {
		return nil, commandtest.Exit(c, 3, "")
	}
	return nil, nil
}

func TestInstallWritesTheUnitsAndEnablesTheTimer(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		every core.Every
		name  string
	}{
		{core.Hourly, "hourly"},
		{core.Daily, "daily"},
		{core.Weekly, "weekly"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			r := &commandtest.Runner{}

			if err := New(home, r).Install(t.Context(), job(tc.every)); err != nil {
				t.Fatal(err)
			}

			golden(t, "gbu.service", read(t, home, "gbu.service"))
			golden(t, tc.name+".timer", read(t, home, "gbu.timer"))
			want := []string{
				"systemctl --user daemon-reload",
				"systemctl --user enable gbu.timer",
				"systemctl --user restart gbu.timer",
			}
			if !reflect.DeepEqual(r.Lines(), want) {
				t.Errorf("calls = %q, want %q", r.Lines(), want)
			}
		})
	}
}

func TestInstallFailsWhenSystemctlFails(t *testing.T) {
	t.Parallel()
	r := &commandtest.Runner{Respond: func(c commandtest.Call) ([]byte, error) {
		return nil, commandtest.Exit(c, 1, "Failed to connect to bus")
	}}

	err := New(t.TempDir(), r).Install(t.Context(), job(core.Daily))

	if err == nil {
		t.Fatal("Install succeeded, want systemctl's error")
	}
}

func TestRemoveDisablesAndDeletes(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	r := &commandtest.Runner{}
	s := New(home, r)
	if err := s.Install(t.Context(), job(core.Daily)); err != nil {
		t.Fatal(err)
	}

	removed, err := s.Remove(t.Context())

	if err != nil || !removed {
		t.Fatalf("Remove = %v, %v; want true, nil", removed, err)
	}
	for _, unit := range []string{"gbu.service", "gbu.timer"} {
		if _, err := os.Stat(filepath.Join(home, ".config", "systemd", "user", unit)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Stat(%s) = %v, want it gone", unit, err)
		}
	}
	want := []string{"systemctl --user disable --now gbu.timer", "systemctl --user daemon-reload"}
	if got := r.Lines()[3:]; !reflect.DeepEqual(got, want) {
		t.Errorf("calls after install = %q, want %q", got, want)
	}
}

func TestRemoveWithNothingInstalled(t *testing.T) {
	t.Parallel()
	r := &commandtest.Runner{}

	removed, err := New(t.TempDir(), r).Remove(t.Context())

	if err != nil || removed {
		t.Errorf("Remove = %v, %v; want false, nil", removed, err)
	}
	if len(r.Lines()) != 0 {
		t.Errorf("calls = %q, want none", r.Lines())
	}
}

func TestStatus(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	active := &commandtest.Runner{}
	s := New(home, active)
	ctx := t.Context()

	before, err := New(home, &commandtest.Runner{Respond: inactive}).Status(ctx, job(core.Daily))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Install(ctx, job(core.Daily)); err != nil {
		t.Fatal(err)
	}
	same, err := s.Status(ctx, job(core.Daily))
	if err != nil {
		t.Fatal(err)
	}
	changed, err := s.Status(ctx, job(core.Hourly))
	if err != nil {
		t.Fatal(err)
	}

	where := filepath.Join(home, ".config", "systemd", "user", "gbu.timer")
	log := "journalctl --user -u gbu.service"
	for _, tc := range []struct {
		name      string
		got, want core.ScheduleStatus
	}{
		{"before install", before, core.ScheduleStatus{Where: where, Log: log}},
		{"same job", same, core.ScheduleStatus{Installed: true, Current: true, Active: true, Where: where, Log: log}},
		{"changed job", changed, core.ScheduleStatus{Installed: true, Active: true, Where: where, Log: log}},
	} {
		if tc.got != tc.want {
			t.Errorf("%s: Status = %+v, want %+v", tc.name, tc.got, tc.want)
		}
	}
}
