package core

import "context"

// Source lists the repos to back up from one place, such as a GitHub account or a list of git
// URLs.
type Source interface {
	// Name is the source's name from the config, used in logs and the run summary.
	Name() string
	// List returns every repo the source holds. An error means the listing is incomplete, and
	// the run treats none of the source's repos as unlisted (record 0004).
	List(ctx context.Context) ([]Repo, error)
}
