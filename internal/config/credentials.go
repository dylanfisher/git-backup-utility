package config

// Credential is one entry of "credentials": where a secret such as a GitHub token comes from
// (record 0003). The config holds where to find it, never the secret.
type Credential struct {
	// Name is how a source's config refers to the credential, and how errors name it. It is
	// unique among credentials.
	Name string
	// Settings holds the kind's own keys. Switch on its type: each kind has one, such as
	// EnvCredential.
	Settings CredentialSettings
}

// CredentialSettings is the settings type of one credential kind, such as EnvCredential.
type CredentialSettings interface{ isCredentialSettings() }

// credentials holds the credential kinds. Each kind registers itself in its own
// credential_<kind>.go. The list may be empty: a config whose sources need no secret has none.
var credentials = &kindedList[CredentialSettings]{
	noun:       "credential",
	kinds:      map[string]kind[CredentialSettings]{},
	allowEmpty: true,
	nameDoc:    "The name a source's config uses to refer to the credential, unique among credentials.",
}

func init() {
	const name = "credentials"
	registerTopKey(key{
		name: name,
		typ:  credentials,
		doc: "Where secrets such as access tokens come from. The config names where to find each " +
			"one, never the secret itself, so the file is safe to share.",
	}, func(c *Config, v values) {
		entries, _ := v[name].([]named[CredentialSettings]) // nil when the key is absent
		for _, e := range entries {
			c.Credentials = append(c.Credentials, Credential{Name: e.name, Settings: e.settings})
		}
	})
}
