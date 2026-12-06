package s3_test

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
)

// fakeBucket is the one bucket the fake has.
const fakeBucket = "gbu-test"

// fakeDomain is the host name endpoints name in tests that use virtual-hosted URLs: a request
// to gbu-test.s3.fake.test is for bucket gbu-test. fakeS3.client dials the fake for any host.
const fakeDomain = "s3.fake.test"

// fakeS3 is an in-memory S3 on httptest. It serves the calls the destination makes, with the
// bucket in the path or in the host name, records each request, and fails the ones fail picks.
type fakeS3 struct {
	t   *testing.T
	srv *httptest.Server
	// pageSize is how many keys one list page holds, small so tests page.
	pageSize int

	mu       sync.Mutex
	objects  map[string][]byte // key → content, in fakeBucket
	uploads  map[string]*upload
	nextID   int
	requests []request
	// fail, when set, picks requests to answer with 403 AccessDenied, as if the run stopped
	// there. The SDK doesn't retry a 403. It runs with mu held, so it must not call the
	// fake's methods.
	fail func(op, key string) bool
}

// request is what the fake saw of one call.
type request struct {
	op, host, path, key string
	header              http.Header
}

// upload is a multipart upload in progress.
type upload struct {
	key   string
	parts map[int][]byte
}

func newFakeS3(t *testing.T) *fakeS3 {
	t.Helper()
	f := &fakeS3{t: t, pageSize: 2, objects: map[string][]byte{}, uploads: map[string]*upload{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

// client returns an HTTP client that sends every request to the fake, whatever host its URL
// names, so virtual-hosted URLs reach it without DNS.
func (f *fakeS3) client() *http.Client {
	addr := f.srv.Listener.Addr().String()
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}}
}

// port returns the port the fake listens on.
func (f *fakeS3) port() string {
	_, port, err := net.SplitHostPort(f.srv.Listener.Addr().String())
	if err != nil {
		f.t.Fatal(err)
	}
	return port
}

// setFail sets the fault picker; nil stops faults.
func (f *fakeS3) setFail(fail func(op, key string) bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail = fail
}

// keys returns the keys under prefix, sorted.
func (f *fakeS3) keys(prefix string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for k := range f.objects {
		if strings.HasPrefix(k, prefix) {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

// setObject stores b as key, as another writer of the bucket could.
func (f *fakeS3) setObject(key string, b []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[key] = b
}

// deleteObject removes key, as another writer of the bucket could.
func (f *fakeS3) deleteObject(key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.objects, key)
}

// object returns the content of key, and whether it exists.
func (f *fakeS3) object(key string) ([]byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.objects[key]
	return b, ok
}

// ops returns the operations the fake served or failed, in order, with the key of each.
func (f *fakeS3) ops() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.requests))
	for i, r := range f.requests {
		out[i] = r.op + " " + r.key
	}
	return out
}

// seen returns the requests so far.
func (f *fakeS3) seen() []request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

func (f *fakeS3) serve(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		f.t.Errorf("fake s3: reading the body: %v", err)
		return
	}
	bucket, key := f.locate(r)
	op := operation(r, key)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, request{op: op, host: r.Host, path: r.URL.Path, key: key, header: r.Header.Clone()})
	switch {
	case bucket != fakeBucket:
		f.writeError(w, http.StatusNotFound, "NoSuchBucket")
		return
	case f.fail != nil && f.fail(op, key):
		f.writeError(w, http.StatusForbidden, "AccessDenied")
		return
	case strings.Contains(r.Header.Get("Content-Encoding"), "aws-chunked"),
		strings.HasPrefix(r.Header.Get("X-Amz-Content-Sha256"), "STREAMING"):
		f.t.Errorf("fake s3: %s %s sent a chunked body, which the fake doesn't decode", op, key)
		f.writeError(w, http.StatusBadRequest, "NotImplemented")
		return
	}
	f.handle(w, r, op, key, body)
}

// locate returns the bucket and key of r, from a virtual-hosted host name when it has one
// and from the path otherwise.
func (f *fakeS3) locate(r *http.Request) (bucket, key string) {
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	path := strings.TrimPrefix(r.URL.Path, "/")
	if b, ok := strings.CutSuffix(host, "."+fakeDomain); ok {
		return b, path
	}
	bucket, key, _ = strings.Cut(path, "/")
	return bucket, key
}

