package config

import "bytes"

// strip returns src with every // comment and every trailing comma replaced by spaces, which
// leaves plain JSON for encoding/json. Each byte stays at its offset and newlines are kept, so a
// position in the result is the same position in the file the user wrote.
//
// A comma is trailing when a } or ] is the next thing after it other than spaces and comments,
// and a value comes before it: "[,]", "[1,,]" and `{"a":,}` are left for the JSON decoder to
// reject.
// /* */ comments are reported, not supported: record 0006 allows // only.
func strip(src []byte, r *report) []byte {
	out := bytes.Clone(src)
	inString, escaped := false, false
	trailing := -1 // offset of a comma that is trailing if a } or ] comes next
	var prev byte  // the last byte outside a comment that isn't a space
	for i := 0; i < len(out); i++ {
		c := out[i]
		if inString {
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
			continue
		}
		switch c {
		case ' ', '\t', '\r', '\n':
			continue
		case '/':
			if i+1 < len(out) && out[i+1] == '/' {
				for ; i < len(out) && out[i] != '\n'; i++ {
					out[i] = ' '
				}
				continue
			}
			if i+1 < len(out) && out[i+1] == '*' {
				r.at(i, "", "/* */ comments aren't supported; use // at the start of each line")
			}
		case '"':
			inString = true
		case ',':
			if prev != '[' && prev != '{' && prev != ',' && prev != ':' {
				trailing = i
				prev = c
				continue
			}
		case '}', ']':
			if trailing >= 0 {
				out[trailing] = ' '
			}
		}
		trailing = -1
		prev = c
	}
	return out
}
