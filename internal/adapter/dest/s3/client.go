package s3

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// partSize is the smallest part of a multipart upload, and the size above which a file goes up
// in parts. 64 MiB parts cover a 625 GiB file in the 10,000 parts S3 allows, and a failed part
// costs little to send again.
const partSize = 64 << 20

// maxParts is the most parts S3 takes in one multipart upload.
const maxParts = 10000

// sizeOfParts returns the part size for a file of size bytes: d.partSize, or for a file too
// large for maxParts of those, the smallest whole number of MiB that fits it in maxParts.
func (d *Destination) sizeOfParts(size int64) int64 {
	const mib = 1 << 20
	need := (size + maxParts - 1) / maxParts
	if need <= d.partSize {
		return d.partSize
	}
	return (need + mib - 1) / mib * mib
}

// abortTimeout bounds the request that abandons a failed multipart upload. It runs even when
// the run was canceled, so the parts don't stay in the bucket, billed, until a lifecycle rule
// removes them.
const abortTimeout = 30 * time.Second

// client returns the S3 client, made on first use. The default chain is read then, not in New,
// because it can fail and New can't.
func (d *Destination) client(ctx context.Context) (*s3.Client, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.s3 != nil {
		return d.s3, nil
	}
	creds, err := d.credentials(ctx)
	if err != nil {
		return nil, err
	}
	o := s3.Options{
		Region:       d.opts.Region,
		Credentials:  creds,
		UsePathStyle: d.opts.PathStyle,
		// Several S3-compatible stores reject the checksum headers the SDK sends by default
		// (record 0008).
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	}
	if d.opts.Endpoint != "" {
		o.BaseEndpoint = aws.String(d.opts.Endpoint)
	}
	if d.opts.HTTPClient != nil {
		o.HTTPClient = d.opts.HTTPClient
	}
	d.s3 = s3.New(o)
	return d.s3, nil
}

// credentials returns the key pair from gbu's credentials, or the SDK's default chain when
// the options name none (record 0008). The SDK's environment, profiles and region are read
// only for the default chain.
func (d *Destination) credentials(ctx context.Context) (aws.CredentialsProvider, error) {
	if d.opts.Credentials == nil {
		cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(d.opts.Region))
		if err != nil {
			return nil, fmt.Errorf("reading the AWS default credential chain: %w", err)
		}
		return cfg.Credentials, nil
	}
	// Resolved here, before any request, so a missing credential fails with its own name.
	id, err := d.opts.Credentials.Resolve(ctx, d.opts.AccessKeyID)
	if err != nil {
		return nil, err
	}
	secret, err := d.opts.Credentials.Resolve(ctx, d.opts.SecretAccessKey)
	if err != nil {
		return nil, err
	}
	return aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
		return aws.Credentials{AccessKeyID: id.Reveal(), SecretAccessKey: secret.Reveal(), Source: "gbu"}, nil
	}), nil
}

// list returns the objects under prefix, by key relative to it, with their sizes.
func (d *Destination) list(ctx context.Context, c *s3.Client, prefix string) (map[string]int64, error) {
	out := map[string]int64{}
	pages := s3.NewListObjectsV2Paginator(c, &s3.ListObjectsV2Input{Bucket: &d.opts.Bucket, Prefix: &prefix})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, o := range page.Contents {
			out[strings.TrimPrefix(aws.ToString(o.Key), prefix)] = aws.ToInt64(o.Size)
		}
	}
	return out, nil
}

// get returns the content of key.
func (d *Destination) get(ctx context.Context, c *s3.Client, key string) ([]byte, error) {
	out, err := c.GetObject(ctx, &s3.GetObjectInput{Bucket: &d.opts.Bucket, Key: &key})
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(out.Body)
	return b, errors.Join(err, out.Body.Close())
}

// putBytes writes b as key.
func (d *Destination) putBytes(ctx context.Context, c *s3.Client, key string, b []byte) error {
	_, err := c.PutObject(ctx, &s3.PutObjectInput{
		Bucket: &d.opts.Bucket, Key: &key, Body: bytes.NewReader(b), ContentLength: aws.Int64(int64(len(b))),
	})
	return err
}

// putFile writes the file at path, of size bytes, as key: in one request, or in parts when it
// is larger than a part. Either way the object appears whole or not at all.
func (d *Destination) putFile(ctx context.Context, c *s3.Client, key, path string, size int64) (err error) {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	if size <= d.partSize {
		_, err = c.PutObject(ctx, &s3.PutObjectInput{Bucket: &d.opts.Bucket, Key: &key, Body: f, ContentLength: aws.Int64(size)})
		return err
	}
	return d.putParts(ctx, c, key, f, size)
}

// putParts uploads f in parts. Each part reads its own section of the file, so the SDK can
// sign it and send it again on a retry. A failure abandons the upload.
func (d *Destination) putParts(ctx context.Context, c *s3.Client, key string, f *os.File, size int64) error {
	up, err := c.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: &d.opts.Bucket, Key: &key})
	if err != nil {
		return err
	}
	var parts []types.CompletedPart
	part := d.sizeOfParts(size)
	for n, off := int32(1), int64(0); off < size; n, off = n+1, off+part {
		length := min(part, size-off)
		res, err := c.UploadPart(ctx, &s3.UploadPartInput{
			Bucket: &d.opts.Bucket, Key: &key, UploadId: up.UploadId, PartNumber: aws.Int32(n),
			Body: io.NewSectionReader(f, off, length), ContentLength: aws.Int64(length),
		})
		if err != nil {
			return d.abort(ctx, c, key, up.UploadId, err)
		}
		parts = append(parts, types.CompletedPart{ETag: res.ETag, PartNumber: aws.Int32(n)})
	}
	_, err = c.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket: &d.opts.Bucket, Key: &key, UploadId: up.UploadId,
		MultipartUpload: &types.CompletedMultipartUpload{Parts: parts},
	})
	if err != nil {
		return d.abort(ctx, c, key, up.UploadId, err)
	}
	return nil
}

// abort abandons a multipart upload that failed with cause, and returns cause with any error
// the abort met.
func (d *Destination) abort(ctx context.Context, c *s3.Client, key string, id *string, cause error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), abortTimeout)
	defer cancel()
	_, err := c.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{Bucket: &d.opts.Bucket, Key: &key, UploadId: id})
	if err != nil {
		return errors.Join(cause, fmt.Errorf("abandoning the multipart upload of %s: %w", key, err))
	}
	return cause
}

// copyObject copies the object at src to dst in the bucket, without the data leaving the
// store.
func (d *Destination) copyObject(ctx context.Context, c *s3.Client, src, dst string) error {
	_, err := c.CopyObject(ctx, &s3.CopyObjectInput{Bucket: &d.opts.Bucket, Key: &dst, CopySource: aws.String(copySource(d.opts.Bucket, src))})
	return err
}

// deleteKeys deletes the keys under prefix, in order. Single deletes, not DeleteObjects:
// that call needs a checksum header, which some S3-compatible stores handle differently.
func (d *Destination) deleteKeys(ctx context.Context, c *s3.Client, prefix string, rels []string) error {
	for _, rel := range rels {
		key := prefix + rel
		if _, err := c.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &d.opts.Bucket, Key: &key}); err != nil {
			return err
		}
	}
	return nil
}

// copySource is CopyObject's source, bucket/key, with each part URL-encoded as S3 asks.
func copySource(bucket, key string) string {
	parts := strings.Split(bucket+"/"+key, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

// sortedKeys returns the keys of m in order.
func sortedKeys(m map[string]int64) []string { return slices.Sorted(maps.Keys(m)) }
