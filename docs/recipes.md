# Recipes

Setups that take more than one key. Each shows only the entries it adds to the config;
[config.md](config.md) describes every key. Credential names such as `github` are your choice:
a source or destination refers to a credential by the name you give it in `credentials`.

- [A read-only GitHub token](#a-read-only-github-token)
- [A NAS over SMB](#a-nas-over-smb)
- [Backblaze B2](#backblaze-b2)
- [Gitea](#gitea)
- [A dead-man's-switch ping](#a-dead-mans-switch-ping)
- [GitHub Actions](#github-actions)
- [The macOS binary and Gatekeeper](#the-macos-binary-and-gatekeeper)

## A read-only GitHub token

gbu only reads from GitHub, so give it a token that can't write.

1. On GitHub, open Settings → Developer settings → Personal access tokens → Fine-grained
   tokens, and generate a token.
2. Set an expiration. gbu warns in its log when the token expires within 14 days.
3. Under Repository access, choose All repositories.
4. Under Repository permissions, set Contents to Read-only. Metadata: Read-only is added for
   you. Leave every other permission at No access.
5. Copy the token into your password manager.

A fine-grained token belongs to one account or organization, its resource owner. To back up an
organization's repos, make a token with the organization as resource owner (an organization
admin may have to approve it), add a second `github` source that uses it, and set that source's
`affiliations` to include `"organization_member"`.

Store the token in the OS credential store once, so scheduled runs never prompt. This example
reads it from 1Password; any command that prints the token works:

```sh
gbu auth set github --from-command "op read op://Private/gbu-github/token"
```

Then point the source at it:

```jsonc
"credentials": [
  {"kind": "keychain", "name": "github"},
],
"sources": [
  {"kind": "github", "name": "my-github", "credential": "github"},
],
```

A classic token, or the one `gh auth token` prints, works too, but it needs the `repo` scope to
read private repos, which also grants write access, so gbu logs a warning on every run. GitHub
doesn't report what a fine-grained token may write, so gbu can't warn about one: setting Contents
to Read-only is up to you. [Record 0011](decisions/0011-github-source.md) has the details.

## A NAS over SMB

Mount the share, then back up to a folder inside it with a `local` destination. Each repo
becomes a bare repo under that folder, at `<host>/<owner>/<name>.git`, that you can clone from.

On macOS, connect in Finder (Go → Connect to Server, `smb://nas.local/backups`). The share
mounts under `/Volumes`. To have it mounted after a restart, add it to System Settings →
General → Login Items. On Linux, mount it with an `/etc/fstab` entry of type `cifs`.

Make the folder once, inside the share:

```sh
mkdir -p /Volumes/backups/git
```

```jsonc
"destinations": [
  {"kind": "local", "name": "nas", "path": "/Volumes/backups/git"},
],
```

gbu never creates the destination's root folder. When the share isn't mounted, the folder is
missing, and the run fails for that destination instead of writing the backup to the local disk
under the mount point. On Linux an unmounted share usually leaves its empty mount point behind,
which is why `path` names a folder inside the share rather than the mount point itself.

If the NAS runs an ssh server with git installed, a `git` destination is the alternative: it
pushes over ssh and needs no mounted share. `init` creates each repo on the NAS:

```jsonc
{"kind": "git", "name": "nas", "url": "ssh://nas.local/volume1/backups/{host}/{owner}/{name}.git", "init": true},
```

## Backblaze B2

B2 speaks the S3 API, so it is an `s3` destination.

1. In the B2 web console, create a private bucket. The bucket's page shows its endpoint, such as
   `s3.us-west-004.backblazeb2.com`; the part after `s3.` is the region.
2. Under Application Keys, add a key that can access only this bucket, with read and write
   access. Note its keyID and applicationKey.
3. Add a lifecycle rule to the bucket that cancels unfinished large files after a day or two
   (B2's `daysFromStartingToCancelingUnfinishedLargeFiles`). A run killed during an upload
   leaves the parts of an unfinished upload in the bucket, and nothing else removes them.

Store both halves of the key:

```sh
gbu auth set b2-key-id --from-command "op read op://Private/gbu-b2/username"
gbu auth set b2-app-key --from-command "op read op://Private/gbu-b2/credential"
```

```jsonc
"credentials": [
  {"kind": "keychain", "name": "b2-key-id"},
  {"kind": "keychain", "name": "b2-app-key"},
],
"destinations": [
  {
    "kind": "s3",
    "name": "b2",
    "bucket": "my-git-backups",
    "region": "us-west-004",
    "endpoint": "https://s3.us-west-004.backblazeb2.com",
    "prefix": "git",
    "access_key_id": "b2-key-id",
    "secret_access_key": "b2-app-key",
  },
],
```

Each repo lands under `git/<host>/<owner>/<name>.git/`. Run gbu against a bucket and prefix
from one machine only: two machines updating the same repo overwrite each other's refs. To back
up from two machines, give each its own `prefix`. [Record
0017](decisions/0017-s3-object-layout.md) explains the layout.

The same shape works for other S3-compatible stores: change `endpoint` and `region`. For AWS,
leave out `endpoint`. To use your AWS profiles or SSO instead of two stored keys, replace
`access_key_id` and `secret_access_key` with `"aws_credentials": "default"`.

## Gitea

A `git` destination pushes each repo to a repo of its own on a Gitea server.

1. In Gitea, create an organization for the backups, such as `backups`.
2. Under Settings → Applications, generate an access token with write access to repositories.
3. Either create each target repo in the organization first, or let pushes create them: set
   `ENABLE_PUSH_CREATE_ORG = true` under `[repository]` in Gitea's `app.ini`.

```sh
gbu auth set gitea --from-command "op read op://Private/gbu-gitea/token"
```

```jsonc
"credentials": [
  {"kind": "keychain", "name": "gitea"},
],
"destinations": [
  {
    "kind": "git",
    "name": "gitea",
    "url": "https://gitea.example.com/backups/{owner}-{name}.git",
    "credential": "gitea",
    "username": "your-gitea-username",
  },
],
```

The URL must hold `{owner}` and `{name}`, so repos of two owners can't push to one target; if
two repos still expand to the same URL, the run fails the second rather than overwrite the
first. Gitea wants the account's name as `username`, unlike GitHub, which takes any. Over ssh,
use an `ssh://` URL and leave out `credential`: your ssh keys are used. `init` can't create
repos on Gitea: it runs a shell command over ssh, and Gitea's ssh server runs only its own git
commands.

When a repo is renamed on GitHub, gbu pushes to the new name and leaves the old Gitea repo in
place, since it can't rename or delete a repo on another host. The run summary names the old
one so you can remove it.

## A dead-man's-switch ping

A failed run can tell you it failed, but a run that never starts can't: the machine was off, the
schedule was removed, or the config has an error. A dead-man's-switch service such as
[healthchecks.io](https://healthchecks.io) expects a ping on every successful run and alerts you
when one doesn't arrive.

1. Create a check with a period that matches the `schedule` (one day for `daily`) and a grace
   time that covers a long run, such as a few hours.
2. Copy its ping URL into the hooks:

```jsonc
"on_success": "curl -fsS -m 10 --retry 3 https://hc-ping.com/your-check-uuid",
"on_failure": "curl -fsS -m 10 --retry 3 --data-raw \"$GBU_SUMMARY\" https://hc-ping.com/your-check-uuid/fail",
```

`on_failure` reports the failure at once instead of waiting for the grace time, with the run
summary's last line as the ping's body. A hook gets the run's counts and outcome in `GBU_*`
variables, never a secret. It runs for at most a minute and never changes gbu's exit code.
No hook runs for `--dry-run`, for a config with errors, or for a run turned away because another
holds the lock. [Record 0019](decisions/0019-run-hooks.md) lists the variables.

Anyone with the ping URL can ping the check. The config is meant to be safe to share, so if you
keep it in a dotfiles repo, keep the URL in a file instead and read it in the hook:
`curl -fsS -m 10 --retry 3 "$(cat ~/.config/gbu/healthcheck-url)"`.

On the backup machine itself, `gbu status` exits 1 when the last run failed or the last
successful run is more than twice the schedule's interval old.

## GitHub Actions

GitHub Actions can run gbu on a schedule with no machine of your own, backing up to a store
such as [Backblaze B2](#backblaze-b2). Each job starts with an empty cache, so every run fetches
every repo in full, and `gbu status` has no history to report. That is fine for an `s3`
destination: a run with a new cache adds to what the bucket holds and never removes it.

The token Actions provides can read only its own repo, so store a [read-only
token](#a-read-only-github-token) as a repository secret named `BACKUP_GITHUB_TOKEN`, and the B2
key as `B2_KEY_ID` and `B2_APP_KEY`. Commit the config as `.github/gbu.json` in a private
repo, with credentials that read those variables:

```jsonc
{
  "credentials": [
    {"kind": "env", "name": "github", "variable": "BACKUP_GITHUB_TOKEN"},
    {"kind": "env", "name": "b2-key-id", "variable": "B2_KEY_ID"},
    {"kind": "env", "name": "b2-app-key", "variable": "B2_APP_KEY"},
  ],
  "sources": [
    {"kind": "github", "name": "my-github", "credential": "github"},
  ],
  "destinations": [
    {
      "kind": "s3",
      "name": "b2",
      "bucket": "my-git-backups",
      "region": "us-west-004",
      "endpoint": "https://s3.us-west-004.backblazeb2.com",
      "access_key_id": "b2-key-id",
      "secret_access_key": "b2-app-key",
    },
  ],
}
```

Then add `.github/workflows/backup.yml`:

```yaml
name: Back up repos
on:
  schedule:
    - cron: "17 3 * * *" # 03:17 UTC daily
  workflow_dispatch:
permissions:
  contents: read
jobs:
  backup:
    runs-on: ubuntu-latest
    timeout-minutes: 300
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with:
          go-version: stable
      - run: go install github.com/dylanfisher/git-backup-utility/cmd/gbu@latest
      - run: gbu run --config .github/gbu.json
        env:
          BACKUP_GITHUB_TOKEN: ${{ secrets.BACKUP_GITHUB_TOKEN }}
          B2_KEY_ID: ${{ secrets.B2_KEY_ID }}
          B2_APP_KEY: ${{ secrets.B2_APP_KEY }}
```

A failed run exits 1, which fails the job, and GitHub emails you about a failed scheduled
workflow. A workflow that stops running sends nothing; a [dead-man's-switch
ping](#a-dead-mans-switch-ping) catches that.

## The macOS binary and Gatekeeper

The release binaries are unsigned: they carry no Apple Developer ID signature and aren't
notarized. macOS blocks such a binary when a browser downloaded it, with a message that it
can't check it for malicious software.

Download the binary for your Mac, `gbu-darwin-arm64` for Apple silicon or `gbu-darwin-amd64`
for Intel, with `checksums.txt`. Check it, make it executable, and remove the quarantine mark
the browser added:

```sh
cd ~/Downloads
grep gbu-darwin-arm64 checksums.txt | shasum -a 256 -c
chmod +x gbu-darwin-arm64
xattr -d com.apple.quarantine gbu-darwin-arm64
sudo mkdir -p /usr/local/bin
sudo mv gbu-darwin-arm64 /usr/local/bin/gbu
gbu version
```

Any folder on your `PATH` works in place of `/usr/local/bin`. The scheduled job runs the binary
from where it was when you ran `gbu schedule install`, so run that again after moving it.

`xattr` reports "No such xattr" when there is no mark, as for a file `curl` downloaded; that is
fine. Instead of `xattr`, you can run `gbu` once, let macOS block it, then choose Open Anyway in
System Settings → Privacy & Security.

To avoid the step, build from source with `go install` (see the [README](../README.md#install)):
macOS doesn't quarantine a binary you build.
