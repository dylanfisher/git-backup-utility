package config

// EnvCredential is the settings of a credential of kind "env": an environment variable.
type EnvCredential struct {
	// Variable is the environment variable's name.
	Variable string
}

func (EnvCredential) isCredentialSettings() {}

// variableKey is the env kind's one key.
const variableKey = "variable"

// exampleGitHubCredential is the env kind's example name, which the github source's example
// refers to, so the default file's examples fit together when uncommented.
const exampleGitHubCredential = "github"

func init() {
	credentials.register(kind[CredentialSettings]{
		name:        "env",
		doc:         "read an environment variable. Suits a run started by a wrapper that sets it, such as op run.",
		exampleName: exampleGitHubCredential,
		keys: []key{{
			name:     variableKey,
			typ:      text{},
			required: true,
			example:  "GITHUB_TOKEN",
			doc:      "The environment variable's name. Unset or empty is an error.",
		}},
		build: func(v values) CredentialSettings { return EnvCredential{Variable: v.str(variableKey)} },
	})
}
