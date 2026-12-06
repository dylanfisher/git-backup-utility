package main

import (
	"errors"
	"fmt"
	"os/exec"
	"runtime"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/secret/file"
	"github.com/dylanfisher/git-backup-utility/internal/adapter/secret/keychain"
	"github.com/dylanfisher/git-backup-utility/internal/adapter/secret/secrettool"
	"github.com/dylanfisher/git-backup-utility/internal/config"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	runner "github.com/dylanfisher/git-backup-utility/internal/lib/command"
)

// store returns this machine's credential store.
func store(e config.Env) (core.CredentialStore, error) {
	return newStore(runtime.GOOS, e, runner.Exec{}, exec.LookPath)
}

// newStore returns the credential store for goos (record 0003). macOS has the keychain. Linux
// keeps secrets in files under config.SecretsDir, and also reads the Secret Service when
// secret-tool is on PATH; gbu auth set writes there instead when a session bus is running too.
// The files are read first, so a run without the bus, such as one cron starts, still finds a
// secret stored as a file.
func newStore(goos string, e config.Env, r runner.Runner, lookPath func(string) (string, error)) (core.CredentialStore, error) {
	switch goos {
	case "darwin":
		return keychain.New(r), nil
	case "linux":
		dir, err := config.SecretsDir(e)
		if err != nil {
			return nil, err
		}
		files := file.NewStore(dir)
		tool, err := lookPath("secret-tool")
		if errors.Is(err, exec.ErrNotFound) {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		service := secrettool.New(r, tool)
		write := core.CredentialStore(files)
		if e.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" {
			write = service
		}
		return core.NewLayeredStore(write, files, service), nil
	}
	return nil, fmt.Errorf("gbu has no credential store on %s; use a credential of kind env, file or command", goos)
}
