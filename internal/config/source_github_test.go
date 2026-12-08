package config

import (
	"errors"
	"reflect"
	"testing"
)

// githubSrc is a config with one github source whose keys are extra, after kind and name.
func githubSrc(extra string) string {
	return `{"sources": [{"kind": "github", "name": "gh", ` + extra + `}],
"destinations": [{"kind": "local", "name": "d", "path": "/d"}]}`
}

func TestParseGitHubSourceDefaults(t *testing.T) {
	t.Parallel()
	cfg, err := parse("c.json", []byte(githubSrc(`"credential": "token"`)), testHome)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	want := GitHubSource{
		Credential:   "token",
		Affiliations: []string{"owner"},
		Forks:        true,
		Archived:     true,
		Private:      true,
		Wikis:        true,
	}
	if got := cfg.Sources[0].Settings; !reflect.DeepEqual(got, want) {
		t.Errorf("settings = %+v, want %+v", got, want)
	}
}

func TestParseGitHubSourceSetKeys(t *testing.T) {
	t.Parallel()
	src := githubSrc(`"credential": "token",
	  "affiliations": ["owner", "organization_member"],
	  "owners": ["me", "my-org"],
	  "include": ["me/*", "my-org/tools-*"],
	  "exclude": ["*/scratch"],
	  "forks": false, "archived": false, "private": false, "wikis": false, "pulls": true`)

	cfg, err := parse("c.json", []byte(src), testHome)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	want := GitHubSource{
		Credential:   "token",
		Affiliations: []string{"owner", "organization_member"},
		Owners:       []string{"me", "my-org"},
		Include:      []string{"me/*", "my-org/tools-*"},
		Exclude:      []string{"*/scratch"},
		Pulls:        true,
	}
	if got := cfg.Sources[0].Settings; !reflect.DeepEqual(got, want) {
		t.Errorf("settings = %+v, want %+v", got, want)
	}
}

func TestParseGitHubSourceErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, extra, want string
	}{
		{"missing credential", `"wikis": true`, `sources[0]: missing required key "credential"`},
		{
			"unknown affiliation", `"credential": "t", "affiliations": ["member"]`,
			`sources[0].affiliations[0]: "member" isn't one of: collaborator, organization_member, owner`,
		},
		{
			"empty affiliations", `"credential": "t", "affiliations": []`,
			`sources[0].affiliations: is empty; add at least one affiliation`,
		},
		{
			"boolean as a string", `"credential": "t", "forks": "no"`,
			`sources[0].forks: want true or false, got a string`,
		},
		{
			"bad glob", `"credential": "t", "include": ["me/[a"]`,
			`sources[0].include[0]: "me/[a" isn't a valid glob`,
		},
		{
			"glob without a slash", `"credential": "t", "exclude": ["scratch"]`,
			`sources[0].exclude[0]: "scratch" has no /; globs match owner/name, such as */scratch`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := parse("c.json", []byte(githubSrc(tc.extra)), testHome)
			var errs Errors
			if !errors.As(err, &errs) || len(errs) != 1 || errs[0].Msg != tc.want {
				t.Errorf("error = %v, want only %q", err, tc.want)
			}
		})
	}
}
