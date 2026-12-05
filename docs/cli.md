# CLI reference: `maizehost`

`maizehost` deploys and manages your functions from a terminal or a pipeline. It's one program with no
dependencies, for macOS, Linux and Windows.

## Install

macOS and Linux:

```sh
curl -fsSL https://github.com/tekscopes/maizehost-cli/releases/latest/download/install.sh | sh
```

A specific version:

```sh
curl -fsSL https://github.com/tekscopes/maizehost-cli/releases/latest/download/install.sh | MAIZEHOST_VERSION=1.2.0 sh
```

The script picks the build for your system and processor, checks its SHA-256 checksum, and installs `maizehost` to
`/usr/local/bin`, or to `~/.local/bin` when it can't write there. If it uses `~/.local/bin`, make sure that folder is
on your `PATH`:

```sh
export PATH="$HOME/.local/bin:$PATH"
```

Windows, or by hand: download the archive for your system from
[the releases page](https://github.com/tekscopes/maizehost-cli/releases) (`maizehost_<os>_<arch>.tar.gz`, or `.zip` for
Windows), check it against `checksums.txt`, unpack it and put `maizehost` (or `maizehost.exe`) on your `PATH`.

Homebrew and npm packages are coming soon.

## Signing in

The CLI needs an access token. Make one in the console under **Settings → Access tokens**. See
[the scopes](#scopes) each command needs.

It looks for the token in this order:

1. `--token mzh_…` on the command line;
2. the `MAIZEHOST_TOKEN` environment variable;
3. the token saved by `maizehost login`.

In CI, use `MAIZEHOST_TOKEN` from your platform's secret store. On your own machine, use `maizehost login`. Avoid
`--token` where others can see your command history or process list.

## Options for every command

| Option | What it does |
|---|---|
| `--json` | Print the answer as JSON, for scripts. |
| `--token <mzh_…>` | The access token to use for this command. |
| `--api <url>` | The API address. Default `https://api.maizehost.com/v1`, or `MAIZEHOST_API` when set. |
| `--no-color` | Plain text, no colours. |

## Environment variables

| Variable | What it does |
|---|---|
| `MAIZEHOST_TOKEN` | The access token, when `--token` isn't given. |
| `MAIZEHOST_API` | The API address, when `--api` isn't given. |
| `CI` | When `true` (set by most CI systems), deploys are recorded as coming from CI rather than the CLI. |

## Exit codes

| Code | Means |
|---|---|
| `0` | It worked. |
| `1` | The request was refused or failed: a bad token, a missing scope, a deploy that failed, a function that doesn't exist. |
| `2` | A usage or config error: a wrong flag, a missing argument, a problem in `maizehost.yaml`. |

Errors are printed as `✗ <message>`, in plain words. A failed deploy also shows its deploy id. The CLI never prints
your token, not even with `--json`.

## Commands

### `maizehost login`

```sh
maizehost login --token mzh_your_token_here
```

Checks the token (by listing your functions), then saves it in your user config folder, readable only by you:

| System | Where |
|---|---|
| macOS | `~/Library/Application Support/maizehost/credentials.json` |
| Linux | `~/.config/maizehost/credentials.json` |
| Windows | `%AppData%\maizehost\credentials.json` |

Opening the console in your browser to approve a sign-in is coming later; for now, `login` takes a token.

### `maizehost logout`

```sh
maizehost logout
```

Forgets the saved token. The token itself still works until you revoke it in the console.

### `maizehost init`

```sh
maizehost init [--runtime nodejs20] [--name orders-webhook] [--force]
```

Writes a `maizehost.yaml` with comments in the current folder. If the folder is empty and the runtime is Node.js or
Python, it also writes a small hello handler.

| Flag | What it does |
|---|---|
| `--runtime` | The runtime, by our id (`nodejs20`, `python3.12`, …). See [the list](maizehost-yaml.md#runtime). |
| `--name` | The function's name. |
| `--force` | Overwrite an existing `maizehost.yaml`. Without it, `init` won't. |

### `maizehost deploy`

```sh
maizehost deploy [-f maizehost.yaml] [--message "…"] [--commit <sha>] [--dry-run]
```

Deploys the function described in `maizehost.yaml`:

1. reads and checks the config file;
2. zips the files it includes, and shows how many and how big;
3. uploads the zip and deploys it;
4. prints the version that is now live and the address.

```
Packing 214 files (3.4 MB)
✓ orders-webhook version 7 is live · https://fn.maizehost.com/0f8d4b3e-b40d-4ce1-bb9d-5cb841cfbe07
```

If the commit is already live and nothing else changed:

```
✓ unchanged (version 7 is live)
```

| Flag | What it does |
|---|---|
| `-f <file>` | The config file. Default `maizehost.yaml`. |
| `--message "…"` | A note for this version, up to 200 characters. Default: in a git repository, the last commit's subject. |
| `--commit <id>` | The commit this code is from, up to 64 characters, no spaces. Default: in a git repository, the current commit (`git rev-parse HEAD`). |
| `--dry-run` | Check the config and build the zip, but don't deploy. The zip is written to `.maizehost/build.zip`. |

Good to know:

- **The first deploy makes the function**; later ones make a new version and make it live. See
  [Versions](versions.md).
- **Same commit, no change.** If `--commit` (or your current git commit) is the live version's commit and the
  settings haven't changed, no new version is made. If you changed files without committing, commit first, or pass
  a new `--commit`.
- **A failed deploy changes nothing**: the live version stays live.
- **The same files always give the same zip** (files in order, fixed timestamps).
- Zips up to 5 MB go in one request. Bigger ones are uploaded first, up to your workspace's code limit (100 MB by
  default).

With `--json`, the answer is:

```json
{"function":"orders-webhook","version":7,"url":"https://fn.maizehost.com/0f8d4b3e-b40d-4ce1-bb9d-5cb841cfbe07","deployId":"3c1e5f0a-9a57-4c55-8f3e-2b0f1d6c7e11","unchanged":false}
```

`url` is `null` for a scheduled function.

### `maizehost functions list`

```sh
maizehost functions list
```

```
NAME             RUNTIME      ACCESS   VERSION  STATUS  UPDATED
nightly-report   Python 3.12  -        3        ACTIVE  2026-12-04 22:10
orders-webhook   Node.js 20   public   7        ACTIVE  2026-12-05 09:41
```

### `maizehost functions show`

```sh
maizehost functions show orders-webhook
```

Shows one function: its address, runtime, handler, memory, timeout, trigger or schedule, region, live version and
the names of its settings (never their values).

### `maizehost versions`

```sh
maizehost versions orders-webhook
```

Lists the versions kept, newest first: number, whether it's live, when, by whom, from where (console, CLI, CI or
API), its commit and its message.

