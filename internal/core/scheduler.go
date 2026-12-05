package core

import (
	"context"
	"time"
)

// Every is how often a scheduled backup runs (record 0012).
type Every int

const (
	// Hourly runs at Job.Minute past every hour.
	Hourly Every = iota + 1
	// Daily runs at Job.Hour:Job.Minute every day.
	Daily
	// Weekly runs at Job.Hour:Job.Minute on WeeklyDay.
	Weekly
)

// WeeklyDay is the day a weekly backup runs.
const WeeklyDay = time.Sunday

// Job is the scheduled backup that a Scheduler installs: a command and when to run it, in local
// time.
type Job struct {
	Every        Every
	Hour, Minute int
	// Args are the program, an absolute path, and its arguments.
	Args []string
	// Env holds KEY=VALUE variables for the command, sorted by name, such as the PATH it finds
	// git on.
	Env []string
	// LogFile receives the command's stdout and stderr, for a scheduler that doesn't keep them
	// itself. It is an absolute path whose folder exists.
	LogFile string
}

// ScheduleStatus is what a Scheduler finds installed.
type ScheduleStatus struct {
	// Installed reports that gbu's entry exists, such as a plist or a crontab line.
	Installed bool
	// Current reports that the entry is the one Install would write for the job asked about,
	// so a schedule changed in the config but not reinstalled shows.
	Current bool
	// Active reports that the OS scheduler has the entry loaded and will run it.
	Active bool
	// Where names the entry, such as the plist's path.
	Where string
	// Log says where a scheduled run's output goes: a file, or the command that shows it.
	Log string
}

// Scheduler installs gbu's scheduled backup into one OS scheduler, such as launchd, a systemd
// user timer or cron. There is one entry per user; Install replaces it.
type Scheduler interface {
	// Install writes the entry for job and has the OS scheduler load it, replacing any entry
	// gbu installed before.
	Install(ctx context.Context, job Job) error
	// Remove unloads and deletes gbu's entry. It reports false when there was none.
	Remove(ctx context.Context) (bool, error)
	// Status reports what is installed, compared with the entry Install would write for job.
	Status(ctx context.Context, job Job) (ScheduleStatus, error)
}
