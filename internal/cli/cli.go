// Package cli is gbu's command line: one file per subcommand, each parsing its flags, calling
// core and printing the result. The command table, the exit codes and the usage text live
// here (record 0009).
package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/dylanfisher/git-backup-utility/internal/config"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/clock"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// Exit codes, so a scheduler or a wrapper script can tell the outcomes apart (record 0009).
const (
	// ExitOK means the command did everything it was asked to.
	ExitOK = 0
	// ExitFailed means the command failed: a source, repo or destination failed, the run was
	// canceled, the config has errors, or the run couldn't start.
	ExitFailed = 1
	// ExitUsage means the command line was wrong: an unknown command or flag, or a missing or
	// extra argument.
	ExitUsage = 2
	// ExitLocked means another gbu run holds the lock, so this one backed up nothing.
	ExitLocked = 3
)

// Build turns a loaded config into the run's sources and destinations, every one running git
// through g, reading credentials through creds and logging to log. The entry point supplies
// it, since it is the tier that knows every adapter.
type Build func(cfg config.Config, g *git.Runner, creds *core.Credentials, log *slog.Logger) ([]core.Source, []core.Destination)

// Credentials turns a loaded config's credentials into a resolver that reads environment
// variables through env. The entry point supplies it, as it does Build.
type Credentials func(cfg config.Config, env config.Env) *core.Credentials

// Options is one invocation of gbu. Every field is required.
type Options struct {
	// Args are the command-line arguments without the program name.
	Args []string
	// Env is the environment and home folder the config paths come from.
	Env config.Env
	// Stdout receives a command's result, such as the run summary. Stderr receives usage,
	// errors and the log.
	Stdout io.Writer
	Stderr io.Writer
	// Version is gbu's version, which "gbu version" prints.
	Version string
	// Clock tells gbu status how old the last successful run is.
	Clock clock.Clock
	// Build makes the run's sources and destinations from the config.
	Build Build
	// Scheduler returns the adapter for a scheduler name, one of config.Schedulers, that keeps
	// its files under home.
	Scheduler func(name, home string) core.Scheduler
	// Executable returns the absolute path of the running gbu, which a schedule runs.
	Executable func() (string, error)
	// Credentials makes the resolver for the config's credentials.
	Credentials Credentials
	// Store returns the OS credential store that gbu auth writes to and credentials of kind
	// keychain read from, finding its folders through env.
	Store func(env config.Env) (core.CredentialStore, error)
}

// command is one subcommand. run gets the arguments after the command's name.
type command struct {
	name    string
	summary string
	run     func(ctx context.Context, o Options, args []string) int
}

// commands lists every subcommand in name order. The usage text is generated from it.
func commands() []command {
	return []command{
		{name: "auth", summary: "store a credential in the OS credential store, or remove it", run: runAuth},
		{name: "init", summary: "write a commented default config file", run: runInit},
		{name: "restore", summary: "restore a repo from a destination, or list its archived refs", run: runRestore},
		{name: "run", summary: "back up every repo the config lists, once", run: runRun},
		{name: "schedule", summary: "install, remove or check the scheduled backup", run: runSchedule},
		{name: "status", summary: "report the last run, what failed, and whether backups are current", run: runStatus},
		{name: "verify", summary: "check the cache and every destination's copy of each backed-up repo", run: runVerify},
		{name: "version", summary: "print the gbu version", run: runVersion},
	}
}

// Main runs one invocation and returns its exit code. ctx cancels a run in progress.
func Main(ctx context.Context, o Options) int {
	if len(o.Args) == 0 {
		return usageError(o.Stderr, "")
	}
	name := o.Args[0]
	if name == "-h" || name == "-help" || name == "--help" {
		return write(o.Stderr, o.Stdout, usage(), ExitOK)
	}
	for _, c := range commands() {
		if c.name == name {
			return c.run(ctx, o, o.Args[1:])
		}
	}
	return usageError(o.Stderr, fmt.Sprintf("unknown command %q", name))
}

// usage returns the top-level usage text.
func usage() string {
	var b strings.Builder
	b.WriteString("usage: gbu <command> [flags]\n\ncommands:\n")
	for _, c := range commands() {
		fmt.Fprintf(&b, "  %-9s %s\n", c.name, c.summary)
	}
	b.WriteString("\nRun \"gbu <command> -h\" for a command's flags.\n")
	return b.String()
}

// usageError prints msg, when there is one, and the usage text to stderr, and returns
// ExitUsage.
func usageError(stderr io.Writer, msg string) int {
	if msg != "" {
		msg = "gbu: " + msg + "\n"
	}
	return write(stderr, stderr, msg+usage(), ExitUsage)
}

// parse parses a command's flags. The flag package prints its own message for a bad flag and
// the flag list for -h; both go to a buffer first, so help can go to stdout and an error to
// stderr. It returns ok false with the exit code when the command should stop there.
func parse(o Options, fs *flag.FlagSet, synopsis string, args []string) (code int, ok bool) {
	var out bytes.Buffer
	fs.SetOutput(&out)
	fs.Usage = func() {
		fmt.Fprintf(&out, "usage: gbu %s\n", synopsis)
		fs.PrintDefaults()
	}
	err := fs.Parse(args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		return write(o.Stderr, o.Stdout, out.String(), ExitOK), false
	case err != nil:
		return write(o.Stderr, o.Stderr, out.String(), ExitUsage), false
	case fs.NArg() > 0:
		fmt.Fprintf(&out, "gbu: unexpected argument %q\n", fs.Arg(0))
		fs.Usage()
		return write(o.Stderr, o.Stderr, out.String(), ExitUsage), false
	}
	return ExitOK, true
}

// configFlag adds --config to fs.
func configFlag(fs *flag.FlagSet) *string {
	return fs.String("config", "", "the config file (default $XDG_CONFIG_HOME/gbu/config.json, or ~/.config/gbu/config.json)")
}

// configPath returns the --config value, or the default path when it is empty. A relative
// value is from the working folder, as a shell user expects, and is made absolute so messages
// name the file wherever they are read, such as in a scheduler's log.
func configPath(flagValue string, env config.Env) (string, error) {
	if flagValue != "" {
		return filepath.Abs(flagValue)
	}
	return config.FilePath(env)
}

// loadConfig loads the config file at path. When it has problems, it prints each one and that
// nothing was done, in the words of outcome, such as "nothing was backed up", and returns ok
// false with the exit code.
func loadConfig(o Options, path, outcome string) (cfg config.Config, code int, ok bool) {
	cfg, err := config.Load(path, o.Env)
	if errs := config.Errors(nil); errors.As(err, &errs) {
		return cfg, write(o.Stderr, o.Stderr, fmt.Sprintf("%v\ngbu: the config has %d %s; %s\n",
			errs, len(errs), plural(len(errs), "problem"), outcome), ExitFailed), false
	}
	if err != nil {
		return cfg, fail(o.Stderr, err), false
	}
	return cfg, ExitOK, true
}

// write writes text to w and returns code, or ExitFailed after reporting to stderr when the
// write fails, as it does when stdout is a closed pipe.
func write(stderr, w io.Writer, text string, code int) int {
	if _, err := io.WriteString(w, text); err != nil {
		// stderr may be the writer that failed; there is nowhere else to report it.
		if w != stderr {
			fail(stderr, fmt.Errorf("write output: %w", err))
		}
		return ExitFailed
	}
	return code
}

// fail prints err to stderr and returns ExitFailed.
func fail(stderr io.Writer, err error) int {
	write(stderr, stderr, "gbu: "+err.Error()+"\n", ExitFailed)
	return ExitFailed
}
