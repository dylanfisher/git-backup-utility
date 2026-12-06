package main

import "runtime/debug"

// version is set at build time with -ldflags "-X main.version=<VERSION>" (scripts/release).
var version string

// buildVersion is the version `gbu version` prints: the ldflags value, else the module version
// a `go install` build records, else "devel" with the VCS revision, else "devel".
func buildVersion() string {
	info, ok := debug.ReadBuildInfo()
	return resolveVersion(version, info, ok)
}

// resolveVersion picks the version from the ldflags value and the build info, which tests inject.
func resolveVersion(ldflags string, info *debug.BuildInfo, ok bool) string {
	if ldflags != "" {
		return ldflags
	}
	var rev, modified string
	if ok {
		if v := info.Main.Version; v != "" && v != "(devel)" {
			return v
		}
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				rev = s.Value
			case "vcs.modified":
				modified = s.Value
			}
		}
	}
	if rev == "" {
		return "devel"
	}
	if len(rev) > 12 {
		rev = rev[:12]
	}
	if modified == "true" {
		rev += "-dirty"
	}
	return "devel+" + rev
}
