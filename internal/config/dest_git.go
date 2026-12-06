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
}

func (GitDestination) isDestinationSettings() {}

const (
	urlKey  = "url"
	initKey = "init"
)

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
			doc: "The target's URL: ssh://, https://, http://, file:// or host:path, with " +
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
		}},
		check: func(v values) string {
			if t := v[urlKey].(git.RemoteTemplate); v.flag(initKey) && !t.CanInit() {
				return `"init" needs an ssh:// or host:path url, where git can run a command on ` +
					`the target's host; over ` + t.Scheme() + `, create each repo on the host first`
			}
			return ""
		},
		build: func(v values) DestinationSettings {
			return GitDestination{URL: v[urlKey].(git.RemoteTemplate), Init: v.flag(initKey)}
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
