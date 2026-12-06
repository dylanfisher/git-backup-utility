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
	code := run(ctx, os.Args[1:], config.OSEnv(), githubCom, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// githubCom is where github sources list repos and fetch them from.
var githubCom = githubHosts{api: github.APIURL, git: github.GitHost}

// githubHosts are a github source's API root and the host its repos' clone URLs must be on.
// Tests point them at local servers.
type githubHosts struct{ api, git string }

// run executes one gbu invocation and returns its exit code, so tests can drive it without a
// process, in a temporary home, with github sources at gh.
func run(ctx context.Context, args []string, env config.Env, gh githubHosts, stdout, stderr io.Writer) int {
	return cli.Main(ctx, cli.Options{
		Args: args, Env: env, Stdout: stdout, Stderr: stderr, Version: version, Clock: clock.Real{}, Build: gh.build,
		Scheduler: scheduler, Executable: os.Executable,
		Credentials: credentials, Store: store,
	})
}

// credentials makes one credential source per configured credential, reading environment
// variables through e and this machine's credential store.
func credentials(cfg config.Config, e config.Env) *core.Credentials {
	return credentialsFrom(cfg, e, store)
}

// credentialsFrom makes one credential source per configured credential, reading environment
// variables through e and stored credentials from what newStore returns. A settings type with
// no case here is a kind added to config without its adapter, a programming error.
func credentialsFrom(cfg config.Config, e config.Env, newStore func(config.Env) (core.CredentialStore, error)) *core.Credentials {
	srcs := map[string]core.CredentialSource{}
	for _, c := range cfg.Credentials {
		switch set := c.Settings.(type) {
		case config.EnvCredential:
			srcs[c.Name] = env.New(set.Variable, e.Getenv)
		case config.FileCredential:
			srcs[c.Name] = file.New(set.Path)
		case config.CommandCredential:
			srcs[c.Name] = command.New(set.Command)
		case config.KeychainCredential:
			st, err := newStore(e)
			if err != nil {
				srcs[c.Name] = core.CredentialSourceFunc(func(context.Context) (core.Secret, error) { return core.Secret{}, err })
				continue
			}
			srcs[c.Name] = core.StoredCredential(st, c.Name)
		default:
			panic(fmt.Sprintf("gbu: no adapter for credential %s's settings %T", c.Name, set))
		}
	}
	return core.NewCredentials(srcs)
}

// build makes one adapter per configured source and destination, github sources at gh's
// hosts. A settings type with no case here is a kind added to config without its adapter, a
// programming error.
func (gh githubHosts) build(cfg config.Config, g *git.Runner, creds *core.Credentials, log *slog.Logger) ([]core.Source, []core.Destination) {
	var sources []core.Source
	for _, s := range cfg.Sources {
		switch set := s.Settings.(type) {
		case config.GitHubSource:
			sources = append(sources, github.New(github.Options{
				Name:         s.Name,
				Credential:   set.Credential,
				Token:        token(creds, set.Credential),
				APIURL:       gh.api,
				GitHost:      gh.git,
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
			var auth core.Auth
			if set.Credential != "" {
				auth = core.Auth{Credential: set.Credential, Username: set.Username}
			}
			dests = append(dests, gitdest.New(d.Name, set.URL, set.Init, auth, creds, g, clock.Real{}))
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

// token returns a token getter that resolves the credential called name.
func token(creds *core.Credentials, name string) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		s, err := creds.Resolve(ctx, name)
		return s.Reveal(), err
	}
}
