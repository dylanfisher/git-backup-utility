package env

import (
	"testing"
)

func TestReadsTheVariable(t *testing.T) {
	t.Parallel()
	src := New("GBU_TOKEN", func(k string) string { return map[string]string{"GBU_TOKEN": "tok"}[k] })

	got, err := src.Read(t.Context())

	if err != nil || got.Reveal() != "tok" {
		t.Errorf("Read = %q, %v; want tok", got.Reveal(), err)
	}
}

func TestMissingVariableFails(t *testing.T) {
	t.Parallel()
	src := New("GBU_TOKEN", func(string) string { return "" })

	_, err := src.Read(t.Context())

	if want := "environment variable GBU_TOKEN is unset or empty"; err == nil || err.Error() != want {
		t.Errorf("Read error = %v, want %q", err, want)
	}
}
