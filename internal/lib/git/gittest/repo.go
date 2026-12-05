// Package gittest builds real git repositories under t.TempDir() for tests, through the same
// runner gbu uses, so the user's git config never applies.
package gittest

import (
	"strings"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// commitEnv fixes the identity and dates of test commits, so a commit's ID depends only on its
// message and parent.
var commitEnv = []string{
	"GIT_AUTHOR_NAME=gittest",
	"GIT_AUTHOR_EMAIL=gittest@example.com",
	"GIT_AUTHOR_DATE=2026-01-01T00:00:00Z",
	"GIT_COMMITTER_NAME=gittest",
	"GIT_COMMITTER_EMAIL=gittest@example.com",
	"GIT_COMMITTER_DATE=2026-01-01T00:00:00Z",
}

// Runner returns a git.Runner for the git on PATH, with a one-minute deadline per call.
func Runner(t testing.TB) *git.Runner {
	t.Helper()
	r, err := git.New(t.Context(), git.Options{Timeout: time.Minute})
	if err != nil {
		t.Fatalf("gittest: %v", err)
	}
	return r
}

// Repo is a non-bare repository with a work tree, for tests to commit into.
type Repo struct {
	// Dir is the work tree; the repository is Dir/.git.
	Dir string
	t   testing.TB
	r   *git.Runner
}

// NewRepo creates an empty repository in a new directory under t.TempDir(), on branch main.
func NewRepo(t testing.TB, r *git.Runner) *Repo {
	t.Helper()
	repo := &Repo{Dir: t.TempDir(), t: t, r: r}
	repo.Git("init", "--quiet", "--initial-branch=main")
	return repo
}

// Git runs git in the work tree and returns its standard output with surrounding white space
// trimmed. It fails the test if git fails.
func (repo *Repo) Git(args ...string) string {
	repo.t.Helper()
	out, err := repo.r.Run(repo.t.Context(), git.Cmd{Dir: repo.Dir, Args: args, Env: commitEnv})
	if err != nil {
		repo.t.Fatalf("gittest: %v", err)
	}
	return strings.TrimSpace(string(out))
}

// Commit makes an empty commit with message on the current branch and returns its ID.
func (repo *Repo) Commit(message string) string {
	repo.t.Helper()
	repo.Git("commit", "--quiet", "--allow-empty", "--message="+message)
	return repo.Git("rev-parse", "HEAD")
}
