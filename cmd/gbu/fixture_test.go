package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/source/list"
	"github.com/dylanfisher/git-backup-utility/internal/config"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git/gittest"
)

// home is a temporary home and XDG layout, so no test reads or writes the real ~/.config,
// ~/.local/state or ~/.local/share.
type home struct {
	t      *testing.T
	git    *git.Runner
	env    config.Env
	config string // the config file's path, inside the temp XDG_CONFIG_HOME
	state  string // gbu's state folder
	data   string // gbu's data folder
	dest   string // an existing folder for a local destination
	github githubHosts
}

func newHome(t *testing.T) *home {
	t.Helper()
	dir := t.TempDir()
	vars := map[string]string{
		"XDG_CONFIG_HOME": filepath.Join(dir, "config"),
		"XDG_STATE_HOME":  filepath.Join(dir, "state"),
		"XDG_DATA_HOME":   filepath.Join(dir, "data"),
	}
	dest := filepath.Join(dir, "dest")
	if err := os.Mkdir(dest, 0o700); err != nil {
		t.Fatal(err)
	}
	return &home{
		t:      t,
		git:    gittest.Runner(t),
		env:    config.Env{Home: filepath.Join(dir, "home"), Getenv: func(k string) string { return vars[k] }},
		config: filepath.Join(vars["XDG_CONFIG_HOME"], "gbu", "config.json"),
		state:  filepath.Join(vars["XDG_STATE_HOME"], "gbu"),
		data:   filepath.Join(vars["XDG_DATA_HOME"], "gbu"),
		dest:   dest,
		github: githubCom,
	}
}

// result is one gbu invocation's exit code and output.
type result struct {
	code           int
	stdout, stderr string
}

// gbu runs one invocation in the temp home with ctx.
func (h *home) gbuCtx(ctx context.Context, args ...string) result {
	h.t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(ctx, args, h.env, h.github, &stdout, &stderr)
	return result{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

// gbu runs one invocation in the temp home.
func (h *home) gbu(args ...string) result {
	h.t.Helper()
	return h.gbuCtx(h.t.Context(), args...)
}

// writeConfig writes a config with one list source of repos and one local destination at root
// to the default config path.
func (h *home) writeConfig(repos []string, root string) {
	h.t.Helper()
	cfg := map[string]any{
		"sources":      []any{map[string]any{"kind": "list", "name": "mine", "repos": repos}},
		"destinations": []any{map[string]any{"kind": "local", "name": "disk", "path": root}},
	}
	src, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		h.t.Fatal(err)
	}
	h.writeFile(h.config, src)
}

func (h *home) writeFile(path string, src []byte) {
	h.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(path, src, 0o600); err != nil {
		h.t.Fatal(err)
	}
}

// newSource returns a source repo with one commit on branch trunk, which is not git's default,
// so a test can tell that HEAD followed the source.
func (h *home) newSource() *gittest.Repo {
	h.t.Helper()
	r := gittest.NewRepo(h.t, h.git)
	r.Git("symbolic-ref", "HEAD", "refs/heads/trunk")
	r.Commit("first")
	return r
}

// relPath returns where a list source entry is backed up, relative to a destination's root.
func (h *home) relPath(entry string) string {
	h.t.Helper()
	repos, err := list.New("x", []string{entry}).List(h.t.Context())
	if err != nil {
		h.t.Fatal(err)
	}
	p, err := repos[0].Path()
	if err != nil {
		h.t.Fatal(err)
	}
	return p
}

// gitOut runs git on the bare repo at gitDir and returns its trimmed output.
func (h *home) gitOut(gitDir string, args ...string) string {
	h.t.Helper()
	out, err := h.git.Run(h.t.Context(), git.Cmd{GitDir: gitDir, Args: args})
	if err != nil {
		h.t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}

// entries returns the names in dir, or nil when it doesn't exist.
func entries(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	return names
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}
