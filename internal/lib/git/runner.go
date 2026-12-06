// Package git runs the git binary: one helper that every invocation goes through, and the
// operations built on it. It knows nothing about the program that uses it.
package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/lib/command"
)

// defaultWaitDelay is how long a canceled git gets to exit after SIGTERM, and how long Wait
// waits for a grandchild that still holds git's output pipes, before the process is killed and
// the pipes closed.
const defaultWaitDelay = 5 * time.Second

const (
	// endOfOptions stops git reading the arguments after it as options, so a URL or ref name
	// that starts with "-" stays an argument. Every git since 2.24 accepts it.
	endOfOptions = "--end-of-options"
	// stdinFlag makes a command read its input, such as ref updates or object IDs, from stdin.
	stdinFlag = "--stdin"
	head      = "HEAD"
	// versionCmd is the subcommand that prints git's version, and the second word it prints.
	versionCmd = "version"
)

// Options configures New.
type Options struct {
	// Path is the git binary to run. Empty means the first "git" on PATH.
	Path string
	// Timeout is the deadline for each git invocation. It must be positive.
	Timeout time.Duration
}

// Runner runs one git binary with a fixed environment and a deadline per invocation. It is
// safe for concurrent use.
type Runner struct {
	path    string
	timeout time.Duration
	version version
	// waitDelay is defaultWaitDelay outside tests.
	waitDelay time.Duration
	// cred, when set, is sent to remotes at its URL (WithCredential). A pointer, so fmt
	// printing a Runner shows an address, not the password.
	cred *Credential
}

// Cmd is one git invocation.
type Cmd struct {
	// GitDir is passed as --git-dir, so git never searches for a repository. Empty runs without
	// one, for commands that need none.
	GitDir string
	// Dir is the working directory. Empty means "/", so a repository that happens to contain
	// the caller's working directory can't contribute its config.
	Dir string
	// Args are the subcommand and its arguments.
	Args []string
	// Stdin is the child's standard input. Nil means none.
	Stdin io.Reader
	// Stdout, when set, receives the child's standard output as it is written, for output too
	// large to hold, and Run returns none. Nil means Run returns it.
	Stdout io.Writer
	// Env holds extra KEY=VALUE variables for this child only, after the runner's own. They are
	// never written into errors.
	Env []string
}

// New returns a Runner for the git binary opts names, after checking that its version is at
// least MinVersion.
func New(ctx context.Context, opts Options) (*Runner, error) {
	if opts.Timeout <= 0 {
		return nil, fmt.Errorf("git: timeout must be positive, got %v", opts.Timeout)
	}
	path := opts.Path
	if path == "" {
		found, err := exec.LookPath("git")
		if err != nil {
			return nil, fmt.Errorf("git: no git binary on PATH; gbu needs git %s or later: %w", minVersion, err)
		}
		path = found
	}
	r := &Runner{path: path, timeout: opts.Timeout, waitDelay: defaultWaitDelay}
	out, err := r.Run(ctx, Cmd{Args: []string{versionCmd}})
	if err != nil {
		return nil, err
	}
	v, err := parseVersion(string(out))
	if err != nil {
		return nil, fmt.Errorf("git: %s: %w", path, err)
	}
	if v.less(minVersion) {
		return nil, fmt.Errorf("git: %s is version %s; gbu needs %s or later", path, v, minVersion)
	}
	r.version = v
	return r, nil
}

// Run runs git with the runner's environment and deadline and returns its standard output,
// unless c.Stdout takes it. A failure is an *Error that carries git's standard error,
// returned with whatever git wrote to standard output before it failed. When ctx is canceled
// or the deadline passes, git and every process it started are terminated, and the *Error
// wraps ctx.Err().
func (r *Runner) Run(ctx context.Context, c Cmd) ([]byte, error) {
	args, credEnv := credentialArgs(r.cred)
	if c.GitDir != "" {
		if err := checkAbs("git dir", c.GitDir); err != nil {
			return nil, err
		}
		args = append(args, "--git-dir="+c.GitDir)
	}
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	args = append(args, c.Args...)

	cmd := exec.CommandContext(ctx, r.path, args...)
	cmd.Dir = c.Dir
	if cmd.Dir == "" {
		cmd.Dir = "/"
	}
	cmd.Env = append(append(baseEnv(os.Environ()), credEnv...), c.Env...)
	cmd.Stdin = c.Stdin
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	if c.Stdout != nil {
		cmd.Stdout = c.Stdout
	}
	cmd.Stderr = &stderr
	// git starts helpers of its own (git-remote-https, ssh, index-pack). A new session makes
	// git the leader of a process group that holds all of them, so a cancel reaches them all.
	// The session also has no controlling terminal, so ssh fails instead of stopping the run
	// to ask for a passphrase or a host key. SIGTERM, not SIGKILL, so git removes its lock
	// files.
	err := command.RunInGroup(ctx, cmd, command.Group{Session: true, Signal: syscall.SIGTERM, WaitDelay: r.waitDelay})
	if kerr := (*command.KillError)(nil); errors.As(err, &kerr) {
		return nil, fmt.Errorf("git: %w", err)
	}
	if err == nil {
		return stdout.Bytes(), nil
	}
	gerr := &Error{Subcommand: subcommand(c.Args), ExitCode: -1, Stderr: strings.TrimSpace(stderr.String()), Err: err}
	if ctx.Err() != nil {
		gerr.Err = ctx.Err()
	} else if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
		gerr.ExitCode = exit.ExitCode()
	}
	return stdout.Bytes(), gerr
}

// baseEnv returns parent with every GIT_* variable removed, except those that choose the ssh
// command, plus the variables every git child gets. The removed ones include
// GIT_CONFIG_PARAMETERS, GIT_CONFIG_COUNT and GIT_DIR, which would bring outside config or a
// different repository into the run.
func baseEnv(parent []string) []string {
	env := make([]string, 0, len(parent)+4)
	for _, kv := range parent {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "GIT_") && !keptGitVars[name] {
			continue
		}
		env = append(env, kv)
	}
	return append(env,
		// A missing credential fails instead of waiting for a terminal no one is at.
		"GIT_TERMINAL_PROMPT=0",
		// Neither the system nor the user's global config applies (record 0007).
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		// Only these transports run. Others, such as fd:: or a git-remote-<name> found on
		// PATH, are refused.
		"GIT_ALLOW_PROTOCOL=file:git:http:https:ssh",
		// Messages stay in English, so callers can parse them.
		"LC_ALL=C",
	)
}

// keptGitVars are the GIT_* variables a child inherits. They pick the ssh command, which
// belongs to the user's ssh setup rather than to git's config.
var keptGitVars = map[string]bool{
	"GIT_SSH":         true,
	"GIT_SSH_COMMAND": true,
	"GIT_SSH_VARIANT": true,
}

// checkAbs refuses a relative path, which git would resolve against the child's working
// directory, "/", rather than the caller's.
func checkAbs(what, path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("git: %s %q must be an absolute path", what, path)
	}
	return nil
}

// subcommand returns the first argument that isn't an option, for naming a call in errors.
func subcommand(args []string) string {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			return a
		}
	}
	return ""
}
