package git

import (
	"context"
	"fmt"
)

// Setting is one git config key and its value, such as {"gc.auto", "0"}.
type Setting struct {
	Key   string
	Value string
}

// InitOptions configures Init.
type InitOptions struct {
	// RefFormat is the ref storage format, such as "files". Empty uses git's default. Gits
	// older than 2.45 have only "files", so they accept it without the flag and refuse any
	// other.
	RefFormat string
	// Config is written into the new repository's config, in order.
	Config []Setting
}

// Init creates a bare repository at gitDir with the given ref format and config. Run on an
// existing repository, it rewrites the config values and leaves the rest alone.
func (r *Runner) Init(ctx context.Context, gitDir string, opts InitOptions) error {
	if err := checkAbs("git dir", gitDir); err != nil {
		return err
	}
	args := []string{"init", "--bare"}
	if opts.RefFormat != "" {
		switch {
		case !r.version.less(refFormatVersion):
			args = append(args, "--ref-format="+opts.RefFormat)
		case opts.RefFormat != "files":
			return fmt.Errorf("git: ref format %q needs git %s or later; this git is %s",
				opts.RefFormat, refFormatVersion, r.version)
		}
	}
	args = append(args, "--", gitDir)
	if _, err := r.Run(ctx, Cmd{Args: args}); err != nil {
		return err
	}
	for _, s := range opts.Config {
		if _, err := r.Run(ctx, Cmd{GitDir: gitDir, Args: []string{"config", "--", s.Key, s.Value}}); err != nil {
			return err
		}
	}
	return nil
}
