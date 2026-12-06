package config

import (
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// GitDestination is the settings of a destination of kind "git": a repo per backed-up repo on
// another git host or a NAS, which gbu pushes to (record 0005).
type GitDestination struct {
	// URL gives each repo's target from its host, owner and name.
	URL git.RemoteTemplate
	// Init creates a missing target with `git init --bare`. Config allows it only for an ssh or
	// file URL, where git can run a command on the target's side.
	Init bool
	// Credential names the credential sent to an https target's host, with Username. Empty
	// sends none: the user's own credential helper isn't consulted (record 0007), so an https
	// target that needs a login needs one.
	Credential string
	// Username is sent with the credential.
	Username string
}

func (GitDestination) isDestinationSettings() {}

const (
	urlKey      = "url"
	initKey     = "init"
	usernameKey = "username"
)

// tokenUsername is the default username sent with a token: GitHub's docs use it, and hosts
// that ignore the username accept it.
const tokenUsername = "x-access-token"

func init() {
	destinations.register(kind[DestinationSettings]{
		name:        "git",
		doc:         "push each repo to a repo of its own on another git host, or on a NAS over ssh.",
		exampleName: "nas",
		keys: []key{{
			name:     urlKey,
			typ:      remoteTemplate{},
			required: true,
			example:  "ssh://nas/volume1/backups/{host}/{owner}/{name}.git",
			doc: "The target's URL: ssh://, https://, file:// or host:path, with " +
				"{owner} and {name}, and optionally {host}, in the path. Without {host}, two " +
				"hosts' repos with the same owner and name would share a target, and the run " +
				"fails the second.",
		}, {
			name: initKey,
			typ:  boolean{},
			def:  false,
			doc: "Create a missing target with git init --bare, and point its HEAD at the " +
				"default branch on every run. Needs an ssh:// or host:path URL whose host has " +
				"git, or a file:// URL. Without it, each target must already exist.",
		}, {
			name: credentialKey,
			typ:  text{},
			doc: "The name of the credential sent to an https:// url's host when pushing. " +
				"Your own git credential helper isn't used, so a host that needs a login needs " +
				"this. Over ssh, your ssh keys are used instead.",
		}, {
			name: usernameKey,
			typ:  text{},
			def:  tokenUsername,
			doc: "The username sent with the credential. Some hosts, such as Gitea, want the " +
				"account's name; GitHub accepts any.",
		}},
		check: func(v values) string {
			t := v[urlKey].(git.RemoteTemplate)
			if v.flag(initKey) && !t.CanInit() {
				return `"init" needs an ssh:// or host:path url, where git can run a command on ` +
					`the target's host; over ` + t.Scheme() + `, create each repo on the host first`
			}
			if v.str(credentialKey) != "" && t.Scheme() != schemeHTTPS {
				return `"credential" needs an https:// url; over ` + t.Scheme() + `, git uses your ` +
					`ssh keys or the file system instead`
			}
			return ""
		},
		build: func(v values) DestinationSettings {
			return GitDestination{
				URL: v[urlKey].(git.RemoteTemplate), Init: v.flag(initKey),
				Credential: v.str(credentialKey), Username: v.str(usernameKey),
			}
		},
	})
}

// remoteTemplate is a git URL with placeholders, checked by git.ParseRemoteTemplate.
type remoteTemplate struct{}

func (remoteTemplate) describe() string { return "a git URL" }

func (remoteTemplate) decode(d *decoder, path string, n *node) (any, bool) {
	s, ok := text{}.decode(d, path, n)
	if !ok {
		return nil, false
	}
	t, err := git.ParseRemoteTemplate(s.(string))
	if err != nil {
		d.at(n.off, path, "%s", err.Error())
		return nil, false
	}
	return t, true
}
