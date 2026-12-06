package coretest

import (
	"context"
	"sync"

	"github.com/dylanfisher/git-backup-utility/internal/core"
)

var _ core.Scheduler = (*Scheduler)(nil)

// Scheduler is a fake core.Scheduler that keeps the installed job in memory.
type Scheduler struct {
	mu       sync.Mutex
	job      *core.Job
	inactive bool
	edited   bool
	err      error
}

// SchedulerWhere is the Where every Status of a fake Scheduler reports.
const SchedulerWhere = "fake entry"

// Install keeps job as the installed one.
func (s *Scheduler) Install(_ context.Context, job core.Job) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.job, s.edited = &job, false
	return nil
}

// Remove forgets the installed job.
func (s *Scheduler) Remove(context.Context) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	had := s.job != nil
	s.job = nil
	return had, s.err
}

// Status reports the installed job. It is intact unless SetEdited was called, and active unless
// SetInactive was.
func (s *Scheduler) Status(context.Context) (core.ScheduleStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := core.ScheduleStatus{Where: SchedulerWhere}
	if s.job != nil {
		st.Installed, st.Active = true, !s.inactive
		if !s.edited {
			st.Intact, st.Job, st.Log = true, *s.job, s.job.LogFile
		}
	}
	return st, s.err
}

// Job returns the installed job, and false when there is none.
func (s *Scheduler) Job() (core.Job, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job == nil {
		return core.Job{}, false
	}
	return *s.job, true
}

// SetInactive makes an installed job report as not loaded by the OS scheduler.
func (s *Scheduler) SetInactive() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inactive = true
}

// SetEdited makes the installed entry report as changed since it was written.
func (s *Scheduler) SetEdited() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.edited = true
}

// Fail makes every later call return err.
func (s *Scheduler) Fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}
