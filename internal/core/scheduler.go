package core

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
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

// JobRecord returns job as one word of base64-encoded JSON. An adapter writes it into a comment
// in the entry, so Status can tell what was installed without parsing the scheduler's format.
// Base64 holds nothing a plist comment, a unit file or a crontab line gives a meaning to, such
// as "--", "%" or a newline.
func JobRecord(job Job) string {
	b, err := json.Marshal(job)
	if err != nil {
		panic(fmt.Sprintf("core: a job doesn't encode as JSON: %v", err)) // only strings and ints
	}
	return base64.StdEncoding.EncodeToString(b)
}

// ParseJobRecord returns the job a JobRecord holds.
func ParseJobRecord(record string) (Job, error) {
	b, err := base64.StdEncoding.DecodeString(record)
	if err != nil {
		return Job{}, fmt.Errorf("read the job record: %w", err)
	}
	var job Job
	if err := json.Unmarshal(b, &job); err != nil {
		return Job{}, fmt.Errorf("read the job record: %w", err)
	}
	return job, nil
}

// ScheduleStatus is what a Scheduler finds installed.
type ScheduleStatus struct {
	// Installed reports that gbu's entry exists, such as a plist or a crontab line.
	Installed bool
	// Intact reports that the entry is exactly what Install writes for Job, so it hasn't been
	// edited since. Job is valid only when Intact is set.
	Intact bool
	// Job is the installed job, read from the entry's job record.
	Job Job
	// Active reports that the OS scheduler has the entry loaded and will run it.
	Active bool
	// Where names the entry, such as the plist's path.
	Where string
	// Log says where a scheduled run's output goes: a file, or the command that shows it.
	Log string
	// Note is something the user should know about this scheduler, or "", such as that a
	// systemd user timer stops when the user logs out.
	Note string
}

// Scheduler installs gbu's scheduled backup into one OS scheduler, such as launchd, a systemd
// user timer or cron. There is one entry per user; Install replaces it.
type Scheduler interface {
	// Install writes the entry for job, with its JobRecord, and has the OS scheduler load it,
	// replacing any entry gbu installed before.
	Install(ctx context.Context, job Job) error
	// Remove unloads and deletes gbu's entry. It reports false when there was none.
	Remove(ctx context.Context) (bool, error)
	// Status reports what is installed.
	Status(ctx context.Context) (ScheduleStatus, error)
}
