# 0011. The github source lists /user/repos, filters it locally, and adds each wiki as a repo

- **Date:** 2026-12-05
- **Status:** accepted

## Context

The plan's phase 2 backs up a GitHub account. gbu has no dependencies beyond the standard
library ([0001](0001-go-stdlib-cli.md)), names each repo's folder `<host>/<owner>/<name>.git` and
tracks repos by the host's stable ID ([0004](0004-run-and-mirror-cache.md)), and takes its token
from a named credential ([0003](0003-credential-sources.md)). Config keys are declared once per
kind ([0006](0006-config-and-state.md)). This record settles the choices the plan left to the
builder of step 2b.

## Decision

**Listing.** A source of kind `github` calls `GET /user/repos` over `net/http` with the
configured `affiliation` values and `per_page=100`, and follows the `Link` header's `rel="next"`
until there is none. A next page on another scheme or host is refused, because the request
would carry the token there, and so is a next page already fetched, which would loop forever.
The HTTP client follows a redirect only to the same host on the same scheme, so an https
request is never redirected to plain http. Each request sends `Authorization: Bearer <token>`,
`Accept: application/vnd.github+json`, `X-GitHub-Api-Version: 2022-11-28` and a `User-Agent`.

**Config keys** (`internal/config/source_github.go`):
- `credential`, required: the name of the credential holding the token.
- `affiliations`, default `["owner"]`: any of `owner`, `collaborator`, `organization_member`.
- `owners`: keep only these owners, ignoring case. Absent keeps every owner.
- `include`, then `exclude`: globs (`path.Match`) over `owner/name`, ignoring case. A glob with
  no `/` can never match and is a config error.
- `forks`, `archived`, `private`, `wikis`: booleans, default `true`. `false` leaves that kind of
  repo out.
- `pulls`: boolean, default `false`. `true` backs up each pull request's head,
  `refs/pull/<n>/head`, open or closed, with the repo's other refs
  ([0004](0004-run-and-mirror-cache.md), Which refs). It is off by default because a busy repo
  has thousands of them, most already merged, and a `git` destination can't receive them
  ([0005](0005-destination-kinds.md)). A wiki has no pull requests.

The filters other than affiliation run in gbu, not as API parameters: `/user/repos` has no
owner, glob, fork or archived filter, and one place for every filter keeps them consistent.

**Each repo.** The host is the clone URL's host, lowercased (`github.com`); the owner is
`owner.login` and the name is `name`, case kept. The clone URL is `clone_url`, which must be an
`https` URL ending in `.git`, with no user info, query or fragment, on the source's git host:
`github.com` for `api.github.com`, or the host the source is configured with. Plain `http` is
accepted only when the API URL is `http` too, as only a test's is. Every repo names the
source's credential, with username `x-access-token`, so the token goes to that host when the
repo is fetched (0007), and an API response must not choose where. A repo whose URL
breaks a rule fails the listing, and the source's other repos are still returned. The ID is `<host>/<GitHub repo ID>`, so a renamed repo keeps it. The
default branch is `default_branch`, the short name; the run checks that the fetch brought it
before pointing `HEAD` there (0004).

**Wikis.** When `wikis` is on and GitHub reports `has_wiki`, the repo is followed by its wiki:
name `<name>.wiki`, clone URL `clone_url` with its path's `.git` replaced by `.wiki.git`, ID `<repo ID>/wiki`, the
repo's flags, no default branch (the run reads it from the remote), and marked optional. GitHub
reports `has_wiki` for wikis nobody has written, which can't be cloned, so an optional repo the
remote doesn't have is skipped as absent rather than failed (0004). A wiki goes with its repo:
a repo the filters leave out has its wiki left out too.

**Rate limits.** Following GitHub's docs, a 403 or 429 is a rate limit when it carries
`retry-after` (wait that long) or `x-ratelimit-remaining: 0` (wait until `x-ratelimit-reset`),
and a 429 with neither waits a minute, doubling on each retry. Waits go through the injected
clock. One request waits at most 3 times, and a wait over an hour fails at once instead, since
it would hold the run's lock. A `retry-after` too large to hold as a duration counts as over
an hour. A 403 with neither header is a refusal, such as SSO enforcement,
and fails with GitHub's message.

**Token checks** (0003). A 401 is reported as "token rejected or expired", naming the source
and the credential. From the first response's headers: `X-OAuth-Scopes` holding any scope that
grants write access (anything but the `read:` scopes, `user:email` and `offline_access`) logs a
warning that lists those scopes; `GitHub-Authentication-Token-Expiration` within 14 days logs a
warning with the time; a value gbu can't parse logs a warning quoting it. Each comes once per
listing. No error or log line carries the token.

## Alternatives considered

- **`affiliations` defaulting to GitHub's own default, all three** — rejected: for a member of
  a large organization that silently backs up thousands of repos the user doesn't own. Adding
  `organization_member` is one word.
- **`/users/{name}/repos` and `/orgs/{org}/repos` per owner** — rejected: one call per owner,
  and they list only public repos unless the token's user can see more, which `/user/repos`
  already covers.
- **Filtering by owner or glob with the search API** — rejected: search results are capped and
  eventually consistent, so a backup could miss a repo.
- **A dependency such as go-github** — rejected by 0001: two endpoints' worth of fields don't
  justify it.
- **Treating every failed wiki as skipped** — rejected: a network or auth failure on a wiki
  would then pass silently. Only git's "no repository there" makes it absent.

## Consequences

The CLI builds the source with a token getter that resolves the named credential; one the
config doesn't define fails the listing with an error naming it. GitHub Enterprise Server would need an API URL key; the source already takes the API root as an
option. A repo that becomes archived, or that a filter change leaves out, is no longer listed,
which the state step (2d) will read as gone upstream; its backup is kept either way (0004).

## Amendments

- 2026-12-05: step 2b review. A clone URL must be on the source's git host, with no query or
  fragment, and the wiki's URL is built from the parsed path. A repeated next page fails the
  listing. Redirects stay on the same scheme and host. A huge `retry-after` can't wrap around
  into a short wait.
- 2026-12-05: step 2c. Every listed repo names the source's credential for the run's git. A
  clone URL must be https, or http only when the API URL is: the token would otherwise cross
  the network unencrypted. The CLI's token getter resolves the named credential.
- 2026-12-07: review against ghorg. Added `pulls`, which record 0004 named but no key set.
