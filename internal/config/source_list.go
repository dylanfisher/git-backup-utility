package config

import (
	"strings"

	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// ListSource is the settings of a source of kind "list": a fixed list of git repos.
type ListSource struct {
	// Repos holds git URLs, as git accepts them, and local repo paths. A path is absolute, with
	// a leading ~ already expanded.
	Repos []string
}

func (ListSource) isSourceSettings() {}

func init() {
	sources.register(kind[SourceSettings]{
		name:        "list",
		doc:         "back up a fixed list of git repos, by URL or by path on this computer.",
		exampleName: "my-repos",
		keys: []key{{
			name:     "repos",
			typ:      list{item: repoRef{}, noun: "repo"},
			required: true,
			example:  []string{"https://github.com/you/project.git", "~/code/notes"},
			doc: "Git URLs (https://, ssh://, git@host:path) or repo paths. A path is absolute " +
				"or starts with ~/.",
		}},
		build: func(v values) SourceSettings { return ListSource{Repos: v.strs("repos")} },
	})
}

// repoRef is a "repos" entry: a git URL, kept as written, or a local path, made absolute.
type repoRef struct{}

func (repoRef) describe() string { return "a git URL or a path" }

// decode keeps a URL as written, because git, not gbu, decides what a URL means, and cleans a
// path. An entry starting with - is an error whatever follows, since git would read it as an
// option such as --upload-pack. A scp-style host:path with no host is an error too.
func (repoRef) decode(d *decoder, path string, n *node) (any, bool) {
	s, ok := text{}.decode(d, path, n)
	if !ok {
		return nil, false
	}
	if strings.HasPrefix(s.(string), "-") {
		d.at(n.off, path, "%q starts with -, which git would read as an option", s)
		return nil, false
	}
	if git.IsURL(s.(string)) {
		return s, true
	}
	if git.IsSCP(s.(string)) {
		// git would run ssh with no host, and the list source couldn't name the repo, so
		// every run would fail it.
		if git.SCPHost(s.(string)) == "" {
			d.at(n.off, path, "%q is a host:path with no host; write host:path, or an absolute path", s)
			return nil, false
		}
		return s, true
	}
	return absPath{}.decode(d, path, n)
}
