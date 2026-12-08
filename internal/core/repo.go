// Package core holds gbu's domain types and the interfaces its backends implement. It does no
// I/O of its own.
package core

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// Repo is one repository as a source reports it.
type Repo struct {
	// ID is the host's stable ID for the repo, which survives a rename. Empty when the host has
	// none, as for a plain git URL.
	ID string
	// Host, Owner and Name place the repo in the cache and in destinations. They come from
	// outside gbu (URLs, host APIs), so Path checks them before they become a path.
	Host  string
	Owner string
	// Name is the repo's name without a ".git" suffix; Path adds one.
	Name string
	// CloneURL is what the cache fetches from: a URL or a local path.
	CloneURL string
	// DefaultBranch is the short branch name the cache's HEAD points at, such as "main".
	DefaultBranch string
	// Fork, Archived and Private are the host's flags for the repo. Sources that don't know
	// them leave them false.
	Fork     bool
	Archived bool
	Private  bool
	// Optional marks a repo the host lists before it exists, such as a GitHub wiki nobody has
	// written a page in. When its remote has no repository there, the run reports it as
	// StatusAbsent instead of failing it, and makes no cache repo for it.
	Optional bool
	// Pulls backs up each pull request's head, refs/pull/<n>/head, with the repo's other refs.
	// Without it no ref under refs/pull/ is fetched.
	Pulls bool
	// Auth names the credential the run's git sends to the clone URL's scheme and host when it
	// reads this repo. The zero value sends none.
	Auth Auth
}

// Auth is the credential a repo's git sends, by name, so a Repo, which logs and the summary
// print, never holds the secret. The run resolves it through RunOptions.Credentials when it
// fetches (record 0007). A source sets it only on repos whose clone URL is on a host it trusts
// with the credential.
type Auth struct {
	// Credential is the name of a credential in the config.
	Credential string
	// Username is sent with the secret, such as "x-access-token" for a GitHub token.
	Username string
}

// Path returns the repo's path relative to the cache root and to a destination's root:
// <host>/<owner>/<name>.git. It fails if any of the three is empty, "." or "..", or holds a
// slash, a backslash or a NUL byte, so the result can never point outside the root it is
// joined to.
func (r Repo) Path() (string, error) {
	parts := []struct{ field, value string }{{"host", r.Host}, {"owner", r.Owner}, {"name", r.Name}}
	for _, p := range parts {
		if err := checkPathPart(p.value); err != nil {
			return "", fmt.Errorf("repo %s %q: %w", p.field, p.value, err)
		}
	}
	return filepath.Join(r.Host, r.Owner, r.Name+".git"), nil
}

// Label names the repo by its folder in the cache and at each destination,
// <host>/<owner>/<name>.git, as logs, the run summary and the state name it. A repo whose
// fields can't make a folder is named by them, quoted. It never holds the clone URL, which may
// hold a password.
func (r Repo) Label() string {
	if p, err := r.Path(); err == nil {
		return p
	}
	return fmt.Sprintf("%q", r.Host+"/"+r.Owner+"/"+r.Name)
}

// checkPathPart rejects a value that would not be exactly one directory level. Backslash is
// refused too, because it separates paths on Windows and a name holding one is never meant as
// a single directory.
func checkPathPart(s string) error {
	switch {
	case s == "":
		return errors.New("is empty")
	case s == "." || s == "..":
		return errors.New("is a relative directory")
	case strings.ContainsAny(s, "/\\\x00"):
		return errors.New("contains a slash, backslash or NUL byte")
	}
	return nil
}
