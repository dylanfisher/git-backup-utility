package config

// KeychainCredential is the settings of a credential of kind "keychain": a secret gbu auth set
// stored in the OS credential store under the credential's name. It has no keys of its own.
type KeychainCredential struct{}

func (KeychainCredential) isCredentialSettings() {}

func init() {
	credentials.register(kind[CredentialSettings]{
		name: "keychain",
		doc: "read the secret gbu auth set stored under this credential's name: the macOS " +
			"keychain, the Secret Service on Linux, or a file in ~/.config/gbu/secrets. Store it " +
			"once with gbu auth set <name> --from-command \"<command>\".",
		exampleName: "github-keychain",
		build:       func(values) CredentialSettings { return KeychainCredential{} },
	})
}
