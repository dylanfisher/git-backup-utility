package git

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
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

// gitattributes is the file whose filter=lfs lines mark the paths git-lfs stores.
const gitattributes = ".gitattributes"

// UsesLFS reports whether the repository at gitDir uses Git LFS: whether the .gitattributes at
// the top of any ref's tree sets filter=lfs on some path. It reads one small file per distinct
// ref target in one git process, and needs no git-lfs. A repo that names the filter only in a
// .gitattributes below the top, or only in commits no ref points at, reads as not using LFS.
func (r *Runner) UsesLFS(ctx context.Context, gitDir string) (bool, error) {
	refs, err := r.ListRefs(ctx, gitDir, "")
	if err != nil {
		return false, err
	}
	oids := slices.Compact(slices.Sorted(maps.Values(refs)))
	if len(oids) == 0 {
		return false, nil
	}
	var in strings.Builder
	for _, oid := range oids {
		in.WriteString(oid + ":" + gitattributes + "\n")
	}
	out, err := r.Run(ctx, Cmd{GitDir: gitDir, Args: []string{"cat-file", "--batch"}, Stdin: strings.NewReader(in.String())})
	if err != nil {
		return false, err
	}
	return batchSetsLFS(out)
}

// batchSetsLFS reads `git cat-file --batch` output and reports whether any blob in it has a
// .gitattributes line that sets filter=lfs. A name that resolves to nothing, as for a commit
// with no .gitattributes or a tag of a blob, is reported as "<name> missing" and skipped.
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
		if len(fields) == 2 && (fields[1] == "missing" || fields[1] == "ambiguous") {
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
		if fields[1] == "blob" && attributesSetLFS(string(body[:size])) {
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
// git-lfs finds the server from remote, a URL or an absolute path, and asks git for its
// credential, so a runner from WithCredential sends the credential to remote's host. Fetch
// include and exclude lists, which a repo's .lfsconfig may set, are emptied, so every object
// is fetched. It returns ErrNoLFS when git-lfs isn't installed.
func (r *Runner) LFSFetchAll(ctx context.Context, gitDir, remote string) error {
	return r.lfs(ctx, gitDir, remote, "fetch", Setting{Key: "lfs.fetchinclude"}, Setting{Key: "lfs.fetchexclude"})
}

// LFSPushAll uploads to remote's LFS server every LFS object in the repository at gitDir that
// any commit reachable from its refs points at, with `git lfs push --all`. Objects missing
// from gitDir are left out rather than failing the push (lfs.allowincompletepush): the fetch
// that should have brought them has already failed loudly, and the push still carries the
// rest. It returns ErrNoLFS when git-lfs isn't installed.
func (r *Runner) LFSPushAll(ctx context.Context, gitDir, remote string) error {
	return r.lfs(ctx, gitDir, remote, "push", Setting{Key: "lfs.allowincompletepush", Value: "true"})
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
