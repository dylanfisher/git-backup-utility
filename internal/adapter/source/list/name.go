package list

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/dylanfisher/git-backup-utility/internal/core"
)

const (
	// localHost is the host of a repo given as a local path or a file:// URL with no host.
	localHost = "local"
	// noOwner is the owner of a repo whose path has nothing before the name.
	noOwner = "_"
	// ownerSep joins the path segments before the name into one owner. It is an escaped
	// slash, as GitLab's API writes a nested group, and escaped is what makes it safe: every
	// "%" in a segment is escaped too, so two different paths never give the same owner.
	ownerSep = "%2F"
	gitExt   = ".git"
)

// escape percent-encodes the bytes of s that can't stand, or shouldn't, in one folder name:
// "/", "\", control characters (below 0x20, and 0x7f), a leading or trailing space and a
// trailing dot, which Windows and SMB shares drop from a name. "%" is encoded too, so the
// result never matches the encoding of a different s.
func escape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		edge := c == ' ' && (i == 0 || i == len(s)-1) || c == '.' && i == len(s)-1
		if c == '%' || c == '/' || c == '\\' || c < 0x20 || c == 0x7f || edge {
			fmt.Fprintf(&b, "%%%02X", c)
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// repoFor names entry as <host>/<owner>/<name> (record 0004). The entry is a URL with a
// scheme, a scp-style host:path, or an absolute local path.
func repoFor(entry string) (core.Repo, error) {
	host, segs, err := split(entry)
	if err != nil {
		return core.Repo{}, err
	}
	if !validHost(host) {
		return core.Repo{}, errors.New("has no host gbu can use as a folder name")
	}
	segs = dropEmpty(segs)
	for _, s := range segs {
		if s == "." || s == ".." {
			return core.Repo{}, errors.New("has a . or .. in its path")
		}
	}
	// A path to a work tree's .git folder names the work tree's repo.
	if len(segs) > 0 && segs[len(segs)-1] == gitExt {
		segs = segs[:len(segs)-1]
	}
	if len(segs) == 0 {
		return core.Repo{}, errors.New("has no repo name in its path")
	}
	name := strings.TrimSuffix(segs[len(segs)-1], gitExt)
	if name == "" {
		return core.Repo{}, errors.New("has no repo name in its path")
	}
	// Checked before escaping, which would turn ".." into ".%2E".
	if name == "." || name == ".." {
		return core.Repo{}, errors.New(`has a repo name of "." or ".."`)
	}
	owner := noOwner
	if len(segs) > 1 {
		parts := make([]string, len(segs)-1)
		for i, s := range segs[:len(segs)-1] {
			parts[i] = escape(s)
		}
		owner = strings.Join(parts, ownerSep)
	}
	return core.Repo{Host: host, Owner: owner, Name: escape(name), CloneURL: entry}, nil
}

// split returns entry's host, lowercased, and its path segments. A URL's segments are
// percent-decoded, as git decodes them; a scp-style path and a local path are taken as written,
// as git takes them.
func split(entry string) (string, []string, error) {
	switch {
	case strings.Contains(entry, "://"):
		u, err := url.Parse(entry)
		if err != nil {
			// url.Parse's error repeats the whole URL, userinfo included, so it isn't wrapped.
			return "", nil, errors.New("is not a URL gbu can read")
		}
		host := strings.ToLower(u.Host)
		if u.Scheme == "file" && host == "" {
			host = localHost
		}
		var segs []string
		for raw := range strings.SplitSeq(u.EscapedPath(), "/") {
			s, err := url.PathUnescape(raw)
			if err != nil {
				return "", nil, errors.New("has a bad %-escape in its path")
			}
			segs = append(segs, s)
		}
		return host, segs, nil
	case isSCP(entry):
		hostPart, path, _ := strings.Cut(entry, ":")
		if at := strings.LastIndexByte(hostPart, '@'); at >= 0 {
			hostPart = hostPart[at+1:]
		}
		return strings.ToLower(hostPart), strings.Split(path, "/"), nil
	case filepath.IsAbs(entry):
		return localHost, strings.Split(entry, "/"), nil
	}
	return "", nil, errors.New("is neither a URL nor an absolute path")
}

// isSCP reports whether git reads entry as scp-style host:path: it has a colon, and no slash
// before it. Config uses the same rule.
func isSCP(entry string) bool {
	colon := strings.IndexByte(entry, ':')
	return colon > 0 && !strings.Contains(entry[:colon], "/")
}

// validHost reports whether host is a name, an IPv4 address or a bracketed IPv6 address, with
// an optional port. Anything else is refused rather than escaped, since a host is never meant
// to hold other characters.
func validHost(host string) bool {
	if host == "" || host == "." || host == ".." {
		return false
	}
	for _, c := range host {
		ok := c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.ContainsRune(".-_:[]", c)
		if !ok {
			return false
		}
	}
	return true
}

func dropEmpty(segs []string) []string {
	out := segs[:0:0]
	for _, s := range segs {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// redact returns entry without its userinfo, for error messages: a URL's userinfo can hold a
// password. It cuts through the last "@" after the scheme, wherever it is, so a password that
// holds a "/" can't leave part of itself behind.
func redact(entry string) string {
	if i := strings.Index(entry, "://"); i >= 0 {
		if at := strings.LastIndexByte(entry[i+3:], '@'); at >= 0 {
			return entry[:i+3] + entry[i+3+at+1:]
		}
		return entry
	}
	if isSCP(entry) {
		hostPart, path, _ := strings.Cut(entry, ":")
		if at := strings.LastIndexByte(hostPart, '@'); at >= 0 {
			return hostPart[at+1:] + ":" + path
		}
	}
	return entry
}
