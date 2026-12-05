package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

type nodeKind int

const (
	objectNode nodeKind = iota
	arrayNode
	stringNode
	numberNode
	boolNode
	nullNode
)

// node is a JSON value with the byte offset where it starts, so a problem found while
// validating it can name its line. encoding/json's Unmarshal keeps no positions.
type node struct {
	kind   nodeKind
	off    int
	str    string
	num    json.Number
	b      bool
	fields []field // objectNode, in file order
	items  []*node // arrayNode
}

// field is one key of an object, with the offset of the key.
type field struct {
	key string
	off int
	val *node
}

// describe names a JSON type for messages such as "want an integer, got a string".
func (k nodeKind) describe() string {
	return [...]string{"an object", "a list", "a string", "a number", "true or false", "null"}[k]
}

// describe names the node's JSON type.
func (n *node) describe() string { return n.kind.describe() }

// field returns the object's field named key, or nil.
func (n *node) field(key string) *field {
	for i := range n.fields {
		if n.fields[i].key == key {
			return &n.fields[i]
		}
	}
	return nil
}

// treeReader builds nodes from the decoder's tokens. A token's start is found by skipping the
// spaces and separators after the previous token's end, which InputOffset reports.
type treeReader struct {
	dec  *json.Decoder
	buf  []byte
	prev int // offset just after the last token
	r    *report
}

// readTree parses buf, the output of strip, into nodes. It reports the first syntax error and
// returns false, because nothing after a syntax error can be trusted. A repeated key is
// reported and its later value dropped.
func readTree(buf []byte, r *report) (*node, bool) {
	t := &treeReader{dec: json.NewDecoder(bytes.NewReader(buf)), buf: buf, r: r}
	t.dec.UseNumber()
	tok, off, ok := t.next()
	if !ok {
		return nil, false
	}
	root, ok := t.value(tok, off)
	if !ok {
		return nil, false
	}
	if _, err := t.dec.Token(); !errors.Is(err, io.EOF) {
		r.at(t.skip(t.prev), "", "unexpected text after the closing }")
		return nil, false
	}
	return root, true
}

// next returns the next token and the offset where it starts.
func (t *treeReader) next() (json.Token, int, bool) {
	tok, err := t.dec.Token()
	if err != nil {
		t.syntax(err)
		return nil, 0, false
	}
	off := t.skip(t.prev)
	t.prev = int(t.dec.InputOffset())
	return tok, off, true
}

// skip returns the offset of the first byte at or after off that isn't a space or separator.
func (t *treeReader) skip(off int) int {
	for off < len(t.buf) && strings.IndexByte(" \t\r\n,:", t.buf[off]) >= 0 {
		off++
	}
	return off
}

func (t *treeReader) syntax(err error) {
	var se *json.SyntaxError
	switch {
	case errors.Is(err, io.EOF) && t.prev == 0:
		t.r.at(len(t.buf), "", "the file is empty")
	// encoding/json reports running out of input as a SyntaxError with this text and no
	// sentinel error to compare with.
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF),
		errors.As(err, &se) && se.Error() == "unexpected end of JSON input":
		t.r.at(len(t.buf), "", "invalid JSON: unexpected end of file")
	case se != nil:
		// Offset counts the bytes read, the bad one included.
		t.r.at(int(se.Offset)-1, "", "invalid JSON: %s", se.Error())
	default:
		t.r.at(t.prev, "", "invalid JSON: %s", err.Error())
	}
}

// value builds the node that starts with tok, reading the rest of it for an object or list.
func (t *treeReader) value(tok json.Token, off int) (*node, bool) {
	switch v := tok.(type) {
	case json.Delim:
		if v == '{' {
			return t.object(off)
		}
		if v == '[' {
			return t.array(off)
		}
		// The decoder rejects a misplaced } or ] itself, so this is a bug in treeReader.
		panic("config: unexpected delimiter " + v.String())
	case string:
		return &node{kind: stringNode, off: off, str: v}, true
	case json.Number:
		return &node{kind: numberNode, off: off, num: v}, true
	case bool:
		return &node{kind: boolNode, off: off, b: v}, true
	case nil:
		return &node{kind: nullNode, off: off}, true
	}
	panic("config: unexpected token type")
}

func (t *treeReader) object(off int) (*node, bool) {
	n := &node{kind: objectNode, off: off}
	for t.dec.More() {
		tok, keyOff, ok := t.next()
		if !ok {
			return nil, false
		}
		key, _ := tok.(string) // the decoder only returns a string here
		tok, valOff, ok := t.next()
		if !ok {
			return nil, false
		}
		val, ok := t.value(tok, valOff)
		if !ok {
			return nil, false
		}
		if n.field(key) != nil {
			t.r.at(keyOff, "", "duplicate key %q", key)
			continue
		}
		n.fields = append(n.fields, field{key: key, off: keyOff, val: val})
	}
	_, _, ok := t.next() // the closing }
	return n, ok
}

func (t *treeReader) array(off int) (*node, bool) {
	n := &node{kind: arrayNode, off: off}
	for t.dec.More() {
		tok, itemOff, ok := t.next()
		if !ok {
			return nil, false
		}
		item, ok := t.value(tok, itemOff)
		if !ok {
			return nil, false
		}
		n.items = append(n.items, item)
	}
	_, _, ok := t.next() // the closing ]
	return n, ok
}
