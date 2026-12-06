package git

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// The placeholders a RemoteTemplate may hold.
const (
	PlaceholderHost  = "{host}"
	PlaceholderOwner = "{owner}"
	PlaceholderName  = "{name}"
)

const (
	schemeSSH   = "ssh"
	schemeFile  = "file"
	schemeHTTPS = "https"
	schemeHTTP  = "http"
)

// templateSchemes are the URL schemes a RemoteTemplate may use. git:// is left out: it has no
// authentication, so a push over it is either refused or open to anyone. So is http://, which
// would send the push, and the credential it needs, in cleartext.
var templateSchemes = []string{schemeSSH, schemeHTTPS, schemeFile}

// RemoteTemplate is a remote URL with placeholders for a repo's host, owner and name, such as
// ssh://nas/backups/{owner}/{name}.git. Placeholders may appear only in the path, so a value
// can never change the host.
type RemoteTemplate struct {
	raw    string
	scheme string
	// url is set for a URL, whose path git percent-decodes, and clear for a scp-style
	// host:path, which git takes as written.
	url bool
}

// ParseRemoteTemplate checks s and returns it as a template. s is a URL with one of the schemes
// ssh, https or file, or a scp-style host:path. It must hold {owner} and {name}, so two
// repos never share a target; {host} is optional. A local path is refused: a file:// URL says
// the same thing.
func ParseRemoteTemplate(s string) (RemoteTemplate, error) {
	t := RemoteTemplate{raw: s}
	var pathStart int
	switch {
	case s == "":
		return t, errors.New("is empty")
	case strings.HasPrefix(s, "-"):
		return t, fmt.Errorf("%q starts with -, which git would read as an option", s)
	case strings.ContainsFunc(s, isControl):
		return t, fmt.Errorf("%q contains a control character", s)
	case IsURL(s):
		scheme, rest, _ := strings.Cut(s, "://")
		t.scheme, t.url = strings.ToLower(scheme), true
		if !slices.Contains(templateSchemes, t.scheme) {
			return t, fmt.Errorf("%q: the scheme must be one of %s", s, strings.Join(templateSchemes, ", "))
		}
		slash := strings.IndexByte(rest, '/')
		if slash < 0 {
			return t, fmt.Errorf("%q has no path", s)
		}
		pathStart = len(scheme) + len("://") + slash
	case IsSCP(s):
		if SCPHost(s) == "" {
			return t, fmt.Errorf("%q is a host:path with no host", s)
		}
		t.scheme = schemeSSH
		pathStart = strings.IndexByte(s, ':') + 1
	default:
		return t, fmt.Errorf("%q is a local path; write it as a file:// URL", s)
	}
	if err := checkPlaceholders(s, pathStart); err != nil {
		return t, fmt.Errorf("%q: %w", s, err)
	}
	return t, nil
}

// checkPlaceholders fails unless every brace in s belongs to a known placeholder at or after
// pathStart, and s holds {owner} and {name}.
func checkPlaceholders(s string, pathStart int) error {
	known := []string{PlaceholderHost, PlaceholderOwner, PlaceholderName}
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '}':
			return errors.New("has a } that ends no placeholder")
		case '{':
			end := strings.IndexByte(s[i:], '}')
			if end < 0 || !slices.Contains(known, s[i:i+end+1]) {
				word, _, _ := strings.Cut(s[i:], "}")
				return fmt.Errorf("unknown placeholder %s; the placeholders are %s", word, strings.Join(known, ", "))
			}
			if i < pathStart {
				return errors.New("placeholders may appear only in the path, so a repo can't change the host")
			}
			i += end
		}
	}
	for _, p := range []string{PlaceholderOwner, PlaceholderName} {
		if !strings.Contains(s, p) {
			return fmt.Errorf("needs %s, so that two repos never push to one target", p)
		}
	}
	return nil
}

// Scheme returns the template's URL scheme in lower case, or "ssh" for a scp-style host:path.
func (t RemoteTemplate) Scheme() string { return t.scheme }

// CanInit reports whether RemoteRefsOptions.InitBare works for the template's remotes: over
// ssh and for file://, where git starts a command on the remote side, and not over https.
func (t RemoteTemplate) CanInit() bool { return t.scheme == schemeSSH || t.scheme == schemeFile }

// String returns the template as written.
func (t RemoteTemplate) String() string { return t.raw }

// Expand returns the remote for one repo. Each value must be a single path segment that git
// can't read as an option or a home folder: not empty, "." or "..", with no slash, backslash
// or control character, and not starting with - or ~. In a URL each value is percent-encoded,
// because git decodes the path, so %2F in a value stays in one folder name.
func (t RemoteTemplate) Expand(host, owner, name string) (string, error) {
	pairs := []string{PlaceholderHost, host, PlaceholderOwner, owner, PlaceholderName, name}
	for i := 0; i < len(pairs); i += 2 {
		v := pairs[i+1]
		if err := checkTemplateValue(v); err != nil {
			return "", fmt.Errorf("git: %s %q: %w", strings.Trim(pairs[i], "{}"), v, err)
		}
		if t.url {
			pairs[i+1] = url.PathEscape(v)
		}
	}
	return strings.NewReplacer(pairs...).Replace(t.raw), nil
}

func checkTemplateValue(v string) error {
	switch {
	case v == "":
		return errors.New("is empty")
	case v == "." || v == "..":
		return errors.New("is a relative directory")
	case strings.ContainsAny(v, `/\`):
		return errors.New("contains a slash or backslash")
	case strings.ContainsFunc(v, isControl):
		return errors.New("contains a control character")
	case strings.HasPrefix(v, "-"):
		return errors.New("starts with -, which git would read as an option")
	case strings.HasPrefix(v, "~"):
		return errors.New("starts with ~, which a remote reads as a home folder")
	}
	return nil
}

// isControl reports bytes below 0x20 and 0x7f, NUL included.
func isControl(r rune) bool { return r < 0x20 || r == 0x7f }
