// Package file reads and writes files the way a program that must survive a crash needs: JSON
// written whole or not at all, and folders moved without replacing anything.
package file

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// ReadJSON decodes the JSON file at path into v. Keys v has no field for, a value of the wrong
// type, and anything after the first value are errors, so a file written by a different shape
// of v is refused rather than half read. A missing file is an error wrapping fs.ErrNotExist.
func ReadJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := DecodeJSON(data, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// DecodeJSON decodes data into v as strictly as ReadJSON decodes a file. It is for a caller
// that reads a file once as raw JSON and decodes it after looking at part of it.
func DecodeJSON(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	// More misses a stray } or ], so a second Decode must find the end of the input.
	var rest json.RawMessage
	if err := dec.Decode(&rest); !errors.Is(err, io.EOF) {
		return errors.New("data after the JSON value")
	}
	return nil
}

// WriteJSON writes v to path as indented JSON, readable by the user alone (0600). It writes a
// temporary file in the same folder, syncs it, renames it over path and syncs the folder, so a
// crash or a power cut leaves either the old file or the new one, never a mix. The folder is
// created, 0700, if it is missing.
func WriteJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	if err := writeSync(tmp, append(data, '\n')); err != nil {
		return errors.Join(err, os.Remove(tmp.Name()))
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return errors.Join(err, os.Remove(tmp.Name()))
	}
	return syncDir(dir)
}

// writeSync writes data to f, syncs it and closes it. CreateTemp makes the file 0600.
func writeSync(f *os.File, data []byte) error {
	_, werr := f.Write(data)
	var serr error
	if werr == nil {
		serr = f.Sync()
	}
	return errors.Join(werr, serr, f.Close())
}

// syncDir syncs a folder, so a rename inside it survives a power cut.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

// Move renames the file or folder at old to path, creating path's missing parent folders. It
// fails with an error wrapping fs.ErrNotExist when old is missing, and one wrapping fs.ErrExist
// when anything is at path already, without touching either: os.Rename would replace an empty
// folder there on Linux. On a case-insensitive disk, a path that differs from old only in
// letter case finds old itself, and the move goes ahead. The check and the rename are two
// steps, so Move is for paths that only the caller, holding a lock, changes.
func Move(old, path string) error {
	oldInfo, err := os.Lstat(old)
	if err != nil {
		return err
	}
	if info, err := os.Lstat(path); err == nil && !os.SameFile(oldInfo, info) {
		return fmt.Errorf("move %s to %s: %w", old, path, fs.ErrExist)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return err
	}
	return os.Rename(old, path)
}
