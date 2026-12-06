package config

import (
	"encoding/json"
	"fmt"
	"strings"
)

// width is the line length the default file's comments wrap at.
const width = 100

// header opens the default file.
const header = "gbu config file. Lines starting with // are comments, and trailing commas are " +
	"allowed. Each key is described above it. Add at least one source and one destination: " +
	"uncomment an example below and edit it."

// kindedKey is a key whose value is a list of kinds, such as "sources". The default file
// describes each kind and shows one commented-out example entry per kind.
type kindedKey interface {
	docLines() []string
	examples() []string
}

// DefaultFile returns the config file that `gbu init` writes: every key with its description,
// keys that have a default set to it, optional keys commented out, and a commented-out example
// for each source and destination kind. It parses, but doesn't validate until the user adds a
// source and a destination, because gbu can't guess which repos to back up or where to.
func DefaultFile() []byte { return renderDefault(false) }

// renderDefault returns the default file for the registered keys, with the examples
// uncommented when withExamples is set. Tests use that to check that the examples validate.
func renderDefault(withExamples bool) []byte { return renderKeys(sortedTopKeys(), withExamples) }

// renderKeys returns the default file for keys. A key with neither a default nor an example is
// shown commented out with its type in place of a value, and stays commented out even with
// withExamples set.
func renderKeys(keys []topKey, withExamples bool) []byte {
	var b strings.Builder
	writeComment(&b, "", header)
	b.WriteString("{\n")
	example := func(indent, line string) {
		if withExamples {
			fmt.Fprintf(&b, "%s%s,\n", indent, line)
		} else {
			fmt.Fprintf(&b, "%s// %s,\n", indent, line)
		}
	}
	for i, k := range keys {
		if i > 0 {
			b.WriteString("\n")
		}
		writeComment(&b, "  ", k.doc)
		name := jsonValue(k.name)
		switch typ := k.typ.(type) {
		case kindedKey:
			writeComment(&b, "  ", "")
			for _, line := range typ.docLines() {
				writeComment(&b, "  ", line)
			}
			fmt.Fprintf(&b, "  %s: [\n", name)
			for _, ex := range typ.examples() {
				example("    ", ex)
			}
			b.WriteString("  ],\n")
		default:
			switch {
			case k.def != nil:
				fmt.Fprintf(&b, "  %s: %s,\n", name, jsonValue(k.def))
			case k.example != nil:
				example("  ", name+": "+jsonValue(k.example))
			default:
				fmt.Fprintf(&b, "  // %s: <%s>,\n", name, k.typ.describe())
			}
		}
	}
	b.WriteString("}\n")
	return []byte(b.String())
}

// writeComment writes text as // comment lines wrapped at width. Leading spaces in text indent
// every line it wraps into, and an indented line's continuations get two more, so a key's
// description lines up under its name. Empty text writes an empty comment.
func writeComment(b *strings.Builder, indent, text string) {
	words := strings.Fields(text)
	if len(words) == 0 {
		b.WriteString(indent + "//\n")
		return
	}
	pad := strings.Repeat(" ", len(text)-len(strings.TrimLeft(text, " ")))
	cont := pad
	if pad != "" {
		cont += "  "
	}
	line := indent + "// " + pad + words[0]
	for _, w := range words[1:] {
		if len(line)+1+len(w) > width {
			b.WriteString(line + "\n")
			line = indent + "// " + cont + w
			continue
		}
		line += " " + w
	}
	b.WriteString(line + "\n")
}

// jsonValue returns v as JSON on one line, with a space after each comma in a list.
func jsonValue(v any) string {
	if items, ok := v.([]string); ok {
		parts := make([]string, len(items))
		for i, s := range items {
			parts[i] = jsonValue(s)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	out, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("config: a default or example value doesn't encode as JSON: %v", err))
	}
	return string(out)
}

// docLines describes the keys every entry has, then each kind and its keys, with the default
// of a key that has one: an entry's example line shows only its required keys.
func (l *kindedList[S]) docLines() []string {
	lines := []string{"Each " + l.noun + " has these keys:"}
	for _, k := range l.common() {
		lines = append(lines, "  "+jsonValue(k.name)+": "+k.doc)
	}
	for _, kd := range l.sorted() {
		lines = append(lines, "", "Kind "+jsonValue(kd.name)+": "+kd.doc)
		for _, k := range kd.keys {
			line := "  " + jsonValue(k.name) + ": " + k.doc
			if k.def != nil {
				line += " Default: " + jsonValue(k.def) + "."
			}
			lines = append(lines, line)
		}
	}
	return lines
}

// examples returns one entry per kind, as a line of JSON.
func (l *kindedList[S]) examples() []string {
	var out []string
	for _, kd := range l.sorted() {
		parts := []string{
			jsonValue(kindKey) + ": " + jsonValue(kd.name),
			jsonValue(nameKey) + ": " + jsonValue(kd.exampleName),
		}
		for _, k := range kd.keys {
			if k.example != nil {
				parts = append(parts, jsonValue(k.name)+": "+jsonValue(k.example))
			}
		}
		out = append(out, "{"+strings.Join(parts, ", ")+"}")
	}
	return out
}
