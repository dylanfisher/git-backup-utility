package config

// FileCredential is the settings of a credential of kind "file": a file only its owner can
// read.
type FileCredential struct {
	// Path is the file's path, absolute, with a leading ~ already expanded. Config doesn't read
	// the file or check its mode: the credential source does, each run.
	Path string
}

func (FileCredential) isCredentialSettings() {}

func init() {
	credentials.register(kind[CredentialSettings]{
		name:        "file",
		doc:         "read a file. Suits a machine with no keychain, such as a server.",
		exampleName: "github-file",
		keys: []key{{
			name:     pathKey,
			typ:      absPath{},
			required: true,
			example:  "~/.config/gbu/github-token",
			doc: "The file, absolute or starting with ~/. gbu refuses a file that group or " +
				"others can read: chmod 600 it. A trailing line break is dropped.",
		}},
		build: func(v values) CredentialSettings { return FileCredential{Path: v.str(pathKey)} },
	})
}
