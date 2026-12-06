package s3_test

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/dest/s3"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
	"github.com/dylanfisher/git-backup-utility/internal/lib/clock/clocktest"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git/gittest"
)

// The test key pair. Tests check that the secret never reaches the wire.
const (
	keyID     = "AKIDTESTKEY"
	secretKey = "s3cr3t-that-must-never-leak"
	region    = "us-west-004"
)

// repoPrefix is where fixture.repo lives in the bucket of a destination made by newDest.
const repoPrefix = "backups/example.com/me/proj.git/"

// fixture is a source repo and a cache repo filled from it, with a branch, a light tag, an
// annotated tag, an archive ref and a staging ref, which must never reach the bucket.
type fixture struct {
	r     *git.Runner
	src   *gittest.Repo
	cache string
	repo  core.Repo
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	r := gittest.Runner(t)
	src := gittest.NewRepo(t, r)
	one := src.Commit("one")
	src.Git("branch", "feature")
	src.Git("tag", "v1")
	src.Commit("two")
	src.Git("tag", "--annotate", "--message=v2", "v2")
	f := &fixture{
		r: r, src: src, cache: filepath.Join(t.TempDir(), "cache.git"),
		repo: core.Repo{Host: "example.com", Owner: "me", Name: "proj", DefaultBranch: "main"},
	}
	f.rebuild(t)
	f.setRef(t, core.RefsArchive+"20260101T000000Z/refs/heads/old", one)
	f.setRef(t, core.RefsIncoming+"heads/main", one)
	return f
}

// rebuild deletes the cache and makes it again from the source, as a new machine or a lost
// data folder does: the source's branches and tags, and no archive refs.
func (f *fixture) rebuild(t *testing.T) {
	t.Helper()
	if err := os.RemoveAll(f.cache); err != nil {
		t.Fatal(err)
	}
	cfg := []git.Setting{{Key: "gc.auto", Value: "0"}, {Key: "maintenance.auto", Value: "false"}, {Key: "fetch.unpackLimit", Value: "1"}}
	if err := f.r.Init(t.Context(), f.cache, git.InitOptions{RefFormat: "files", Config: cfg}); err != nil {
		t.Fatal(err)
	}
	f.fetch(t)
	if err := f.r.SetHEAD(t.Context(), f.cache, "refs/heads/main"); err != nil {
		t.Fatal(err)
	}
}

// fetch brings the source's branches and tags into the cache, as one new pack.
func (f *fixture) fetch(t *testing.T) {
	t.Helper()
	specs := []string{"+refs/heads/*:refs/heads/*", "+refs/tags/*:refs/tags/*"}
	if err := f.r.Fetch(t.Context(), f.cache, f.src.Dir, specs, false); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) setRef(t *testing.T, ref, oid string) {
	t.Helper()
	if err := f.r.UpdateRefs(t.Context(), f.cache, []git.RefUpdate{{Ref: ref, New: oid}}); err != nil {
		t.Fatal(err)
	}
}

// refs returns the refs of the repo at gitDir.
func (f *fixture) refs(t *testing.T, gitDir string) map[string]string {
	t.Helper()
	refs, err := f.r.ListRefs(t.Context(), gitDir, "")
	if err != nil {
		t.Fatal(err)
	}
	return refs
}

// wantRefs returns the cache's refs without its staging refs: what the bucket must hold.
func (f *fixture) wantRefs(t *testing.T) map[string]string {
	t.Helper()
	want := f.refs(t, f.cache)
	maps.DeleteFunc(want, func(ref, _ string) bool { return strings.HasPrefix(ref, core.RefsIncoming) })
	return want
}

// download copies every object under prefix into a new folder, adds the empty refs folder
// a bucket can't hold, checks the result with git fsck, and returns its path.
func (f *fixture) download(t *testing.T, fake *fakeS3, prefix string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "restored.git")
	for _, key := range fake.keys(prefix) {
		b, _ := fake.object(key)
		file := filepath.Join(dir, filepath.FromSlash(strings.TrimPrefix(key, prefix)))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "refs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := f.r.Run(t.Context(), git.Cmd{GitDir: dir, Args: []string{"fsck", "--full", "--strict"}}); err != nil {
		t.Fatalf("the downloaded repo fails fsck: %v", err)
	}
	return dir
}

// newDest returns a destination on fake with the test key pair, the bucket in the path and
// repos under "backups". edit, when given, changes the options first.
func newDest(t *testing.T, f *fixture, fake *fakeS3, edit ...func(*s3.Options)) *s3.Destination {
	t.Helper()
	opts := s3.Options{
		Name:      "bucket",
		Bucket:    fakeBucket,
		Prefix:    "backups",
		Region:    region,
		Endpoint:  fake.srv.URL,
		PathStyle: true,
		Credentials: core.NewCredentials(map[string]core.CredentialSource{
			"key-id": coretest.NewCredential(keyID + "\n"),
			"secret": coretest.NewCredential(secretKey + "\n"),
		}),
		AccessKeyID:     "key-id",
		SecretAccessKey: "secret",
		Git:             f.r,
		Clock:           clocktest.New(time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)),
		HTTPClient:      fake.client(),
	}
	for _, e := range edit {
		e(&opts)
	}
	return s3.New(opts)
}

// relKeys returns keys with prefix removed.
func relKeys(keys []string, prefix string) []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = strings.TrimPrefix(k, prefix)
	}
	return out
}

// isPackFile reports whether rel, a key relative to a repo's prefix, is a pack or its index.
func isPackFile(rel string) bool {
	return strings.HasPrefix(rel, "objects/pack/pack-") && !strings.Contains(strings.TrimPrefix(rel, "objects/pack/"), "/") &&
		(strings.HasSuffix(rel, ".pack") || strings.HasSuffix(rel, ".idx"))
}
