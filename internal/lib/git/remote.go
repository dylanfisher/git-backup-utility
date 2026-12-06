package git

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ErrNoHEAD means a remote reports no branch for HEAD: the repository is empty, or its HEAD is
// detached or missing.
var ErrNoHEAD = errors.New("git: remote reports no default branch")

const (
	// atomic makes a fetch's or a push's ref updates one transaction. Fetch needs git 2.31;
	// the minimum is 2.32.
	atomic   = "--atomic"
	lsRemote = "ls-remote"
)

// ErrNotFound means the remote has no repository at that URL or path. A host that hides
// private repos from those who can't read them, as GitHub does, reports the same for a repo
// the credential can't read.
var ErrNotFound = errors.New("git: remote has no repository there")

// Fetch fetches the refspecs from remote, a URL or an absolute path, into the repository at
// gitDir.
// Only the refspecs are fetched: no tags are followed and FETCH_HEAD isn't written. With prune,
// refs under a refspec's destination that the remote no longer has are deleted. The ref
// updates and deletions are one transaction: a fetch that fails or is interrupted, or meets a
// ref another git has locked, changes no ref.
func (r *Runner) Fetch(ctx context.Context, gitDir, remote string, refspecs []string, prune bool) error {
	if err := checkRemote(remote); err != nil {
		return err
	}
	if len(refspecs) == 0 {
		return errors.New("git: fetch needs at least one refspec")
	}
	args := []string{"fetch", atomic, "--no-tags", "--no-write-fetch-head"}
	if prune {
		args = append(args, "--prune")
	}
	args = append(args, endOfOptions, remote)
	args = append(args, refspecs...)
	_, err := r.Run(ctx, Cmd{GitDir: gitDir, Args: args})
	return err
}

// DefaultBranch returns the ref the remote's HEAD points at, such as "refs/heads/main". It
// returns ErrNoHEAD when the remote reports none. An empty repository usually reports none,
// though a server may report the branch its HEAD names before that branch has a commit. An
// error that is ErrNotFound by errors.Is means the remote has no repository there.
func (r *Runner) DefaultBranch(ctx context.Context, remote string) (string, error) {
	if err := checkRemote(remote); err != nil {
		return "", err
	}
	out, err := r.Run(ctx, Cmd{Args: []string{lsRemote, "--symref", endOfOptions, remote, head}})
	if err != nil {
		var gerr *Error
		if errors.As(err, &gerr) && notFound(gerr.Stderr) {
			gerr.notFound = true
		}
		return "", err
	}
	// The symref line reads "ref: refs/heads/main<TAB>HEAD". The pattern HEAD also matches the
	// end of other names, such as a clone's refs/remotes/origin/HEAD, so only the line named
	// exactly HEAD counts.
	for line := range strings.Lines(string(out)) {
		target, ok := strings.CutPrefix(line, "ref: ")
		if !ok {
			continue
		}
		ref, name, ok := strings.Cut(strings.TrimRight(target, "\n"), "\t")
		if !ok || ref == "" {
			return "", fmt.Errorf("git ls-remote: unrecognized symref line %q", line)
		}
		if name == head {
			return ref, nil
		}
	}
	return "", ErrNoHEAD
}

// notFound reports whether git's stderr says the remote has no repository. The messages are
// git's own, in English because the runner sets LC_ALL=C: a local path or ssh remote "does
// not appear to be a git repository", and an HTTP remote that answers 404 is "repository
// '<url>' not found".
func notFound(stderr string) bool {
	for line := range strings.Lines(stderr) {
		line = strings.TrimRight(line, "\n")
		if !strings.HasPrefix(line, "fatal: ") {
			continue
		}
		if strings.HasSuffix(line, "' does not appear to be a git repository") ||
			strings.HasPrefix(line, "fatal: repository '") && strings.HasSuffix(line, "' not found") {
			return true
		}
	}
	return false
}

// checkRemote refuses a remote git would read as an option, and a relative local path.
// --end-of-options already stops the first; this check fails earlier with a clearer message.
func checkRemote(remote string) error {
	if remote == "" {
		return errors.New("git: remote is empty")
	}
	if strings.HasPrefix(remote, "-") {
		return fmt.Errorf("git: remote %q starts with '-'", remote)
	}
	if !IsURL(remote) && !IsSCP(remote) {
		return checkAbs("local remote", remote)
	}
	return nil
}

// IsURL reports whether git reads remote as a URL: a scheme of ASCII letters, digits and
// "+-.", starting with a letter or digit, then "://". git's is_url() applies the same test.
func IsURL(remote string) bool {
	scheme, rest, ok := strings.Cut(remote, ":")
	if !ok || scheme == "" || !strings.HasPrefix(rest, "//") {
		return false
	}
	for i := 0; i < len(scheme); i++ {
		c := scheme[i]
		alnum := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
		if !alnum && (i == 0 || !strings.ContainsRune("+-.", rune(c))) {
			return false
		}
	}
	return true
}

