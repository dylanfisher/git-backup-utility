package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"

	"github.com/dylanfisher/git-backup-utility/internal/config"
	"github.com/dylanfisher/git-backup-utility/internal/core"
)

// LogFile is the name of the scheduled run's log in the state folder (record 0012).
const LogFile = "schedule.log"

const scheduleSynopsis = "schedule install|remove|status [--config <path>]"

// The actions of gbu schedule.
const (
	install = "install"
	remove  = "remove"
	status  = "status"
)

// runSchedule installs, removes or checks the OS scheduler's entry that runs "gbu run" on the
// config's schedule (record 0012).
func runSchedule(ctx context.Context, o Options, args []string) int {
	flags := flag.NewFlagSet("schedule", flag.ContinueOnError)
	cfgFlag := configFlag(flags)
	action := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	if code, ok := parse(o, flags, scheduleSynopsis, args); !ok {
		return code
	}
	if !slices.Contains([]string{install, remove, status}, action) {
		var b strings.Builder
		if action == "" {
			b.WriteString("gbu: schedule needs install, remove or status\n")
		} else {
			fmt.Fprintf(&b, "gbu: unknown schedule action %q\n", action)
		}
		fmt.Fprintf(&b, "usage: gbu %s\n", scheduleSynopsis)
		flags.SetOutput(&b)
		flags.PrintDefaults()
		return write(o.Stderr, o.Stderr, b.String(), ExitUsage)
	}

	path, err := configPath(*cfgFlag, o.Env)
	if err != nil {
		return fail(o.Stderr, err)
	}
	cfg, code, ok := loadConfig(o, path, "nothing was "+map[string]string{
		install: "installed", remove: "removed", status: "checked",
	}[action])
	if !ok {
		return code
	}
	if !filepath.IsAbs(o.Env.Home) {
		return fail(o.Stderr, errors.New("the home folder is unknown or not an absolute path; set HOME"))
	}
	name := cfg.Schedule.Scheduler
	if name == "" {
		if name, err = defaultScheduler(runtime.GOOS); err != nil {
			return fail(o.Stderr, err)
		}
	}
	s := o.Scheduler(name, o.Env.Home)
	if action == remove {
		removed, err := s.Remove(ctx)
		if err != nil {
			return fail(o.Stderr, err)
		}
		if !removed {
			return write(o.Stderr, o.Stdout, fmt.Sprintf("No %s schedule was installed.\n", name), ExitOK)
		}
		return write(o.Stderr, o.Stdout, fmt.Sprintf("Removed the %s schedule.\n", name), ExitOK)
	}

	job, err := scheduleJob(o, path, cfg.Schedule)
	if err != nil {
		return fail(o.Stderr, err)
	}
	again := "gbu schedule install"
	if *cfgFlag != "" {
		again += " --config " + shellQuote(path)
	}
	if action == install {
		if err := checkInstallable(job, o.Env); err != nil {
			return fail(o.Stderr, err)
		}
		// The log holds repo names, so its folder is the user's alone, as the state folder is
		// for a run.
		if err := os.MkdirAll(filepath.Dir(job.LogFile), 0o700); err != nil {
			return fail(o.Stderr, err)
		}
		if err := s.Install(ctx, job); err != nil {
			return fail(o.Stderr, err)
		}
	}
	st, err := s.Status(ctx)
	if err != nil {
		return fail(o.Stderr, err)
	}
	if action == install && (!st.Installed || !st.Intact || !st.Active) {
		return fail(o.Stderr, fmt.Errorf("installed %s, but %s reports it not active", st.Where, name))
	}
	text, code := statusReport(name, again, st, job)
	return write(o.Stderr, o.Stdout, text, code)
}

// statusReport describes what is installed, compared with job, the job install would write
// from this config and this shell. A difference in what the config decides (the schedule and
// the config file) or an entry that can't run exits 1. A difference in what the shell decides
// (the PATH, the XDG variables and so the log file, the gbu binary) is only a note: status is
// often run from another shell than install was, and the installed entry still runs (record
// 0012).
func statusReport(name, again string, st core.ScheduleStatus, job core.Job) (string, int) {
	installed := st.Job
	var head string
	code := ExitFailed
	switch {
	case !st.Installed:
		head = fmt.Sprintf("%s: not installed; to install it, run:\n  %s", name, again)
	case !st.Intact || len(installed.Args) == 0:
		head = fmt.Sprintf("%s: installed, but changed since gbu wrote it; to write it again, run:\n  %s", name, again)
	case describe(installed) != describe(job):
		head = fmt.Sprintf("%s: installed for %s, but the config says %s; to update it, run:\n  %s",
			name, describe(installed), describe(job), again)
	case !slices.Equal(installed.Args[1:], job.Args[1:]):
		head = fmt.Sprintf("%s: installed to run %q, not %q; to switch it, run:\n  %s",
			name, strings.Join(installed.Args[1:], " "), strings.Join(job.Args[1:], " "), again)
	case !exists(installed.Args[0]):
		head = fmt.Sprintf("%s: installed, but its gbu binary %s doesn't exist; to use this one, run:\n  %s",
			name, installed.Args[0], again)
	case !st.Active:
		head = fmt.Sprintf("%s: installed, but not active; to load it again, run:\n  %s", name, again)
	default:
		head, code = fmt.Sprintf("%s: installed and active, %s", name, describe(installed)), ExitOK
	}
	text := fmt.Sprintf("%s\nentry: %s\n", head, st.Where)
	if st.Log != "" {
		text += "log: " + st.Log + "\n"
	}
	if code == ExitOK {
		if diffs := shellDiffs(installed, job); len(diffs) > 0 {
			text += fmt.Sprintf("note: this shell has a different %s than the install had; the scheduled run "+
				"uses the installed ones. To give it this shell's, run:\n  %s\n", strings.Join(diffs, ", "), again)
		}
	}
	if st.Note != "" {
		text += "note: " + st.Note + "\n"
	}
	return text, code
}

