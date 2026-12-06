package git

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// ErrNoLFS means git has no lfs command: git-lfs isn't installed, or isn't on PATH.
var ErrNoLFS = errors.New("git: git-lfs isn't installed")

// LFSObjects returns the folder where git-lfs keeps the objects of the repository at gitDir.
// Each file in it is named by its content's SHA-256, so a file of the same name holds the same
// bytes.
func LFSObjects(gitDir string) string { return filepath.Join(gitDir, "lfs", "objects") }

const (
	catFile = "cat-file"
	// The words cat-file prints for an object's type, or for a name it can't resolve.
	objBlob      = "blob"
	objMissing   = "missing"
	objAmbiguous = "ambiguous"
	// lfsURL is git-lfs's setting for a repo's LFS endpoint.
	lfsURL = "lfs.url"
)

// gitattributes is the file whose filter=lfs lines mark the paths git-lfs stores.
const gitattributes = ".gitattributes"

// maxAttributes is the largest .gitattributes UsesLFS reads. A real one is a few lines; a
// larger blob is read as setting nothing, as git itself ignores huge attribute files, so a
// repo can't make every run read a large blob.
const maxAttributes = 1 << 20

// UsesLFS reports whether the repository at gitDir uses Git LFS: whether the .gitattributes at
// the top of any ref's tree sets filter=lfs on some path. It looks up the file at each
// distinct ref target, then reads each distinct blob of at most maxAttributes once, in two git
// processes, and needs no git-lfs. A repo that names the filter only in a .gitattributes below
// the top, or only in commits no ref points at, reads as not using LFS.
func (r *Runner) UsesLFS(ctx context.Context, gitDir string) (bool, error) {
	refs, err := r.ListRefs(ctx, gitDir, "")
	if err != nil {
		return false, err
	}
	var in strings.Builder
	for _, oid := range slices.Compact(slices.Sorted(maps.Values(refs))) {
		// ^{tree} peels an annotated tag; a tag of a blob resolves to nothing.
		in.WriteString(oid + "^{tree}:" + gitattributes + "\n")
	}
	if in.Len() == 0 {
		return false, nil
	}
	out, err := r.Run(ctx, Cmd{
		GitDir: gitDir, Args: []string{catFile, "--batch-check=%(objectname) %(objecttype) %(objectsize)"},
		Stdin: strings.NewReader(in.String()),
	})
	if err != nil {
		return false, err
	}
	blobs := map[string]bool{}
	for line := range strings.Lines(string(out)) {
		fields := strings.Fields(line)
		if len(fields) == 2 && (fields[1] == objMissing || fields[1] == objAmbiguous) {
			continue
		}
		if len(fields) != 3 {
			return false, fmt.Errorf("git cat-file: unrecognized line %q", line)
		}
		size, err := strconv.Atoi(fields[2])
		if err != nil {
			return false, fmt.Errorf("git cat-file: unrecognized line %q", line)
		}
		if fields[1] == objBlob && size <= maxAttributes {
			blobs[fields[0]] = true
		}
	}
	if len(blobs) == 0 {
		return false, nil
	}
	in.Reset()
	for _, oid := range slices.Sorted(maps.Keys(blobs)) {
		in.WriteString(oid + "\n")
	}
	out, err = r.Run(ctx, Cmd{GitDir: gitDir, Args: []string{catFile, "--batch"}, Stdin: strings.NewReader(in.String())})
	if err != nil {
		return false, err
	}
	return batchSetsLFS(out)
}

// batchSetsLFS reads `git cat-file --batch` output and reports whether any blob in it has a
// .gitattributes line that sets filter=lfs. A name that resolves to nothing is reported as
// "<name> missing" and skipped.
func batchSetsLFS(out []byte) (bool, error) {
	br := bufio.NewReader(bytes.NewReader(out))
	for {
		header, err := br.ReadString('\n')
		if errors.Is(err, io.EOF) && header == "" {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("git cat-file: truncated output: %w", err)
		}
		fields := strings.Fields(header)
		if len(fields) == 2 && (fields[1] == objMissing || fields[1] == objAmbiguous) {
			continue
		}
		if len(fields) != 3 {
			return false, fmt.Errorf("git cat-file: unrecognized header %q", header)
		}
		size, err := strconv.Atoi(fields[2])
		if err != nil || size < 0 {
			return false, fmt.Errorf("git cat-file: unrecognized header %q", header)
		}
		// The object, then the newline cat-file writes after it.
		body := make([]byte, size+1)
		if _, err := io.ReadFull(br, body); err != nil {
			return false, fmt.Errorf("git cat-file: truncated output: %w", err)
		}
		if fields[1] == objBlob && attributesSetLFS(string(body[:size])) {
			return true, nil
		}
	}
}

