package config

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// The keys and kinds below exist only in these tests. They use what later steps will need
// (optional keys, a list default, a list that may be empty) without touching the product
// table.

type widget struct {
	label string
	tags  []string
	extra []string
}

// testTable is a set of top-level keys and what they decoded to.
type testTable struct {
	keys    []topKey
	widgets []named[widget]
	note    string
}

func newTestTable() *testTable {
	widgets := newKindedList[widget]("widget")
	widgets.register(kind[widget]{
		name:        "w",
		doc:         "a test kind.",
		exampleName: "w1",
		keys: []key{
			{name: "label", typ: text{}, doc: "Optional, with no default."},
			{name: "tags", typ: list{item: text{}, noun: "tag"}, def: []string{"a", "b"}, doc: "A list with a default."},
			{name: "extra", typ: list{item: text{}, noun: "extra", allowEmpty: true}, required: true, example: []string{}, doc: "A list that may be empty."},
		},
		build: func(v values) widget {
			return widget{label: v.str("label"), tags: v.strs("tags"), extra: v.strs("extra")}
		},
	})
	tt := &testTable{}
	tt.keys = []topKey{
		{key{name: "note", typ: text{}, example: "hello", doc: "Optional, with an example."}, func(_ *Config, v values) {
			tt.note = v.str("note")
		}},
		{key{name: "secret", typ: text{}, doc: "Optional, with no example."}, func(*Config, values) {}},
		{key{name: "widgets", typ: widgets, required: true, doc: "A kinded list."}, func(_ *Config, v values) {
			tt.widgets = v["widgets"].([]named[widget])
		}},
	}
	return tt
}

func TestOptionalKeysAndDefaults(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		src    string
		widget widget
		note   string
	}{
		{
			name:   "absent keys get defaults or zero values",
			src:    `{"widgets": [{"kind": "w", "name": "a", "extra": []}]}`,
			widget: widget{tags: []string{"a", "b"}, extra: []string{}},
		},
		{
			name: "set keys",
			src: `{"widgets": [{"kind": "w", "name": "a", "label": "x", "tags": ["c"], "extra": ["e"]}],
			       "note": "n"}`,
			widget: widget{label: "x", tags: []string{"c"}, extra: []string{"e"}},
			note:   "n",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tt := newTestTable()

			if _, err := parseKeys("c.json", []byte(tc.src), testHome, tt.keys); err != nil {
				t.Fatalf("parse: %v", err)
			}

			want := []named[widget]{{name: "a", settings: tc.widget}}
			if !reflect.DeepEqual(tt.widgets, want) {
				t.Errorf("widgets = %+v, want %+v", tt.widgets, want)
			}
			if tt.note != tc.note {
				t.Errorf("note = %q, want %q", tt.note, tc.note)
			}
		})
	}
}

func TestRenderOptionalKeys(t *testing.T) {
	t.Parallel()
	tt := newTestTable()

	src := renderKeys(tt.keys, false)
	_, err := parseKeys("c.json", src, testHome, tt.keys)

	var errs Errors
	if !errors.As(err, &errs) || len(errs) != 1 || errs[0].Msg != "widgets: is empty; add at least one widget" {
		t.Fatalf("parse of the rendered file: %v, want only the empty widgets error\n%s", err, src)
	}
	if !strings.Contains(string(src), `"secret"`) {
		t.Errorf("the rendered file doesn't mention the optional key with no example\n%s", src)
	}

	src = renderKeys(tt.keys, true)
	if _, err := parseKeys("c.json", src, testHome, tt.keys); err != nil {
		t.Fatalf("parse of the rendered file with examples: %v\n%s", err, src)
	}
	want := []named[widget]{{name: "w1", settings: widget{tags: []string{"a", "b"}, extra: []string{}}}}
	if tt.note != "hello" || !reflect.DeepEqual(tt.widgets, want) {
		t.Errorf("note = %q, widgets = %+v; want the examples\n%s", tt.note, tt.widgets, src)
	}
}

// undocumented lists the keys and kinds of l that have no description.
func (l *kindedList[S]) undocumented() []string {
	out := undocumentedKeys(l.noun+" ", l.common())
	for _, k := range l.sorted() {
		if strings.TrimSpace(k.doc) == "" || k.exampleName == "" {
			out = append(out, l.noun+" kind "+k.name)
		}
		out = append(out, undocumentedKeys(l.noun+" kind "+k.name+" key ", k.keys)...)
	}
	return out
}

func undocumentedKeys(prefix string, keys []key) []string {
	var out []string
	for _, k := range keys {
		if strings.TrimSpace(k.doc) == "" {
			out = append(out, prefix+k.name)
		}
		if l, ok := k.typ.(interface{ undocumented() []string }); ok {
			out = append(out, l.undocumented()...)
		}
	}
	return out
}

func undocumented(keys []topKey) []string {
	plain := make([]key, len(keys))
	for i, k := range keys {
		plain[i] = k.key
	}
	return undocumentedKeys("key ", plain)
}

func TestEveryKeyAndKindHasADoc(t *testing.T) {
	t.Parallel()
	if missing := undocumented(sortedTopKeys()); len(missing) > 0 {
		t.Errorf("no description: %v", missing)
	}
}

func TestUndocumentedFindsEmptyDocs(t *testing.T) {
	t.Parallel()
	tt := newTestTable()
	tt.keys[1].doc = " "
	tt.keys[2].typ.(*kindedList[widget]).kinds["w"].keys[0].doc = ""

	got := undocumented(tt.keys)

	want := []string{"key secret", "widget kind w key label"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("undocumented = %v, want %v", got, want)
	}
}
