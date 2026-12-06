// Command gbu backs up git repositories to the destinations its config names.
package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/dest/local"
	"github.com/dylanfisher/git-backup-utility/internal/adapter/schedule/cron"
	"github.com/dylanfisher/git-backup-utility/internal/adapter/schedule/launchd"
	"github.com/dylanfisher/git-backup-utility/internal/adapter/schedule/systemd"
	"github.com/dylanfisher/git-backup-utility/internal/adapter/source/list"
	"github.com/dylanfisher/git-backup-utility/internal/cli"
	"github.com/dylanfisher/git-backup-utility/internal/config"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/clock"
	"github.com/dylanfisher/git-backup-utility/internal/lib/command"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// version is set at build time with -ldflags "-X main.version=<VERSION>".
var version = "dev"

func main() {
	ctx, stop := cli.SignalContext()
	code := run(ctx, os.Args[1:], config.OSEnv(), os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run executes one gbu invocation and returns its exit code, so tests can drive it without a
// process, in a temporary home.
func run(ctx context.Context, args []string, env config.Env, stdout, stderr io.Writer) int {
	return cli.Main(ctx, cli.Options{
		Args: args, Env: env, Stdout: stdout, Stderr: stderr, Version: version, Build: build,
		Scheduler: scheduler, Executable: os.Executable,
	})
}

// build makes one adapter per configured source and destination. A settings type with no case
// here is a kind added to config without its adapter, a programming error.
func build(cfg config.Config, g *git.Runner) ([]core.Source, []core.Destination) {
	var sources []core.Source
	for _, s := range cfg.Sources {
		switch set := s.Settings.(type) {
		case config.ListSource:
			sources = append(sources, list.New(s.Name, set.Repos))
		default:
			panic(fmt.Sprintf("gbu: no adapter for source %s's settings %T", s.Name, set))
		}
	}
	var dests []core.Destination
	for _, d := range cfg.Destinations {
		switch set := d.Settings.(type) {
		case config.LocalDestination:
			dests = append(dests, local.New(d.Name, set.Path, g, clock.Real{}))
		default:
			panic(fmt.Sprintf("gbu: no adapter for destination %s's settings %T", d.Name, set))
		}
	}
	return sources, dests
}

// scheduler returns the adapter for a scheduler name from config.Schedulers. A name with no
// case here is a scheduler added to config without its adapter, a programming error.
func scheduler(name, home string) core.Scheduler {
	switch name {
	case config.Cron:
		return cron.New(command.Exec{})
	case config.Launchd:
		return launchd.New(home, os.Getuid(), command.Exec{}, clock.Real{})
	case config.Systemd:
		return systemd.New(home, os.Getuid(), command.Exec{})
	}
	panic(fmt.Sprintf("gbu: no adapter for scheduler %q", name))
}
