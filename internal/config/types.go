package config

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// key declares one config key: everything the parser, the default file and the generated docs
// need to know about it. Each key is declared once, in the file for its feature or kind.
type key struct {
	name     string
	typ      valueType
	required bool
	def      any    // the value when the key is absent, or nil for none
	example  any    // a value shown in the default file's example, for a key with no default
	doc      string // one or two sentences for the default file and the docs
}

// valueType is a type a key can hold. Later kinds add types here (durations, nested
// objects) by implementing it.
type valueType interface {
	// describe names the type in messages, as in "want an integer, got a string".
	describe() string
	// decode checks n and returns the Go value it holds. It reports each problem at the
	// offending node and returns false when the value can't be used.
	decode(d *decoder, path string, n *node) (any, bool)
}

// decoder carries what decoding needs besides the node: where to report problems, and the home
// folder that a leading ~ stands for.
type decoder struct {
	*report
	home string
}

// wrongType reports that n isn't the JSON type t needs.
func (d *decoder) wrongType(path string, t valueType, n *node) {
	d.at(n.off, path, "want %s, got %s", t.describe(), n.describe())
}

// values holds an object's decoded keys, with defaults filled in. A getter returns the zero
// value for an optional key that is absent and has no default. A getter of the wrong type
// panics, because that is a bug in a build or set function, not a problem in the user's file.
type values map[string]any

func (v values) str(name string) string { return get[string](v, name) }

func (v values) integer(name string) int { return get[int](v, name) }

func (v values) flag(name string) bool { return get[bool](v, name) }

// strs returns a list of strings, from the file ([]any) or from a default ([]string). The
// result is a copy, so a caller can't change a default shared by every config.
func (v values) strs(name string) []string {
	switch items := v[name].(type) {
	case nil:
		return nil
	case []string:
		return slices.Clone(items)
	default:
		decoded := items.([]any)
		out := make([]string, len(decoded))
		for i, item := range decoded {
			out[i] = item.(string)
		}
		return out
	}
}

func get[T any](v values, name string) T {
	x, ok := v[name]
	if !ok {
		var zero T
		return zero
	}
	return x.(T)
}

// decodeObject checks that n is an object holding only the given keys and every required one,
// and returns their values with defaults filled in.
func decodeObject(d *decoder, path string, n *node, keys []key) (values, bool) {
	if n.kind != objectNode {
		d.at(n.off, path, "want an object, got %s", n.describe())
		return nil, false
	}
	vals, ok := values{}, true
	for _, f := range n.fields {
		k, found := findKey(keys, f.key)
		if !found {
			d.at(f.off, path, "unknown key %q", f.key)
			ok = false
			continue
		}
		v, vok := k.typ.decode(d, joinPath(path, k.name), f.val)
		ok = ok && vok
		vals[k.name] = v
	}
	for _, k := range keys {
		if _, set := vals[k.name]; set {
			continue
		}
		switch {
		case k.required:
			d.at(n.off, path, "missing required key %q", k.name)
			ok = false
		case k.def != nil:
			vals[k.name] = k.def
		}
	}
	return vals, ok
}

func findKey(keys []key, name string) (key, bool) {
	for _, k := range keys {
		if k.name == name {
			return k, true
		}
	}
	return key{}, false
}

