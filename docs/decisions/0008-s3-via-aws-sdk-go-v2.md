# 0008. The S3 destination uses the AWS SDK for Go v2

- **Date:** 2026-12-05
- **Status:** accepted; amended by `0017-s3-object-layout.md` (the modules, multipart)

## Context

The `s3` destination ([0005](0005-destination-kinds.md)) signs requests with AWS Signature V4 and
uploads pack files that can run to gigabytes. gbu has no runtime dependencies so far
([0001](0001-go-stdlib-cli.md)). The owner chose the SDK, and gave the rule for dependencies:
"prefer non-third party".

## Decision

Use `github.com/aws/aws-sdk-go-v2`, and only the modules the destination needs: `service/s3`,
its `aws` core and `smithy-go`, and `config` for the default chain below. They are imported
only from `internal/adapter/dest/s3`. Multipart uploads use `service/s3`'s own calls, about 40
lines in the destination, not `feature/s3/manager`, which AWS deprecated in favor of
`feature/s3/transfermanager`, still a v0 module ([0017](0017-s3-object-layout.md)).

- **Credentials** come from gbu's own credential sources ([0003](0003-credential-sources.md)): an
  access key ID and a secret, handed to a static credentials provider. A destination can set
  `"aws_credentials": "default"` to use the SDK's default chain (profiles, SSO, instance roles),
  which brings in the `config` module. This is never a silent fallback when a named credential is
  missing.
- **Non-AWS stores** (Backblaze B2, Wasabi, MinIO, Cloudflare R2) work through `endpoint`
  (the client's `BaseEndpoint`) and `path_style`. Request checksums are set to "when required",
  because the SDK's default checksum headers have been rejected by several S3-compatible stores.

## Alternatives considered

- **minio-go** — rejected: smaller and S3-only, but a third-party client.
- **A hand-written SigV4 signer** — rejected: about 200 lines of signing code to own and keep
  correct, plus multipart upload and retry logic the SDK already has.

## Consequences

The main `go.mod` gets its first dependencies when step 4b lands, and AGENTS.md's Stack line
changes with it. Builds get larger by a few MB. Tests point `BaseEndpoint` at an in-memory S3 fake
on `httptest` and never reach AWS. The checksum setting has to be tested against a real B2 or
MinIO bucket once, as an owner check.

## Amendments

- 2026-12-05: step 4b. Dropped `feature/s3/manager`: AWS deprecated it, and its successor,
  `feature/s3/transfermanager`, is pre-1.0; the destination makes the multipart calls itself.
  `credentials` isn't needed either: gbu's key pair goes to the client as a provider function.
  The `config` module is in, for the default chain. The layout and update order are in
  [0017](0017-s3-object-layout.md).
