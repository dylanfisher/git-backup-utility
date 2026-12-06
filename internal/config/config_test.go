package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const testHome = "/home/u"

func TestParseValidConfig(t *testing.T) {
	t.Parallel()
	src := `// My backups.
{
  "sources": [
    {
      "kind": "list",
      "name": "mine", // used in logs
      "repos": [
        "https://github.com/me/a.git", // a URL holds // but isn't a comment
        "git@github.com:me/b.git",
        "~/code/c",
        "/srv/git/d.git/",
        "/srv/f://g/", // a path: a slash comes before the first colon
      ],
    },
  ],
  "destinations": [
    {"kind": "local", "name": "disk", "path": "~"},
    {"kind": "local", "name": "nas", "path": "/Volumes/nas/git/"},
  ],
}
`
	cfg, err := parse("c.json", []byte(src), testHome)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	want := Config{
		Sources: []Source{{Name: "mine", Settings: ListSource{Repos: []string{
			"https://github.com/me/a.git", "git@github.com:me/b.git", "/home/u/code/c", "/srv/git/d.git", "/srv/f:/g",
		}}}},
		Destinations: []Destination{
			{Name: "disk", Settings: LocalDestination{Path: "/home/u"}},
			{Name: "nas", Settings: LocalDestination{Path: "/Volumes/nas/git"}},
		},
		Concurrency:    4,
		RepackInterval: 7 * 24 * time.Hour,
		Schedule:       Schedule{Every: Daily, Hour: 3},
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Errorf("parse =\n%+v\nwant\n%+v", cfg, want)
	}
}

func TestParseSetConcurrency(t *testing.T) {
	t.Parallel()
	src := `{"sources": [{"kind": "list", "name": "s", "repos": ["/r"]}],
	         "destinations": [{"kind": "local", "name": "d", "path": "/d"}],
	         "concurrency": 9}`

	cfg, err := parse("c.json", []byte(src), testHome)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.Concurrency != 9 {
		t.Errorf("Concurrency = %d, want 9", cfg.Concurrency)
	}
}

// archive_days is optional: absent keeps archive refs forever, and a value is from 7 to
// 36500. Zero is refused rather than read as "forever", so a value always means a retention.
func TestParseArchiveDays(t *testing.T) {
	t.Parallel()
	cfg, err := parse("c.json", []byte(validSrc(`  "concurrency": 4`)), testHome)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.ArchiveRetention != 0 {
		t.Errorf("ArchiveRetention without the key = %v, want 0", cfg.ArchiveRetention)
	}
	cfg, err = parse("c.json", []byte(validSrc(`  "archive_days": 90`)), testHome)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if want := 90 * 24 * time.Hour; cfg.ArchiveRetention != want {
		t.Errorf("ArchiveRetention = %v, want %v", cfg.ArchiveRetention, want)
	}
	for src, want := range map[string]string{
		`  "archive_days": 0`:     `archive_days: must be at least 7, got 0`,
		`  "archive_days": 6`:     `archive_days: must be at least 7, got 6`,
		`  "archive_days": 36501`: `archive_days: must be at most 36500, got 36501`,
	} {
		_, err := parse("c.json", []byte(validSrc(src)), testHome)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("parse(%s) = %v, want %q", src, err, want)
		}
	}
}

func TestParseRepackDays(t *testing.T) {
	t.Parallel()
	cfg, err := parse("c.json", []byte(validSrc(`  "repack_days": 30`)), testHome)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if want := 30 * 24 * time.Hour; cfg.RepackInterval != want {
		t.Errorf("RepackInterval = %v, want %v", cfg.RepackInterval, want)
	}
	for src, want := range map[string]string{
		`  "repack_days": 0`:   `4:18: repack_days: must be at least 1, got 0`,
		`  "repack_days": 366`: `4:18: repack_days: must be at most 365, got 366`,
	} {
		_, err := parse("c.json", []byte(validSrc(src)), testHome)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("parse(%s) = %v, want %q", src, err, want)
		}
	}
}

// validSrc fills the required keys around extra, so a test can show one problem at a time. Its
// first line is the opening brace and extra starts on line 4.
func validSrc(extra string) string {
	return "{\n" +
		`  "sources": [{"kind": "list", "name": "s", "repos": ["/r"]}],` + "\n" +
		`  "destinations": [{"kind": "local", "name": "d", "path": "/d"}],` + "\n" +
		extra + "\n}"
}

func TestParseErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		src  string
		want []string // "line:column: message"; a want ending in "…" matches as a prefix
	}{
		{"unknown key", validSrc(`  "concurency": 4`), []string{
			`4:3: unknown key "concurency"`,
		}},
		{"wrong type", validSrc(`  "concurrency": "4"`), []string{
			`4:18: concurrency: want an integer, got a string`,
		}},
		{"null", validSrc(`  "concurrency": null`), []string{
			`4:18: concurrency: want an integer, got null`,
		}},
		{"below the minimum", validSrc(`  "concurrency": 0`), []string{
			`4:18: concurrency: must be at least 1, got 0`,
		}},
		{"not a whole number", validSrc(`  "concurrency": 2.5`), []string{
			`4:18: concurrency: want a whole number written without a fraction or exponent, got 2.5`,
		}},
		{"whole number with a fraction", validSrc(`  "concurrency": 1.0`), []string{
			`4:18: concurrency: want a whole number written without a fraction or exponent, got 1.0`,
		}},
		{"exponent", validSrc(`  "concurrency": 1e1`), []string{
			`4:18: concurrency: want a whole number written without a fraction or exponent, got 1e1`,
		}},
		{"above the maximum", validSrc(`  "concurrency": 65`), []string{
			`4:18: concurrency: must be at most 64, got 65`,
		}},
		{"too large for an integer", validSrc(`  "concurrency": 99999999999999999999`), []string{
			`4:18: concurrency: must be at most 64, got 99999999999999999999`,
		}},
		{"byte order mark", "\xef\xbb\xbf{\"concurrency\": \"x\"}", []string{
			`1:1: missing required key "destinations"`,
			`1:1: missing required key "sources"`,
			`1:17: concurrency: want an integer, got a string`,
		}},
		{"repo that git would read as an option", "{\n" +
			`"sources": [{"kind": "list", "name": "s", "repos": ["--upload-pack=touch:x"]}],` + "\n" +
			`"destinations": [{"kind": "local", "name": "d", "path": "/d"}]}`, []string{
			`2:53: sources[0].repos[0]: "--upload-pack=touch:x" starts with -, which git would read as an option`,
		}},
		{"scp-style repo with no host", "{\n" +
			`"sources": [{"kind": "list", "name": "s", "repos": [":me/a", "me@:a"]}],` + "\n" +
			`"destinations": [{"kind": "local", "name": "d", "path": "/d"}]}`, []string{
			`2:53: sources[0].repos[0]: ":me/a" is a host:path with no host; write host:path, or an absolute path`,
			`2:62: sources[0].repos[1]: "me@:a" is a host:path with no host; write host:path, or an absolute path`,
		}},
		{"syntax error on the last byte", `{"a": }`, []string{
			`1:7: invalid JSON: missing value after object key`,
		}},
		{"comma after a colon", `{"a":,}`, []string{
			`1:6: invalid JSON: invalid character ',' looking for beginning of value`,
		}},
		{"missing required keys", "{\n}", []string{
			`1:1: missing required key "destinations"`,
			`1:1: missing required key "sources"`,
		}},
		{"empty lists", "{\n  \"sources\": [],\n  \"destinations\": [\n  ],\n}", []string{
			`2:14: sources: is empty; add at least one source`,
			`3:19: destinations: is empty; add at least one destination`,
		}},
		{"unknown kind", "{\n" + `"sources": [{"kind": "gitlab", "name": "s"}],` + "\n" +
			`"destinations": [{"kind": "local", "name": "d", "path": "/d"}]}`, []string{
			`2:22: sources[0].kind: unknown source kind "gitlab"; the kinds are: github, list`,
		}},
		{"missing kind", "{\n" + `"sources": [{"name": "s", "repos": ["/r"]}],` + "\n" +
			`"destinations": [{"kind": "local", "name": "d", "path": "/d"}]}`, []string{
			`2:13: sources[0]: missing required key "kind"`,
		}},
		{"unknown and missing keys in an entry", "{\n" +
			`"sources": [{"kind": "list", "name": "s", "repo": ["/r"]}],` + "\n" +
			`"destinations": [{"kind": "local", "name": "d", "path": "/d"}]}`, []string{
			`2:13: sources[0]: missing required key "repos"`,
			`2:43: sources[0]: unknown key "repo"`,
		}},
		{"entry is not an object", "{\n" + `"sources": ["/r"],` + "\n" +
			`"destinations": [{"kind": "local", "name": "d", "path": "/d"}]}`, []string{
			`2:13: sources[0]: want an object, got a string`,
		}},
		{"duplicate name", "{\n" + `"sources": [{"kind": "list", "name": "s", "repos": ["/r"]}],` + "\n" +
			`"destinations": [` + "\n" +
			`  {"kind": "local", "name": "d", "path": "/a"},` + "\n" +
			`  {"kind": "local", "name": "d", "path": "/b"}]}`, []string{
			`5:29: destinations[1].name: "d" is already the name of destinations[0]`,
		}},
		{"empty name", "{\n" + `"sources": [{"kind": "list", "name": " ", "repos": ["/r"]}],` + "\n" +
			`"destinations": [{"kind": "local", "name": "d", "path": "/d"}]}`, []string{
			`2:38: sources[0].name: is empty`,
		}},
		{"duplicate key", validSrc(`  "concurrency": 2,` + "\n" + `  "concurrency": 3`), []string{
			`5:3: duplicate key "concurrency"`,
		}},
		{"relative destination path", "{\n" +
			`"sources": [{"kind": "list", "name": "s", "repos": ["/r"]}],` + "\n" +
			`"destinations": [{"kind": "local", "name": "d", "path": "backups"}]}`, []string{
			`3:57: destinations[0].path: "backups" is a relative path; write an absolute path or one starting with ~/`,
		}},
		{"tilde user path", "{\n" +
			`"sources": [{"kind": "list", "name": "s", "repos": ["/r"]}],` + "\n" +
			`"destinations": [{"kind": "local", "name": "d", "path": "~bob/git"}]}`, []string{
			`3:57: destinations[0].path: "~bob/git": ~user paths aren't supported; write the full path`,
		}},
		{"relative repo path and empty repo list", "{\n" +
			`"sources": [{"kind": "list", "name": "s", "repos": ["/r", "code/x"]},` + "\n" +
			`            {"kind": "list", "name": "t", "repos": []}],` + "\n" +
			`"destinations": [{"kind": "local", "name": "d", "path": "/d"}]}`, []string{
			`2:59: sources[0].repos[1]: "code/x" is a relative path; write an absolute path or one starting with ~/`,
			`3:52: sources[1].repos: is empty; add at least one repo`,
		}},
		{"root is not an object", "[]", []string{
			`1:1: want an object, got a list`,
		}},
		{"empty file", "// nothing yet\n", []string{
			`2:1: the file is empty`,
		}},
		{"text after the object", validSrc("") + "\n{}", []string{
			`6:1: unexpected text after the closing }`,
		}},
		{"syntax error stops at the first", "{\n  // a comment\n  \"a\": 1\n  \"b\": 2,\n  \"c\" 3\n}", []string{
			`4:3: invalid JSON: …`,
		}},
		{"unterminated object", "{\n  \"sources\": [", []string{
			`2:15: invalid JSON: unexpected end of file`,
		}},
		{"block comment", "{\n/* x */\n}", []string{
			`2:1: /* */ comments aren't supported; use // at the start of each line`,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := parse("c.json", []byte(tt.src), testHome)

			var errs Errors
			if !errors.As(err, &errs) {
				t.Fatalf("parse error = %v, want Errors", err)
			}
			if len(errs) != len(tt.want) {
				t.Fatalf("got %d errors, want %d:\n%v", len(errs), len(tt.want), err)
			}
			for i, e := range errs {
				got := fmt.Sprintf("%d:%d: %s", e.Line, e.Column, e.Msg)
				want, prefix := strings.CutSuffix(tt.want[i], "…")
				if matched := got == want || prefix && strings.HasPrefix(got, want); !matched {
					t.Errorf("error %d = %q, want %q", i, got, tt.want[i])
				}
				if e.File != "c.json" {
					t.Errorf("error %d file = %q, want c.json", i, e.File)
				}
			}
		})
	}
}

