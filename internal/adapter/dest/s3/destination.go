// Package s3 is the destination of kind "s3": a bucket of AWS S3 or an S3-compatible store that
// holds each repo's bare-repo files as objects (records 0005, 0008, 0017).
package s3

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/clock"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

var (
	_ core.Destination   = (*Destination)(nil)
	_ core.Renamer       = (*Destination)(nil)
	_ core.ArchivePruner = (*Destination)(nil)
)

// The objects of a repo, relative to its prefix, that are written last, in this order: refs
// first, then HEAD (record 0005).
const (
	packedRefs = "packed-refs"
	headFile   = "HEAD"
)

// Options configures a Destination. Every field is required unless its comment says otherwise.
type Options struct {
	// Name is the destination's name from the config.
	Name   string
	Bucket string
	// Prefix is the folder in the bucket that repos go under, without a leading or trailing
	// slash. Optional: empty puts them at the top of the bucket.
	Prefix string
	Region string
	// Endpoint is the store's URL. Optional: empty uses AWS.
	Endpoint string
	// PathStyle puts the bucket in the URL's path instead of its host name.
	PathStyle bool
	// Credentials resolves AccessKeyID and SecretAccessKey, the names of the credentials that
	// hold the key pair. With Credentials nil, the key pair comes from the AWS SDK's default
	// chain instead, and the two names are unused.
	Credentials     *core.Credentials
	AccessKeyID     string
	SecretAccessKey string
	// Git reads the cache's refs, and Clock dates the archive refs an update adds.
	Git   *git.Runner
	Clock clock.Clock
	// HTTPClient sends the requests. Optional: nil uses the SDK's client.
	HTTPClient *http.Client
}

// Destination keeps each repo under <prefix>/<host>/<owner>/<name>.git/ in a bucket. It is
// safe for concurrent use on different repos.
type Destination struct {
	opts Options
	// partSize is the size of a multipart upload's parts; the partSize constant outside tests.
	partSize int64
	// indexLimit and refsLimit are the largest pack index and packed-refs Verify downloads;
	// refsLimit also caps the HEAD and packed-refs a restore reads. The constants of those
	// names outside tests.
	indexLimit, refsLimit int64

	mu sync.Mutex
	s3 *s3.Client
}

// New returns a destination for the bucket opts names. It makes no request until the first
// update.
func New(opts Options) *Destination {
	return &Destination{opts: opts, partSize: partSize, indexLimit: indexLimit, refsLimit: refsLimit}
}

// Name returns the destination's name from the config.
func (d *Destination) Name() string { return d.opts.Name }

// Update brings repo's objects in the bucket up to date with the cache repo at cachePath. It
// uploads the pack files and loose objects the bucket lacks, every index after the packs, then
// one packed-refs object generated from the cache's refs, then the cache's HEAD, then the
// LFS objects the bucket lacks (putLFSObjects), and last it deletes the packs and loose
// objects a repack of the cache replaced (prune). A pack is
// sent again when the bucket's copy has another size, or when its name isn't its checksum,
// and its index goes with it. A packed-refs object in the bucket that isn't exactly git's
// format fails the update before anything is written. A run stopped
// before packed-refs leaves the previous snapshot's refs, whose objects are all still there:
// an update deletes only files whose every object the cache, and so the bucket, still holds
// elsewhere. The refs are the cache's, staging left out, plus the
// archive refs the bucket holds and the cache lacks, as a rebuilt cache does, plus an archive
// ref for each branch and tag of the bucket that the update moves or deletes without keeping
// its old commit (record 0004). An archive ref the bucket holds at a different commit than the
// cache fails the update before anything is written.
func (d *Destination) Update(ctx context.Context, repo core.Repo, cachePath string) error {
	prefix, err := d.repoPrefix(repo)
	if err != nil {
		return fmt.Errorf("s3 destination %s: %w", d.opts.Name, err)
	}
	if err := d.update(ctx, prefix, cachePath); err != nil {
		return fmt.Errorf("s3 destination %s: s3://%s/%s: %w", d.opts.Name, d.opts.Bucket, prefix, err)
	}
	return nil
}

func (d *Destination) update(ctx context.Context, prefix, cachePath string) error {
	c, err := d.client(ctx)
	if err != nil {
		return err
	}
	have, err := d.list(ctx, c, prefix)
	if err != nil {
		return err
	}
	oldRefs, oldPacked, err := d.readRefs(ctx, c, prefix, have)
	if err != nil {
		return err
	}
	refs, err := d.plan(ctx, cachePath, oldRefs)
	if err != nil {
		return err
	}
	loose, packs, err := objectFiles(cachePath)
	if err != nil {
		return err
	}
	put := func(o objectFile) error {
		return d.putFile(ctx, c, prefix+o.rel, filepath.Join(cachePath, filepath.FromSlash(o.rel)), o.size)
	}
	for _, o := range loose {
		// A loose object's name is the hash of its content.
		if size, ok := have[o.rel]; !ok || size != o.size {
			if err := put(o); err != nil {
				return err
			}
		}
	}
	var indexes []objectFile
	for _, p := range packs {
		size, ok := have[p.pack.rel]
		sent := !ok || size != p.pack.size || !p.named
		if sent {
			if err := put(p.pack); err != nil {
				return err
			}
		}
		// A pack sent again takes its index with it, so the bucket never pairs a new pack
		// with an old index.
		if size, ok := have[p.index.rel]; sent || !ok || size != p.index.size {
			indexes = append(indexes, p.index)
		}
	}
	for _, o := range indexes {
		if err := put(o); err != nil {
			return err
		}
	}
	if packed := packRefs(refs); packed != string(oldPacked) {
		if err := d.putBytes(ctx, c, prefix+packedRefs, []byte(packed)); err != nil {
			return err
		}
	}
	if err := d.putHEAD(ctx, c, prefix, cachePath, have); err != nil {
		return err
	}
	// After the refs, so a failed LFS upload doesn't hold back the history.
	lfsErr := d.putLFSObjects(ctx, c, prefix, cachePath, have)
	// Last, once the refs and HEAD name only objects the new files hold. It runs even after
	// a failed LFS upload, which has nothing to do with packs.
	return errors.Join(lfsErr, d.prune(ctx, c, prefix, cachePath, have, loose, packs))
}

