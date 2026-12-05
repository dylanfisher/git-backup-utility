package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/cli"
	"github.com/dylanfisher/git-backup-utility/internal/config"
)

func TestRunVersionPrintsVersion(t *testing.T) {
	t.Parallel()
	res := newHome(t).gbu("version")

	if res.code != cli.ExitOK {
		t.Fatalf("exit code = %d, want 0; stderr: %s", res.code, res.stderr)
	}
	if got, want := res.stdout, version+"\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
}

func TestUsage(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name      string
		args      []string
		code      int
		toStdout  bool
		wantInErr string
	}{
		{name: "no command", args: nil, code: cli.ExitUsage},
		{name: "-h", args: []string{"-h"}, code: cli.ExitOK, toStdout: true},
		{name: "--help", args: []string{"--help"}, code: cli.ExitOK, toStdout: true},
		{name: "unknown command", args: []string{"backup"}, code: cli.ExitUsage, wantInErr: `unknown command "backup"`},
		{name: "unknown flag", args: []string{"run", "--fast"}, code: cli.ExitUsage, wantInErr: "-fast"},
		{name: "extra argument", args: []string{"version", "now"}, code: cli.ExitUsage, wantInErr: `"now"`},
		{name: "run -h", args: []string{"run", "-h"}, code: cli.ExitOK, toStdout: true},
		{name: "run --help", args: []string{"run", "--help"}, code: cli.ExitOK, toStdout: true},
		{name: "run extra argument", args: []string{"run", "now"}, code: cli.ExitUsage, wantInErr: `"now"`},
		{name: "run flag without value", args: []string{"run", "--config"}, code: cli.ExitUsage, wantInErr: "-config"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			res := newHome(t).gbu(c.args...)

			if res.code != c.code {
				t.Errorf("exit = %d, want %d", res.code, c.code)
			}
			out, other := res.stderr, res.stdout
			if c.toStdout {
				out, other = res.stdout, res.stderr
			}
			if !strings.HasPrefix(out, "usage: gbu") && !strings.Contains(out, "\nusage: gbu") {
				t.Errorf("output = %q, want usage", out)
			}
			if other != "" {
				t.Errorf("the other stream = %q, want nothing", other)
			}
			if !strings.Contains(res.stderr, c.wantInErr) {
				t.Errorf("stderr = %q, want %q", res.stderr, c.wantInErr)
			}
		})
	}
}

func TestUsageListsEveryCommand(t *testing.T) {
	t.Parallel()
	res := newHome(t).gbu("-h")

	for _, cmd := range []string{"init", "run", "version"} {
		if !strings.Contains(res.stdout, "\n  "+cmd+" ") {
			t.Errorf("usage lacks %s:\n%s", cmd, res.stdout)
		}
	}
}

func TestInitWritesDefaultFile(t *testing.T) {
	t.Parallel()
	h := newHome(t)

	res := h.gbu("init")

	if res.code != cli.ExitOK {
		t.Fatalf("exit = %d, stderr %s", res.code, res.stderr)
	}
	_, err := config.Load(h.config, h.env)
	var errs config.Errors
	if !errors.As(err, &errs) || len(errs) != 2 {
		t.Fatalf("Load(init's file) = %v, want the two \"is empty\" errors", err)
	}
	for _, e := range errs {
		if !strings.Contains(e.Msg, "is empty") {
			t.Errorf("unexpected problem in init's file: %v", e)
		}
	}
	// A dry run reads nothing beyond the config, so the advice doesn't promise it checks more.
	if !strings.Contains(res.stdout, `"gbu run --dry-run" to list what it would back up`) {
		t.Errorf("stdout = %q, want what to do next", res.stdout)
	}
}

func TestInitRefusesToOverwrite(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	path := filepath.Join(t.TempDir(), "mine.json")
	h.writeFile(path, []byte("keep me"))

	res := h.gbu("init", "--config", path)

	if res.code != cli.ExitFailed {
		t.Errorf("exit = %d, want %d", res.code, cli.ExitFailed)
	}
	if !strings.Contains(res.stderr, path) {
		t.Errorf("stderr = %q, want the path", res.stderr)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "keep me" {
		t.Errorf("file = %q, %v; want it unchanged", got, err)
	}
}