func joinPath(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

// text is a string that isn't empty or only spaces.
type text struct{}

func (text) describe() string { return stringNode.describe() }

func (t text) decode(d *decoder, path string, n *node) (any, bool) {
	if n.kind != stringNode {
		d.wrongType(path, t, n)
		return nil, false
	}
	if strings.TrimSpace(n.str) == "" {
		d.at(n.off, path, "is empty")
		return nil, false
	}
	return n.str, true
}

// integer is a whole number from min to max, written as plain digits: 1.0 and 1e2 are errors,
// so a value means what it looks like.
type integer struct{ min, max int }

func (integer) describe() string { return "an integer" }

func (t integer) decode(d *decoder, path string, n *node) (any, bool) {
	if n.kind != numberNode {
		d.wrongType(path, t, n)
		return nil, false
	}
	s := n.num.String()
	if strings.ContainsAny(s, ".eE") {
		d.at(n.off, path, "want a whole number written without a fraction or exponent, got %s", s)
		return nil, false
	}
	v, err := n.num.Int64() // fails only when s is out of int64's range
	switch {
	case err == nil && v >= int64(t.min) && v <= int64(t.max):
		return int(v), true
	case err == nil && v < int64(t.min), err != nil && strings.HasPrefix(s, "-"):
		d.at(n.off, path, "must be at least %d, got %s", t.min, s)
	default:
		d.at(n.off, path, "must be at most %d, got %s", t.max, s)
	}
	return nil, false
}

// boolean is true or false.
type boolean struct{}

func (boolean) describe() string { return boolNode.describe() }

func (t boolean) decode(d *decoder, path string, n *node) (any, bool) {
	if n.kind != boolNode {
		d.wrongType(path, t, n)
		return nil, false
	}
	return n.b, true
}

// oneOf is a string from a fixed set of choices, listed in name order.
type oneOf struct{ choices []string }

func (oneOf) describe() string { return stringNode.describe() }

func (t oneOf) decode(d *decoder, path string, n *node) (any, bool) {
	s, ok := text{}.decode(d, path, n)
	if !ok {
		return nil, false
	}
	if !slices.Contains(t.choices, s.(string)) {
		d.at(n.off, path, "%q isn't one of: %s", s, strings.Join(t.choices, ", "))
		return nil, false
	}
	return s, true
}

// list is a list of item values. It needs at least one entry unless allowEmpty is set; noun
// names an entry in the message for an empty list.
type list struct {
	item       valueType
	noun       string
	allowEmpty bool
}

func (list) describe() string { return arrayNode.describe() }

func (t list) decode(d *decoder, path string, n *node) (any, bool) {
	if n.kind != arrayNode {
		d.wrongType(path, t, n)
		return nil, false
	}
	if len(n.items) == 0 && !t.allowEmpty {
		d.at(n.off, path, "is empty; add at least one %s", t.noun)
		return nil, false
	}
	out, ok := make([]any, len(n.items)), true
	for i, item := range n.items {
		v, iok := t.item.decode(d, fmt.Sprintf("%s[%d]", path, i), item)
		ok = ok && iok
		out[i] = v
	}
	return out, ok
}

// pathKey is the name of a kind's key that holds an absPath, in each kind that has one.
const pathKey = "path"

// absPath is a folder or file path that is absolute or starts with ~/. A relative path is an
// error, because a scheduled run starts in a folder the user didn't choose.
type absPath struct{}

func (absPath) describe() string { return "a path" }

func (t absPath) decode(d *decoder, path string, n *node) (any, bool) {
	s, ok := text{}.decode(d, path, n)
	if !ok {
		return nil, false
	}
	p, err := expandPath(d.home, s.(string))
	if err != nil {
		d.at(n.off, path, "%s", err.Error())
		return nil, false
	}
	return p, true
}

// expandPath returns p as a clean absolute path, with a leading ~ replaced by home.
func expandPath(home, p string) (string, error) {
	switch {
	case p == "~" || strings.HasPrefix(p, "~/"):
		if !filepath.IsAbs(home) {
			return "", fmt.Errorf("%q starts with ~, but the home folder is unknown", p)
		}
		return filepath.Join(home, p[1:]), nil
	case strings.HasPrefix(p, "~"):
		return "", fmt.Errorf("%q: ~user paths aren't supported; write the full path", p)
	case !filepath.IsAbs(p):
		return "", fmt.Errorf("%q is a relative path; write an absolute path or one starting with ~/", p)
	}
	return filepath.Clean(p), nil
}
