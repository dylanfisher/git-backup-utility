package main

import (
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/dest/s3"
	"github.com/dylanfisher/git-backup-utility/internal/config"
	"github.com/dylanfisher/git-backup-utility/internal/core"
)

// An s3 destination is built with named credentials or with the default chain, and makes no
// request until it updates a repo.
func TestBuildMakesS3Destinations(t *testing.T) {
	t.Parallel()
	cfg := config.Config{Destinations: []config.Destination{
		{Name: "named", Settings: config.S3Destination{Bucket: "b", Region: "r", AccessKeyID: "id", SecretAccessKey: "secret"}},
		{Name: "chain", Settings: config.S3Destination{Bucket: "b", Region: "r", DefaultChain: true}},
	}}
	_, dests := githubCom.build(cfg, nil, core.NewCredentials(nil), nil)
	if len(dests) != 2 {
		t.Fatalf("built %d destinations, want 2", len(dests))
	}
	for i, want := range []string{"named", "chain"} {
		if _, ok := dests[i].(*s3.Destination); !ok || dests[i].Name() != want {
			t.Errorf("destination %d = %T named %q, want an s3 destination named %q", i, dests[i], dests[i].Name(), want)
		}
	}
}