// shellDiffs names what the shell decides that differs between the installed job and job.
func shellDiffs(installed, job core.Job) []string {
	var diffs []string
	if installed.Args[0] != job.Args[0] {
		diffs = append(diffs, fmt.Sprintf("gbu binary (installed: %s)", installed.Args[0]))
	}
	vars := func(env []string) map[string]string {
		m := map[string]string{}
		for _, kv := range env {
			k, v, _ := strings.Cut(kv, "=")
			m[k] = v
		}
		return m
	}
	was, now := vars(installed.Env), vars(job.Env)
	var names []string
	for k := range was {
		names = append(names, k)
	}
	for k := range now {
		if _, ok := was[k]; !ok {
			names = append(names, k)
		}
	}
	slices.Sort(names)
	for _, k := range names {
		if was[k] != now[k] {
			diffs = append(diffs, k)
		}
	}
	if installed.LogFile != job.LogFile {
		diffs = append(diffs, fmt.Sprintf("log file (installed: %s)", installed.LogFile))
	}
	return diffs
}

// exists reports whether a file is at path.
func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// defaultScheduler returns the scheduler for an OS, for a config without "scheduler".
func defaultScheduler(goos string) (string, error) {
	switch goos {
	case "darwin":
		return config.Launchd, nil
	case "linux":
		return config.Systemd, nil
	}
	return "", fmt.Errorf("gbu has no default scheduler on %s; set \"scheduler\" in the config", goos)
}

// scheduleJob returns the job that runs this gbu with the config at path on schedule. The job
// gets the PATH and XDG variables of this shell, so the scheduled run finds the same git and
// folders. Relative PATH entries are dropped: the scheduled run starts in another folder.
func scheduleJob(o Options, path string, schedule config.Schedule) (core.Job, error) {
	exe, err := o.Executable()
	if err != nil {
		return core.Job{}, fmt.Errorf("find the gbu binary: %w", err)
	}
	state, err := config.StateDir(o.Env)
	if err != nil {
		return core.Job{}, err
	}
	var dirs []string
	for _, d := range filepath.SplitList(o.Env.Getenv("PATH")) {
		if filepath.IsAbs(d) && !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	env := []string{"PATH=" + strings.Join(dirs, string(filepath.ListSeparator))}
	for _, v := range config.XDGVars {
		if val := o.Env.Getenv(v); filepath.IsAbs(val) {
			env = append(env, v+"="+val)
		}
	}
	every := map[config.Every]core.Every{config.Hourly: core.Hourly, config.Daily: core.Daily, config.Weekly: core.Weekly}
	return core.Job{
		Every:   every[schedule.Every],
		Hour:    schedule.Hour,
		Minute:  schedule.Minute,
		Args:    []string{exe, "run", "--config", path},
		Env:     env,
		LogFile: filepath.Join(state, LogFile),
	}, nil
}

// checkInstallable fails for a job that could never run: one whose gbu is a temporary go run
// build, deleted when it exits, or whose PATH has no git. It also refuses a control character in
// any word of the job: a newline ends a crontab line or starts a new unit file directive, so a
// path holding one could add an entry of its own (record 0012).
func checkInstallable(job core.Job, env config.Env) error {
	for _, w := range slices.Concat(job.Args, job.Env, []string{job.LogFile}) {
		if strings.IndexFunc(w, unicode.IsControl) >= 0 {
			return fmt.Errorf("%q holds a control character, which a scheduler entry can't hold; use a path without one", w)
		}
	}
	if strings.Contains(job.Args[0], string(filepath.Separator)+"go-build") {
		return fmt.Errorf("gbu is running from a temporary build (%s); install it with go install or a release, and run that gbu", job.Args[0])
	}
	for _, d := range filepath.SplitList(strings.TrimPrefix(job.Env[0], "PATH=")) {
		if info, err := os.Stat(filepath.Join(d, "git")); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			return nil
		}
	}
	return fmt.Errorf("no git on PATH (%s); the scheduled run gets this PATH, so put git on it first", env.Getenv("PATH"))
}

// describe returns a schedule in words, such as "daily at 03:00".
func describe(s core.Job) string {
	switch s.Every {
	case core.Hourly:
		return fmt.Sprintf("hourly at minute %02d", s.Minute)
	case core.Weekly:
		return fmt.Sprintf("weekly on %s at %02d:%02d", core.WeeklyDay, s.Hour, s.Minute)
	}
	return fmt.Sprintf("daily at %02d:%02d", s.Hour, s.Minute)
}
