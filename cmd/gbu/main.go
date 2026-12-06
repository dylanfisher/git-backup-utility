// Command gbu backs up git repositories to the destinations its config names.
package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	gitdest "github.com/dylanfisher/git-backup-utility/internal/adapter/dest/git"
	"github.com/dylanfisher/git-backup-utility/internal/adapter/dest/local"
	"github.com/dylanfisher/git-backup-utility/internal/adapter/dest/s3"
	"github.com/dylanfisher/git-backup-utility/internal/adapter/schedule/cron"
	"github.com/dylanfisher/git-backup-utility/internal/adapter/schedule/launchd"
	"github.com/dylanfisher/git-backup-utility/internal/adapter/schedule/systemd"
	"github.com/dylanfisher/git-backup-utility/internal/adapter/secret/command"
	"github.com/dylanfisher/git-backup-utility/internal/adapter/secret/env"
	"github.com/dylanfisher/git-backup-utility/internal/adapter/secret/file"
	"github.com/dylanfisher/git-backup-utility/internal/adapter/source/github"
	"github.com/dylanfisher/git-backup-utility/internal/adapter/source/list"
	"github.com/dylanfisher/git-backup-utility/internal/cli"
	"github.com/dylanfisher/git-backup-utility/internal/config"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/clock"
	runner "github.com/dylanfisher/git-backup-utility/internal/lib/command"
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
		Credentials: credentials,
	})
}

// credentials makes one credential source per configured credential, reading environment
// variables through e. A settings type with no case here is a kind added to config without
// its adapter, a programming error.
func credentials(cfg config.Config, e config.Env) *core.Credentials {
	srcs := map[string]core.CredentialSource{}
	for _, c := range cfg.Credentials {
		switch set := c.Settings.(type) {
		case config.EnvCredential:
			srcs[c.Name] = env.New(set.Variable, e.Getenv)
		case config.FileCredential:
			srcs[c.Name] = file.New(set.Path)
		case config.CommandCredential:
			srcs[c.Name] = command.New(set.Command)
		default:
			panic(fmt.Sprintf("gbu: no adapter for credential %s's settings %T", c.Name, set))
		}
	}
	return core.NewCredentials(srcs)
}

// build makes one adapter per configured source and destination. A settings type with no case
// here is a kind added to config without its adapter, a programming error.
func build(cfg config.Config, g *git.Runner, creds *core.Credentials, log *slog.Logger) ([]core.Source, []core.Destination) {
	var sources []core.Source
	for _, s := range cfg.Sources {
		switch set := s.Settings.(type) {
		case config.GitHubSource:
			sources = append(sources, github.New(github.Options{
				Name:         s.Name,
				Credential:   set.Credential,
				Token:        unresolved(set.Credential),
				APIURL:       github.APIURL,
				GitHost:      github.GitHost,
				Client:       github.NewHTTPClient(apiTimeout),
				Clock:        clock.Real{},
				Log:          log,
				Affiliations: set.Affiliations,
				Owners:       set.Owners,
				Include:      set.Include,
				Exclude:      set.Exclude,
				Forks:        set.Forks,
				Archived:     set.Archived,
				Private:      set.Private,
				Wikis:        set.Wikis,
			}))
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
		case config.GitDestination:
			dests = append(dests, gitdest.New(d.Name, set.URL, set.Init, g, clock.Real{}))
		case config.S3Destination:
			opts := s3.Options{
				Name: d.Name, Bucket: set.Bucket, Prefix: set.Prefix, Region: set.Region,
				Endpoint: set.Endpoint, PathStyle: set.PathStyle, Git: g, Clock: clock.Real{},
			}
			if !set.DefaultChain {
				opts.Credentials, opts.AccessKeyID, opts.SecretAccessKey = creds, set.AccessKeyID, set.SecretAccessKey
			}
			dests = append(dests, s3.New(opts))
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
		return cron.New(runner.Exec{})
	case config.Launchd:
		return launchd.New(home, os.Getuid(), runner.Exec{}, clock.Real{})
	case config.Systemd:
		return systemd.New(home, os.Getuid(), runner.Exec{})
	}
	panic(fmt.Sprintf("gbu: no adapter for scheduler %q", name))
}

// apiTimeout bounds each request to a host's API, so a hung connection fails the listing
// instead of blocking every scheduled run after it.
const apiTimeout = 5 * time.Minute

// unresolved returns a token getter that fails: build doesn't receive the credential
// resolver, so a github source fails its listing with an error that names the credential.
func unresolved(name string) func(context.Context) (string, error) {
	return func(context.Context) (string, error) {
		return "", fmt.Errorf("credential %q isn't passed to github sources yet", name)
	}
}
