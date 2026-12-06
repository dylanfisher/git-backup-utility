package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// apiVersion is the REST API version gbu is written against.
	apiVersion = "2022-11-28"
	// maxBody caps a response body. A page of 100 repos is under 1 MiB.
	maxBody = 32 << 20
	// rateLimitRetries is how many times one request waits out a rate limit before the
	// listing fails, as GitHub asks of clients whose requests keep failing.
	rateLimitRetries = 3
	// maxRateLimitWait is the longest gbu waits for a rate limit. The primary limit resets
	// within an hour; a longer wait would hold the run's lock for nothing.
	maxRateLimitWait = time.Hour
	// secondaryWait is the first wait for a secondary limit that names no time, as GitHub's
	// docs ask; it doubles on each retry.
	secondaryWait = time.Minute
	// expiryWarning is how close a token's expiry has to be for a warning (record 0003).
	expiryWarning = 14 * 24 * time.Hour
)

// NewHTTPClient returns an HTTP client for the API with a deadline per request. It follows a
// redirect only to the same host on the same scheme: the token rides on every request, and
// Go's client resends it to a same-host URL even on plain http.
func NewHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, CheckRedirect: checkRedirect}
}

// schemeHTTPS is the scheme a request must keep once it uses it.
const schemeHTTPS = "https"

// schemeHTTP is plain http, which only a test's API and git host use.
const schemeHTTP = "http"

// maxRedirects is the most redirects one request follows, as Go's default client allows.
const maxRedirects = 10

func checkRedirect(req *http.Request, via []*http.Request) error {
	first := via[0].URL
	switch {
	case len(via) >= maxRedirects:
		return fmt.Errorf("stopped after %d redirects", maxRedirects)
	case first.Scheme == schemeHTTPS && req.URL.Scheme != schemeHTTPS:
		return fmt.Errorf("refused a redirect from https to %s, which would send the token unencrypted", req.URL.Scheme)
	case !strings.EqualFold(req.URL.Host, first.Host):
		return fmt.Errorf("refused a redirect to another host, %s, which would get the token", req.URL.Host)
	}
	return nil
}

// client makes one listing's requests with one token.
type client struct {
	s     *Source
	api   *url.URL
	token string
	// checked is set once the token's headers have been read, so each warning comes once
	// per listing.
	checked bool
}

func (s *Source) newClient(token string) (*client, error) {
	api, err := url.Parse(s.opts.APIURL)
	if err != nil || api.Scheme == "" || api.Host == "" {
		return nil, fmt.Errorf("github source %s: API URL %q isn't an absolute URL", s.opts.Name, s.opts.APIURL)
	}
	return &client{s: s, api: api, token: token}, nil
}

// getPage fetches the page of repos at u and returns it with the next page's URL from the
// Link header, or nil on the last page. A next page on another scheme or host is refused,
// because the request would carry the token there; the page is still returned with that
// error.
func (c *client) getPage(ctx context.Context, u *url.URL) ([]apiRepo, *url.URL, error) {
	resp, err := c.get(ctx, u)
	if err != nil {
		return nil, nil, err
	}
	var page []apiRepo
	err = json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&page)
	if err := errors.Join(err, resp.Body.Close()); err != nil {
		return nil, nil, c.errorf(u, "read the response: %w", err)
	}
	next, err := nextLink(resp.Header.Get("Link"), u)
	if err != nil {
		return page, nil, c.errorf(u, "%w", err)
	}
	if next != nil && (next.Scheme != c.api.Scheme || next.Host != c.api.Host) {
		return page, nil, c.errorf(u, "the next page is on another host, %s, which would get the token", next.Host)
	}
	return page, next, nil
}

// get sends a GET for u and returns a 200 response, whose body the caller closes. It waits
// out a rate limit on the source's clock, up to rateLimitRetries times. A 401 means GitHub
// rejected the token, and the error names the credential.
func (c *client) get(ctx context.Context, u *url.URL) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, c.errorf(u, "%w", err)
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("Authorization", "Bearer "+c.token)
		req.Header.Set("X-GitHub-Api-Version", apiVersion)
		req.Header.Set("User-Agent", "gbu")
		resp, err := c.s.opts.Client.Do(req)
		if err != nil {
			// The client's error quotes the URL, which never holds the token.
			return nil, fmt.Errorf("github source %s: %w", c.s.opts.Name, err)
		}
		if !c.checked {
			c.checked = true
			c.checkToken(resp.Header)
		}
		if resp.StatusCode == http.StatusOK {
			return resp, nil
		}
		msg := message(resp)
		if resp.StatusCode == http.StatusUnauthorized {
			return nil, fmt.Errorf("github source %s: credential %q: token rejected or expired (HTTP 401: %s)",
				c.s.opts.Name, c.s.opts.Credential, msg)
		}
		wait, limited := c.rateLimitWait(resp, attempt)
		if !limited {
			return nil, c.errorf(u, "HTTP %d: %s", resp.StatusCode, msg)
		}
		if attempt == rateLimitRetries {
			return nil, c.errorf(u, "still rate limited after %d waits: HTTP %d: %s", attempt, resp.StatusCode, msg)
		}
		if wait > maxRateLimitWait {
			return nil, c.errorf(u, "rate limited for %v, more than %v: HTTP %d: %s",
				wait.Round(time.Second), maxRateLimitWait, resp.StatusCode, msg)
		}
		c.s.opts.Log.Warn("GitHub rate limit; waiting", "source", c.s.opts.Name, "wait", wait.Round(time.Second))
		if err := c.s.opts.Clock.Sleep(ctx, wait); err != nil {
			return nil, c.errorf(u, "waiting for a rate limit: %w", err)
		}
	}
}

