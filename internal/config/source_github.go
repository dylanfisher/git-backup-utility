package config

import (
	"path"
	"strings"
)

// GitHubSource is the settings of a source of kind "github": the repos a GitHub token can see
// (record 0011).
type GitHubSource struct {
	// Credential names the credential that holds the GitHub token. Config holds the name only,
	// never the token (record 0003).
	Credential string
	// Affiliations are the values of /user/repos's affiliation parameter. Never empty.
	Affiliations []string
	// Owners keeps only repos whose owner is one of these logins, ignoring case. Empty keeps
	// every owner.
	Owners []string
	// Include keeps only repos whose owner/name matches one of these globs, ignoring case.
	// Empty keeps every repo. Exclude then drops any repo that matches one of its globs.
	Include []string
	Exclude []string
	// Forks, Archived and Private keep repos with that flag; false leaves them out.
	Forks    bool
	Archived bool
	Private  bool
	// Wikis backs up each kept repo's wiki as a repo of its own.
	Wikis bool
	// Pulls backs up each pull request's head commits, refs/pull/<n>/head.
	Pulls bool
}

func (GitHubSource) isSourceSettings() {}

// credentialKey is the github kind's key that names its credential.
const credentialKey = "credential"

// ownerAffiliation is the affiliation for repos the token's user owns, and the default.
const ownerAffiliation = "owner"

func init() {
	globs := list{item: glob{}, noun: "glob"}
	globDoc := " Each glob matches owner/name, ignoring case, as in you/* or */dotfiles; * " +
		"doesn't match a /."
	sources.register(kind[SourceSettings]{
		name:        "github",
		doc:         "back up the repos a GitHub token can see, with their wikis.",
		exampleName: "my-github",
		keys: []key{
			{
				name:     credentialKey,
				typ:      text{},
				required: true,
				example:  exampleGitHubCredential,
				doc: "The name of the credential that holds the GitHub token. A read-only, " +
					"fine-grained token with an expiry is safest; gbu warns when a token can " +
					"write or expires within 14 days.",
			},
			{
				name: "affiliations",
				typ: list{
					item: oneOf{choices: []string{"collaborator", "organization_member", ownerAffiliation}},
					noun: "affiliation",
				},
				def: []string{ownerAffiliation},
				doc: "Which repos to list: \"owner\" (yours), \"collaborator\" (others' repos you " +
					"were added to), \"organization_member\" (repos of your organizations).",
			},
			{
				name: "owners",
				typ:  list{item: text{}, noun: "owner"},
				doc:  "Keep only repos owned by these users or organizations. Absent keeps every owner.",
			},
			{
				name: "include",
				typ:  globs,
				doc:  "Keep only repos that match one of these globs. Absent keeps every repo." + globDoc,
			},
			{
				name: "exclude",
				typ:  globs,
				doc:  "Leave out repos that match one of these globs, after include." + globDoc,
			},
			{name: "forks", typ: boolean{}, def: true, doc: "Back up forks."},
			{name: "archived", typ: boolean{}, def: true, doc: "Back up archived repos."},
			{name: "private", typ: boolean{}, def: true, doc: "Back up private repos."},
			{
				name: "wikis",
				typ:  boolean{},
				def:  true,
				doc: "Back up each repo's wiki as <name>.wiki. A wiki with no pages yet is " +
					"skipped, not failed.",
			},
			{
				name: "pulls",
				typ:  boolean{},
				def:  false,
				doc: "Back up the commits of every pull request, open or closed, as " +
					"refs/pull/<n>/head. A git destination doesn't receive them: hosts refuse " +
					"pushes to refs/pull/.",
			},
		},
		build: func(v values) SourceSettings {
			return GitHubSource{
				Credential:   v.str(credentialKey),
				Affiliations: v.strs("affiliations"),
				Owners:       v.strs("owners"),
				Include:      v.strs("include"),
				Exclude:      v.strs("exclude"),
				Forks:        v.flag("forks"),
				Archived:     v.flag("archived"),
				Private:      v.flag("private"),
				Wikis:        v.flag("wikis"),
				Pulls:        v.flag("pulls"),
			}
		},
	})
}

// glob is a path.Match pattern for a repo's owner/name. A pattern with no / can never match
// one, so it is an error rather than a filter that silently keeps or drops nothing.
type glob struct{}

func (glob) describe() string { return stringNode.describe() }

func (glob) decode(d *decoder, p string, n *node) (any, bool) {
	s, ok := text{}.decode(d, p, n)
	if !ok {
		return nil, false
	}
	pattern := s.(string)
	if _, err := path.Match(pattern, ""); err != nil {
		d.at(n.off, p, "%q isn't a valid glob", pattern)
		return nil, false
	}
	if !strings.Contains(pattern, "/") {
		d.at(n.off, p, "%q has no /; globs match owner/name, such as */%s", pattern, pattern)
		return nil, false
	}
	return pattern, true
}
