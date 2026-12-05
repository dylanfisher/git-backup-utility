package config

import "strings"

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
// option such as --upload-pack.
func (repoRef) decode(d *decoder, path string, n *node) (any, bool) {
	s, ok := text{}.decode(d, path, n)
	if !ok {
		return nil, false
	}
	if strings.HasPrefix(s.(string), "-") {
		d.at(n.off, path, "%q starts with -, which git would read as an option", s)
		return nil, false
	}
	if isGitURL(s.(string)) {
		return s, true
	}
	return absPath{}.decode(d, path, n)
}

// isGitURL reports whether git reads s as a URL rather than a path: it has a scheme
// ("https://", "file://"), or it is scp-like ("git@host:path"), with a colon before any slash.
func isGitURL(s string) bool {
	if strings.Contains(s, "://") {
		return true
	}
	colon := strings.IndexByte(s, ':')
	return colon > 0 && !strings.Contains(s[:colon], "/")
}
