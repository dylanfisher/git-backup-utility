package git

import (
	"fmt"
	"strconv"
	"strings"
)

// version is a git release number.
type version struct{ major, minor, patch int }

// minVersion is the oldest git gbu runs. 2.32 is the first with GIT_CONFIG_GLOBAL, which keeps
// the user's global config out without changing HOME (record 0007).
var minVersion = version{2, 32, 0}

// refFormatVersion is the first git with `init --ref-format`. Older gits store refs only as
// files.
var refFormatVersion = version{2, 45, 0}

func (v version) String() string { return fmt.Sprintf("%d.%d.%d", v.major, v.minor, v.patch) }

func (v version) less(w version) bool {
	if v.major != w.major {
		return v.major < w.major
	}
	if v.minor != w.minor {
		return v.minor < w.minor
	}
	return v.patch < w.patch
}

// parseVersion reads the output of `git version`, such as "git version 2.37.1 (Apple
// Git-137.1)" or "git version 2.39.2.windows.1". A missing patch number reads as 0.
func parseVersion(out string) (version, error) {
	fields := strings.Fields(out)
	if len(fields) < 3 || fields[0] != "git" || fields[1] != versionCmd {
		return version{}, fmt.Errorf("unrecognized `git version` output %q", strings.TrimSpace(out))
	}
	parts := strings.Split(fields[2], ".")
	if len(parts) < 2 {
		return version{}, fmt.Errorf("unrecognized git version %q", fields[2])
	}
	nums := [3]int{}
	for i := 0; i < 3 && i < len(parts); i++ {
		n, err := strconv.Atoi(parts[i])
		if err != nil {
			if i == 2 {
				break // a suffix such as "2.45.rc0" in place of a patch number
			}
			return version{}, fmt.Errorf("unrecognized git version %q", fields[2])
		}
		nums[i] = n
	}
	return version{nums[0], nums[1], nums[2]}, nil
}
