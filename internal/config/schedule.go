package config

import (
	"fmt"
	"slices"
	"strings"
)

// Every is how often "gbu schedule install" runs the backup: the "schedule" key.
type Every string

// The values of "schedule".
const (
	Hourly Every = "hourly"
	Daily  Every = "daily"
	Weekly Every = "weekly"
)

// The values of "scheduler".
const (
	Cron    = "cron"
	Launchd = "launchd"
	Systemd = "systemd"
)

// Schedulers lists the values of "scheduler", in name order.
var Schedulers = []string{Cron, Launchd, Systemd}

// Schedule is when the OS scheduler runs gbu, and which scheduler, from the "schedule", "at"
// and "scheduler" keys (records 0006 and 0012).
type Schedule struct {
	Every Every
	// Hour and Minute are the local time from "at". An hourly schedule uses only Minute.
	Hour, Minute int
	// Scheduler is one of Schedulers, or "" to pick one by OS.
	Scheduler string
}

func init() {
	const every, at, scheduler = "schedule", "at", "scheduler"
	registerTopKey(key{
		name: every,
		typ:  enum{string(Daily), string(Hourly), string(Weekly)},
		def:  string(Daily), // record 0002: daily unless the config says otherwise
		doc: `How often "gbu schedule install" has the OS run the backup: "hourly", "daily" or ` +
			`"weekly" (on Sundays). Run "gbu schedule install" again after changing it.`,
	}, func(c *Config, v values) { c.Schedule.Every = Every(v.str(every)) })
	registerTopKey(key{
		name: at,
		typ:  clockTime{},
		def:  "03:00",
		doc:  "The local time the scheduled backup runs, as HH:MM in 24-hour time. An hourly schedule uses only the minutes.",
	}, func(c *Config, v values) {
		c.Schedule.Hour, c.Schedule.Minute, _ = parseClock(v.str(at))
	})
	registerTopKey(key{
		name:    scheduler,
		typ:     enum(Schedulers),
		example: Cron,
		doc: `Which OS scheduler "gbu schedule install" uses: "launchd", "systemd" (a user timer) ` +
			`or "cron". Unset, it is launchd on macOS and systemd on Linux.`,
	}, func(c *Config, v values) { c.Schedule.Scheduler = v.str(scheduler) })
}

// enum is a string that is one of a fixed list, given in name order.
type enum []string

func (enum) describe() string { return stringNode.describe() }

func (t enum) decode(d *decoder, path string, n *node) (any, bool) {
	if n.kind != stringNode {
		d.wrongType(path, t, n)
		return nil, false
	}
	if !slices.Contains(t, n.str) {
		quoted := make([]string, len(t))
		for i, s := range t {
			quoted[i] = fmt.Sprintf("%q", s)
		}
		d.at(n.off, path, "want one of %s, got %q", strings.Join(quoted, ", "), n.str)
		return nil, false
	}
	return n.str, true
}

// clockTime is a time of day as HH:MM, two digits each, in 24-hour time.
type clockTime struct{}

func (clockTime) describe() string { return stringNode.describe() }

func (t clockTime) decode(d *decoder, path string, n *node) (any, bool) {
	if n.kind != stringNode {
		d.wrongType(path, t, n)
		return nil, false
	}
	if _, _, ok := parseClock(n.str); !ok {
		d.at(n.off, path, `want a time as HH:MM, such as "03:00", got %q`, n.str)
		return nil, false
	}
	return n.str, true
}

// parseClock returns the hour and minute of s, an HH:MM time, and false when s isn't one.
func parseClock(s string) (hour, minute int, ok bool) {
	digit := func(i int) (int, bool) { return int(s[i] - '0'), s[i] >= '0' && s[i] <= '9' }
	if len(s) != len("HH:MM") || s[2] != ':' {
		return 0, 0, false
	}
	h1, ok1 := digit(0)
	h2, ok2 := digit(1)
	m1, ok3 := digit(3)
	m2, ok4 := digit(4)
	hour, minute = h1*10+h2, m1*10+m2
	return hour, minute, ok1 && ok2 && ok3 && ok4 && hour < 24 && minute < 60
}
