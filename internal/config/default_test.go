package config

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestDefaultFileParsesAndAsksForSourcesAndDestinations(t *testing.T) {
	t.Parallel()
	src := DefaultFile()

	_, err := parse("config.json", src, testHome)

	// The file can't name the user's repos or folder, so the only problems in it are the two
	// empty lists, and their messages say what to add.
	var errs Errors
	if !errors.As(err, &errs) {
		t.Fatalf("parse(DefaultFile()) error = %v, want Errors\n%s", err, src)
	}
	var got []string
	for _, e := range errs {
		got = append(got, e.Msg)
	}
	want := []string{
		"destinations: is empty; add at least one destination",
		"sources: is empty; add at least one source",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("errors = %q, want %q\n%s", got, want, src)
	}
}

func TestDefaultFileWithExamplesValidates(t *testing.T) {
	t.Parallel()
	src := renderDefault(true)

	cfg, err := parse("config.json", src, testHome)
	if err != nil {
		t.Fatalf("parse: %v\n%s", err, src)
	}

	want := Config{
		Sources: []Source{
			{Name: "my-github", Settings: GitHubSource{
				Credential: "github", Affiliations: []string{"owner"},
				Forks: true, Archived: true, Private: true, Wikis: true,
			}},
			{Name: "my-repos", Settings: ListSource{Repos: []string{
				"https://github.com/you/project.git", "/home/u/code/notes",
			}}},
		},
		Destinations: []Destination{
			{Name: "nas", Settings: GitDestination{URL: mustTemplate(t, "ssh://nas/volume1/backups/{host}/{owner}/{name}.git"), Username: "x-access-token"}},
			{Name: "backup-disk", Settings: LocalDestination{Path: "/home/u/Backups/git"}},
			{Name: "s3-backup", Settings: S3Destination{
				Bucket: "my-git-backups", Region: "us-east-1",
				AccessKeyID: "aws-key-id", SecretAccessKey: "aws-secret-key",
			}},
		},
		Concurrency:      4,
		RepackInterval:   7 * 24 * time.Hour,
		ArchiveRetention: 365 * 24 * time.Hour,
		Schedule:         Schedule{Every: Daily, Hour: 3, Scheduler: "cron"},
		Credentials: []Credential{
			{Name: "github-cli", Settings: CommandCredential{Command: "gh auth token"}},
			{Name: "github", Settings: EnvCredential{Variable: "GITHUB_TOKEN"}},
			{Name: "github-file", Settings: FileCredential{Path: "/home/u/.config/gbu/github-token"}},
			{Name: "github-keychain", Settings: KeychainCredential{}},
		},
		Hooks: Hooks{
			OnFailure: `curl -fsS -m 10 --retry 3 -d "$GBU_SUMMARY" https://ntfy.sh/your-topic`,
			OnSuccess: "curl -fsS -m 10 --retry 3 https://hc-ping.com/your-check-uuid",
		},
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Errorf("parse =\n%+v\nwant\n%+v", cfg, want)
	}
}

func TestDefaultFileExamplesAreItsCommentedLines(t *testing.T) {
	t.Parallel()
	// Uncommenting the example lines by hand gives the file renderDefault(true) returns, so the
	// test above covers what a user gets by uncommenting.
	commented := strings.Split(string(DefaultFile()), "\n")
	plain := strings.Split(string(renderDefault(true)), "\n")
	if len(commented) != len(plain) {
		t.Fatalf("the files have %d and %d lines, want the same", len(commented), len(plain))
	}
	changed := 0
	for i := range commented {
		if commented[i] == plain[i] {
			continue
		}
		changed++
		if strings.Replace(commented[i], "// ", "", 1) != plain[i] {
			t.Errorf("line %d: %q doesn't uncomment to %q", i+1, commented[i], plain[i])
		}
	}
	want := len(sources.kinds) + len(destinations.kinds) + len(credentials.kinds)
	for _, k := range sortedTopKeys() {
		if k.def == nil && k.example != nil {
			want++
		}
	}
	if changed != want {
		t.Errorf("%d example lines, want %d: one per kind and per optional key with an example", changed, want)
	}
}

func TestDefaultFileDocumentsEveryKey(t *testing.T) {
	t.Parallel()
	src := string(DefaultFile())
	var docs []string
	for _, k := range sortedTopKeys() {
		docs = append(docs, k.doc)
	}
	for _, l := range []interface{ docLines() []string }{sources, destinations} {
		docs = append(docs, l.docLines()...)
	}
	var text []string
	for line := range strings.SplitSeq(src, "\n") {
		text = append(text, strings.TrimPrefix(strings.TrimSpace(line), "//"))
	}
	flat := strings.Join(strings.Fields(strings.Join(text, " ")), " ")
	for _, d := range docs {
		if !strings.Contains(flat, strings.Join(strings.Fields(d), " ")) {
			t.Errorf("the default file lacks %q", d)
		}
	}
	for _, name := range []string{"sources", "destinations", "concurrency", "kind", "name", "repos", "path"} {
		if !strings.Contains(src, fmt.Sprintf("%q", name)) {
			t.Errorf("the default file doesn't mention %q", name)
		}
	}
}
