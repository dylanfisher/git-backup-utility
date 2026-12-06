package config

import (
	"errors"
	"reflect"
	"testing"
)

func TestParseCredentials(t *testing.T) {
	t.Parallel()
	src := validSrc(`  "credentials": [
    {"kind": "env", "name": "a", "variable": "GITHUB_TOKEN"},
    {"kind": "file", "name": "b", "path": "~/.config/gbu/token"},
    {"kind": "command", "name": "c", "command": "op read 'op://vault/gh/token'"},
    {"kind": "keychain", "name": "d"},
  ],`)

	cfg, err := parse("c.json", []byte(src), testHome)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	want := []Credential{
		{Name: "a", Settings: EnvCredential{Variable: "GITHUB_TOKEN"}},
		{Name: "b", Settings: FileCredential{Path: "/home/u/.config/gbu/token"}},
		{Name: "c", Settings: CommandCredential{Command: "op read 'op://vault/gh/token'"}},
		{Name: "d", Settings: KeychainCredential{}},
	}
	if !reflect.DeepEqual(cfg.Credentials, want) {
		t.Errorf("Credentials =\n%+v\nwant\n%+v", cfg.Credentials, want)
	}
}

func TestCredentialsAreOptional(t *testing.T) {
	t.Parallel()
	for _, extra := range []string{"", `  "credentials": [],`} {
		cfg, err := parse("c.json", []byte(validSrc(extra)), testHome)
		if err != nil {
			t.Errorf("%q: parse: %v", extra, err)
			continue
		}
		if len(cfg.Credentials) != 0 {
			t.Errorf("%q: Credentials = %+v, want none", extra, cfg.Credentials)
		}
	}
}

func TestParseCredentialErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		extra string
		want  string
	}{
		{
			"same name twice",
			`"credentials": [{"kind": "env", "name": "a", "variable": "X"}, {"kind": "command", "name": "a", "command": "true"}],`,
			`4:92: credentials[1].name: "a" is already the name of credentials[0]`,
		},
		{
			"unknown kind", `"credentials": [{"kind": "keyring", "name": "a"}],`,
			`4:26: credentials[0].kind: unknown credential kind "keyring"; the kinds are: command, env, file, keychain`,
		},
		{
			"missing key", `"credentials": [{"kind": "env", "name": "a"}],`,
			`4:17: credentials[0]: missing required key "variable"`,
		},
		{
			"relative file", `"credentials": [{"kind": "file", "name": "a", "path": "token"}],`,
			`4:55: credentials[0].path: "token" is a relative path; write an absolute path or one starting with ~/`,
		},
		{
			"empty command", `"credentials": [{"kind": "command", "name": "a", "command": " "}],`,
			`4:61: credentials[0].command: is empty`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := parse("c.json", []byte(validSrc(tt.extra)), testHome)

			var errs Errors
			if !errors.As(err, &errs) || len(errs) != 1 {
				t.Fatalf("parse error = %v, want one problem", err)
			}
			if got := errs[0].Error(); got != "c.json:"+tt.want {
				t.Errorf("error = %q, want %q", got, "c.json:"+tt.want)
			}
		})
	}
}
