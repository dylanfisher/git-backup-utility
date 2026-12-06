// Package systemd installs gbu's scheduled backup as a systemd user service and timer in
// ~/.config/systemd/user, enabled with systemctl --user (record 0012).
package systemd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/command"
)

// Unit file names. The service is named after gbu, so journalctl -u gbu finds its output.
const (
	service = "gbu.service"
	timer   = "gbu.timer"
)

const systemctl = "systemctl"

// recordPrefix starts the service's first line, a comment holding the job record.
const recordPrefix = "# gbu-job: "

var _ core.Scheduler = (*Scheduler)(nil)

// Scheduler is core.Scheduler for systemd user units.
type Scheduler struct {
	home string
	uid  int
	run  command.Runner
}

// New returns a Scheduler that writes units under home, an absolute path, for the user with
// uid, and runs systemctl and loginctl through r.
func New(home string, uid int, r command.Runner) *Scheduler {
	return &Scheduler{home: home, uid: uid, run: r}
}

// dir is the folder for the user's own units. It is fixed rather than taken from
// XDG_CONFIG_HOME, because systemd reads its own environment, not the shell's.
func (s *Scheduler) dir() string { return filepath.Join(s.home, ".config", "systemd", "user") }

func (s *Scheduler) path(unit string) string { return filepath.Join(s.dir(), unit) }

// Install writes both units, reloads systemd and enables the timer. The restart makes a timer
// that was already running pick up a changed schedule.
func (s *Scheduler) Install(ctx context.Context, job core.Job) error {
	if err := os.MkdirAll(s.dir(), 0o755); err != nil {
		return err
	}
	for unit, text := range units(job) {
		if err := os.WriteFile(s.path(unit), text, 0o644); err != nil {
			return err
		}
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", timer}, {"restart", timer}} {
		if err := s.systemctl(ctx, args...); err != nil {
			return err
		}
	}
	return nil
}

// Remove disables the timer, deletes both units and reloads systemd.
func (s *Scheduler) Remove(ctx context.Context) (bool, error) {
	_, err := os.Stat(s.path(timer))
	if errors.Is(err, fs.ErrNotExist) {
		return s.removeService(ctx)
	}
	if err != nil {
		return false, err
	}
	if err := s.systemctl(ctx, "disable", "--now", timer); err != nil {
		return false, err
	}
	if err := os.Remove(s.path(timer)); err != nil {
		return false, err
	}
	if _, err := s.removeService(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// removeService deletes the service unit, if there is one, and reloads systemd.
func (s *Scheduler) removeService(ctx context.Context) (bool, error) {
	err := os.Remove(s.path(service))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, s.systemctl(ctx, "daemon-reload")
}

// Status reads the job record from the service, checks both units against it, and asks systemd
// whether the timer is active. Both units must exist for the entry to count as installed.
func (s *Scheduler) Status(ctx context.Context) (core.ScheduleStatus, error) {
	st := core.ScheduleStatus{Where: s.path(timer), Log: "journalctl --user -u " + service, Installed: true}
	got := map[string][]byte{}
	for _, unit := range []string{service, timer} {
		b, err := os.ReadFile(s.path(unit))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			st.Installed = false
		case err != nil:
			return st, err
		}
		got[unit] = b
	}
	if st.Installed {
		first, _, _ := strings.Cut(string(got[service]), "\n")
		job, err := core.ParseJobRecord(strings.TrimPrefix(first, recordPrefix))
		want := units(job)
		if err == nil && bytes.Equal(got[service], want[service]) && bytes.Equal(got[timer], want[timer]) {
			st.Intact, st.Job = true, job
		}
	}
	// is-active exits 3 for an inactive or failed unit and 4 for an unknown one. Any other
	// failure, such as no user bus to talk to, is systemctl failing, not a stopped timer.
	_, err := s.run.Run(ctx, nil, systemctl, "--user", "is-active", "--quiet", timer)
	exit := (*command.ExitError)(nil)
	switch {
	case err == nil:
		st.Active = true
	case !errors.As(err, &exit) || exit.Code != 3 && exit.Code != 4:
		return st, err
	}
	if st.Installed {
		st.Note = s.lingerNote(ctx)
	}
	return st, nil
}

// lingerNote returns how to keep the timer running after the user logs out, unless lingering is
// already on. A user's systemd instance, and so the timer, stops at logout without it. When
// loginctl can't tell, the note says so rather than failing status over a hint.
func (s *Scheduler) lingerNote(ctx context.Context) string {
	const hint = "a systemd user timer runs only while you are logged in, unless lingering is on; " +
		"to run it after you log out too, run: loginctl enable-linger"
	out, err := s.run.Run(ctx, nil, "loginctl", "show-user", strconv.Itoa(s.uid), "--property=Linger", "--value")
	switch {
	case err != nil:
		return fmt.Sprintf("couldn't check lingering (%v); %s", err, hint)
	case strings.TrimSpace(string(out)) == "yes":
		return ""
	}
	return hint
}

func (s *Scheduler) systemctl(ctx context.Context, args ...string) error {
	_, err := s.run.Run(ctx, nil, systemctl, append([]string{"--user"}, args...)...)
	return err
}

// units returns the service and timer for job, by file name.
func units(job core.Job) map[string][]byte {
	var svc strings.Builder
	svc.WriteString(recordPrefix + core.JobRecord(job) + "\n")
	svc.WriteString("[Unit]\nDescription=gbu: back up git repos\n\n[Service]\nType=oneshot\n")
	for _, kv := range job.Env {
		fmt.Fprintf(&svc, "Environment=%s\n", quote(kv, false))
	}
	args := make([]string, len(job.Args))
	for i, a := range job.Args {
		args[i] = quote(a, true)
	}
	fmt.Fprintf(&svc, "ExecStart=%s\n", strings.Join(args, " "))

	var when string
	switch job.Every {
	case core.Hourly:
		when = fmt.Sprintf("*-*-* *:%02d:00", job.Minute)
	case core.Daily:
		when = fmt.Sprintf("*-*-* %02d:%02d:00", job.Hour, job.Minute)
	case core.Weekly:
		when = fmt.Sprintf("%s *-*-* %02d:%02d:00", core.WeeklyDay.String()[:3], job.Hour, job.Minute)
	default:
		panic(fmt.Sprintf("systemd: unknown schedule %d", job.Every))
	}
	// Persistent runs a time that was missed while the machine was off or asleep at the next
	// boot or wake.
	tmr := "[Unit]\nDescription=Run gbu on its schedule\n\n[Timer]\nOnCalendar=" + when +
		"\nPersistent=true\n\n[Install]\nWantedBy=timers.target\n"
	return map[string][]byte{service: []byte(svc.String()), timer: []byte(tmr)}
}

// quote returns s as one word of a unit file setting: double-quoted when it holds a space, a
// quote or a backslash, and with % doubled, since systemd expands %-specifiers in every setting.
// In ExecStart, inExec, $ is doubled too, since systemd expands $VAR there.
func quote(s string, inExec bool) string {
	s = strings.ReplaceAll(s, "%", "%%")
	if inExec {
		s = strings.ReplaceAll(s, "$", "$$")
	}
	if !strings.ContainsAny(s, " \t\"'\\") {
		return s
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}
