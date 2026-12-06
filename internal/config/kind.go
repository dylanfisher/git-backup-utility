package config

import (
	"fmt"
	"slices"
	"strings"
)

// Names of the keys every source and destination has.
const (
	kindKey = "kind"
	nameKey = "name"
)

// kind declares one kind of source or destination: its own keys, and how to turn their values
// into the settings type the rest of gbu switches on. S is SourceSettings or
// DestinationSettings.
type kind[S any] struct {
	name        string
	doc         string
	exampleName string // the "name" in the default file's example
	keys        []key
	// check, when set, returns a problem that involves more than one key, or "" for none.
	check func(values) string
	build func(values) S
}

// kindedList is the type of "sources" and "destinations": a non-empty list of objects, each
// with a "kind" that picks its other keys and a "name" unique in the list. Each kind registers
// itself from its own file, so adding a kind edits no shared file.
type kindedList[S any] struct {
	noun  string // "source" or "destination"
	kinds map[string]kind[S]
	// allowEmpty lets the list have no entries, for a list no run needs.
	allowEmpty bool
	// nameDoc describes the "name" key, when the default description doesn't fit.
	nameDoc string
}

// named is one decoded entry of a kindedList.
type named[S any] struct {
	name     string
	settings S
}

func newKindedList[S any](noun string) *kindedList[S] {
	return &kindedList[S]{noun: noun, kinds: map[string]kind[S]{}}
}

// register adds a kind. It runs from init functions, so a repeated name panics at startup.
func (l *kindedList[S]) register(k kind[S]) {
	if _, dup := l.kinds[k.name]; dup {
		panic(fmt.Sprintf("config: %s kind %q registered twice", l.noun, k.name))
	}
	l.kinds[k.name] = k
}

// sorted returns the kinds in name order, so messages and the default file don't change
// between runs.
func (l *kindedList[S]) sorted() []kind[S] {
	out := make([]kind[S], 0, len(l.kinds))
	for _, k := range l.kinds {
		out = append(out, k)
	}
	slices.SortFunc(out, func(a, b kind[S]) int { return strings.Compare(a.name, b.name) })
	return out
}

// common returns the keys every entry has, whatever its kind.
func (l *kindedList[S]) common() []key {
	nameDoc := l.nameDoc
	if nameDoc == "" {
		nameDoc = "A name for the " + l.noun + " in logs and the run summary, unique among " + l.noun + "s."
	}
	return []key{
		{name: kindKey, typ: text{}, required: true, doc: "Which kind of " + l.noun + " this is, from the kinds below."},
		{name: nameKey, typ: text{}, required: true, doc: nameDoc},
	}
}

func (l *kindedList[S]) describe() string { return "a list of " + l.noun + "s" }

func (l *kindedList[S]) decode(d *decoder, path string, n *node) (any, bool) {
	if n.kind != arrayNode {
		d.wrongType(path, l, n)
		return nil, false
	}
	if len(n.items) == 0 && !l.allowEmpty {
		d.at(n.off, path, "is empty; add at least one %s", l.noun)
		return nil, false
	}
	out, ok := make([]named[S], 0, len(n.items)), true
	firstUse := map[string]string{} // name → path of the entry that has it
	for i, item := range n.items {
		p := fmt.Sprintf("%s[%d]", path, i)
		e, eok := l.entry(d, p, item)
		if !eok {
			ok = false
			continue
		}
		if prev, dup := firstUse[e.name]; dup {
			d.at(item.field(nameKey).val.off, p+"."+nameKey, "%q is already the name of %s", e.name, prev)
			ok = false
			continue
		}
		firstUse[e.name] = p
		out = append(out, e)
	}
	return out, ok
}

// entry decodes one object of the list. An entry with a missing or unknown kind is reported
// once: without its kind, which of its other keys are unknown can't be told.
func (l *kindedList[S]) entry(d *decoder, path string, n *node) (named[S], bool) {
	if n.kind != objectNode {
		d.at(n.off, path, "want an object, got %s", n.describe())
		return named[S]{}, false
	}
	kf := n.field(kindKey)
	if kf == nil {
		d.at(n.off, path, "missing required key %q", kindKey)
		return named[S]{}, false
	}
	kpath := joinPath(path, kindKey)
	kname, ok := text{}.decode(d, kpath, kf.val)
	if !ok {
		return named[S]{}, false
	}
	k, found := l.kinds[kname.(string)]
	if !found {
		names := make([]string, 0, len(l.kinds))
		for _, k := range l.sorted() {
			names = append(names, k.name)
		}
		d.at(kf.val.off, kpath, "unknown %s kind %q; the kinds are: %s", l.noun, kname, strings.Join(names, ", "))
		return named[S]{}, false
	}
	vals, ok := decodeObject(d, path, n, append(l.common(), k.keys...))
	if !ok {
		return named[S]{}, false
	}
	if k.check != nil {
		if msg := k.check(vals); msg != "" {
			d.at(n.off, path, "%s", msg)
			return named[S]{}, false
		}
	}
	return named[S]{name: vals.str(nameKey), settings: k.build(vals)}, true
}
