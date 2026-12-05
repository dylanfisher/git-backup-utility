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
	st, err := s.Status(ctx, job)
	if err != nil {
		return fail(o.Stderr, err)
	}
	when := describe(cfg.Schedule)
	var head string
	code = ExitFailed
	switch {
	case !st.Installed:
		head = fmt.Sprintf("%s: not installed; to install it, run:\n  %s", name, again)
	case !st.Current:
		head = fmt.Sprintf("%s: installed, but not as the config says (%s); to update it, run:\n  %s", name, when, again)
	case !st.Active:
		head = fmt.Sprintf("%s: installed, but not active; to load it again, run:\n  %s", name, again)
	default:
		head, code = fmt.Sprintf("%s: installed and active, %s", name, when), ExitOK
	}
	if action == install && code != ExitOK {
		return fail(o.Stderr, fmt.Errorf("installed %s, but %s reports it not active", st.Where, name))
	}
	return write(o.Stderr, o.Stdout, fmt.Sprintf("%s\nentry: %s\nlog: %s\n", head, st.Where, st.Log), code)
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
func describe(s config.Schedule) string {
	switch s.Every {
	case config.Hourly:
		return fmt.Sprintf("hourly at minute %02d", s.Minute)
	case config.Weekly:
		return fmt.Sprintf("weekly on %s at %02d:%02d", core.WeeklyDay, s.Hour, s.Minute)
	}
	return fmt.Sprintf("daily at %02d:%02d", s.Hour, s.Minute)
}
