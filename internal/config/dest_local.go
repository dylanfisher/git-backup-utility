package config

// LocalDestination is the settings of a destination of kind "local": a folder of bare repos
// (record 0005).
type LocalDestination struct {
	// Path is the root folder, absolute, with a leading ~ already expanded. Config doesn't check
	// that it exists: the destination does, on every run, because a share can be unmounted
	// between runs.
	Path string
}

func (LocalDestination) isDestinationSettings() {}

func init() {
	destinations.register(kind[DestinationSettings]{
		name:        "local",
		doc:         "a folder of bare repos on this computer or a mounted share, such as a NAS.",
		exampleName: "backup-disk",
		keys: []key{{
			name:     pathKey,
			typ:      absPath{},
			required: true,
			example:  "~/Backups/git",
			doc: "The root folder, absolute or starting with ~/. It must already exist: gbu " +
				"never creates it, so an unmounted share is an error instead of a backup on " +
				"the wrong disk.",
		}},
		build: func(v values) DestinationSettings { return LocalDestination{Path: v.str(pathKey)} },
	})
}
