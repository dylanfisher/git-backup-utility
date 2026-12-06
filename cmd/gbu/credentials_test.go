package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/cli"
	"github.com/dylanfisher/git-backup-utility/internal/config"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
)

func TestCredentialsResolvesEveryKind(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte("from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Credentials: []config.Credential{
		{Name: "e", Settings: config.EnvCredential{Variable: "TOKEN"}},
		{Name: "f", Settings: config.FileCredential{Path: file}},
		{Name: "c", Settings: config.CommandCredential{Command: "echo from-command"}},
		{Name: "k", Settings: config.KeychainCredential{}},
	}}
	env := config.Env{Getenv: func(k string) string { return map[string]string{"TOKEN": "from-env"}[k] }}
	st := coretest.NewCredentialStore()
	if err := st.Set(t.Context(), "k", core.NewSecret("from-store")); err != nil {
		t.Fatal(err)
	}

	creds := credentialsFrom(cfg, env, func(config.Env) (core.CredentialStore, error) { return st, nil })

	for name, want := range map[string]string{"e": "from-env", "f": "from-file", "c": "from-command", "k": "from-store"} {
		got, err := creds.Resolve(t.Context(), name)
		if err != nil || got.Reveal() != want {
			t.Errorf("Resolve(%q) = %q, %v; want %q", name, got.Reveal(), err, want)
		}
	}
}

func TestRunStopsOnABrokenCredential(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	src := h.newSource()
	cfg := map[string]any{
		"sources":      []any{map[string]any{"kind": "list", "name": "mine", "repos": []string{src.Dir}}},
		"destinations": []any{map[string]any{"kind": "local", "name": "disk", "path": h.dest}},
		"credentials": []any{
			map[string]any{"kind": "command", "name": "ok", "command": "echo tok"},
			map[string]any{"kind": "env", "name": "gh", "variable": "GBU_UNSET_TOKEN"},
		},
	}
	body, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	h.writeFile(h.config, body)

	res := h.gbu("run")

	if res.code != cli.ExitFailed {
		t.Errorf("exit = %d, want %d", res.code, cli.ExitFailed)
	}
	if want := `credential "gh": environment variable GBU_UNSET_TOKEN is unset or empty`; !strings.Contains(res.stderr, want) {
		t.Errorf("stderr lacks %q:\n%s", want, res.stderr)
	}
	if exists(filepath.Join(h.dest, h.relPath(src.Dir))) {
		t.Errorf("a run with a broken credential backed up a repo")
	}
}