// rateLimitWait reports whether resp is a rate limit and how long to wait before retrying,
// by the rules in GitHub's docs: retry-after when present; else the reset time when no
// requests remain; else, for a 429, a minute that doubles with each retry. A 403 with
// neither header is a refusal, such as an organization's SSO enforcement, not a limit.
func (c *client) rateLimitWait(resp *http.Response, attempt int) (time.Duration, bool) {
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusTooManyRequests {
		return 0, false
	}
	if s, err := strconv.ParseInt(resp.Header.Get("Retry-After"), 10, 64); err == nil && s >= 0 {
		// Clamped before the multiplication, which would overflow into a short or negative
		// wait for a huge value. Anything past the clamp fails as too long either way.
		return time.Duration(min(s, int64(maxRateLimitWait/time.Second)+1)) * time.Second, true
	}
	if resp.Header.Get("X-RateLimit-Remaining") == "0" {
		if reset, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			// At least a second, so a reset that has just passed doesn't spend the retries
			// at once.
			return max(time.Unix(reset, 0).Sub(c.s.opts.Clock.Now()), time.Second), true
		}
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return secondaryWait << attempt, true
	}
	return 0, false
}

// message returns GitHub's error message from resp's JSON body, or the status text when the
// body can't be read or has none. It closes the body.
func message(resp *http.Response) string {
	var body struct {
		Message string `json:"message"`
	}
	err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&body)
	if err := errors.Join(err, resp.Body.Close()); err != nil || body.Message == "" {
		return http.StatusText(resp.StatusCode)
	}
	const limit = 300 // keep a pasted HTML page or a long message to one readable line
	if len(body.Message) > limit {
		return body.Message[:limit] + "…"
	}
	return body.Message
}

// errorf returns an error about the request for u, named by its path and query, which never
// hold the token.
func (c *client) errorf(u *url.URL, format string, args ...any) error {
	return fmt.Errorf("github source %s: GET %s: %w", c.s.opts.Name, u.RequestURI(), fmt.Errorf(format, args...))
}

// nextLink returns the rel="next" URL of a Link header, resolved against the request's URL,
// or nil when there is none.
func nextLink(header string, base *url.URL) (*url.URL, error) {
	for part := range strings.SplitSeq(header, ",") {
		target, params, ok := strings.Cut(strings.TrimSpace(part), ";")
		if !ok || !strings.HasPrefix(target, "<") || !strings.HasSuffix(target, ">") {
			continue
		}
		for p := range strings.SplitSeq(params, ";") {
			name, val, _ := strings.Cut(strings.TrimSpace(p), "=")
			if name != "rel" || !hasRel(strings.Trim(val, `"`), "next") {
				continue
			}
			u, err := base.Parse(target[1 : len(target)-1])
			if err != nil {
				return nil, fmt.Errorf("the Link header's next page: %w", err)
			}
			return u, nil
		}
	}
	return nil, nil
}

// hasRel reports whether a space-separated rel value holds want.
func hasRel(rels, want string) bool {
	for r := range strings.FieldsSeq(rels) {
		if strings.EqualFold(r, want) {
			return true
		}
	}
	return false
}

// checkToken logs the warnings record 0003 promises, from the first response's headers: a
// token that can write, and one that expires within 14 days. GitHub reports a classic or
// OAuth token's scopes in X-OAuth-Scopes; a fine-grained token gets no such header, and no
// header tells what it may write, so it gets no write warning.
func (c *client) checkToken(h http.Header) {
	log := c.s.opts.Log.With("source", c.s.opts.Name, "credential", c.s.opts.Credential)
	if scopes, ok := h[http.CanonicalHeaderKey("X-OAuth-Scopes")]; ok {
		if w := writeScopes(strings.Join(scopes, ",")); len(w) > 0 {
			log.Warn("the GitHub token can write; gbu only reads, so a read-only fine-grained token is safer",
				"scopes", strings.Join(w, ", "))
		}
	}
	raw := h.Get("GitHub-Authentication-Token-Expiration")
	if raw == "" {
		return // a token with no expiry
	}
	exp, err := parseExpiry(raw)
	if err != nil {
		log.Warn("can't read the GitHub token's expiry", "expiry", raw)
		return
	}
	if exp.Sub(c.s.opts.Clock.Now()) < expiryWarning {
		log.Warn("the GitHub token expires within 14 days; replace it before then", "expires", exp.UTC().Format(time.RFC3339))
	}
}

// writeScopes returns the scopes in an X-OAuth-Scopes value that grant any write access, in
// the header's order. Only the read: scopes, user:email and offline_access don't.
func writeScopes(header string) []string {
	var out []string
	for s := range strings.SplitSeq(header, ",") {
		s = strings.TrimSpace(s)
		if s == "" || strings.HasPrefix(s, "read:") || s == "user:email" || s == "offline_access" {
			continue
		}
		out = append(out, s)
	}
	return out
}

// expiryLayouts are the forms GitHub-Authentication-Token-Expiration has been seen in. GitHub
// doesn't document one.
var expiryLayouts = []string{"2006-01-02 15:04:05 MST", "2006-01-02 15:04:05 -0700", time.RFC3339}

func parseExpiry(s string) (time.Time, error) {
	for _, layout := range expiryLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, errors.New("unrecognized time")
}
