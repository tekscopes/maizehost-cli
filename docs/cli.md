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
maizehost deploy [-f maizehost.yaml] [--message "…"] [--commit <sha>] [--only function|apis] [--dry-run]
```

Deploys the function described in `maizehost.yaml`, then its [APIs](apis.md):

1. reads and checks the config file;
2. zips the files it includes, and shows how many and how big;
3. uploads the zip and deploys it;
4. prints the version that is now live and the address;
5. makes each API under `apis:` match the file, in the file's order, and prints what changed.

```
Packing 214 files (3.4 MB)
✓ orders-webhook version 7 is live · https://fn.maizehost.com/0f8d4b3e-b40d-4ce1-bb9d-5cb841cfbe07
✓ API shop · https://shop.fn.maizehost.com · 2 routes added, 1 updated
```

If the commit is already live and nothing else changed:

```
✓ unchanged (version 7 is live)
✓ API shop unchanged
```

A new API says `✓ API shop made · …`. If an API is refused, the deploy stops there, and says which APIs were applied
before it (the function, deployed first, stays deployed; the refused API stays as it was):

```
✗ API admin: No function named orders-old in this workspace.
  Applied before it: shop. The APIs after it weren't tried.
```

| Flag | What it does |
|---|---|
| `-f <file>` | The config file. Default `maizehost.yaml`. |
| `--message "…"` | A note for this version, up to 200 characters. Default: in a git repository, the last commit's subject. |
| `--commit <id>` | The commit this code is from, up to 64 characters, no spaces. Default: in a git repository, the current commit (`git rev-parse HEAD`). |
| `--only function` | Deploy only the function, not the APIs. |
| `--only apis` | Apply only the APIs: nothing is packed or deployed. |
| `--dry-run` | Check the config, build the zip and print what each API would be, but change nothing. The zip is written to `.maizehost/build.zip`. |

A config with only `apis:` (no `function:`) applies its APIs and packs nothing.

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

With `--json`, the answer is one line:

```json
{"function":"orders-webhook","version":7,"url":"https://fn.maizehost.com/0f8d4b3e-b40d-4ce1-bb9d-5cb841cfbe07","deployId":"3c1e5f0a-9a57-4c55-8f3e-2b0f1d6c7e11","unchanged":false,"apis":[{"slug":"shop","url":"https://shop.fn.maizehost.com","created":false,"changes":{"added":2,"updated":1,"removed":0,"settings":false}}]}
```

- `url` is `null` for a scheduled function.
- `apis` lists each API applied, in the file's order (`[]` when there are none). `created` is `true` when the deploy
  made it; `changes` counts the routes added, updated and removed, and `settings` is `true` when its settings changed.
  All zero and `false` means it already matched the file.
- For a config with only `apis:` (or with `--only apis`), `function`, `version`, `url`, `deployId` and `unchanged`
  are `null`.
- If an API is refused, the answer is the error, with `api` (the refused one), `applied` (the slugs applied before it)
  and, when the function was deployed first, `deployed` (its `function`, `version`, `url`, `deployId` and
  `unchanged`):

```json
{"error":{"code":"invalid_request","message":"API admin: No function named orders-old in this workspace.","api":"admin","applied":["shop"],"deployed":{"function":"orders-webhook","version":7,"url":"https://fn.maizehost.com/0f8d4b3e-b40d-4ce1-bb9d-5cb841cfbe07","deployId":"3c1e5f0a-9a57-4c55-8f3e-2b0f1d6c7e11","unchanged":false}}}
```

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

### `maizehost apis`

[APIs](apis.md) are made and changed by `maizehost deploy` from `apis:` in `maizehost.yaml`. These commands read
them, delete them, and manage their keys. Each takes `--json`, which prints the API's answer as it is.

#### `maizehost apis list`

```sh
maizehost apis list
```

```
SLUG   NAME      STATUS  ROUTES  URL
shop   Shop API  ACTIVE  4       https://shop.fn.maizehost.com
```

#### `maizehost apis show`

```sh
maizehost apis show shop
```

Shows the API's addresses (and its staging address), rate limit, CORS origins, IP lists, sign-in token issuer, and
its routes: method, path, function, target, staging target, auth and rate limit. A route with a problem (say, its
function was deleted) is listed after the table with `!`.

#### `maizehost apis delete`

```sh
maizehost apis delete shop --yes
```

Deletes the API with its routes and keys; its addresses stop answering. The functions behind it aren't touched.
`--yes` is required. Take the API out of `maizehost.yaml` too, or the next deploy makes it again.

#### `maizehost apis keys`

```sh
maizehost apis keys shop
```

Lists the API's keys: id, name, the first characters of the key, daily quota, calls today, rate limit, status and when
it was last used. Never the keys themselves. (For an API whose slug is `create` or `revoke`, use
`maizehost apis keys list <slug>`.)

```sh
maizehost apis keys create shop --name "Mobile app" [--quota-per-day 10000] [--rate-limit 20]
```

Makes a key and prints it **once**: the key alone on standard output, and a note on standard error. Keep it
somewhere safe; we keep only a hash. To capture it in a script:

```sh
KEY=$(maizehost apis keys create shop --name ci)
```

With `--json`, the answer (`keyId`, `name`, `key`, `prefix`, `quotaPerDay`, `rateLimitRps`) holds the key, once.

| Flag | What it does |
|---|---|
| `--name` | Required. What the key is for, up to 100 characters. |
| `--quota-per-day <n>` | Calls the key may make a day (UTC). Over it, calls answer `429` until midnight UTC. |
| `--rate-limit <n>` | Calls a second the key may make. |

```sh
maizehost apis keys revoke shop <keyId>
```

Stops the key working, straight away.

#### `maizehost apis usage`

```sh
maizehost apis usage shop [--from 2026-12-01] [--to 2026-12-05] [--by hour|route|key]
```

```
shop · 2026-11-29T00 to 2026-12-05T14 (UTC) · by route
ROUTE             CALLS  ERRORS  THROTTLED
GET /orders/{id}  10412  3       27
POST /orders      812    0       0
TOTAL             11224  3       27
```

Calls, errors (`5xx` answers) and throttled calls (`429`). `--from` and `--to` take a UTC day (`2026-12-05`) or hour
(`2026-12-05T14`); the default is the last 7 days. `--by` groups by `hour` (default), `route` or `key`.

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
| `apis list`, `apis show`, `apis keys <slug>`, `apis usage` | `functions:read` |
| `deploy` (the function and its APIs), `rollback`, `delete` | `functions:deploy` |
| `apis delete`, `apis keys create`, `apis keys revoke` | `functions:deploy` |
| `invoke` | `functions:invoke` |
| `logs` | `functions:logs` |

A token without the scope gets a clear refusal, e.g. "This token can't deploy. It needs the functions:deploy scope."

For a pipeline that only deploys, `functions:deploy` is enough, APIs included. Add `functions:read` if the same token
also lists or checks functions or APIs.
