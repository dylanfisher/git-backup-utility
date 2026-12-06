package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/config"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
)

// scheduleTest is a config file, a home folder, a folder holding a git, a gbu binary, and a
// fake scheduler.
type scheduleTest struct {
	dir, config, bin string
	env              map[string]string
	sched            *coretest.Scheduler
	picked           []string // the scheduler names asked for, in order
	exe              string
}

// newScheduleTest writes a valid config file with extra top-level keys after the required
// ones, such as `"schedule": "weekly",`.
func newScheduleTest(t *testing.T, extra string) *scheduleTest {
	t.Helper()
	dir := t.TempDir()
	st := &scheduleTest{
		dir: dir, config: filepath.Join(dir, "config.json"), bin: filepath.Join(dir, "bin"),
		sched: &coretest.Scheduler{}, exe: filepath.Join(dir, "gbu"),
	}
	src := `{"sources": [{"kind": "list", "name": "s", "repos": ["/r"]}],
		"destinations": [{"kind": "local", "name": "d", "path": "/d"}],` + extra + `}`
	if err := os.WriteFile(st.config, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(st.bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, exe := range []string{filepath.Join(st.bin, "git"), st.exe} {
		if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// A relative entry and a repeated one, which the scheduled PATH drops.
	st.env = map[string]string{
		"PATH":           "bin:" + st.bin + ":/usr/bin:" + st.bin,
		"XDG_STATE_HOME": filepath.Join(dir, "state"),
		"XDG_DATA_HOME":  "relative/data",
	}
	return st
}

// run runs gbu schedule with args and the --config of the test.
func (st *scheduleTest) run(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	o := Options{
		Args:   append(append([]string{"schedule"}, args...), "--config", st.config),
		Env:    config.Env{Home: filepath.Join(st.dir, "home"), Getenv: func(k string) string { return st.env[k] }},
		Stdout: &out, Stderr: &errOut,
		Scheduler: func(name, home string) core.Scheduler {
			st.picked = append(st.picked, name)
			if home != filepath.Join(st.dir, "home") {
				t.Errorf("Scheduler home = %q, want the home folder", home)
			}
			return st.sched
		},
		Executable: func() (string, error) { return st.exe, nil },
	}
	code = Main(t.Context(), o)
	return code, out.String(), errOut.String()
}

func TestScheduleInstall(t *testing.T) {
	t.Parallel()
	st := newScheduleTest(t, `"schedule": "weekly", "at": "04:05", "scheduler": "cron"`)

	code, stdout, stderr := st.run(t, "install")

	if code != ExitOK {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	state := filepath.Join(st.dir, "state", "gbu")
	want := core.Job{
		Every: core.Weekly, Hour: 4, Minute: 5,
		Args:    []string{st.exe, "run", "--config", st.config},
		Env:     []string{"PATH=" + st.bin + ":/usr/bin", "XDG_STATE_HOME=" + filepath.Join(st.dir, "state")},
		LogFile: filepath.Join(state, "schedule.log"),
	}
	if got, ok := st.sched.Job(); !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("installed job =\n%+v\nwant\n%+v", got, want)
	}
	if !reflect.DeepEqual(st.picked, []string{config.Cron}) {
		t.Errorf("schedulers picked = %q, want the config's", st.picked)
	}
	if info, err := os.Stat(state); err != nil || !info.IsDir() {
		t.Errorf("Stat(state folder) = %v, want the log's folder created", err)
	}
	for _, s := range []string{"cron", "weekly on Sunday at 04:05", coretest.SchedulerWhere, want.LogFile} {
		if !strings.Contains(stdout, s) {
			t.Errorf("stdout lacks %q:\n%s", s, stdout)
		}
	}
}

// A go run binary is deleted after it exits, so a schedule pointing at it would never run.
func TestScheduleInstallRefusesATemporaryBuild(t *testing.T) {
	t.Parallel()
	st := newScheduleTest(t, "")
	st.exe = "/var/folders/x/T/go-build123/b001/exe/gbu"

	code, _, stderr := st.run(t, "install")

	if code != ExitFailed || !strings.Contains(stderr, "temporary build") {
		t.Errorf("exit = %d, stderr = %q; want 1 and a message about the temporary build", code, stderr)
	}
	if _, ok := st.sched.Job(); ok {
		t.Error("a job was installed")
	}
}

// A newline would end a crontab line or start a new unit file directive, so a path with one
// could add a second, unintended entry. Any control character is refused before anything is
// written.
func TestScheduleInstallRefusesControlCharacters(t *testing.T) {
	t.Parallel()
	const injected = "x\n* * * * * touch /tmp/pwned"
	for name, change := range map[string]func(t *testing.T, st *scheduleTest){
		"config path": func(t *testing.T, st *scheduleTest) {
			dir := filepath.Join(st.dir, injected)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			moved := filepath.Join(dir, "config.json")
			if err := os.Rename(st.config, moved); err != nil {
				t.Fatal(err)
			}
			st.config = moved
		},
		"PATH entry": func(_ *testing.T, st *scheduleTest) {
			st.env["PATH"] = "/" + injected + ":" + st.bin
		},
		"XDG value": func(_ *testing.T, st *scheduleTest) {
			st.env["XDG_STATE_HOME"] = filepath.Join(st.dir, injected)
		},
		"tab": func(_ *testing.T, st *scheduleTest) {
			st.env["XDG_CONFIG_HOME"] = "/x\ty"
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			st := newScheduleTest(t, "")
			change(t, st)

			code, _, stderr := st.run(t, "install")

			if code != ExitFailed || !strings.Contains(stderr, "control character") {
				t.Errorf("exit = %d, stderr = %q; want 1 and a message about the control character", code, stderr)
			}
			if _, ok := st.sched.Job(); ok {
				t.Error("a job was installed")
			}
			if _, err := os.Stat(filepath.Join(st.dir, "state")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("Stat(state folder) = %v, want nothing created", err)
			}
		})
	}
}

func TestScheduleInstallNeedsGitOnPath(t *testing.T) {
	t.Parallel()
	st := newScheduleTest(t, "")
	st.env["PATH"] = "/nonexistent"

	code, _, stderr := st.run(t, "install")

	if code != ExitFailed || !strings.Contains(stderr, "git") {
		t.Errorf("exit = %d, stderr = %q; want 1 and a message about git", code, stderr)
	}
	if _, ok := st.sched.Job(); ok {
		t.Error("a job was installed")
	}
}

// Install checks its own work: an entry the OS didn't load is a failure.
func TestScheduleInstallFailsWhenNotActive(t *testing.T) {
	t.Parallel()
	st := newScheduleTest(t, "")
	st.sched.SetInactive()

	code, _, stderr := st.run(t, "install")

	if code != ExitFailed || !strings.Contains(stderr, "not active") {
		t.Errorf("exit = %d, stderr = %q; want 1 and that it isn't active", code, stderr)
	}
}

func TestScheduleInstallReportsTheSchedulersError(t *testing.T) {
	t.Parallel()
	st := newScheduleTest(t, "")
	st.sched.Fail(errors.New("launchctl exited with code 5"))

	code, _, stderr := st.run(t, "install")

	if code != ExitFailed || !strings.Contains(stderr, "code 5") {
		t.Errorf("exit = %d, stderr = %q; want 1 and the error", code, stderr)
	}
}

func TestScheduleInstallWithConfigErrors(t *testing.T) {
	t.Parallel()
	st := newScheduleTest(t, `"at": "25:00"`)

	code, _, stderr := st.run(t, "install")

	if code != ExitFailed || !strings.Contains(stderr, "at: want a time") || !strings.Contains(stderr, "nothing was installed") {
		t.Errorf("exit = %d, stderr = %q; want 1 and the config error", code, stderr)
	}
}

func TestScheduleStatus(t *testing.T) {
	t.Parallel()
	st := newScheduleTest(t, `"scheduler": "launchd"`)

	notInstalled, stdout, _ := st.run(t, "status")
	if notInstalled != ExitFailed || !strings.Contains(stdout, "not installed") {
		t.Errorf("before install: exit = %d, stdout = %q; want 1 and not installed", notInstalled, stdout)
	}
	if code, _, stderr := st.run(t, "install"); code != ExitOK {
		t.Fatalf("install: exit = %d\n%s", code, stderr)
	}
	ok, stdout, _ := st.run(t, "status")
	if ok != ExitOK || !strings.Contains(stdout, "launchd: installed and active, daily at 03:00") {
		t.Errorf("after install: exit = %d, stdout = %q; want 0 and installed and active", ok, stdout)
	}

	// The config changes after the install: status says to install again.
	if err := os.WriteFile(st.config, []byte(`{"sources": [{"kind": "list", "name": "s", "repos": ["/r"]}],
		"destinations": [{"kind": "local", "name": "d", "path": "/d"}], "scheduler": "launchd", "schedule": "hourly", "at": "00:30"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	stale, stdout, _ := st.run(t, "status")
	for _, s := range []string{"installed for daily at 03:00", "the config says hourly at minute 30", "gbu schedule install --config"} {
		if stale != ExitFailed || !strings.Contains(stdout, s) {
			t.Errorf("after a config change: exit = %d, stdout = %q; want 1 and %q", stale, stdout, s)
		}
	}
}

// status run from another shell, such as an IDE's or one with a different PATH, isn't a config
// change: the installed entry still runs, so it exits 0 and notes the difference.
func TestScheduleStatusFromAShellWithAnotherPath(t *testing.T) {
	t.Parallel()
	st := newScheduleTest(t, "")
	if code, _, stderr := st.run(t, "install"); code != ExitOK {
		t.Fatalf("install: exit = %d\n%s", code, stderr)
	}
	st.env["PATH"] = "/usr/bin"
	delete(st.env, "XDG_STATE_HOME")

	code, stdout, _ := st.run(t, "status")

	if code != ExitOK || !strings.Contains(stdout, "installed and active, daily at 03:00") {
		t.Errorf("exit = %d, stdout = %q; want 0 and installed and active", code, stdout)
	}
	for _, s := range []string{"note:", "PATH", "XDG_STATE_HOME", "log file (installed: ", filepath.Join(st.dir, "state", "gbu", "schedule.log")} {
		if !strings.Contains(stdout, s) {
			t.Errorf("stdout lacks %q:\n%s", s, stdout)
		}
	}
	if strings.Contains(stdout, "the config says") {
		t.Errorf("stdout blames the config:\n%s", stdout)
	}
}

// A gbu binary moved or deleted after the install: another binary is a note, a missing one a
// schedule that can't run.
func TestScheduleStatusOfAMovedBinary(t *testing.T) {
	t.Parallel()
	st := newScheduleTest(t, "")
	installed := st.exe
	if code, _, stderr := st.run(t, "install"); code != ExitOK {
		t.Fatalf("install: exit = %d\n%s", code, stderr)
	}
	st.exe = filepath.Join(st.bin, "git") // any file that exists

	other, stdout, _ := st.run(t, "status")
	if other != ExitOK || !strings.Contains(stdout, "note:") || !strings.Contains(stdout, installed) {
		t.Errorf("another binary: exit = %d, stdout = %q; want 0 and a note naming the installed one", other, stdout)
	}
	if err := os.Remove(installed); err != nil {
		t.Fatal(err)
	}
	gone, stdout, _ := st.run(t, "status")
	if gone != ExitFailed || !strings.Contains(stdout, "doesn't exist") {
		t.Errorf("binary gone: exit = %d, stdout = %q; want 1 and that it doesn't exist", gone, stdout)
	}
}

// An entry edited by hand is reported as such, since what runs is no longer what gbu wrote.
func TestScheduleStatusOfAnEditedEntry(t *testing.T) {
	t.Parallel()
	st := newScheduleTest(t, "")
	if code, _, stderr := st.run(t, "install"); code != ExitOK {
		t.Fatalf("install: exit = %d\n%s", code, stderr)
	}
	st.sched.SetEdited()

	code, stdout, _ := st.run(t, "status")

	if code != ExitFailed || !strings.Contains(stdout, "changed since gbu wrote it") {
		t.Errorf("exit = %d, stdout = %q; want 1 and that it was changed", code, stdout)
	}
}

func TestScheduleStatusOfAnInactiveEntry(t *testing.T) {
	t.Parallel()
	st := newScheduleTest(t, "")
	if code, _, stderr := st.run(t, "install"); code != ExitOK {
		t.Fatalf("install: exit = %d\n%s", code, stderr)
	}
	st.sched.SetInactive()

	code, stdout, _ := st.run(t, "status")

	if code != ExitFailed || !strings.Contains(stdout, "not active") {
		t.Errorf("exit = %d, stdout = %q; want 1 and not active", code, stdout)
	}
}

func TestScheduleRemove(t *testing.T) {
	t.Parallel()
	st := newScheduleTest(t, "")
	if code, _, stderr := st.run(t, "install"); code != ExitOK {
		t.Fatalf("install: exit = %d\n%s", code, stderr)
	}

	removed, stdout, _ := st.run(t, "remove")
	if removed != ExitOK || !strings.Contains(stdout, "Removed") {
		t.Errorf("remove: exit = %d, stdout = %q; want 0 and Removed", removed, stdout)
	}
	if _, ok := st.sched.Job(); ok {
		t.Error("the job is still installed")
	}
	again, stdout, _ := st.run(t, "remove")
	if again != ExitOK || !strings.Contains(stdout, "No ") {
		t.Errorf("second remove: exit = %d, stdout = %q; want 0 and that there was none", again, stdout)
	}
}

func TestScheduleUsage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		args     []string
		code     int
		inStdout bool
	}{
		{nil, ExitUsage, false},
		{[]string{"frob"}, ExitUsage, false},
		{[]string{"install", "extra"}, ExitUsage, false},
		{[]string{"-h"}, ExitOK, true},
		{[]string{"install", "-h"}, ExitOK, true},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			o := Options{Args: append([]string{"schedule"}, tc.args...), Stdout: &stdout, Stderr: &stderr}

			code := Main(t.Context(), o)

			out := stderr.String()
			if tc.inStdout {
				out = stdout.String()
			}
			if code != tc.code || !strings.Contains(out, "usage: gbu schedule install|remove|status") {
				t.Errorf("exit = %d, output = %q; want %d and the usage", code, out, tc.code)
			}
		})
	}
}

func TestDefaultScheduler(t *testing.T) {
	t.Parallel()
	for goos, want := range map[string]string{"darwin": config.Launchd, "linux": config.Systemd} {
		if got, err := defaultScheduler(goos); got != want || err != nil {
			t.Errorf("defaultScheduler(%q) = %q, %v; want %q", goos, got, err, want)
		}
	}
	if _, err := defaultScheduler("plan9"); err == nil || !strings.Contains(err.Error(), `"scheduler"`) {
		t.Errorf("defaultScheduler(plan9) error = %v, want one that names the scheduler key", err)
	}
}
