package core

import (
	"context"
	"fmt"
	"strings"
	"sync"
)

// Secret is a credential's value. Its String and GoString return a placeholder, so a secret
// passed to a log line, an error or fmt by mistake doesn't show. Reveal returns the value, for
// the one call that hands it on. The value sits behind a pointer because fmt prints a
// struct's unexported fields without calling their methods: a struct that keeps a Secret in
// such a field prints an address, not the value.
type Secret struct{ value *string }

// NewSecret returns a Secret holding value.
func NewSecret(value string) Secret { return Secret{value: &value} }

// Reveal returns the secret's value, or "" for the zero Secret.
func (s Secret) Reveal() string {
	if s.value == nil {
		return ""
	}
	return *s.value
}

// String returns a placeholder, never the value.
func (Secret) String() string { return "[secret]" }

// GoString returns a placeholder, never the value, for %#v.
func (Secret) GoString() string { return "core.Secret{[secret]}" }

// CredentialSource reads one credential from the place the config names: an environment
// variable, a file or a command's output (record 0003).
type CredentialSource interface {
	// Read returns the credential's value as stored, trailing line break included. Its error
	// says what went wrong without the value, and without the credential's name, which the
	// caller adds.
	Read(ctx context.Context) (Secret, error)
}

// Credentials resolves the config's credentials by name. It is safe for concurrent use.
type Credentials struct {
	sources map[string]CredentialSource

	mu    sync.Mutex
	known map[string]Secret
}

// NewCredentials returns a resolver for sources, keyed by credential name.
func NewCredentials(sources map[string]CredentialSource) *Credentials {
	return &Credentials{sources: sources, known: map[string]Secret{}}
}

// Resolve returns the value of the credential called name. Trailing line breaks are dropped,
// since files and command output end with one, and a value that is empty after that is an
// error. A source is read once and its value kept, so a command runs once however many times
// a run asks; a failed read is tried again on the next call. Errors name the credential.
func (c *Credentials) Resolve(ctx context.Context, name string) (Secret, error) {
	src, ok := c.sources[name]
	if !ok {
		return Secret{}, fmt.Errorf("no credential is called %q", name)
	}
	// Held during the read, so two callers asking at once run a command once, not twice.
	c.mu.Lock()
	defer c.mu.Unlock()
	if s, ok := c.known[name]; ok {
		return s, nil
	}
	s, err := src.Read(ctx)
	if err != nil {
		return Secret{}, fmt.Errorf("credential %q: %w", name, err)
	}
	s = NewSecret(strings.TrimRight(s.Reveal(), "\r\n"))
	if s.Reveal() == "" {
		return Secret{}, fmt.Errorf("credential %q: the value is empty", name)
	}
	c.known[name] = s
	return s, nil
}