// putHEAD writes the cache's HEAD as the repo's HEAD, unless the bucket's is the same.
func (d *Destination) putHEAD(ctx context.Context, c *s3.Client, prefix, cachePath string, have map[string]int64) error {
	head, err := os.ReadFile(filepath.Join(cachePath, headFile))
	if err != nil {
		return err
	}
	if _, ok := have[headFile]; ok {
		old, err := d.get(ctx, c, prefix+headFile)
		if err != nil || string(old) == string(head) {
			return err
		}
	}
	return d.putBytes(ctx, c, prefix+headFile, head)
}

// readRefs returns the refs of the bucket's packed-refs object and its content, or nothing
// when have, the objects under the repo's prefix, holds none.
func (d *Destination) readRefs(ctx context.Context, c *s3.Client, prefix string, have map[string]int64) (map[string]string, []byte, error) {
	if _, ok := have[packedRefs]; !ok {
		return map[string]string{}, nil, nil
	}
	b, err := d.get(ctx, c, prefix+packedRefs)
	if err != nil {
		return nil, nil, err
	}
	refs, err := parsePackedRefs(b)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", packedRefs, err)
	}
	return refs, b, nil
}

// plan returns the refs the bucket's packed-refs must hold after the update, given old, the
// refs it holds now. core.PlanTarget decides which of old's branches and tags need an archive
// ref, as for any destination git can only push to.
func (d *Destination) plan(ctx context.Context, cachePath string, old map[string]string) (map[string]string, error) {
	p, err := core.PlanTarget(ctx, d.opts.Git, d.opts.Clock, cachePath, old, true)
	if err != nil {
		return nil, err
	}
	refs, err := d.opts.Git.ListRefs(ctx, cachePath, "refs/")
	if err != nil {
		return nil, err
	}
	maps.DeleteFunc(refs, func(ref, _ string) bool { return strings.HasPrefix(ref, core.RefsIncoming) })
	for ref, oid := range old {
		if _, ok := refs[ref]; !ok && strings.HasPrefix(ref, core.RefsArchive) {
			refs[ref] = oid
		}
	}
	for _, a := range p.Archived {
		refs[a.Archive] = a.Object
	}
	return refs, nil
}

// RemoveArchives drops archives from the packed-refs object of repo's copy for the archive
// retention (record 0004), in one write. It deletes no object: what only those refs reached
// stays in the bucket. An archive ref packed-refs doesn't hold at the object the run listed
// fails the removal before anything is written.
func (d *Destination) RemoveArchives(ctx context.Context, repo core.Repo, _ string, archives []core.ArchivedRef) error {
	prefix, err := d.repoPrefix(repo)
	if err != nil {
		return fmt.Errorf("s3 destination %s: %w", d.opts.Name, err)
	}
	if err := d.removeArchives(ctx, prefix, archives); err != nil {
		return fmt.Errorf("s3 destination %s: s3://%s/%s: %w", d.opts.Name, d.opts.Bucket, prefix, err)
	}
	return nil
}

func (d *Destination) removeArchives(ctx context.Context, prefix string, archives []core.ArchivedRef) error {
	c, err := d.client(ctx)
	if err != nil {
		return err
	}
	have, err := d.list(ctx, c, prefix)
	if err != nil {
		return err
	}
	refs, _, err := d.readRefs(ctx, c, prefix, have)
	if err != nil {
		return err
	}
	for _, a := range archives {
		switch oid, ok := refs[a.Archive]; {
		case !strings.HasPrefix(a.Archive, core.RefsArchive):
			return fmt.Errorf("%s is not an archive ref", a.Archive)
		case !ok:
			return fmt.Errorf("%s doesn't hold archive ref %s", packedRefs, a.Archive)
		case oid != a.Object:
			return fmt.Errorf("archive ref %s is %s, not %s", a.Archive, oid, a.Object)
		}
		delete(refs, a.Archive)
	}
	return d.putBytes(ctx, c, prefix+packedRefs, []byte(packRefs(refs)))
}

// repoPrefix returns the key prefix of repo's objects: <prefix>/<host>/<owner>/<name>.git/.
func (d *Destination) repoPrefix(repo core.Repo) (string, error) {
	rel, err := repo.Path()
	if err != nil {
		return "", err
	}
	return path.Join(d.opts.Prefix, filepath.ToSlash(rel)) + "/", nil
}