// IsSCP reports whether git reads remote as scp-style [user@]host:path: it isn't a URL, and it
// has a colon with no slash before the first one (git-clone(1), "GIT URLS"). A leading colon
// counts, with an empty host, as git reads it. A remote that is neither a URL nor scp-style is
// a local path, so /srv/a:b is a path.
func IsSCP(remote string) bool {
	colon := strings.IndexByte(remote, ':')
	return colon >= 0 && !strings.Contains(remote[:colon], "/") && !IsURL(remote)
}

// SCPHost returns the host of a scp-style remote, without the user before the last "@", or ""
// when remote isn't scp-style or names no host, as ":path" and "user@:path" don't.
func SCPHost(remote string) string {
	if !IsSCP(remote) {
		return ""
	}
	host, _, _ := strings.Cut(remote, ":")
	if at := strings.LastIndexByte(host, '@'); at >= 0 {
		host = host[at+1:]
	}
	return host
}

// WithoutUserinfo returns remote without its userinfo, which can hold a password, for error
// messages. It cuts through the last "@" after "://", wherever it is, so a password holding "/"
// leaves nothing behind. Any remote holding "://" is cut that way, URL or not, since cutting
// too much from a message costs less than showing a password. A local path is returned as it
// is.
func WithoutUserinfo(remote string) string {
	if i := strings.Index(remote, "://"); i >= 0 {
		rest := remote[i+3:]
		if at := strings.LastIndexByte(rest, '@'); at >= 0 {
			return remote[:i+3] + rest[at+1:]
		}
		return remote
	}
	if IsSCP(remote) {
		colon := strings.IndexByte(remote, ':')
		if at := strings.LastIndexByte(remote[:colon], '@'); at >= 0 {
			return remote[at+1:]
		}
	}
	return remote
}

// RemoteRefsOptions configures RemoteRefs.
type RemoteRefsOptions struct {
	// InitBare runs `git init --bare` on the remote's path before listing, so a missing
	// repository is created. It works over ssh and for a file:// remote, where git starts a
	// command on the remote side; over http it has no effect. Init on an existing repository
	// leaves its refs alone.
	InitBare bool
	// HEAD, with InitBare, is the ref the remote's HEAD is pointed at after the init, such as
	// "refs/heads/main". Empty leaves HEAD as it is.
	HEAD string
}

// initScript is the upload-pack command that RemoteRefs runs with InitBare. git appends the
// repository path, quoted, after HEAD, so the path reaches the script as $2 and is never
// parsed by the shell. A path git sends as ~/x, from ssh://host/~/x, is made relative to the
// ssh login's folder, the home folder, since git init doesn't expand ~ the way upload-pack
// does. Init writes nothing to standard output, which carries the protocol.
const initScript = `p=$2; case $p in "~/"*) p=${p#"~/"};; esac; ` +
	`git init --quiet --bare -- "$p" >/dev/null || exit; ` +
	`if [ -n "$1" ]; then git --git-dir="$p" symbolic-ref HEAD "$1" || exit; fi; ` +
	`exec git upload-pack -- "$2"`

// RemoteRefs returns the refs of remote as ref name to object ID, without HEAD and without the
// peeled entries of annotated tags. A missing repository fails with git's message unless
// opts.InitBare creates it.
func (r *Runner) RemoteRefs(ctx context.Context, remote string, opts RemoteRefsOptions) (map[string]string, error) {
	if err := checkRemote(remote); err != nil {
		return nil, err
	}
	args := []string{lsRemote, "--refs"}
	if opts.InitBare {
		if strings.ContainsRune(opts.HEAD, 0) {
			return nil, fmt.Errorf("git: HEAD %q contains a NUL byte", opts.HEAD)
		}
		args = append(args, "--upload-pack=sh -c "+shellQuote(initScript)+" gbu-init "+shellQuote(opts.HEAD))
	}
	out, err := r.Run(ctx, Cmd{Args: append(args, endOfOptions, remote)})
	if err != nil {
		var gerr *Error
		if errors.As(err, &gerr) && notFound(gerr.Stderr) {
			gerr.notFound = true
		}
		return nil, err
	}
	refs := map[string]string{}
	for line := range strings.Lines(string(out)) {
		oid, name, ok := strings.Cut(strings.TrimRight(line, "\n"), "\t")
		if !ok {
			return nil, fmt.Errorf("git ls-remote: unrecognized line %q", line)
		}
		refs[name] = oid
	}
	return refs, nil
}

// Push sends refspecs from the repository at gitDir to remote in one atomic push: every ref
// update and deletion takes effect at the remote, or none does. With prune, refs under a
// refspec's destination that the repository at gitDir lacks are deleted at the remote. Tags
// are not followed and no local hook runs.
func (r *Runner) Push(ctx context.Context, gitDir, remote string, refspecs []string, prune bool) error {
	if err := checkRemote(remote); err != nil {
		return err
	}
	if len(refspecs) == 0 {
		return errors.New("git: push needs at least one refspec")
	}
	args := []string{"push", atomic, "--quiet", "--no-verify", "--no-follow-tags"}
	if prune {
		args = append(args, "--prune")
	}
	args = append(args, endOfOptions, remote)
	args = append(args, refspecs...)
	_, err := r.Run(ctx, Cmd{GitDir: gitDir, Args: args})
	return err
}

// shellQuote returns s in single quotes for a POSIX shell, each ' written as '\”.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