func TestParseReportsEveryErrorInFileOrder(t *testing.T) {
	t.Parallel()
	src := `{
  // Comments come first, so a scanner that drops them would shift every line.
  "concurrency": 0,
  "sources": [
    {"kind": "list", "name": "s", "repos": ["rel"]},
    {"kind": "nope"},
  ],
  "destinations": [{"kind": "local", "name": "d", "path": "/d", "extra": true}],
  "colour": "blue",
}`
	_, err := parse("c.json", []byte(src), testHome)

	want := strings.Join([]string{
		`c.json:3:18: concurrency: must be at least 1, got 0`,
		`c.json:5:45: sources[0].repos[0]: "rel" is a relative path; write an absolute path or one starting with ~/`,
		`c.json:6:14: sources[1].kind: unknown source kind "nope"; the kinds are: github, list`,
		`c.json:8:65: destinations[0]: unknown key "extra"`,
		`c.json:9:3: unknown key "colour"`,
	}, "\n")
	if err == nil || err.Error() != want {
		t.Errorf("parse error =\n%v\nwant\n%s", err, want)
	}
}

func TestLoadMissingFileSuggestsInit(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.json")

	_, err := Load(path, Env{Home: testHome})

	if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "gbu init") {
		t.Errorf("Load error = %v, want one naming %s and suggesting gbu init", err, path)
	}
}

func TestLoadReadsFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.json")
	src := validSrc(`  "concurrency": 2,`)
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path, Env{Home: testHome})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Concurrency != 2 || len(cfg.Sources) != 1 || len(cfg.Destinations) != 1 {
		t.Errorf("Load = %+v, want the file's values", cfg)
	}
}

func TestLoadNamesTheFileInErrors(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte("{\n}"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := Load(path, Env{Home: testHome})

	if err == nil || !strings.HasPrefix(err.Error(), path+":1:1: ") {
		t.Errorf("Load error = %v, want it to start with %s:1:1", err, path)
	}
}

// A config written for an earlier release keeps loading: within a major version a key is never
// removed, renamed or narrowed (record 0022). Each file in testdata is named for the release it
// was written for and sets every key and kind that release had.
func TestConfigFromAnEarlierReleaseLoads(t *testing.T) {
	t.Parallel()
	paths, err := filepath.Glob(filepath.Join("testdata", "*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no configs from earlier releases in testdata: %v", err)
	}
	for _, path := range paths {
		if _, err := Load(path, Env{Home: testHome}); err != nil {
			t.Errorf("Load(%s): %v", path, err)
		}
	}
}
