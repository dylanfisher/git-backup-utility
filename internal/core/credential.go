package core

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"

	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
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

// Git returns g when auth names no credential, and otherwise a runner like g that sends the
// credential's value, with auth's username, to remote's scheme and host and nowhere else
// (record 0007). remote must be https, or http to this machine, where the value crosses no
// network. The value is resolved here, when git is about to need it, so it never sits in a
// Repo or a destination. c may be nil, for a run with no credentials; then a named credential
// is an error.
func (c *Credentials) Git(ctx context.Context, g *git.Runner, auth Auth, remote string) (*git.Runner, error) {
	if auth == (Auth{}) {
		return g, nil
	}
	name := auth.Credential
	if c == nil {
		return nil, fmt.Errorf("credential %q: the run has no credentials", name)
	}
	u, err := url.Parse(remote)
	if err != nil || u.Host == "" || u.Scheme != "https" && (u.Scheme != "http" || !git.IsLoopback(u.Hostname())) {
		return nil, fmt.Errorf("credential %q: %s isn't https, or http to this machine, so the credential isn't sent to it",
			name, git.WithoutUserinfo(remote))
	}
	secret, err := c.Resolve(ctx, name)
	if err != nil {
		return nil, err
	}
	authed, err := g.WithCredential(git.Credential{URL: u.Scheme + "://" + u.Host, Username: auth.Username, Password: secret.Reveal()})
	if err != nil {
		return nil, fmt.Errorf("credential %q: %w", name, err)
	}
	return authed, nil
}