// attributesSetLFS reports whether a .gitattributes file sets filter=lfs on any pattern. A
// line is a pattern and then attributes, separated by white space; "#" starts a comment line.
func attributesSetLFS(content string) bool {
	for line := range strings.Lines(content) {
		fields := strings.Fields(line)
		if len(fields) < 2 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		if slices.Contains(fields[1:], "filter=lfs") {
			return true
		}
	}
	return false
}

// LFSFetchAll downloads into the repository at gitDir every LFS object that any commit
// reachable from its refs points at, from remote's LFS server, with `git lfs fetch --all`.
// git-lfs asks git for the server's credential, so a runner from WithCredential sends the
// credential to remote's host. A repo's .lfsconfig can't change what is fetched or where
// from: the endpoint is pinned to remote's (lfsEndpoint), so it can't point git-lfs at
// another host or have it ssh to one; the include and exclude lists are emptied, so every
// object is fetched; and download errors aren't skipped, so a missing object fails the fetch.
// It returns ErrNoLFS when git-lfs isn't installed.
func (r *Runner) LFSFetchAll(ctx context.Context, gitDir, remote string) error {
	ep := lfsEndpoint(remote)
	return r.lfs(ctx, gitDir, remote, "fetch",
		Setting{Key: lfsURL, Value: ep},
		Setting{Key: "remote." + remote + ".lfsurl", Value: ep},
		Setting{Key: "lfs.fetchinclude"},
		Setting{Key: "lfs.fetchexclude"},
		Setting{Key: "lfs.skipdownloaderrors", Value: "false"})
}

// LFSPushAll uploads to remote's LFS server every LFS object in the repository at gitDir that
// any commit reachable from its refs points at, with `git lfs push --all`. The endpoint is
// pinned to remote's (lfsEndpoint), for pushes too, so the repo's .lfsconfig, which the
// source wrote, can't send the objects to its own LFS server or to another repo on the
// target's host. Objects missing from gitDir are left out rather than failing the push
// (lfs.allowincompletepush): the fetch that should have brought them has already failed
// loudly, and the push still carries the rest. It returns ErrNoLFS when git-lfs isn't
// installed.
func (r *Runner) LFSPushAll(ctx context.Context, gitDir, remote string) error {
	ep := lfsEndpoint(remote)
	return r.lfs(ctx, gitDir, remote, "push",
		Setting{Key: lfsURL, Value: ep},
		Setting{Key: "lfs.pushurl", Value: ep},
		Setting{Key: "remote." + remote + ".lfsurl", Value: ep},
		Setting{Key: "remote." + remote + ".lfspushurl", Value: ep},
		Setting{Key: "lfs.allowincompletepush", Value: "true"})
}

// lfsEndpoint returns the LFS endpoint git-lfs derives from remote when no config names one,
// for pinning it. Over http(s) that is the repo's URL with ".git" added unless it ends so, then
// "/info/lfs"; git:// reads as https. An ssh, scp-style or file:// remote is its own endpoint:
// git-lfs reaches the server over ssh, or reads the path, as it does for the remote itself. A
// local path becomes a file:// URL.
func lfsEndpoint(remote string) string {
	switch {
	case IsSCP(remote):
		return remote
	case !IsURL(remote):
		return (&url.URL{Scheme: "file", Path: remote}).String()
	}
	u, err := url.Parse(remote)
	if err != nil {
		return remote
	}
	switch u.Scheme {
	case "git":
		u.Scheme = schemeHTTPS
	case schemeHTTP, schemeHTTPS:
	default:
		return remote
	}
	p := strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(p, ".git") {
		p += ".git"
	}
	u.Path, u.RawPath = p+"/info/lfs", ""
	return u.String()
}

// lfs runs `git lfs <sub> --all -- <remote>` in the repository at gitDir with settings set for
// this call. They go in GIT_CONFIG_COUNT variables rather than -c, so git's error names the
// lfs subcommand; git passes both forms on to git-lfs's own git calls.
func (r *Runner) lfs(ctx context.Context, gitDir, remote, sub string, settings ...Setting) error {
	if err := checkRemote(remote); err != nil {
		return err
	}
	env := []string{"GIT_CONFIG_COUNT=" + strconv.Itoa(len(settings))}
	for i, s := range settings {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, s.Key), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, s.Value))
	}
	// git-lfs reads "--" as the end of its options, as git reads --end-of-options.
	_, err := r.Run(ctx, Cmd{GitDir: gitDir, Args: []string{"lfs", sub, "--all", "--", remote}, Env: env})
	var gerr *Error
	if errors.As(err, &gerr) && strings.Contains(gerr.Stderr, "'lfs' is not a git command") {
		return ErrNoLFS
	}
	return err
}
