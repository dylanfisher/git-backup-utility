package core_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/core"
)

func TestJobRecordRoundTrips(t *testing.T) {
	t.Parallel()
	job := core.Job{
		Every: core.Weekly, Hour: 4, Minute: 5,
		Args:    []string{"/a b/gbu", "run", "--config", "/100%/c.json"},
		Env:     []string{"PATH=/usr/bin"},
		LogFile: "/s/schedule.log",
	}

	record := core.JobRecord(job)
	got, err := core.ParseJobRecord(record)

	if err != nil || !reflect.DeepEqual(got, job) {
		t.Errorf("ParseJobRecord(JobRecord(job)) = %+v, %v; want %+v", got, err, job)
	}
	// The record goes into comments of three formats: nothing in it may mean anything there.
	if strings.ContainsAny(record, " \n%-<>\"'") {
		t.Errorf("record %q holds a character a scheduler entry gives a meaning to", record)
	}
}

func TestParseJobRecordRejectsGarbage(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"not base64!", "bm90IGpzb24="} {
		if _, err := core.ParseJobRecord(s); err == nil {
			t.Errorf("ParseJobRecord(%q) succeeded, want an error", s)
		}
	}
}
