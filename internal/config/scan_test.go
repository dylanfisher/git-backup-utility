package config

import (
	"strings"
	"testing"
)

func TestStrip(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"plain JSON is unchanged", `{"a": [1, 2]}`, `{"a": [1, 2]}`},
		{"line comment", "{\"a\": 1} // note", "{\"a\": 1}        "},
		{"comment keeps the newline", "// one\n{}", "      \n{}"},
		{"comment with CRLF", "// x\r\n{}", "     \n{}"},
		{"comment ends at end of file", "{} //", "{}   "},
		{"slashes inside a string", `{"u": "https://x.org/a.git"}`, `{"u": "https://x.org/a.git"}`},
		{"escaped quote inside a string", `{"s": "a\" // b"}`, `{"s": "a\" // b"}`},
		{"escaped backslash ends the string", `{"s": "a\\"} // c`, `{"s": "a\\"}     `},
		{"trailing comma in an object", `{"a": 1,}`, `{"a": 1 }`},
		{"trailing comma in a list", `[1, 2,]`, `[1, 2 ]`},
		{"trailing comma before a comment", "[1, // x\n]", "[1      \n]"},
		{"trailing comma across lines", "[\n  1,\n\n]", "[\n  1 \n\n]"},
		{"comma between values is kept", `[1, 2]`, `[1, 2]`},
		{"comma after a string is trailing", `["a",]`, `["a" ]`},
		{"lone comma in a list is kept", `[,]`, `[,]`},
		{"double comma is kept", `[1,,]`, `[1,,]`},
		{"comma after an opening brace is kept", `{,}`, `{,}`},
		{"comma after a colon is kept", `{"a":,}`, `{"a":,}`},
		{"multibyte comment", "{} // café", "{}         "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := &report{file: "c.json", src: []byte(tt.in)}

			got := string(strip([]byte(tt.in), r))

			if got != tt.want {
				t.Errorf("strip(%q) = %q, want %q", tt.in, got, tt.want)
			}
			if len(got) != len(tt.in) {
				t.Errorf("strip changed the length from %d to %d", len(tt.in), len(got))
			}
			if strings.Count(got, "\n") != strings.Count(tt.in, "\n") {
				t.Errorf("strip changed the number of lines")
			}
			if len(r.errs) != 0 {
				t.Errorf("errors = %v, want none", r.errs)
			}
		})
	}
}

func TestStripRejectsBlockComments(t *testing.T) {
	t.Parallel()
	src := "{\n  /* old */ \"a\": 1\n}"
	r := &report{file: "c.json", src: []byte(src)}

	strip([]byte(src), r)

	if len(r.errs) != 1 {
		t.Fatalf("errors = %v, want one", r.errs)
	}
	if e := r.errs[0]; e.Line != 2 || e.Column != 3 || !strings.Contains(e.Msg, "use //") {
		t.Errorf("error = %+v, want line 2 column 3 suggesting //", e)
	}
}

func TestStripIgnoresBlockCommentMarkersInStrings(t *testing.T) {
	t.Parallel()
	src := `{"a": "/* not a comment */"}`
	r := &report{file: "c.json", src: []byte(src)}

	if got := string(strip([]byte(src), r)); got != src || len(r.errs) != 0 {
		t.Errorf("strip = %q with errors %v, want the input unchanged and no errors", got, r.errs)
	}
}
