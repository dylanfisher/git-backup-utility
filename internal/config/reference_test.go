package config

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite docs/config.md from the key table")

// referencePath is the config reference, relative to this package.
var referencePath = filepath.Join("..", "..", "docs", "config.md")

// The config reference in docs/ is rendered from the key table, like the default file, so a
// key's docs are written once (record 0006). It lives in a test because only the docs need
// it: the gate fails when the file and the table disagree, and -update rewrites the file.
func TestConfigReferenceIsCurrent(t *testing.T) {
	t.Parallel()
	got := renderReference(sortedTopKeys())
	if *update {
		if err := os.WriteFile(referencePath, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(referencePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("%s is out of date with the key table. Regenerate it with:\n"+
			"  go test ./internal/config -run TestConfigReferenceIsCurrent -update", referencePath)
	}
}

func TestConfigReferenceListsEveryKeyAndKind(t *testing.T) {
	t.Parallel()
	doc := string(renderReference(sortedTopKeys()))
	var want []string
	for _, k := range sortedTopKeys() {
		want = append(want, "| `"+k.name+"` |")
		if kl, ok := k.typ.(referenceList); ok {
			for _, kd := range kl.referenceKinds() {
				want = append(want, "### Kind `"+kd.name+"`")
				for _, kk := range kd.keys {
					want = append(want, "| `"+kk.name+"` |")
				}
			}
		}
	}
	for _, w := range want {
		if !strings.Contains(doc, w) {
			t.Errorf("the reference is missing %q", w)
		}
	}
}

func TestReferenceEscapesMarkdown(t *testing.T) {
	t.Parallel()
	got := mdText("at <prefix>/<host>, you/* or a|b_c")
	want := `at &lt;prefix&gt;/&lt;host&gt;, you/\* or a\|b\_c`
	if got != want {
		t.Errorf("mdText = %q, want %q", got, want)
	}
}

// referenceHeader opens docs/config.md.
const referenceHeader = `# Config reference

<!-- Generated from the key table in internal/config. Don't edit this file: change a key's
     declaration and run: go test ./internal/config -run TestConfigReferenceIsCurrent -update -->

gbu reads one config file: ` + "`~/.config/gbu/config.json`" + `, or ` + "`$XDG_CONFIG_HOME/gbu/config.json`" + `
when that is set, or the path given to ` + "`--config`" + `. ` + "`gbu init`" + ` writes a commented starting file
with every key below. The file is JSON that allows ` + "`//`" + ` comments and trailing commas. An
unknown key or an invalid value is an error, and gbu doesn't run until it is fixed.
[Record 0006](decisions/0006-config-and-state.md) has the full rules.

In the tables, **required** marks a key that must be set, and a value in the Default column is
the one used when the key is absent. For an optional key with no default, its description says
what leaving it out does.
`

// referenceKind is one source, destination or credential kind as the reference shows it.
type referenceKind struct {
	name, doc, example string
	keys               []key
}

// referenceList is a top-level key that holds a list of kinds.
type referenceList interface {
	referenceCommon() []key
	referenceKinds() []referenceKind
	referenceNoun() string
}

func (l *kindedList[S]) referenceCommon() []key { return l.common() }

func (l *kindedList[S]) referenceNoun() string { return l.noun }

func (l *kindedList[S]) referenceKinds() []referenceKind {
	examples := l.examples()
	var out []referenceKind
	for i, kd := range l.sorted() {
		out = append(out, referenceKind{name: kd.name, doc: kd.doc, example: examples[i], keys: kd.keys})
	}
	return out
}

// renderReference returns the config reference for keys as Markdown: a table of the plain
// top-level keys, then a section per list of kinds with a table and an example per kind.
func renderReference(keys []topKey) []byte {
	var b strings.Builder
	b.WriteString(referenceHeader)
	b.WriteString("\n## Top-level keys\n\n")
	var lists []topKey
	all := make([]key, len(keys))
	for i, k := range keys {
		all[i] = k.key
		if _, ok := k.typ.(referenceList); ok {
			lists = append(lists, k)
		}
	}
	writeKeyTable(&b, all)
	for _, k := range lists {
		kl := k.typ.(referenceList)
		fmt.Fprintf(&b, "\n## `%s`\n\n%s\n\nEvery %s has these keys:\n\n", k.name, mdText(k.doc), kl.referenceNoun())
		writeKeyTable(&b, kl.referenceCommon())
		for _, kd := range kl.referenceKinds() {
			fmt.Fprintf(&b, "\n### Kind `%s`\n\n%s\n\n", kd.name, mdText(upperFirst(kd.doc)))
			if len(kd.keys) == 0 {
				b.WriteString("It has no keys besides `kind` and `name`.\n")
			} else {
				writeKeyTable(&b, kd.keys)
			}
			fmt.Fprintf(&b, "\n```json\n%s\n```\n", kd.example)
		}
	}
	return []byte(b.String())
}

// writeKeyTable writes keys as a Markdown table.
func writeKeyTable(b *strings.Builder, keys []key) {
	b.WriteString("| Key | Type | Default | Description |\n|---|---|---|---|\n")
	for _, k := range keys {
		def := ""
		switch {
		case k.required:
			def = "**required**"
		case k.def != nil:
			def = "`" + jsonValue(k.def) + "`"
		}
		doc := mdText(k.doc)
		if _, ok := k.typ.(referenceList); ok {
			// The list's own section holds its description.
			doc = "See [" + k.name + "](#" + k.name + ")."
		}
		if k.def == nil && k.example != nil && !k.required {
			doc += " Example: `" + strings.ReplaceAll(jsonValue(k.example), "|", `\|`) + "`."
		}
		fmt.Fprintf(b, "| `%s` | %s | %s | %s |\n", k.name, mdText(typeName(k.typ)), def, doc)
	}
}

// typeName names t for the Type column.
func typeName(t valueType) string {
	switch t := t.(type) {
	case integer:
		return fmt.Sprintf("integer, %d to %d", t.min, t.max)
	case oneOf:
		quoted := make([]string, len(t.choices))
		for i, c := range t.choices {
			quoted[i] = jsonValue(c)
		}
		return strings.Join(quoted, ", ")
	case list:
		return "list, each " + t.item.describe()
	}
	s := t.describe()
	for _, article := range []string{"a ", "an "} {
		s = strings.TrimPrefix(s, article)
	}
	return s
}

// upperFirst capitalizes a kind's description, which the default file shows after a colon.
func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// mdText escapes the characters Markdown would read as markup or as a table's column break.
func mdText(s string) string {
	return strings.NewReplacer(
		`\`, `\\`, "*", `\*`, "_", `\_`, "|", `\|`, "<", "&lt;", ">", "&gt;", "[", `\[`, "]", `\]`,
	).Replace(s)
}