### `maizehost rollback`

```sh
maizehost rollback orders-webhook 6 [--message "Back to 6: totals bug in 7"]
```

Makes a kept version live again. No new version is made. See [Versions](versions.md#rolling-back).

### `maizehost invoke`

```sh
maizehost invoke orders-webhook --data '{"orderId": "A-1001"}'
maizehost invoke orders-webhook --data-file event.json
```

Runs the live version once with that JSON payload (none means `{}`) and prints what it answered, then the end of its
log (dimmed). Works for HTTP and scheduled functions.

| Flag | What it does |
|---|---|
| `--data '<json>'` | The payload. |
| `--data-file <file>` | Read the payload from a file. |

### `maizehost logs`

```sh
maizehost logs orders-webhook [--since 15m] [-f]
```

Prints the function's log lines, oldest first: what your code wrote, plus a line for each run like
"Finished in 12.5 ms, used 64 MB of 128 MB".

| Flag | What it does |
|---|---|
| `--since <when>` | How far back: `30s`, `15m`, `1h`, `2d`, or a time like `2026-12-05T10:00:00Z`. Default `15m`. |
| `-f` | Keep following new lines (every 2 seconds) until you press Ctrl-C. |

### `maizehost delete`

```sh
maizehost delete orders-webhook --yes
```

Deletes the function with all its versions, its schedule and its API keys. This can't be undone. `--yes` is
required, so it's never done by accident.

### `maizehost version`

```sh
maizehost version
```

Prints the CLI's own version.

## Scopes

Each command needs the token to have a scope:

| Command | Scope |
|---|---|
| `login`, `functions list`, `functions show`, `versions` | `functions:read` |
| `deploy`, `rollback`, `delete` | `functions:deploy` |
| `invoke` | `functions:invoke` |
| `logs` | `functions:logs` |

A token without the scope gets a clear refusal, e.g. "This token can't deploy. It needs the functions:deploy scope."

For a pipeline that only deploys, `functions:deploy` is enough. Add `functions:read` if the same token also lists
or checks functions.
