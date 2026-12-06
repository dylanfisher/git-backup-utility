package s3_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/dest/s3"
)

// The SDK's default chain reads these. Tests set every one, so a developer's own AWS
// credentials, profile or region never reach a test.
var awsEnv = []string{
	"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_PROFILE",
	"AWS_DEFAULT_PROFILE", "AWS_REGION", "AWS_DEFAULT_REGION", "AWS_ENDPOINT_URL",
	"AWS_ENDPOINT_URL_S3", "AWS_ROLE_ARN", "AWS_WEB_IDENTITY_TOKEN_FILE",
	"AWS_CONTAINER_CREDENTIALS_FULL_URI", "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI",
}

// clearAWSEnv empties the AWS environment, points the SDK's config files at nothing and turns
// off the instance metadata service, so only what a test sets is seen.
func clearAWSEnv(t *testing.T) {
	t.Helper()
	for _, v := range awsEnv {
		t.Setenv(v, "")
	}
	none := filepath.Join(t.TempDir(), "none")
	t.Setenv("AWS_CONFIG_FILE", none)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", none)
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
}

// checkRequests fails t unless every request went to wantHost, with the bucket in the path
// exactly when pathStyle is set, signed with the test key ID for the configured region, and
// with no checksum header the store didn't ask for. The secret is in no header.
func checkRequests(t *testing.T, fake *fakeS3, wantHost string, pathStyle bool, wantKeyID string) {
	t.Helper()
	reqs := fake.seen()
	if len(reqs) == 0 {
		t.Fatal("no request reached the fake")
	}
	for _, r := range reqs {
		if r.host != wantHost {
			t.Errorf("%s went to host %q, want %q", r.op, r.host, wantHost)
		}
		if strings.HasPrefix(r.path, "/"+fakeBucket+"/") != pathStyle && r.op != "ListObjectsV2" {
			t.Errorf("%s path %q, want the bucket in the path: %v", r.op, r.path, pathStyle)
		}
		auth := r.header.Get("Authorization")
		if !strings.Contains(auth, "Credential="+wantKeyID+"/") || !strings.Contains(auth, "/"+region+"/s3/aws4_request") {
			t.Errorf("%s Authorization = %q, want key %s in region %s", r.op, auth, wantKeyID, region)
		}
		for name, values := range r.header {
			if strings.Contains(strings.Join(values, " "), secretKey) {
				t.Errorf("%s header %s holds the secret", r.op, name)
			}
			if lower := strings.ToLower(name); strings.HasPrefix(lower, "x-amz-checksum-") || lower == "x-amz-sdk-checksum-algorithm" {
				t.Errorf("%s sent checksum header %s; checksums are sent only when required", r.op, name)
			}
		}
	}
}

// With path_style the bucket is in the path of the configured endpoint, and the key pair comes
// from gbu's credentials even when AWS's environment variables hold another.
func TestEndpointWithPathStyle(t *testing.T) {
	clearAWSEnv(t)
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIDFROMENV")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "env-secret")
	f := newFixture(t)
	fake := newFakeS3(t)
	// A host name, not the fake's IP address: the SDK puts the bucket in the path for an IP
	// address whatever path_style says.
	endpoint := fakeDomain + ":" + fake.port()
	d := newDest(t, f, fake, func(o *s3.Options) { o.Endpoint = "http://" + endpoint })
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	checkRequests(t, fake, endpoint, true, keyID)
}

// Without path_style the bucket is in the endpoint's host name.
func TestEndpointWithVirtualHost(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake, func(o *s3.Options) {
		o.Endpoint = "http://" + fakeDomain + ":" + fake.port()
		o.PathStyle = false
		o.Prefix = ""
	})
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	checkRequests(t, fake, fakeBucket+"."+fakeDomain+":"+fake.port(), false, keyID)
	if _, ok := fake.object("example.com/me/proj.git/packed-refs"); !ok {
		t.Errorf("no packed-refs at the top of the bucket: %v", fake.keys(""))
	}
}

// With no credential names the key pair comes from the SDK's default chain, here the
// environment.
func TestDefaultChain(t *testing.T) {
	clearAWSEnv(t)
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIDFROMENV")
	t.Setenv("AWS_SECRET_ACCESS_KEY", secretKey)
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake, func(o *s3.Options) {
		o.Credentials, o.AccessKeyID, o.SecretAccessKey = nil, "", ""
	})
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	checkRequests(t, fake, fake.srv.Listener.Addr().String(), true, "AKIDFROMENV")
}

// The default chain finding no credentials fails the update; it never sends unsigned
// requests.
func TestDefaultChainWithoutCredentialsFails(t *testing.T) {
	clearAWSEnv(t)
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake, func(o *s3.Options) {
		o.Credentials, o.AccessKeyID, o.SecretAccessKey = nil, "", ""
	})
	if err := d.Update(t.Context(), f.repo, f.cache); err == nil {
		t.Error("update without credentials succeeded")
	}
	for _, r := range fake.seen() {
		if r.header.Get("Authorization") == "" {
			t.Errorf("%s was sent unsigned", r.op)
		}
	}
}
