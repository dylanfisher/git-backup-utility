package config

import (
	"errors"
	"os"
	"path/filepath"
)

// appDir is the folder gbu uses inside each XDG base folder.
const appDir = "gbu"

// The XDG variables that move gbu's folders.
const (
	configHomeVar = "XDG_CONFIG_HOME"
	dataHomeVar   = "XDG_DATA_HOME"
	stateHomeVar  = "XDG_STATE_HOME"
)

// XDGVars lists the environment variables that move gbu's folders. A scheduled run gets the
// values they had at install, so it uses the same folders (record 0012).
var XDGVars = []string{configHomeVar, dataHomeVar, stateHomeVar}

// Env is what config reads from the process environment. It is passed in so tests don't depend
// on the real environment.
type Env struct {
	// Home is the user's home folder, an absolute path, or "" when it is unknown. A leading ~
	// in a config path stands for it, and the XDG folders default to places inside it. Each
	// function that needs it and finds it empty fails with an error that says what to set.
	Home string
	// Getenv returns an environment variable, or "" when it isn't set.
	Getenv func(key string) string
}

// OSEnv returns the process's environment and the user's home folder. An unknown home, as
// when HOME is unset, is left empty rather than failing here: a command that needs no path
// still runs, and the XDG variables and --config can stand in for it.
func OSEnv() Env {
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	return Env{Home: home, Getenv: os.Getenv}
}

// FilePath returns the config file's default path, $XDG_CONFIG_HOME/gbu/config.json, which
// is ~/.config/gbu/config.json when the variable isn't set. The --config flag overrides it.
func FilePath(env Env) (string, error) {
	dir, err := xdgDir(env, configHomeVar, ".config")
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// SecretsDir returns the folder where gbu auth set keeps secrets as files, on a Linux machine
// without a Secret Service: $XDG_CONFIG_HOME/gbu/secrets, which is ~/.config/gbu/secrets when
// the variable isn't set (record 0003).
func SecretsDir(env Env) (string, error) {
	dir, err := xdgDir(env, configHomeVar, ".config")
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "secrets"), nil
}

// StateDir returns the folder for gbu's run state, $XDG_STATE_HOME/gbu, which is
// ~/.local/state/gbu when the variable isn't set (record 0006).
func StateDir(env Env) (string, error) {
	return xdgDir(env, stateHomeVar, filepath.Join(".local", "state"))
}

// DataDir returns the folder for gbu's data, $XDG_DATA_HOME/gbu, which is ~/.local/share/gbu
// when the variable isn't set. The mirror cache lives inside it (record 0004).
func DataDir(env Env) (string, error) {
	return xdgDir(env, dataHomeVar, filepath.Join(".local", "share"))
}

// xdgDir returns gbu's folder inside the XDG base folder that variable names, or inside
// fallback under the home folder. The XDG spec says a relative value is invalid and must be
// ignored, so it falls back too.
func xdgDir(env Env, variable, fallback string) (string, error) {
	if dir := env.Getenv(variable); filepath.IsAbs(dir) {
		return filepath.Join(dir, appDir), nil
	}
	if !filepath.IsAbs(env.Home) {
		return "", errors.New("the home folder is unknown or not an absolute path; set HOME or " + variable)
	}
	return filepath.Join(env.Home, fallback, appDir), nil
}
