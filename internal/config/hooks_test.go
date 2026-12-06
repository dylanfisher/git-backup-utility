package config

import (
	"errors"
	"fmt"
	"testing"
)

func TestHooksAreUnsetByDefault(t *testing.T) {
	t.Parallel()
	cfg, err := parse("c.json", []byte(validSrc("")), testHome)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.Hooks != (Hooks{}) {
		t.Errorf("Hooks = %+v, want none", cfg.Hooks)
	}
}

func TestParseHooks(t *testing.T) {
	t.Parallel()
	src := validSrc(`  "on_failure": "notify 'it broke'", "on_success": "curl -fsS https://example.com/ping | cat"`)

	cfg, err := parse("c.json", []byte(src), testHome)
	if err != nil {
		t.Fatal(err)
	}

	want := Hooks{OnFailure: "notify 'it broke'", OnSuccess: "curl -fsS https://example.com/ping | cat"}
	if cfg.Hooks != want {
		t.Errorf("Hooks = %+v, want %+v", cfg.Hooks, want)
	}
}

func TestParseHookErrors(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ extra, want string }{
		{`  "on_failure": " "`, `4:17: on_failure: is empty`},
		{`  "on_success": ["true"]`, `4:17: on_success: want a string, got a list`},
	} {
		_, err := parse("c.json", []byte(validSrc(tc.extra)), testHome)

		var errs Errors
		if !errors.As(err, &errs) || len(errs) != 1 || fmt.Sprintf("%d:%d: %s", errs[0].Line, errs[0].Column, errs[0].Msg) != tc.want {
			t.Errorf("%s: error = %v, want %s", tc.extra, err, tc.want)
		}
	}
}