// operation names the S3 call r makes.
func operation(r *http.Request, key string) string {
	q := r.URL.Query()
	switch {
	case r.Method == http.MethodGet && key == "" && q.Get("list-type") == "2":
		return "ListObjectsV2"
	case r.Method == http.MethodPost && q.Has("uploads"):
		return "CreateMultipartUpload"
	case r.Method == http.MethodPost && q.Has("uploadId"):
		return "CompleteMultipartUpload"
	case r.Method == http.MethodPut && q.Has("uploadId"):
		return "UploadPart"
	case r.Method == http.MethodDelete && q.Has("uploadId"):
		return "AbortMultipartUpload"
	case r.Method == http.MethodPut && r.Header.Get("X-Amz-Copy-Source") != "":
		return "CopyObject"
	case r.Method == http.MethodPut:
		return "PutObject"
	case r.Method == http.MethodGet:
		return "GetObject"
	case r.Method == http.MethodHead:
		return "HeadObject"
	case r.Method == http.MethodDelete:
		return "DeleteObject"
	}
	return r.Method
}

// handle serves one call; f.mu is held.
func (f *fakeS3) handle(w http.ResponseWriter, r *http.Request, op, key string, body []byte) {
	q := r.URL.Query()
	switch op {
	case "PutObject":
		f.objects[key] = body
		w.Header().Set("ETag", etag(body))
	case "CopyObject":
		src, err := url.PathUnescape(strings.TrimPrefix(r.Header.Get("X-Amz-Copy-Source"), "/"))
		srcBucket, srcKey, _ := strings.Cut(src, "/")
		b, ok := f.objects[srcKey]
		if err != nil || srcBucket != fakeBucket || !ok {
			f.writeError(w, http.StatusNotFound, "NoSuchKey")
			return
		}
		f.objects[key] = b
		f.writeXML(w, copyResult{ETag: etag(b), LastModified: "2026-12-05T09:00:00.000Z"})
	case "GetObject", "HeadObject":
		b, ok := f.objects[key]
		if !ok {
			f.writeError(w, http.StatusNotFound, "NoSuchKey")
			return
		}
		w.Header().Set("ETag", etag(b))
		if n, ok := suffixRange(r.Header.Get("Range")); ok && op == "GetObject" {
			if len(b) == 0 {
				// S3 answers any range of an empty object so.
				f.writeError(w, http.StatusRequestedRangeNotSatisfiable, "InvalidRange")
				return
			}
			n = min(n, len(b))
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", len(b)-n, len(b)-1, len(b)))
			w.Header().Set("Content-Length", strconv.Itoa(n))
			w.WriteHeader(http.StatusPartialContent)
			f.send(w, b[len(b)-n:])
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(b)))
		if op == "GetObject" {
			f.send(w, b)
		}
	case "DeleteObject":
		delete(f.objects, key)
		w.WriteHeader(http.StatusNoContent)
	case "ListObjectsV2":
		f.list(w, q.Get("prefix"), q.Get("continuation-token"))
	case "CreateMultipartUpload":
		f.nextID++
		id := fmt.Sprintf("upload-%d", f.nextID)
		f.uploads[id] = &upload{key: key, parts: map[int][]byte{}}
		f.writeXML(w, initiateResult{Bucket: fakeBucket, Key: key, UploadID: id})
	case "UploadPart":
		u, n, ok := f.part(q)
		if !ok || u.key != key {
			f.writeError(w, http.StatusNotFound, "NoSuchUpload")
			return
		}
		u.parts[n] = body
		w.Header().Set("ETag", etag(body))
	case "CompleteMultipartUpload":
		f.complete(w, q.Get("uploadId"), key, body)
	case "AbortMultipartUpload":
		delete(f.uploads, q.Get("uploadId"))
		w.WriteHeader(http.StatusNoContent)
	default:
		f.writeError(w, http.StatusNotImplemented, "NotImplemented")
	}
}

func (f *fakeS3) part(q url.Values) (*upload, int, bool) {
	u, ok := f.uploads[q.Get("uploadId")]
	n, err := strconv.Atoi(q.Get("partNumber"))
	return u, n, ok && err == nil
}

