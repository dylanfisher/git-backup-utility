// Package launchd installs gbu's scheduled backup as a launchd agent: a plist in
// ~/Library/LaunchAgents, loaded into the user's GUI session with launchctl (record 0012).
package launchd

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/clock"
	"github.com/dylanfisher/git-backup-utility/internal/lib/command"
)

// Label is the agent's launchd label, and the plist's name without .plist.
const Label = "com.github.dylanfisher.gbu"

const launchctl = "launchctl"

// notLoaded is the code launchctl print exits with for a service it doesn't have loaded.
const notLoaded = 113

var _ core.Scheduler = (*Scheduler)(nil)

// Scheduler is core.Scheduler for launchd.
type Scheduler struct {
	home  string
	uid   int
	run   command.Runner
	clock clock.Clock
}

// New returns a Scheduler that writes under home, an absolute path, and loads the agent into
// the GUI session of the user with uid, running launchctl through r. It waits on clk for an
// unload to finish.
func New(home string, uid int, r command.Runner, clk clock.Clock) *Scheduler {
	return &Scheduler{home: home, uid: uid, run: r, clock: clk}
}

// path returns the plist's path.
func (s *Scheduler) path() string {
	return filepath.Join(s.home, "Library", "LaunchAgents", Label+".plist")
}

// domain returns the user's GUI session, where an agent that runs while the user is logged in
// is loaded.
func (s *Scheduler) domain() string { return fmt.Sprintf("gui/%d", s.uid) }

func (s *Scheduler) service() string { return s.domain() + "/" + Label }

// Install writes the plist and loads it. A loaded agent is unloaded first, since launchctl
// bootstrap refuses a label that is already loaded, and an unloaded one keeps running the old
// plist.
func (s *Scheduler) Install(ctx context.Context, job core.Job) error {
	loaded, err := s.loaded(ctx)
	if err != nil {
		return err
	}
	if loaded {
		if _, err := s.run.Run(ctx, nil, launchctl, "bootout", s.service()); err != nil {
			return fmt.Errorf("unload the old agent: %w", err)
		}
		if err := s.waitUnloaded(ctx); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(s.path()), 0o755); err != nil {
		return err
	}
	// launchd refuses a plist that others can write.
	if err := os.WriteFile(s.path(), plist(job), 0o644); err != nil {
		return err
	}
	if _, err := s.run.Run(ctx, nil, launchctl, "bootstrap", s.domain(), s.path()); err != nil {
		return fmt.Errorf("load %s: %w", s.path(), err)
	}
	return nil
}

// Remove unloads the agent and deletes its plist.
func (s *Scheduler) Remove(ctx context.Context) (bool, error) {
	loaded, err := s.loaded(ctx)
	if err != nil {
		return false, err
	}
	if loaded {
		if _, err := s.run.Run(ctx, nil, launchctl, "bootout", s.service()); err != nil {
			return false, fmt.Errorf("unload the agent: %w", err)
		}
	}
	err = os.Remove(s.path())
	if errors.Is(err, fs.ErrNotExist) {
		return loaded, nil
	}
	return err == nil, err
}

// Status reads the plist's job record and asks launchctl whether the agent is loaded.
func (s *Scheduler) Status(ctx context.Context) (core.ScheduleStatus, error) {
	st := core.ScheduleStatus{Where: s.path()}
	got, err := os.ReadFile(s.path())
	switch {
	case err == nil:
		st.Installed = true
		_, rest, _ := strings.Cut(string(got), recordStart)
		record, _, _ := strings.Cut(rest, recordEnd)
		if job, err := core.ParseJobRecord(record); err == nil && bytes.Equal(got, plist(job)) {
			st.Intact, st.Job, st.Log = true, job, job.LogFile
		}
	case !errors.Is(err, fs.ErrNotExist):
		return st, err
	}
	st.Active, err = s.loaded(ctx)
	return st, err
}

// The comment around the plist's job record. Base64 holds no "--", which would end it.
const (
	recordStart = "<!-- gbu-job: "
	recordEnd   = " -->"
)

// How often, and how many times, Install checks that a booted-out agent is gone: up to five
// seconds, well past the time launchd takes to stop an agent that isn't running a backup.
const (
	unloadPoll   = 200 * time.Millisecond
	unloadChecks = 25
)

// waitUnloaded waits for launchd to finish unloading the agent. bootout can return before it
// has, and a bootstrap then fails with "Input/output error".
func (s *Scheduler) waitUnloaded(ctx context.Context) error {
	for i := 1; ; i++ {
		loaded, err := s.loaded(ctx)
		switch {
		case err != nil:
			return err
		case !loaded:
			return nil
		case i == unloadChecks:
			return fmt.Errorf("the old agent %s is still loaded %v after launchctl bootout", s.service(), unloadPoll*unloadChecks)
		}
		if err := s.clock.Sleep(ctx, unloadPoll); err != nil {
			return err
		}
	}
}

// loaded reports whether launchd has the agent loaded.
func (s *Scheduler) loaded(ctx context.Context) (bool, error) {
	_, err := s.run.Run(ctx, nil, launchctl, "print", s.service())
	if exit := (*command.ExitError)(nil); errors.As(err, &exit) && exit.Code == notLoaded {
		return false, nil
	}
	return err == nil, err
}

// plist returns the agent's property list. launchd runs a StartCalendarInterval job that was
// missed during sleep when the Mac wakes, once.
func plist(job core.Job) []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
`)
	b.WriteString(recordStart + core.JobRecord(job) + recordEnd + "\n")
	b.WriteString(`<plist version="1.0">
<dict>
`)
	str := func(indent, k, v string) {
		fmt.Fprintf(&b, "%s<key>%s</key>\n%s<string>%s</string>\n", indent, k, indent, escape(v))
	}
	integer := func(k string, v int) {
		fmt.Fprintf(&b, "\t\t<key>%s</key>\n\t\t<integer>%d</integer>\n", k, v)
	}
	str("\t", "Label", Label)
	b.WriteString("\t<key>ProgramArguments</key>\n\t<array>\n")
	for _, a := range job.Args {
		fmt.Fprintf(&b, "\t\t<string>%s</string>\n", escape(a))
	}
	b.WriteString("\t</array>\n\t<key>EnvironmentVariables</key>\n\t<dict>\n")
	for _, kv := range job.Env {
		k, v, _ := strings.Cut(kv, "=")
		str("\t\t", k, v)
	}
	b.WriteString("\t</dict>\n\t<key>StartCalendarInterval</key>\n\t<dict>\n")
	switch job.Every {
	case core.Hourly:
		integer("Minute", job.Minute)
	case core.Daily:
		integer("Hour", job.Hour)
		integer("Minute", job.Minute)
	case core.Weekly:
		integer("Hour", job.Hour)
		integer("Minute", job.Minute)
		integer("Weekday", int(core.WeeklyDay))
	default:
		panic(fmt.Sprintf("launchd: unknown schedule %d", job.Every))
	}
	b.WriteString("\t</dict>\n")
	str("\t", "StandardOutPath", job.LogFile)
	str("\t", "StandardErrorPath", job.LogFile)
	b.WriteString("</dict>\n</plist>\n")
	return []byte(b.String())
}

// escape returns s with the characters XML gives a meaning to escaped.
func escape(s string) string {
	var b strings.Builder
	if err := xml.EscapeText(&b, []byte(s)); err != nil {
		panic(err) // a strings.Builder doesn't fail
	}
	return b.String()
}
