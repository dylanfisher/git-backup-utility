package config

// CommandCredential is the settings of a credential of kind "command": what a command prints.
type CommandCredential struct {
	// Command is a line for /bin/sh -c, kept as written.
	Command string
}

func (CommandCredential) isCredentialSettings() {}

func init() {
	credentials.register(kind[CredentialSettings]{
		name:        "command",
		doc:         "run a command and read the secret from what it prints, such as gh auth token or op read.",
		exampleName: "github-cli",
		keys: []key{{
			name:     "command",
			typ:      text{},
			required: true,
			example:  "gh auth token",
			doc: "A command line, run by /bin/sh. It must exit 0 and print the secret; a " +
				"trailing line break is dropped.",
		}},
		build: func(v values) CredentialSettings { return CommandCredential{Command: v.str("command")} },
	})
}