func (f *fakeS3) complete(w http.ResponseWriter, id, key string, body []byte) {
	u, ok := f.uploads[id]
	var req struct {
		Parts []struct {
			PartNumber int
			ETag       string
		} `xml:"Part"`
	}
	if !ok || u.key != key || xml.Unmarshal(body, &req) != nil || len(req.Parts) == 0 {
		f.writeError(w, http.StatusBadRequest, "InvalidRequest")
		return
	}
	var all bytes.Buffer
	for _, p := range req.Parts {
		b, ok := u.parts[p.PartNumber]
		if !ok || etag(b) != p.ETag {
			f.writeError(w, http.StatusBadRequest, "InvalidPart")
			return
		}
		all.Write(b)
	}
	f.objects[key] = all.Bytes()
	delete(f.uploads, id)
	f.writeXML(w, completeResult{Bucket: fakeBucket, Key: key, ETag: etag(all.Bytes())})
}

func (f *fakeS3) list(w http.ResponseWriter, prefix, after string) {
	var keys []string
	for k := range f.objects {
		if strings.HasPrefix(k, prefix) && k > after {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	res := listResult{Name: fakeBucket, Prefix: prefix}
	if len(keys) > f.pageSize {
		keys = keys[:f.pageSize]
		res.IsTruncated = true
		res.NextContinuationToken = keys[len(keys)-1]
	}
	for _, k := range keys {
		res.Contents = append(res.Contents, listEntry{Key: k, Size: len(f.objects[k]), ETag: etag(f.objects[k])})
	}
	res.KeyCount = len(res.Contents)
	f.writeXML(w, res)
}

const s3NS = "http://s3.amazonaws.com/doc/2006-03-01/"

type listResult struct {
	XMLName               xml.Name    `xml:"ListBucketResult"`
	NS                    string      `xml:"xmlns,attr"`
	Name                  string      `xml:"Name"`
	Prefix                string      `xml:"Prefix"`
	KeyCount              int         `xml:"KeyCount"`
	IsTruncated           bool        `xml:"IsTruncated"`
	NextContinuationToken string      `xml:"NextContinuationToken,omitempty"`
	Contents              []listEntry `xml:"Contents"`
}

type listEntry struct {
	Key  string `xml:"Key"`
	Size int    `xml:"Size"`
	ETag string `xml:"ETag"`
}

type copyResult struct {
	XMLName      xml.Name `xml:"CopyObjectResult"`
	ETag         string   `xml:"ETag"`
	LastModified string   `xml:"LastModified"`
}

type initiateResult struct {
	XMLName  xml.Name `xml:"InitiateMultipartUploadResult"`
	Bucket   string   `xml:"Bucket"`
	Key      string   `xml:"Key"`
	UploadID string   `xml:"UploadId"`
}

type completeResult struct {
	XMLName xml.Name `xml:"CompleteMultipartUploadResult"`
	Bucket  string   `xml:"Bucket"`
	Key     string   `xml:"Key"`
	ETag    string   `xml:"ETag"`
}

func (f *fakeS3) writeXML(w http.ResponseWriter, v any) {
	if l, ok := v.(listResult); ok {
		l.NS = s3NS
		v = l
	}
	b, err := xml.Marshal(v)
	if err != nil {
		panic(err)
	}
	w.Header().Set("Content-Type", "application/xml")
	f.send(w, append([]byte(xml.Header), b...))
}

func (f *fakeS3) writeError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	f.send(w, fmt.Appendf(nil, "%s<Error><Code>%s</Code><Message>%s</Message></Error>", xml.Header, code, code))
}

// suffixRange reads a Range header of the one form the destination sends, bytes=-<n>, the
// last n bytes.
func suffixRange(h string) (int, bool) {
	v, ok := strings.CutPrefix(h, "bytes=-")
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(v)
	return n, err == nil && n > 0
}

func etag(b []byte) string {
	sum := md5.Sum(b)
	return `"` + hex.EncodeToString(sum[:]) + `"`
}

// send writes b as the response body. The answer to a HEAD request has none, so its body is
// dropped. A client that hangs up partway, as a restore does on a body larger than listed, is
// not the fake's error.
func (f *fakeS3) send(w http.ResponseWriter, b []byte) {
	_, err := w.Write(b)
	hungUp := errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET)
	if err != nil && !hungUp && !errors.Is(err, http.ErrBodyNotAllowed) {
		f.t.Errorf("fake s3: writing a response: %v", err)
	}
}
