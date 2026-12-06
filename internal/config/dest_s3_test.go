package config

import (
	"errors"
	"strings"
	"testing"
)

func TestParseS3Destination(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		dest string
		want S3Destination
	}{
		{
			`{"kind": "s3", "name": "b", "bucket": "bk", "region": "us-east-1", "access_key_id": "id", "secret_access_key": "secret"}`,
			S3Destination{Bucket: "bk", Region: "us-east-1", AccessKeyID: "id", SecretAccessKey: "secret"},
		},
		{
			`{"kind": "s3", "name": "b", "bucket": "bk", "region": "us-west-004", "prefix": "gbu/backups/",
			  "endpoint": "https://s3.us-west-004.backblazeb2.com", "path_style": true, "aws_credentials": "default"}`,
			S3Destination{
				Bucket: "bk", Region: "us-west-004", Prefix: "gbu/backups",
				Endpoint: "https://s3.us-west-004.backblazeb2.com", PathStyle: true, DefaultChain: true,
			},
		},
		{
			`{"kind": "s3", "name": "b", "bucket": "bk", "region": "r", "endpoint": "http://127.0.0.1:9000", "aws_credentials": "default"}`,
			S3Destination{Bucket: "bk", Region: "r", Endpoint: "http://127.0.0.1:9000", DefaultChain: true},
		},
	} {
		cfg, err := parse("c.json", []byte(gitDestSrc(tt.dest)), testHome)
		if err != nil {
			t.Errorf("%s: parse: %v", tt.dest, err)
			continue
		}
		if got := cfg.Destinations[0].Settings; got != tt.want {
			t.Errorf("%s: settings = %+v, want %+v", tt.dest, got, tt.want)
		}
	}
}

func TestParseS3DestinationErrors(t *testing.T) {
	t.Parallel()
	const base = `"kind": "s3", "name": "b", "bucket": "bk", "region": "r"`
	const keys = `"access_key_id": "id", "secret_access_key": "secret"`
	for _, tt := range []struct{ dest, want string }{
		{`{"kind": "s3", "name": "b", "region": "r", ` + keys + `}`, `missing required key "bucket"`},
		{`{"kind": "s3", "name": "b", "bucket": "bk", ` + keys + `}`, `missing required key "region"`},
		{`{` + base + `}`, `needs "access_key_id" and "secret_access_key"`},
		{`{` + base + `, "access_key_id": "id"}`, `needs "access_key_id" and "secret_access_key"`},
		{`{` + base + `, ` + keys + `, "aws_credentials": "default"}`, `either "aws_credentials"`},
		{`{` + base + `, "aws_credentials": "env"}`, `"env" isn't one of: default`},
		{`{` + base + `, ` + keys + `, "prefix": "/gbu"}`, "prefix: starts with /"},
		{`{` + base + `, ` + keys + `, "prefix": "a//b"}`, "prefix: has an empty, . or .. part"},
		{`{` + base + `, ` + keys + `, "prefix": "a/../b"}`, "prefix: has an empty, . or .. part"},
		{`{` + base + `, ` + keys + `, "endpoint": "s3.example.com"}`, "endpoint: want an http:// or https:// URL"},
		{`{` + base + `, ` + keys + `, "endpoint": "ftp://s3.example.com"}`, "endpoint: want an http:// or https:// URL"},
		{`{` + base + `, ` + keys + `, "endpoint": "https://user:pw@s3.example.com"}`, "endpoint: has a user name"},
		{`{` + base + `, ` + keys + `, "endpoint": "https://s3.example.com/b?x=1"}`, "endpoint: has a query or fragment"},
		{`{` + base + `, ` + keys + `, "path_style": "yes"}`, "path_style: want true or false, got a string"},
	} {
		_, err := parse("c.json", []byte(gitDestSrc(tt.dest)), testHome)
		var errs Errors
		if !errors.As(err, &errs) || len(errs) != 1 || !strings.Contains(errs[0].Error(), tt.want) {
			t.Errorf("%s: parse error = %v, want one problem containing %q", tt.dest, err, tt.want)
		}
	}
}
