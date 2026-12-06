package cron

import (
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

// job returns a job for every. Its paths hold characters the shell and cron give a meaning to.
func job(every core.Every) core.Job {
	return core.Job{
		Every: every, Hour: 3, Minute: 7,
		Args:    []string{"/home/u/it's/gbu", "run", "--config", "/home/u/100%/config.json"},
		Env:     []string{"PATH=/home/u/bin:/usr/bin:/bin", "XDG_STATE_HOME=/home/u/state"},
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

// fakeCrontab is a crontab held in memory behind a fake runner. An empty table is one the user
// never made, which crontab -l reports as an error.
func fakeCrontab(table string) (*commandtest.Runner, *string) {
	r := &commandtest.Runner{}
	r.Respond = func(c commandtest.Call) ([]byte, error) {
		switch c.Line {
		case "crontab -l":
			if table == "" {
				return nil, commandtest.Exit(c, 1, "crontab: no crontab for u")
			}
			return []byte(table), nil
		case "crontab -":
			table = c.Stdin
			return nil, nil
		}
		return nil, commandtest.Exit(c, 1, "unexpected call")
	}
	return r, &table
}

// mine is a line of the user's own, which gbu keeps where it is.
const mine = "MAILTO=u@example.com\n0 * * * * /home/u/bin/mine\n"

func TestInstallAddsTheLineAndKeepsTheUsersOwn(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		every  core.Every
		golden string
	}{
		{core.Hourly, "hourly.crontab"},
		{core.Daily, "daily.crontab"},
		{core.Weekly, "weekly.crontab"},
	} {
		t.Run(tc.golden, func(t *testing.T) {
			t.Parallel()
			r, table := fakeCrontab(mine)

			if err := New(r).Install(t.Context(), job(tc.every)); err != nil {
				t.Fatal(err)
			}

			golden(t, tc.golden, []byte(*table))
		})
	}
}

// A second install replaces gbu's line rather than adding another, wherever the first is.
func TestInstallReplacesItsLine(t *testing.T) {
	t.Parallel()
	r, table := fakeCrontab("")
	s := New(r)
	ctx := t.Context()
	if err := s.Install(ctx, job(core.Hourly)); err != nil {
		t.Fatal(err)
	}
	*table += mine

	if err := s.Install(ctx, job(core.Daily)); err != nil {
		t.Fatal(err)
	}

	want := mine + strings.Join(block(job(core.Daily)), "\n") + "\n"
	if *table != want {
		t.Errorf("crontab =\n%s\nwant\n%s", *table, want)
	}
}

func TestInstallFailsWhenCrontabFails(t *testing.T) {
	t.Parallel()
	r := &commandtest.Runner{Respond: func(c commandtest.Call) ([]byte, error) {
		return nil, commandtest.Exit(c, 1, "crontab: permission denied")
	}}

	if err := New(r).Install(t.Context(), job(core.Daily)); err == nil {
		t.Fatal("Install succeeded, want crontab's error")
	}
	if got := r.Lines(); !reflect.DeepEqual(got, []string{"crontab -l"}) {
		t.Errorf("calls = %q, want no write after a failed read", got)
	}
}

func TestRemoveKeepsTheUsersOwnLines(t *testing.T) {
	t.Parallel()
	r, table := fakeCrontab(mine)
	s := New(r)
	if err := s.Install(t.Context(), job(core.Daily)); err != nil {
		t.Fatal(err)
	}

	removed, err := s.Remove(t.Context())

	if err != nil || !removed {
		t.Fatalf("Remove = %v, %v; want true, nil", removed, err)
	}
	if *table != mine {
		t.Errorf("crontab =\n%s\nwant\n%s", *table, mine)
	}
}

func TestRemoveWithNothingInstalledWritesNothing(t *testing.T) {
	t.Parallel()
	r, _ := fakeCrontab(mine)

	removed, err := New(r).Remove(t.Context())

	if err != nil || removed {
		t.Errorf("Remove = %v, %v; want false, nil", removed, err)
	}
	if got := r.Lines(); !reflect.DeepEqual(got, []string{"crontab -l"}) {
		t.Errorf("calls = %q, want only the read", got)
	}
}

// Status reads the installed job back from the marker line's record. A line edited by hand
// isn't intact, since what runs is no longer what gbu wrote.
func TestStatus(t *testing.T) {
	t.Parallel()
	r, table := fakeCrontab(mine)
	s := New(r)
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
	*table = strings.Replace(*table, "7 3 * * *", "7 4 * * *", 1)
	edited, err := s.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}

	where := "crontab"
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
