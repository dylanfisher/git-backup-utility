package config

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// Error is one problem in a config file. Line and Column count from 1 in the file as written,
// comments included, and Column counts characters rather than bytes, so they match an editor.
type Error struct {
	File   string
	Line   int
	Column int
	Msg    string
}

// Error returns the problem as "file:line:column: message", the form editors and terminals
// recognize as a link to the spot.
func (e Error) Error() string {
	return fmt.Sprintf("%s:%d:%d: %s", e.File, e.Line, e.Column, e.Msg)
}

// Errors is every problem found in a config file, in file order. Load returns it as its error
// when the file has any problem, so a caller can list them all with errors.As.
type Errors []Error

// Error returns one problem per line.
func (es Errors) Error() string {
	lines := make([]string, len(es))
	for i, e := range es {
		lines[i] = e.Error()
	}
	return strings.Join(lines, "\n")
}

// report collects problems found in src, turning byte offsets into lines and columns.
type report struct {
	file string
	src  []byte
	errs Errors
}

// at records a problem at byte offset off. A non-empty path, such as "sources[0].repos", is
// put in front of the message so the reader knows which value is meant.
func (r *report) at(off int, path, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if path != "" {
		msg = path + ": " + msg
	}
	line, col := position(r.src, off)
	r.errs = append(r.errs, Error{File: r.file, Line: line, Column: col, Msg: msg})
}

// err returns the problems sorted into file order, or nil when there are none.
func (r *report) err() error {
	if len(r.errs) == 0 {
		return nil
	}
	sort.SliceStable(r.errs, func(i, j int) bool {
		a, b := r.errs[i], r.errs[j]
		return a.Line < b.Line || a.Line == b.Line && a.Column < b.Column
	})
	return r.errs
}

// position returns the line and column of byte offset off in src.
func position(src []byte, off int) (line, col int) {
	off = max(0, min(off, len(src)))
	before := src[:off]
	lineStart := bytes.LastIndexByte(before, '\n') + 1
	return 1 + bytes.Count(before, []byte{'\n'}), 1 + utf8.RuneCount(before[lineStart:])
}
