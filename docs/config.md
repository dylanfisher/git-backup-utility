# Config reference

<!-- Generated from the key table in internal/config. Don't edit this file: change a key's
     declaration and run: go test ./internal/config -run TestConfigReferenceIsCurrent -update -->

gbu reads one config file: `~/.config/gbu/config.json`, or `$XDG_CONFIG_HOME/gbu/config.json`
when that is set, or the path given to `--config`. `gbu init` writes a commented starting file
with every key below. The file is JSON that allows `//` comments and trailing commas. An
unknown key or an invalid value is an error, and gbu doesn't run until it is fixed.
[Record 0006](decisions/0006-config-and-state.md) has the full rules.

In the tables, **required** marks a key that must be set, and a value in the Default column is
the one used when the key is absent. For an optional key with no default, its description says
what leaving it out does.

## Top-level keys

| Key | Type | Default | Description |
|---|---|---|---|
| `archive_days` | integer, 7 to 36500 |  | How many days archive refs, the history kept when a branch or tag is deleted or rewritten upstream, are kept in the cache and at every destination, from 7 to 36500. Leave it out to keep them forever. Removing a ref frees no space. Example: `365`. |
| `at` | string | `"03:00"` | The local time the scheduled backup runs, as HH:MM in 24-hour time. An hourly schedule uses only the minutes. |
| `concurrency` | integer, 1 to 64 | `4` | How many repos a run fetches at the same time, from 1 to 64. |
| `credentials` | list of credentials |  | See [credentials](#credentials). |
| `destinations` | list of destinations | **required** | See [destinations](#destinations). |
| `on_failure` | string |  | A command line, run by /bin/sh after a "gbu run" that failed, was canceled or stopped early, with the outcome in GBU\_\* environment variables. A hook never changes the run's exit code. Example: `"curl -fsS -m 10 --retry 3 -d \"$GBU_SUMMARY\" https://ntfy.sh/your-topic"`. |
| `on_success` | string |  | A command line, run by /bin/sh after a "gbu run" that backed up everything, with the GBU\_\* variables on\_failure gets. Neither hook runs for --dry-run. Example: `"curl -fsS -m 10 --retry 3 https://hc-ping.com/your-check-uuid"`. |
| `repack_days` | integer, 1 to 365 | `7` | How many days pass between repacks of each repo's cache and of its copies at local destinations, from 1 to 365. A repack combines the small packs that each run adds. |
| `schedule` | "daily", "hourly", "weekly" | `"daily"` | How often "gbu schedule install" has the OS run the backup: "hourly", "daily" or "weekly" (on Sundays). Run "gbu schedule install" again after changing it. |
| `scheduler` | "cron", "launchd", "systemd" |  | Which OS scheduler "gbu schedule install" uses: "launchd", "systemd" (a user timer) or "cron". Unset, it is launchd on macOS and systemd on Linux. Example: `"cron"`. |
| `sources` | list of sources | **required** | See [sources](#sources). |

## `credentials`

Where secrets such as access tokens come from. The config names where to find each one, never the secret itself, so the file is safe to share.

Every credential has these keys:

| Key | Type | Default | Description |
|---|---|---|---|
| `kind` | string | **required** | Which kind of credential this is, from the kinds below. |
| `name` | string | **required** | The name a source's config uses to refer to the credential, unique among credentials. |

### Kind `command`

Run a command and read the secret from what it prints, such as gh auth token or op read.

| Key | Type | Default | Description |
|---|---|---|---|
| `command` | string | **required** | A command line, run by /bin/sh. It must exit 0 and print the secret; a trailing line break is dropped. |

```json
{"kind": "command", "name": "github-cli", "command": "gh auth token"}
```

### Kind `env`

Read an environment variable. Suits a run started by a wrapper that sets it, such as op run.

| Key | Type | Default | Description |
|---|---|---|---|
| `variable` | string | **required** | The environment variable's name. Unset or empty is an error. |

```json
{"kind": "env", "name": "github", "variable": "GITHUB_TOKEN"}
```

### Kind `file`

Read a file. Suits a machine with no keychain, such as a server.

| Key | Type | Default | Description |
|---|---|---|---|
| `path` | path | **required** | The file, absolute or starting with ~/. gbu refuses a file that group or others can read: chmod 600 it. A trailing line break is dropped. |

```json
{"kind": "file", "name": "github-file", "path": "~/.config/gbu/github-token"}
```

### Kind `keychain`

Read the secret gbu auth set stored under this credential's name: the macOS keychain, the Secret Service on Linux, or a file in ~/.config/gbu/secrets. Store it once with gbu auth set &lt;name&gt; --from-command "&lt;command&gt;".

It has no keys besides `kind` and `name`.

```json
{"kind": "keychain", "name": "github-keychain"}
```

## `destinations`

Where backups go. Each run brings every destination up to date with every repo.

Every destination has these keys:

| Key | Type | Default | Description |
|---|---|---|---|
| `kind` | string | **required** | Which kind of destination this is, from the kinds below. |
| `name` | string | **required** | A name for the destination in logs and the run summary, unique among destinations. |

### Kind `git`

Push each repo to a repo of its own on another git host, or on a NAS over ssh.

| Key | Type | Default | Description |
|---|---|---|---|
| `url` | git URL | **required** | The target's URL: ssh://, https://, file:// or host:path, with {owner} and {name}, and optionally {host}, in the path. Without {host}, two hosts' repos with the same owner and name would share a target, and the run fails the second. |
| `init` | true or false | `false` | Create a missing target with git init --bare, and point its HEAD at the default branch on every run. Needs an ssh:// or host:path URL whose host has git, or a file:// URL. Without it, each target must already exist. |
| `credential` | string |  | The name of the credential sent to an https:// url's host when pushing. Your own git credential helper isn't used, so a host that needs a login needs this. Over ssh, your ssh keys are used instead. |
| `username` | string | `"x-access-token"` | The username sent with the credential. Some hosts, such as Gitea, want the account's name; GitHub accepts any. |

```json
{"kind": "git", "name": "nas", "url": "ssh://nas/volume1/backups/{host}/{owner}/{name}.git"}
```

### Kind `local`

A folder of bare repos on this computer or a mounted share, such as a NAS.

| Key | Type | Default | Description |
|---|---|---|---|
| `path` | path | **required** | The root folder, absolute or starting with ~/. It must already exist: gbu never creates it, so an unmounted share is an error instead of a backup on the wrong disk. |

```json
{"kind": "local", "name": "backup-disk", "path": "~/Backups/git"}
```

### Kind `s3`

A bucket on AWS S3 or an S3-compatible store such as Backblaze B2, Wasabi, MinIO or Cloudflare R2.

| Key | Type | Default | Description |
|---|---|---|---|
| `bucket` | string | **required** | The bucket's name. It must already exist. |
| `prefix` | string |  | The folder in the bucket that repos go under, as in backups/git. Each repo is at &lt;prefix&gt;/&lt;host&gt;/&lt;owner&gt;/&lt;name&gt;.git/. Absent puts them at the top of the bucket. |
| `region` | string | **required** | The bucket's region. A store that has none, such as MinIO, takes us-east-1. |
| `endpoint` | URL |  | The store's URL, for a store other than AWS, as in https://s3.us-west-004.backblazeb2.com. Absent uses AWS. |
| `path_style` | true or false | `false` | Put the bucket in the URL's path instead of its host name, as MinIO and some other stores need. |
| `access_key_id` | string |  | The name of the credential that holds the access key ID. Example: `"aws-key-id"`. |
| `secret_access_key` | string |  | The name of the credential that holds the secret access key. Example: `"aws-secret-key"`. |
| `aws_credentials` | "default" |  | Set to "default" to take credentials from the AWS SDK's default chain (environment, ~/.aws profiles, SSO, instance roles) instead of the two keys above. |

```json
{"kind": "s3", "name": "s3-backup", "bucket": "my-git-backups", "region": "us-east-1", "access_key_id": "aws-key-id", "secret_access_key": "aws-secret-key"}
```

## `sources`

Where the repos to back up come from. Each run backs up every repo of every source.

Every source has these keys:

| Key | Type | Default | Description |
|---|---|---|---|
| `kind` | string | **required** | Which kind of source this is, from the kinds below. |
| `name` | string | **required** | A name for the source in logs and the run summary, unique among sources. |

### Kind `github`

Back up the repos a GitHub token can see, with their wikis.

| Key | Type | Default | Description |
|---|---|---|---|
| `credential` | string | **required** | The name of the credential that holds the GitHub token. A read-only, fine-grained token with an expiry is safest; gbu warns when a token can write or expires within 14 days. |
| `affiliations` | list, each a string | `["owner"]` | Which repos to list: "owner" (yours), "collaborator" (others' repos you were added to), "organization\_member" (repos of your organizations). |
| `owners` | list, each a string |  | Keep only repos owned by these users or organizations. Absent keeps every owner. |
| `include` | list, each a string |  | Keep only repos that match one of these globs. Absent keeps every repo. Each glob matches owner/name, ignoring case, as in you/\* or \*/dotfiles; \* doesn't match a /. |
| `exclude` | list, each a string |  | Leave out repos that match one of these globs, after include. Each glob matches owner/name, ignoring case, as in you/\* or \*/dotfiles; \* doesn't match a /. |
| `forks` | true or false | `true` | Back up forks. |
| `archived` | true or false | `true` | Back up archived repos. |
| `private` | true or false | `true` | Back up private repos. |
| `wikis` | true or false | `true` | Back up each repo's wiki as &lt;name&gt;.wiki. A wiki with no pages yet is skipped, not failed. |
| `pulls` | true or false | `false` | Back up the commits of every pull request, open or closed, as refs/pull/&lt;n&gt;/head. A git destination doesn't receive them: hosts refuse pushes to refs/pull/. |

```json
{"kind": "github", "name": "my-github", "credential": "github"}
```

### Kind `list`

Back up a fixed list of git repos, by URL or by path on this computer.

| Key | Type | Default | Description |
|---|---|---|---|
| `repos` | list, each a git URL or a path | **required** | Git URLs (https://, ssh://, git@host:path) or repo paths. A path is absolute or starts with ~/. |

```json
{"kind": "list", "name": "my-repos", "repos": ["https://github.com/you/project.git", "~/code/notes"]}
```
