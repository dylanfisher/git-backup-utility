package config

import (
	"strings"
	"testing"
)

func TestDirs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                string
		env                 map[string]string
		config, state, data string
		secrets             string
	}{
		{
			name:    "defaults under home",
			config:  "/home/u/.config/gbu/config.json",
			state:   "/home/u/.local/state/gbu",
			data:    "/home/u/.local/share/gbu",
			secrets: "/home/u/.config/gbu/secrets",
		},
		{
			name:    "absolute XDG variables win",
			env:     map[string]string{"XDG_CONFIG_HOME": "/c", "XDG_STATE_HOME": "/s/", "XDG_DATA_HOME": "/d"},
			config:  "/c/gbu/config.json",
			state:   "/s/gbu",
			data:    "/d/gbu",
			secrets: "/c/gbu/secrets",
		},
		{
			name:    "relative XDG variables are ignored, as the spec says",
			env:     map[string]string{"XDG_CONFIG_HOME": "c", "XDG_STATE_HOME": "./s", "XDG_DATA_HOME": "~/d"},
			config:  "/home/u/.config/gbu/config.json",
			state:   "/home/u/.local/state/gbu",
			data:    "/home/u/.local/share/gbu",
			secrets: "/home/u/.config/gbu/secrets",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := Env{Home: testHome, Getenv: func(k string) string { return tt.env[k] }}

			for _, c := range []struct {
				what string
				fn   func(Env) (string, error)
				want string
			}{
				{"FilePath", FilePath, tt.config},
				{"StateDir", StateDir, tt.state},
				{"DataDir", DataDir, tt.data},
				{"SecretsDir", SecretsDir, tt.secrets},
			} {
				got, err := c.fn(env)
				if err != nil || got != c.want {
					t.Errorf("%s = %q, %v; want %q", c.what, got, err, c.want)
				}
			}
		})
	}
}

func TestDirsNeedAnAbsoluteHome(t *testing.T) {
	t.Parallel()
	for _, home := range []string{"", "home/u"} {
		env := Env{Home: home, Getenv: func(string) string { return "" }}

		if got, err := StateDir(env); err == nil || !strings.Contains(err.Error(), "home") {
			t.Errorf("StateDir with home %q = %q, %v; want an error about the home folder", home, got, err)
		}
	}
}

func TestDirsDoNotNeedHomeWhenXDGIsSet(t *testing.T) {
	t.Parallel()
	env := Env{Getenv: func(string) string { return "/x" }}

	if got, err := DataDir(env); err != nil || got != "/x/gbu" {
		t.Errorf("DataDir = %q, %v; want /x/gbu", got, err)
	}
}

// Changes HOME, so it can't run in parallel. A missing home doesn't fail OSEnv: commands that
// need no path still run, and an XDG variable can stand in for it.
func TestOSEnvWithoutHome(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "/c")

	env := OSEnv()

	if env.Home != "" {
		t.Errorf("Home = %q, want empty", env.Home)
	}
	if got, err := FilePath(env); err != nil || got != "/c/gbu/config.json" {
		t.Errorf("FilePath = %q, %v; want /c/gbu/config.json", got, err)
	}
}
