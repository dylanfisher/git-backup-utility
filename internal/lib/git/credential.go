package git

import (
	"fmt"
	"net/url"
	"strings"
)

// Credential is a username and password git sends to remotes at one scheme and host, over
// HTTP Basic auth. Its String and GoString leave the password out.
type Credential struct {
	// URL is the scheme and host the credential is for, with a port if it isn't the scheme's
	// default, such as "https://github.com". git sends the credential to no other.
	URL string
	// Username is sent with the password, such as "x-access-token" for a GitHub token.
	Username string
	// Password is the secret, such as a token.
	Password string
}

// String returns the URL and username, never the password.
func (c Credential) String() string { return c.Username + " at " + c.URL }

// GoString returns the URL and username, never the password, for %#v.
func (c Credential) GoString() string {
	return fmt.Sprintf("git.Credential{URL: %q, Username: %q}", c.URL, c.Username)
}

// The variables the credential helper reads. They are set on each git child only, and git
// passes them on to the commands it starts, the helper among them.
const (
	usernameVar = "CREDENTIAL_HELPER_USERNAME"
	passwordVar = "CREDENTIAL_HELPER_PASSWORD"
)

// helper is the credential helper, a shell snippet git runs with the action as its argument.
// It reads git's request so git's write doesn't fail, and answers only "get", with the
// username and password from its environment, so the secret is in no argument list. It never
// stores or erases anything.
const helper = `!f() { cat >/dev/null; test "$1" = get || return 0; printf 'username=%s\npassword=%s\n' "$` +
	usernameVar + `" "$` + passwordVar + `"; }; f`

// WithCredential returns a Runner like r whose every git sends cred to remotes at cred.URL,
// for fetching and pushing over HTTP(S) (record 0007). git asks a credential helper that reads
// the password from the child's environment; the list of helpers is emptied first, so no
// helper from the repository's config, or any other, answers instead or stores the password.
// The password is in no argument, URL or file. It refuses a URL with anything but a scheme
// and host, since git would match its path only with credential.useHttpPath, and a username
// or password git's credential protocol can't carry.
func (r *Runner) WithCredential(cred Credential) (*Runner, error) {
	u, err := url.Parse(cred.URL)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || u.User != nil ||
		u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, fmt.Errorf("git: credential URL %q isn't an http(s) scheme and host alone", cred.URL)
	}
	for _, f := range []struct{ name, value string }{{"username", cred.Username}, {"password", cred.Password}} {
		switch {
		case f.value == "":
			return nil, fmt.Errorf("git: credential for %s: the %s is empty", cred.URL, f.name)
		case strings.ContainsAny(f.value, "\n\x00"):
			return nil, fmt.Errorf("git: credential for %s: the %s holds a line break or NUL byte", cred.URL, f.name)
		}
	}
	c := *r
	c.cred = &cred
	return &c, nil
}

// credentialArgs returns the options that point git at the helper for cred's URL, after
// emptying the helper list, and the variables the helper reads.
func credentialArgs(cred *Credential) (args, env []string) {
	if cred == nil {
		return nil, nil
	}
	return []string{
		// An empty value empties the list of helpers config set before it.
		"-c", "credential.helper=",
		"-c", "credential." + cred.URL + ".helper=" + helper,
	}, []string{
		usernameVar + "=" + cred.Username,
		passwordVar + "=" + cred.Password,
	}
}
