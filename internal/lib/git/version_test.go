package git

import "testing"

func TestParseVersion(t *testing.T) {
	t.Parallel()
	tests := []struct {
		out  string
		want version
	}{
		{"git version 2.37.1 (Apple Git-137.1)\n", version{2, 37, 1}},
		{"git version 2.54.0\n", version{2, 54, 0}},
		{"git version 2.39.2.windows.1\n", version{2, 39, 2}},
		{"git version 2.45.0.rc0\n", version{2, 45, 0}},
		{"git version 2.45\n", version{2, 45, 0}},
	}
	for _, tt := range tests {
		got, err := parseVersion(tt.out)
		if err != nil {
			t.Errorf("parseVersion(%q): %v", tt.out, err)
			continue
		}
		if got != tt.want {
			t.Errorf("parseVersion(%q) = %v, want %v", tt.out, got, tt.want)
		}
	}
}

func TestParseVersionRejectsOtherOutput(t *testing.T) {
	t.Parallel()
	for _, out := range []string{"", "hub version 2.14.2", "git version two", "git version 2"} {
		if v, err := parseVersion(out); err == nil {
			t.Errorf("parseVersion(%q) = %v, want an error", out, v)
		}
	}
}
