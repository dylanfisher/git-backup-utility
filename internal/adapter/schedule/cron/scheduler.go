// Package cron installs gbu's scheduled backup as a line in the user's crontab, read and
// written with the crontab command. The user's other lines are kept as they are (record 0012).
package cron

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/command"
)

// marker starts the comment line above gbu's crontab line, which is how gbu finds the line
// again. The job record follows it on the same line.
const marker = `# gbu: scheduled backup, written by "gbu schedule install"; "gbu schedule remove" deletes it; job `

const crontab = "crontab"

var _ core.Scheduler = (*Scheduler)(nil)

// Scheduler is core.Scheduler for cron.
type Scheduler struct{ run command.Runner }

// New returns a Scheduler that runs crontab through r.
func New(r command.Runner) *Scheduler { return &Scheduler{run: r} }

// Install replaces gbu's line in the crontab, or adds it at the end.
func (s *Scheduler) Install(ctx context.Context, job core.Job) error {
	lines, _, err := s.read(ctx)
	if err != nil {
		return err
	}
	return s.write(ctx, append(lines, block(job)...))
}

// Remove deletes gbu's line from the crontab.
func (s *Scheduler) Remove(ctx context.Context) (bool, error) {
	lines, ours, err := s.read(ctx)
	if err != nil || ours == nil {
		return false, err
	}
	return true, s.write(ctx, lines)
}

// Status finds gbu's lines in the crontab and reads the job record back. cron runs every line
// it has, so an installed line is an active one.
func (s *Scheduler) Status(ctx context.Context) (core.ScheduleStatus, error) {
	_, ours, err := s.read(ctx)
	st := core.ScheduleStatus{Installed: ours != nil, Active: ours != nil, Where: crontab}
	if ours != nil {
		job, perr := core.ParseJobRecord(strings.TrimPrefix(ours[0], marker))
		if perr == nil && slices.Equal(ours, block(job)) {
			st.Intact, st.Job, st.Log = true, job, job.LogFile
		}
	}
	return st, err
}

// block returns gbu's two crontab lines for job: the marker with the job record, and the line
// cron runs.
func block(job core.Job) []string { return []string{marker + core.JobRecord(job), line(job)} }

// read returns the crontab's lines without gbu's, and gbu's two lines, or nil when there are
// none. A user with no crontab has no lines.
func (s *Scheduler) read(ctx context.Context) (others, ours []string, err error) {
	out, err := s.run.Run(ctx, nil, crontab, "-l")
	if exit := (*command.ExitError)(nil); errors.As(err, &exit) && strings.Contains(exit.Stderr, "no crontab") {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	all := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(out) == 0 {
		all = nil
	}
	for i := 0; i < len(all); i++ {
		if strings.HasPrefix(all[i], marker) && i+1 < len(all) {
			ours = all[i : i+2]
			i++
			continue
		}
		others = append(others, all[i])
	}
	return others, ours, nil
}

// write replaces the crontab with lines. cron ignores a last line without a newline, so every
// line gets one.
func (s *Scheduler) write(ctx context.Context, lines []string) error {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l + "\n")
	}
	_, err := s.run.Run(ctx, []byte(b.String()), crontab, "-")
	return err
}

// line returns job's crontab line. cron runs it with /bin/sh and a bare environment, so the
// variables go before the command, and its output is appended to the log file.
func line(job core.Job) string {
	var when string
	switch job.Every {
	case core.Hourly:
		when = fmt.Sprintf("%d * * * *", job.Minute)
	case core.Daily:
		when = fmt.Sprintf("%d %d * * *", job.Minute, job.Hour)
	case core.Weekly:
		when = fmt.Sprintf("%d %d * * %d", job.Minute, job.Hour, int(core.WeeklyDay))
	default:
		panic(fmt.Sprintf("cron: unknown schedule %d", job.Every))
	}
	words := []string{when}
	for _, kv := range job.Env {
		k, v, _ := strings.Cut(kv, "=")
		words = append(words, k+"="+quote(v))
	}
	for _, a := range job.Args {
		words = append(words, quote(a))
	}
	words = append(words, ">>"+quote(job.LogFile), "2>&1")
	return strings.Join(words, " ")
}

// quote returns s single-quoted for /bin/sh, with % escaped, since cron turns an unescaped %
// into a newline before the shell sees the line.
func quote(s string) string {
	s = "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	return strings.ReplaceAll(s, "%", `\%`)
}
