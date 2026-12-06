package main

import (
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/config"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/command/commandtest"
)

const secretTool = "/usr/bin/secret-tool"

// found and missing are lookPath functions for a machine with and without secret-tool.
func found(string) (string, error) { return secretTool, nil }

func missing(name string) (string, error) {
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}

// storeEnv returns an environment with its config folder in a temporary folder, and the bus
// variable set when bus is true.
func storeEnv(t *testing.T, bus bool) (config.Env, string) {
	t.Helper()
	dir := t.TempDir()
	vars := map[string]string{"XDG_CONFIG_HOME": dir}
	if bus {
		vars["DBUS_SESSION_BUS_ADDRESS"] = "unix:path=/run/user/1000/bus"
	}
	return config.Env{Getenv: func(k string) string { return vars[k] }}, filepath.Join(dir, "gbu", "secrets")
}

func TestStoreOnMacOSIsTheKeychain(t *testing.T) {
	t.Parallel()
	r := &commandtest.Runner{}
	env, _ := storeEnv(t, false)

	st, err := newStore("darwin", env, r, missing)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Read(t.Context(), "gh"); err != nil {
		t.Fatal(err)
	}

	if st.Where() != "the macOS keychain" || len(r.Lines()) != 1 || !strings.HasPrefix(r.Lines()[0], "/usr/bin/security ") {
		t.Errorf("Where = %q, calls = %q; want the keychain through security", st.Where(), r.Lines())
	}
}

func TestStoreOnLinuxWithoutSecretToolIsFiles(t *testing.T) {
	t.Parallel()
	r := &commandtest.Runner{}
	env, dir := storeEnv(t, true)

	st, err := newStore("linux", env, r, missing)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Set(t.Context(), "gh", core.NewSecret("tok")); err != nil {
		t.Fatal(err)
	}

	if st.Where() != dir {
		t.Errorf("Where = %q, want %s", st.Where(), dir)
	}
	if got, err := st.Read(t.Context(), "gh"); err != nil || got.Reveal() != "tok" {
		t.Errorf("Read = %q, %v; want tok", got.Reveal(), err)
	}
	if len(r.Calls()) != 0 {
		t.Errorf("ran %q", r.Lines())
	}
}

func TestStoreOnLinuxWritesToTheSecretServiceWhenABusRuns(t *testing.T) {
	t.Parallel()
	r := &commandtest.Runner{}
	env, _ := storeEnv(t, true)

	st, err := newStore("linux", env, r, found)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Set(t.Context(), "gh", core.NewSecret("tok")); err != nil {
		t.Fatal(err)
	}

	if !slices.Contains(r.Lines(), secretTool+" store --label gbu gh service gbu account gh") {
		t.Errorf("calls = %q, want secret-tool store", r.Lines())
	}
}

// Without a bus secret-tool can't reach the Secret Service, so Set couldn't remove an old copy
// there; the store is the files alone.
func TestStoreOnLinuxWithoutABusIsFiles(t *testing.T) {
	t.Parallel()
	r := &commandtest.Runner{}
	env, dir := storeEnv(t, false)

	st, err := newStore("linux", env, r, found)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Set(t.Context(), "gh", core.NewSecret("tok")); err != nil {
		t.Fatal(err)
	}
	if err := st.Remove(t.Context(), "gh"); err != nil {
		t.Fatal(err)
	}

	if st.Where() != dir {
		t.Errorf("Where = %q, want %s", st.Where(), dir)
	}
	if len(r.Calls()) != 0 {
		t.Errorf("ran %q", r.Lines())
	}
}

func TestStoreElsewhereFails(t *testing.T) {
	t.Parallel()
	env, _ := storeEnv(t, false)

	_, err := newStore("windows", env, &commandtest.Runner{}, found)

	if err == nil || !strings.Contains(err.Error(), "no credential store on windows") {
		t.Errorf("newStore error = %v, want no credential store", err)
	}
}

func TestKeychainCredentialFailsWithTheStoresError(t *testing.T) {
	t.Parallel()
	cfg := config.Config{Credentials: []config.Credential{{Name: "k", Settings: config.KeychainCredential{}}}}
	broken := errors.New("no credential store here")

	_, err := credentialsFrom(cfg, config.Env{}, func(config.Env) (core.CredentialStore, error) { return nil, broken }).
		Resolve(t.Context(), "k")

	if !errors.Is(err, broken) {
		t.Errorf("Resolve error = %v, want the store's error", err)
	}
}
