package config

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"
)

func TestScheduleDefaultsToDailyAtThree(t *testing.T) {
	t.Parallel()
	cfg, err := parse("c.json", []byte(validSrc("")), testHome)
	if err != nil {
		t.Fatal(err)
	}

	want := Schedule{Every: Daily, Hour: 3, Minute: 0}
	if cfg.Schedule != want {
		t.Errorf("Schedule = %+v, want %+v", cfg.Schedule, want)
	}
}

func TestEveryInterval(t *testing.T) {
	t.Parallel()
	for every, want := range map[Every]time.Duration{Hourly: time.Hour, Daily: 24 * time.Hour, Weekly: 7 * 24 * time.Hour} {
		if got := every.Interval(); got != want {
			t.Errorf("%s.Interval() = %v, want %v", every, got, want)
		}
	}
}

func TestParseSchedule(t *testing.T) {
	t.Parallel()
	src := validSrc(`  "schedule": "weekly", "at": "23:59", "scheduler": "cron"`)

	cfg, err := parse("c.json", []byte(src), testHome)
	if err != nil {
		t.Fatal(err)
	}

	want := Schedule{Every: Weekly, Hour: 23, Minute: 59, Scheduler: "cron"}
	if cfg.Schedule != want {
		t.Errorf("Schedule = %+v, want %+v", cfg.Schedule, want)
	}
}

func TestParseScheduleErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		extra string
		want  []string
	}{
		{`  "schedule": "monthly"`, []string{
			`4:15: schedule: "monthly" isn't one of: daily, hourly, weekly`,
		}},
		{`  "schedule": 1`, []string{`4:15: schedule: want a string, got a number`}},
		{`  "scheduler": "anacron"`, []string{
			`4:16: scheduler: "anacron" isn't one of: cron, launchd, systemd`,
		}},
		{`  "at": "3:00"`, []string{`4:9: at: want a time as HH:MM, such as "03:00", got "3:00"`}},
		{`  "at": "24:00"`, []string{`4:9: at: want a time as HH:MM, such as "03:00", got "24:00"`}},
		{`  "at": "12:60"`, []string{`4:9: at: want a time as HH:MM, such as "03:00", got "12:60"`}},
		{`  "at": "1a:00"`, []string{`4:9: at: want a time as HH:MM, such as "03:00", got "1a:00"`}},
		{`  "at": "03:00pm"`, []string{`4:9: at: want a time as HH:MM, such as "03:00", got "03:00pm"`}},
		{`  "at": 3`, []string{`4:9: at: want a string, got a number`}},
	}
	for _, tt := range tests {
		t.Run(tt.extra, func(t *testing.T) {
			t.Parallel()
			_, err := parse("c.json", []byte(validSrc(tt.extra)), testHome)

			var errs Errors
			if !errors.As(err, &errs) {
				t.Fatalf("parse error = %v, want Errors", err)
			}
			var got []string
			for _, e := range errs {
				got = append(got, fmt.Sprintf("%d:%d: %s", e.Line, e.Column, e.Msg))
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("errors = %q, want %q", got, tt.want)
			}
		})
	}
}
