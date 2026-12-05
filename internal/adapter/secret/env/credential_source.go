// Package env is the credential source of kind "env": a credential read from an environment
// variable (record 0003).
package env

import (
	"context"
	"fmt"

	"github.com/dylanfisher/git-backup-utility/internal/core"
)

var _ core.CredentialSource = (*CredentialSource)(nil)

// CredentialSource reads a credential from an environment variable.
type CredentialSource struct {
	variable string
	getenv   func(string) string
}

// New returns a source that reads variable through getenv, which returns "" for a variable
// that isn't set.
func New(variable string, getenv func(string) string) *CredentialSource {
	return &CredentialSource{variable: variable, getenv: getenv}
}

// Read returns the variable's value. An unset variable and an empty one are the same error,
// since getenv can't tell them apart and neither holds a credential.
func (s *CredentialSource) Read(context.Context) (core.Secret, error) {
	v := s.getenv(s.variable)
	if v == "" {
		return core.Secret{}, fmt.Errorf("environment variable %s is unset or empty", s.variable)
	}
	return core.NewSecret(v), nil
}
