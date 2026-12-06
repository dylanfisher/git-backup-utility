package config

import (
	"net/url"
	"slices"
	"strings"
)

// S3Destination is the settings of a destination of kind "s3": a bucket of an S3-compatible
// store that holds each repo's bare-repo files as objects (records 0005, 0008).
type S3Destination struct {
	Bucket string
	// Prefix is the folder in the bucket that repos go under, without a leading or trailing
	// slash. Empty puts them at the top of the bucket.
	Prefix string
	Region string
	// Endpoint is the store's URL for a store other than AWS, or empty for AWS.
	Endpoint string
	// PathStyle puts the bucket in the URL's path instead of its host name.
	PathStyle bool
	// AccessKeyID and SecretAccessKey name the credentials that hold the key pair. Both are
	// empty when DefaultChain is set, and both set otherwise.
	AccessKeyID     string
	SecretAccessKey string
	// DefaultChain takes credentials from the AWS SDK's default chain: environment, profiles,
	// SSO and instance roles.
	DefaultChain bool
}

func (S3Destination) isDestinationSettings() {}

const (
	accessKeyIDKey     = "access_key_id"
	secretAccessKeyKey = "secret_access_key"
	awsCredentialsKey  = "aws_credentials"
	// defaultChain is the one value of aws_credentials.
	defaultChain = "default"
)

func init() {
	destinations.register(kind[DestinationSettings]{
		name:        "s3",
		doc:         "a bucket on AWS S3 or an S3-compatible store such as Backblaze B2, Wasabi, MinIO or Cloudflare R2.",
		exampleName: "s3-backup",
		keys: []key{{
			name:     "bucket",
			typ:      text{},
			required: true,
			example:  "my-git-backups",
			doc:      "The bucket's name. It must already exist.",
		}, {
			name: "prefix",
			typ:  s3Prefix{},
			doc: "The folder in the bucket that repos go under, as in backups/git. Each repo is " +
				"at <prefix>/<host>/<owner>/<name>.git/. Absent puts them at the top of the bucket.",
		}, {
			name:     "region",
			typ:      text{},
			required: true,
			example:  "us-east-1",
			doc:      "The bucket's region. A store that has none, such as MinIO, takes us-east-1.",
		}, {
			name: "endpoint",
			typ:  endpointURL{},
			doc: "The store's URL, for a store other than AWS, as in " +
				"https://s3.us-west-004.backblazeb2.com. Absent uses AWS.",
		}, {
			name: "path_style",
			typ:  boolean{},
			def:  false,
			doc: "Put the bucket in the URL's path instead of its host name, as MinIO and some " +
				"other stores need.",
		}, {
			name:    accessKeyIDKey,
			typ:     text{},
			example: "aws-key-id",
			doc:     "The name of the credential that holds the access key ID.",
		}, {
			name:    secretAccessKeyKey,
			typ:     text{},
			example: "aws-secret-key",
			doc:     "The name of the credential that holds the secret access key.",
		}, {
			name: awsCredentialsKey,
			typ:  oneOf{choices: []string{defaultChain}},
			doc: "Set to \"default\" to take credentials from the AWS SDK's default chain " +
				"(environment, ~/.aws profiles, SSO, instance roles) instead of the two keys above.",
		}},
		check: func(v values) string {
			_, id := v[accessKeyIDKey]
			_, secret := v[secretAccessKeyKey]
			_, chain := v[awsCredentialsKey]
			switch {
			case chain && (id || secret):
				return `set either "aws_credentials" or "access_key_id" and "secret_access_key", not both`
			case !chain && (!id || !secret):
				return `needs "access_key_id" and "secret_access_key", the names of two credentials, ` +
					`or "aws_credentials": "default"`
			}
			return ""
		},
		build: func(v values) DestinationSettings {
			return S3Destination{
				Bucket:          v.str("bucket"),
				Prefix:          v.str("prefix"),
				Region:          v.str("region"),
				Endpoint:        v.str("endpoint"),
				PathStyle:       v.flag("path_style"),
				AccessKeyID:     v.str(accessKeyIDKey),
				SecretAccessKey: v.str(secretAccessKeyKey),
				DefaultChain:    v.str(awsCredentialsKey) == defaultChain,
			}
		},
	})
}

// s3Prefix is a folder path in a bucket, such as backups/git. A trailing slash is dropped. A
// leading slash and empty, . or .. parts are refused: stores treat them as literal key
// characters, so the objects would land somewhere other than the folder the user means.
type s3Prefix struct{}

func (s3Prefix) describe() string { return stringNode.describe() }

func (s3Prefix) decode(d *decoder, path string, n *node) (any, bool) {
	s, ok := text{}.decode(d, path, n)
	if !ok {
		return nil, false
	}
	p := strings.TrimSuffix(s.(string), "/")
	if strings.HasPrefix(p, "/") {
		d.at(n.off, path, "starts with /; write the folder without it, as in backups/git")
		return nil, false
	}
	if slices.ContainsFunc(strings.Split(p, "/"), func(part string) bool {
		return part == "" || part == "." || part == ".."
	}) {
		d.at(n.off, path, "has an empty, . or .. part")
		return nil, false
	}
	return p, true
}

// schemeHTTPS is the scheme of a URL over TLS, in the keys that take a URL.
const schemeHTTPS = "https"

// endpointURL is an http:// or https:// URL with a host and nothing after its path. Plain http
// is allowed for a store on the local network, such as MinIO. Requests are signed, so the
// secret key never crosses the wire, but the access key ID and the data do, in cleartext
// (record 0017).
type endpointURL struct{}

func (endpointURL) describe() string { return "a URL" }

func (endpointURL) decode(d *decoder, path string, n *node) (any, bool) {
	s, ok := text{}.decode(d, path, n)
	if !ok {
		return nil, false
	}
	u, err := url.Parse(s.(string))
	switch {
	case err != nil || u.Scheme != "http" && u.Scheme != schemeHTTPS || u.Host == "":
		d.at(n.off, path, "want an http:// or https:// URL, as in https://s3.example.com")
	case u.User != nil:
		d.at(n.off, path, "has a user name; credentials go in access_key_id and secret_access_key")
	case u.RawQuery != "" || u.ForceQuery || u.Fragment != "":
		d.at(n.off, path, "has a query or fragment")
	default:
		return s, true
	}
	return nil, false
}
