// Package config reads gbu's config file and environment and returns a validated Config. It is
// the only package that does. Every key is declared once, in a table split into one file per
// feature or kind; the parser and the default file both come from that table (record 0006).
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"
)

// Config is a config file that passed validation.
type Config struct {
	// Sources lists where repos come from, in file order. It is never empty.
	Sources []Source
	// Destinations lists where backups go, in file order. It is never empty.
	Destinations []Destination
	// Concurrency is how many repos a run fetches at the same time. It is at least 1.
	Concurrency int
	// RepackInterval is how often a run repacks each cache repo and each local copy, from
	// "repack_days". It is a whole number of days, at least one.
	RepackInterval time.Duration
	// ArchiveRetention is how long archive refs are kept, from "archive_days": a whole number
	// of days, at least seven. Zero, when the key is absent, keeps them forever.
	ArchiveRetention time.Duration
	// Schedule is when and how "gbu schedule install" has the OS run the backup.
	Schedule Schedule
	// Credentials lists where secrets come from, in file order. It may be empty.
	Credentials []Credential
	// Hooks are the commands a run starts when it finishes.
	Hooks Hooks
}

// Source is one entry of "sources".
type Source struct {
	// Name identifies the source in logs and the run summary. It is unique among sources.
	Name string
	// Settings holds the kind's own keys. Switch on its type: each kind has one, such as
	// ListSource.
	Settings SourceSettings
}

// SourceSettings is the settings type of one source kind, such as ListSource.
type SourceSettings interface{ isSourceSettings() }

// Destination is one entry of "destinations".
type Destination struct {
	// Name identifies the destination in logs, the run summary and the run state. It is unique
	// among destinations.
	Name string
	// Settings holds the kind's own keys. Switch on its type: each kind has one, such as
	// LocalDestination.
	Settings DestinationSettings
}

// DestinationSettings is the settings type of one destination kind, such as LocalDestination.
type DestinationSettings interface{ isDestinationSettings() }

// topKey is a key at the top level of the file, with the function that stores its value in a
// Config. set reads its own key from the top-level values, through the getters for an optional
// key.
type topKey struct {
	key
	set func(c *Config, v values)
}

// topKeys holds the top-level keys. Each registers itself from its own file.
var topKeys = map[string]topKey{}

func registerTopKey(k key, set func(c *Config, v values)) {
	if _, dup := topKeys[k.name]; dup {
		panic(fmt.Sprintf("config: key %q registered twice", k.name))
	}
	topKeys[k.name] = topKey{key: k, set: set}
}

// sortedTopKeys returns the top-level keys in name order, so the default file is the same on
// every run.
func sortedTopKeys() []topKey {
	out := make([]topKey, 0, len(topKeys))
	for _, k := range topKeys {
		out = append(out, k)
	}
	slices.SortFunc(out, func(a, b topKey) int { return strings.Compare(a.name, b.name) })
	return out
}

// Load reads and validates the config file at path. A leading ~ in a path value stands for
// env.Home. When the file has problems the error is Errors, with every problem found.
func Load(path string, env Env) (Config, error) {
	src, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Config{}, fmt.Errorf("config file %s doesn't exist; run \"gbu init\" to create it", path)
	}
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}
	return parse(path, src, env.Home)
}

// bom is the UTF-8 byte order mark that some Windows editors put at the start of a file.
var bom = []byte{0xEF, 0xBB, 0xBF}

// parse validates src, the contents of the file named file, against the registered keys.
func parse(file string, src []byte, home string) (Config, error) {
	return parseKeys(file, src, home, sortedTopKeys())
}

// parseKeys validates src against keys. Problems in the scanner or the JSON syntax stop it
// there; every problem in the values is reported together. A leading byte order mark is
// dropped first, so positions count from the first character an editor shows.
func parseKeys(file string, src []byte, home string, keys []topKey) (Config, error) {
	src = bytes.TrimPrefix(src, bom)
	r := &report{file: file, src: src}
	clean := strip(src, r)
	if len(r.errs) > 0 {
		return Config{}, r.err()
	}
	root, ok := readTree(clean, r)
	if !ok {
		return Config{}, r.err()
	}
	plain := make([]key, len(keys))
	for i, k := range keys {
		plain[i] = k.key
	}
	vals, ok := decodeObject(&decoder{report: r, home: home}, "", root, plain)
	if !ok || len(r.errs) > 0 { // a duplicate key is reported by readTree, which goes on
		return Config{}, r.err()
	}
	var cfg Config
	for _, k := range keys {
		k.set(&cfg, vals)
	}
	return cfg, nil
}
