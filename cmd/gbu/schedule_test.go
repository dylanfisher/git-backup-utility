package main

import (
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/config"
)

// Every scheduler the config accepts has an adapter. Building one runs nothing.
func TestSchedulerForEveryConfigName(t *testing.T) {
	t.Parallel()
	for _, name := range config.Schedulers {
		if s := scheduler(name, t.TempDir()); s == nil {
			t.Errorf("scheduler(%q) = nil", name)
		}
	}
}
