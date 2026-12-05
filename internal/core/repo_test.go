package core_test

import (
	"path/filepath"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/core"
)

func TestRepoPath(t *testing.T) {
	r := core.Repo{Host: "github.com", Owner: "octo", Name: "hello"}
	got, err := r.Path()
	if err != nil {
		t.Fatalf("Path() error: %v", err)
	}
	want := filepath.Join("github.com", "octo", "hello.git")
	if got != want {
		t.Errorf("Path() = %q, want %q", got, want)
	}
}

func TestRepoPathAllowsDotsInsideNames(t *testing.T) {
	r := core.Repo{Host: "git.example.com:8443", Owner: "a.b", Name: "x..y"}
	if _, err := r.Path(); err != nil {
		t.Errorf("Path() error: %v", err)
	}
}

func TestRepoPathRejectsUnsafeParts(t *testing.T) {
	ok := core.Repo{Host: "github.com", Owner: "octo", Name: "hello"}
	cases := []struct {
		name string
		edit func(*core.Repo)
	}{
		{"empty host", func(r *core.Repo) { r.Host = "" }},
		{"empty owner", func(r *core.Repo) { r.Owner = "" }},
		{"empty name", func(r *core.Repo) { r.Name = "" }},
		{"dot owner", func(r *core.Repo) { r.Owner = "." }},
		{"dot-dot host", func(r *core.Repo) { r.Host = ".." }},
		{"dot-dot owner", func(r *core.Repo) { r.Owner = ".." }},
		{"dot-dot name", func(r *core.Repo) { r.Name = ".." }},
		{"absolute owner", func(r *core.Repo) { r.Owner = "/etc" }},
		{"slash in name", func(r *core.Repo) { r.Name = "a/b" }},
		{"traversal in name", func(r *core.Repo) { r.Name = "../../x" }},
		{"backslash in owner", func(r *core.Repo) { r.Owner = `..\x` }},
		{"NUL in name", func(r *core.Repo) { r.Name = "a\x00b" }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := ok
			c.edit(&r)
			if got, err := r.Path(); err == nil {
				t.Errorf("Path() = %q, want an error", got)
			}
		})
	}
}
