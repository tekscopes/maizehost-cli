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
`/usr/local/bin`, or to `~/.local/bin` when it can't write there. When the folder isn't on your `PATH`, it adds it
in your shell's startup file (once; not in CI; `MAIZEHOST_NO_MODIFY_PATH=1` skips it). Open a new terminal afterwards.

On Windows, in PowerShell (it installs `maizehost.exe` to `%LOCALAPPDATA%\maizehost\bin` and adds it to your `PATH`;
`$env:MAIZEHOST_VERSION = "1.2.0"` first for a version):

```powershell
irm https://github.com/tekscopes/maizehost-cli/releases/latest/download/install.ps1 | iex
```

By hand: download the archive for your system from
[the releases page](https://github.com/tekscopes/maizehost-cli/releases) (`maizehost_<os>_<arch>.tar.gz`, or `.zip` for
Windows), check it against `checksums.txt`, unpack it and put `maizehost` (or `maizehost.exe`) on your `PATH`.

Homebrew and npm packages are coming soon.

## Signing in

The CLI needs an access token. Make one in the console under **Team → Access tokens**. See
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
| `MAIZEHOST_NO_UPDATE_CHECK` | When set, never look for a newer version. |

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
| `--template` | Start from a built-in template instead: see [`maizehost templates`](#maizehost-templates). `--template container` writes a `maizehost.yaml` for a [container](containers.md) instead. |
| `--name` | The function's (or the container's) name. |
| `--force` | Overwrite files that are already there. Without it, `init` won't. |

#### Starting from a template

```sh
maizehost init --template webhook-node --name orders-webhook
```

Writes the template's code and its `maizehost.yaml` (with your function's name in it) in the current folder, ready
for `maizehost deploy`. The templates are inside the CLI, so this works offline. If any of the template's files is
already in the folder, nothing is written; add `--force` to overwrite them. `--template` comes with its own runtime,
so it doesn't take `--runtime`.

### `maizehost templates`

```sh
maizehost templates [--json]
```

Lists the built-in templates. Each is for Node.js 20 and Python 3.12 (ids ending `-node` and `-python`):

| Template | What it does |
|---|---|
| `hello-node`, `hello-python` | Hello world: answers every request with a little JSON naming the path. Public HTTP. |
| `webhook-node`, `webhook-python` | Webhook receiver: takes POSTs and answers 204. With a `WEBHOOK_SECRET` secret set, each request's `x-signature` header must be the HMAC-SHA256 of its body (hex, `sha256=` in front is fine), or it gets 401. |
| `schedule-node`, `schedule-python` | Scheduled job: runs every hour (change it in `maizehost.yaml`) and writes a line to its logs. |
| `queue-worker-node`, `queue-worker-python` | Queue worker: takes messages from one of your queues in batches and logs each one. A message whose body is `fail` makes the batch fail, to show how failed messages are tried again. |

The console has the same templates (Functions, New function, From a template), and the API lists them at
[`GET /v1/templates`](api.md#templates).

### `maizehost deploy`

```sh
maizehost deploy [-f maizehost.yaml] [--message "…"] [--commit <sha>] [--only function|apis|queues|databases|containers] [--dry-run] [--yes]
```

Deploys the function described in `maizehost.yaml`, with its [queues](queues.md) before it and its [APIs](apis.md)
after it:

1. reads and checks the config file;
2. zips the files it includes, and shows how many and how big;
3. when the file lists `secrets:`, checks each is set on the function (see [secrets](#maizehost-secrets));
4. makes each queue under `queues:` match the file, in the file's order (`✓ Queue orders made`, `updated` or
   `unchanged`); a refused queue stops the deploy before the function;
5. uploads the zip and deploys it;
6. prints the version that is now live and the address;
7. makes each API under `apis:` match the file, in the file's order, and prints what changed.

```
Packing 214 files (3.4 MB)
✓ orders-webhook version 7 is live · https://7k3x9p2mqa.fn.maizehost.com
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
✗ API admin: No function named orders-old in this tenant.
  Applied before it: shop. The APIs after it weren't tried.
```

| Flag | What it does |
|---|---|
| `-f <file>` | The config file. Default `maizehost.yaml`. |
| `--message "…"` | A note for this version, up to 200 characters. Default: in a git repository, the last commit's subject. |
| `--commit <id>` | The commit this code is from, up to 64 characters, no spaces. Default: in a git repository, the current commit (`git rev-parse HEAD`). |
| `--only function` | Deploy only the function, not the APIs. |
| `--only apis` | Apply only the APIs: nothing is packed or deployed. |
| `--only queues` | Apply only the queues: nothing is packed or deployed. |
| `--only databases` | Create only the missing databases under `databases:`: nothing is packed or deployed. |
| `--only containers` | Deploy only the containers under `containers:`: create the missing ones, update the others. Nothing is packed. |
| `--yes` | Create the databases under `databases:` and the containers under `containers:` that the tenant doesn't have yet. Without it, a deploy that would create one prints the price and changes nothing. See [Databases](databases.md#in-maizehostyaml) and [Containers](containers.md#in-maizehostyaml). |
| `--dry-run` | Check the config, build the zip and print what each queue and API would be, but change nothing. The zip is written to `.maizehost/build.zip`. |

A config with only `apis:` and `queues:` (no `function:`) applies them and packs nothing.

Good to know:

- **The first deploy makes the function**; later ones make a new version and make it live. See
  [Versions](versions.md).
- **Same commit, no change.** If `--commit` (or your current git commit) is the live version's commit and the
  settings haven't changed, no new version is made. If you changed files without committing, commit first, or pass
  a new `--commit`.
- **A failed deploy changes nothing**: the live version stays live.
- **Secrets are checked first.** If a name under `secrets:` isn't set on the function, nothing is uploaded or changed:
  `✗ STRIPE_KEY isn't set. Run: maizehost secrets set orders-webhook STRIPE_KEY` (exit code 1, `secret_missing` with
  `--json`). A function's first deploy can't check (it doesn't exist yet): it deploys and lists the secrets to set
  next, and `--json` adds `"secretsToSet": ["STRIPE_KEY"]`.
- **The same files always give the same zip** (files in order, fixed timestamps).
- Zips up to 5 MB go in one request. Bigger ones are uploaded first, up to your tenant's code limit (100 MB by
  default).

With `--json`, the answer is one line:

```json
{"function":"orders-webhook","version":7,"url":"https://7k3x9p2mqa.fn.maizehost.com","deployId":"3c1e5f0a-9a57-4c55-8f3e-2b0f1d6c7e11","unchanged":false,"apis":[{"slug":"shop","url":"https://shop.fn.maizehost.com","created":false,"changes":{"added":2,"updated":1,"removed":0,"settings":false}}]}
```

- `url` is `null` for a scheduled function.
- `apis` lists each API applied, in the file's order (`[]` when there are none). `created` is `true` when the deploy
  made it; `changes` counts the routes added, updated and removed, and `settings` is `true` when its settings changed.
  All zero and `false` means it already matched the file.
- For a config with only `apis:` and `queues:` (or with `--only apis` or `--only queues`), `function`, `version`,
  `url`, `deployId` and `unchanged` are `null`.
- A config with `queues:` adds `"queues": [{"name":"orders","created":true,"changed":false}]`, in the file's order
  (`changed` is `true` when a setting of an existing queue changed). If a queue is refused, the answer is the error,
  with `queue` (the refused one) and `applied` (the queues applied before it); the function and APIs weren't tried.
- If an API is refused, the answer is the error, with `api` (the refused one), `applied` (the slugs applied before it)
  and, when the function was deployed first, `deployed` (its `function`, `version`, `url`, `deployId` and
  `unchanged`):

```json
{"error":{"code":"invalid_request","message":"API admin: No function named orders-old in this tenant.","api":"admin","applied":["shop"],"deployed":{"function":"orders-webhook","version":7,"url":"https://7k3x9p2mqa.fn.maizehost.com","deployId":"3c1e5f0a-9a57-4c55-8f3e-2b0f1d6c7e11","unchanged":false}}}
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

Shows one function: its address, runtime, handler, memory, timeout, architecture (`x86` or `arm`), trigger or
schedule, region, live version, the names of its settings and the names of its secrets (never their values). For a
function in one of your [private networks](maizehost-yaml.md#private-networks), the network, its subnets and whether
it can reach the internet:

```
Network       main (private subnets; no internet)
              This function can reach your servers but not the internet. Add an internet gateway to the network to change that.
```

### `maizehost versions`

```sh
maizehost versions orders-webhook
```

Lists the versions kept, newest first: number, whether it's live, its architecture, when, by whom, from where
(console, CLI, CI or API), its commit and its message. With `--json`, each version also lists the names that were
secrets in it (never their values).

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
maizehost logs orders-webhook --request-id 8f5c2b1e-4d3a-4f7e-9c2d-1a2b3c4d5e6f
```

Prints the function's log lines, oldest first: what your code wrote, plus a line for each run like
"Finished in 12.5 ms, used 64 MB of 128 MB". When a line says which run wrote it and how serious it is, those are
shown before the message:

```
2026-12-05T09:41:20.114Z WARN  8f5c2b1e-4d3a-4f7e-9c2d-1a2b3c4d5e6f Stock is low for A-1001
2026-12-05T09:41:20.127Z INFO  8f5c2b1e-4d3a-4f7e-9c2d-1a2b3c4d5e6f Finished in 12.5 ms, used 64 MB of 128 MB
```

The level is `INFO`, `WARN` or `ERROR`. Lines written with `console.log`, `console.warn`, `console.error` (Node.js)
or the `logging` module (Python) carry both; a plain `print()` carries neither. A run that failed or timed out ends
with an `ERROR` line.

| Flag | What it does |
|---|---|
| `--since <when>` | How far back: `30s`, `15m`, `1h`, `2d`, or a time like `2026-12-05T10:00:00Z`. Default `15m` (`24h` with `--request-id`). |
| `--request-id <id>` | Only the lines of that run. Copy the id from a line, or from your function's own error report. |
| `--limit <n>` | Lines per request, 1 to 1000. |
| `-f` | Keep following new lines (every 2 seconds) until you press Ctrl-C. |

### `maizehost metrics`

```sh
maizehost metrics orders-webhook [--range 24h] [--version 3]
```

Prints how the function has been doing over the range: a summary, then a short table (times in UTC).

```
orders-webhook · last 24h
Runs       1234
Errors     12 (0.97%)
Throttles  0
Run time   p50 12.5 ms · p95 80.1 ms · max 312 ms

FROM (UTC)  RUNS  ERRORS  THROTTLES  P95 MS
10:10       98    1       0          75.2
12:10       110   0       0          80.1
…
```

- **Runs**: times the function ran. **Errors**: runs that failed, and their share of runs.
- **Throttles**: runs turned away because too many were already running at once.
- **Run time**: half the runs took at most p50, 95 in 100 took at most p95, and the longest took max.
- Each table row adds up its runs, errors and throttles, and shows its slowest p95.

| Flag | What it does |
|---|---|
| `--range <range>` | `1h`, `24h`, `7d` or `30d`. Default `24h`. |
| `--version <n>` | Only that version's runs (see `maizehost versions`). Throttled runs never started, so they show as 0. |

With `--json` it prints the API's answer as it is (see [the API](api.md#read-metrics)).

### `maizehost secrets`

A **secret** is a setting whose value is never shown again: the function reads it like any other setting, but no
answer, version, log or output of this CLI holds its value, not even with `--json` or in an error. List the names a
function needs under [`secrets:`](maizehost-yaml.md#secrets) in `maizehost.yaml`, and set each value once.

```sh
maizehost secrets list orders-webhook
maizehost secrets set orders-webhook STRIPE_KEY [--value-file key.txt]
maizehost secrets delete orders-webhook STRIPE_KEY --yes
```

`list` shows the names, when each was last set and by whom:

```
NAME        UPDATED               BY
DB_URL      2026-12-06T08:30:00Z  Ada Obi
STRIPE_KEY  2026-12-06T08:31:12Z  Ada Obi
```

`set` reads the value from standard input, never from an argument, so it stays out of your shell history:

- **Pipe it in** (in a pipeline, from the platform's secret store):
  `printf '%s' "$STRIPE_KEY" | maizehost secrets set orders-webhook STRIPE_KEY`
- **From a file**: `--value-file key.txt`. Good for multi-line values such as keys.
- **Type or paste it** when asked, then press Enter. It shows on screen as you type, so prefer a pipe or a file on
  a shared screen.

One trailing line break is dropped. A plain setting of the same name becomes the secret.

```
✓ STRIPE_KEY set on orders-webhook · version 8 is live
```

`delete` removes the secret from the function; `--yes` is required.

```
✓ STRIPE_KEY removed from orders-webhook · version 9 is live
```

| Flag | What it does |
|---|---|
| `--value-file <file>` | `set`: read the value from a file instead of standard input. |
| `--yes` | `delete`: confirm. |

Good to know:

- Setting or deleting a secret makes a **new version**, shown in the deploy history as "secret STRIPE_KEY set" or
  "secret STRIPE_KEY removed". After a rollback, the next change keeps today's secrets (see [Versions](versions.md)).
- Names: capital letters, digits and `_`, not starting with a digit, at most 64 characters. Values: at most 4 KB.
  A function's settings and secrets together can be at most 4 KB, and count together towards its 50 settings.
- `env:` in `maizehost.yaml` replaces the plain settings only: secrets are kept. A secret's name in `env:` is refused.
- A secret's value of 4 characters or more is shown as `****` in `invoke` and `logs` output.
- With `--json`, `set` and `delete` print `{"function","secret","deployId","version"}`; `list` prints the API's answer.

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

### `maizehost alerts`

An alert watches one of a function's metrics and tells you when it goes wrong, and again when it's fine. See
[Alerts](api.md#alerts) for how they're checked and what the webhook is sent. Each command takes `--json`, which
prints the API's answer as it is.

#### `maizehost alerts list`

```sh
maizehost alerts list orders
```

```
ID     NAME             RULE                   STATE   STATUS  LAST VALUE  LAST FIRED            SENDS TO
5b0c…  Checkout errors  errors >= 5 in 15 min  FIRING  ACTIVE  7           2026-12-06T10:05:00Z  2 emails, webhook
```

#### `maizehost alerts create`

```sh
maizehost alerts create orders --metric errors --threshold 5 --window 15 \
  --email ops@example.com --email dev@example.com --webhook https://hooks.example.com/alerts
```

| Flag | What it does |
|---|---|
| `--metric` | Required. `errors` (failed runs), `error_rate` (failed runs as a percentage of runs), `duration_p95` (the 95th percentile run time, in ms) or `throttles` (runs turned away for being over the function's limit). |
| `--threshold <n>` | Required. The value that fires the alert: a whole number for `errors` and `throttles`, up to `100` for `error_rate`, up to `900000` (ms) for `duration_p95`. |
| `--window <min>` | The minutes the metric is read over: `5`, `15` (default) or `60`. |
| `--name` | What to call it. By default, what it watches ("5 or more errors in 15 minutes"). |
| `--email` | An address to email. Repeat it, or separate addresses with commas; 10 at most. The tenant owner always gets a notice in the console. |
| `--webhook` | A public `https` address we POST each alert to, signed. |

With `--webhook`, the webhook's secret (`whsec_…`) is printed **once**: alone on standard output, with a note on
standard error. Keep it to check the signatures:

```sh
SECRET=$(maizehost alerts create orders --metric errors --threshold 5 --webhook https://hooks.example.com/alerts)
```

A function can have up to 10 alerts.

#### `maizehost alerts delete`

```sh
maizehost alerts delete orders <alertId> --yes
```

The alert is no longer checked. `--yes` is required.

#### `maizehost alerts test`

```sh
maizehost alerts test orders <alertId>
```

Sends a notice on every channel the alert has, with state `TEST`: the owner's notice, each address and the webhook.
The alert's state doesn't change. Exits `1` when the webhook didn't take it, with the reason.

### `maizehost queues`

[Queues](queues.md) hold messages until a function handles them. `maizehost deploy` makes and changes them from
`queues:` in `maizehost.yaml`; these commands do it by hand, send messages and look after held ones. Each takes
`--json`, which prints the API's answer as it is.

#### `maizehost queues list`

```
NAME    VISIBILITY  KEPT  TRIES  FUNCTIONS
orders  90 s        96 h  5      orders-worker
```

#### `maizehost queues create`

```sh
maizehost queues create orders [--visibility-timeout 90] [--retention-hours 96] [--max-receives 5] [--region <code>]
```

| Flag | What it does |
|---|---|
| `--visibility-timeout <sec>` | Seconds a message being handled is hidden from others: 0 to 43200, default 30. At least the timeout of each function on the queue. |
| `--retention-hours <h>` | Hours an unhandled message is kept: 1 to 336, default 96. |
| `--max-receives <n>` | Failed tries before a message moves to the holding queue: 1 to 50, default 5. |
| `--region <code>` | Where to make it; default the tenant's. |

#### `maizehost queues show`

```sh
maizehost queues show orders
```

Its settings, the functions on it, the messages waiting, being handled and held now, and what was handled and
failed in the last 24 hours. When messages are held, it says how to move them back.

#### `maizehost queues send`

```sh
maizehost queues send orders --body '{"id": "A-1001"}' [--delay 60]
maizehost queues send orders --file order.json
echo '{"id": "A-1002"}' | maizehost queues send orders
```

The message is `--body`, else the contents of `--file`, else standard input: text of at most 256 KB. `--delay`
(0 to 900 seconds) holds it back before it can be handled. Prints `✓ Sent to orders · <id>`.

#### `maizehost queues redrive`

```sh
maizehost queues redrive orders
```

Moves the held messages back to the queue to be handled again (fix the function first). It happens in the
background: `✓ Moving 2 held messages back to orders`.

#### `maizehost queues purge`

```sh
maizehost queues purge orders --yes
```

Deletes every waiting message (held ones stay). It can't be undone, so `--yes` is required. Once a minute at most.

#### `maizehost queues delete`

```sh
maizehost queues delete orders --yes
```

Deletes the queue, its holding queue and every message. Refused while a function runs on it.

### `maizehost domains`

Serve one of your APIs, or an HTTP function, on a domain you own: one DNS record, and a certificate we make and
renew. See [Custom domains](domains.md) for the record, how long it takes and what to do when it fails. Each command takes `--json`, which prints the API's answer as
it is.

#### `maizehost domains add`

```sh
maizehost domains add api.example.com --api shop          # an API, by slug (its production address)
maizehost domains add hooks.example.com --function hook   # an HTTP function, by name (the whole path is the function's)
```

Prints the DNS record to add at your DNS host:

```
✓ Added api.example.com (API shop) · PENDING_DNS (waiting for the domain to point at MaizeHost)

Add this DNS record at your DNS host:
  TYPE   NAME             VALUE                     WHY
  CNAME  api.example.com  domains.fn.maizehost.com  points the domain at Maizehost
```

For a bare domain (`example.com`) it adds a note: use your DNS host's ALIAS, ANAME or CNAME-flattening record.

Give exactly one of `--api` and `--function`. On this command `--api` takes the API's slug; `--api https://…` is
still the API address, as on every command. A tenant can have 5 domains.

#### `maizehost domains list`

```sh
maizehost domains list
```

```
DOMAIN             STATUS   SERVES         URL
api.example.com    ACTIVE   API shop       https://api.example.com
hooks.example.com  FAILED   function hook  https://hooks.example.com
```

#### `maizehost domains show`

```sh
maizehost domains show api.example.com
```

Its status (`PENDING_DNS`, `ISSUING`, `ACTIVE` or `FAILED`), what it serves, when we last checked, until when its
certificate runs (it renews by itself), why it failed if it did, and the DNS record to add.

#### `maizehost domains remove`

```sh
maizehost domains remove api.example.com --yes
```

It stops answering within a minute. `--yes` is required. Remove its DNS record at your DNS host afterwards.

### `maizehost db`

Managed PostgreSQL and MySQL [databases](databases.md). `<db>` is a database's name or id. Each command takes
`--json`, which prints the API's answer as it is.

| Command | What it does |
|---|---|
| `maizehost db list` | The tenant's databases: name, engine and version, plan, disk, status, address. |
| `maizehost db plans` | The engines and versions, the plans and their monthly prices, the disk price. |
| `maizehost db create <name> --engine postgres\|mysql --plan <code> [--version V] [--disk GB] [--auto-grow] [--max-disk GB] [--region R] [--allow …] [--yes]` | Prints the price; with `--yes` creates it and prints the admin password **once**. `--allow` is IPv4 addresses or ranges (comma-separated), `me` (the default) or `anywhere`. |
| `maizehost db show <db>` | Its plan, disk, status, address, port, database, user, allowed IPs and backups, and a ready `psql` line. |
| `maizehost db connect <db> [--user U] [--database D] [--password-stdin] [-- client flags]` | Opens `psql` (14 or later) or `mysql` (8.1 or later) with SSL required. The client asks for the password, or `--password-stdin` reads it from the first line of standard input and gives it to the client for this run only. |
| `maizehost db snapshot <db> [--name NAME]` | Takes a snapshot. |
| `maizehost db snapshots [<db>]` | Its snapshots; with no database, every snapshot, with the final ones of deleted databases. |
| `maizehost db restore <snapshot-id> --name NAME [--plan] [--disk] [--yes]` | Restores a snapshot into a new database (billed as new). |
| `maizehost db restore --from <db> [--at TIME] --name NAME [--yes]` | Restores a database as it was at a time (RFC 3339; default the latest) into a new database. |
| `maizehost db resize <db> [--plan] [--disk GB] [--auto-grow\|--no-auto-grow] [--max-disk GB] [--yes]` | Prints the price of the change; with `--yes` applies it. A plan change restarts the database. |
| `maizehost db allow <db> <ip\|range\|me> [--remove]` | Adds an address to (or takes it off) the allowed IPs. |
| `maizehost db reset-password <db> --yes` | Makes a new admin password and prints it once. |
| `maizehost db delete <db> --yes [--no-final-snapshot]` | Deletes it, keeping a final snapshot unless told not to. Refused while deletion protection is on. |
| `maizehost db users list\|create\|password\|delete <db> [<username>]` | The database's users: `create` takes `--role read-write\|read-only` and `--databases a,b`, and prints the password once; `password` and `delete` need `--yes`. |
| `maizehost db query <db> "<sql>" [--database D] [--write] [--file FILE]` | Runs one statement as the admin and prints the rows (at most 1,000, 25 seconds). Read-only unless `--write`. |

`create`, `restore` and `resize` without `--yes` print the price, change nothing, and end with exit code 2.

### `maizehost storage`

[Drives](storage.md) of files. `<drive>` is a drive's name or id; a file is `<drive>/<key>`, and a folder is a key
ending in `/`. Each command takes `--json`.

| Command | What it does |
|---|---|
| `maizehost storage drives` | The tenant's drives: name, region, status, space used, files. |
| `maizehost storage create <drive> [--region R]` | Makes a drive. |
| `maizehost storage delete <drive> [--force] --yes` | Deletes an empty drive; with `--force`, with every file in it. |
| `maizehost storage ls <drive>[/folder/] [--search TEXT]` | Its folders and files: name, size, last changed. |
| `maizehost storage cp <local-file> <drive>[/path]` | Uploads a file. A path that is empty or ends in `/` keeps the file's name. Big files go up in parts, 4 at a time; Ctrl-C stops and throws the upload away. |
| `maizehost storage cp -r <local-folder> <drive>[/path]` | Uploads a folder and everything in it. |
| `maizehost storage cp <drive>/<key> <local-path\|->` | Downloads a file (into a folder, to a new name, or to standard output with `-`). |
| `maizehost storage rm <drive>/<key> … [-r] --yes` | Deletes files; `-r` deletes a folder and everything in it. |
| `maizehost storage mv <drive>/<from> <drive>/<to>` | Moves or renames a file or folder inside a drive. |
| `maizehost storage mkdir <drive>/<folder>/` | Makes an empty folder. |
| `maizehost storage share <drive>/<key> [--hours 24]` | Makes a link anyone can download the file with, for 1 to 168 hours, and prints it **once**. |
| `maizehost storage shares <drive>[/<key>]` | The share links, active ones first, with their downloads. |
| `maizehost storage unshare <id>` | Turns a share link off. |
| `maizehost storage usage` | Space used of your size, downloads this month, and each drive. |

`cp` uploads when the first path is a file or folder on your computer, and downloads otherwise. Progress shows on
standard error when it's a terminal.

### `maizehost cache`

Managed Redis [caches](caches.md). `<cache>` is a cache's name or id. Each command takes `--json`, which prints the
API's answer as it is.

| Command | What it does |
|---|---|
| `maizehost cache list` | The tenant's caches: name, version, plan, status, address. |
| `maizehost cache plans` | The plans, their memory and monthly prices, and the Redis versions. |
| `maizehost cache create <name> --plan <code> [--version V] [--region R] [--allow …] [--yes]` | Prints the price, with the region's connection gateway on its own line when this is its first cache; with `--yes` creates it and prints the token **once**. `--allow` is IPv4 addresses or ranges (comma-separated), `me` (the default) or `anywhere`. |
| `maizehost cache show <cache>` | Its plan, status, address, port, allowed IPs, and the `rediss://` address apps use. |
| `maizehost cache connect <cache> [--token-stdin] [-- redis-cli flags]` | Opens `redis-cli` (6 or later) with TLS. `redis-cli` asks for the token, or `--token-stdin` reads it from the first line of standard input and gives it to `redis-cli` for this run only. |
| `maizehost cache allow <cache> <ip\|range\|me> [--remove]` | Adds an address to (or takes it off) the allowed IPs. |
| `maizehost cache plan <cache> --plan <code> [--yes]` | Prints the price of the change; with `--yes` applies it. |
| `maizehost cache token <cache> --yes` | Makes a new token and prints it once; the old one stops within about 10 minutes. |
| `maizehost cache delete <cache> [--no-final-snapshot] --yes` | Deletes it, keeping a final snapshot unless told not to. |

`create` and `plan` without `--yes` print the price, change nothing, and end with exit code 2.

### `maizehost containers`

[Containers](containers.md): your app from an image, run as one or more copies of a size. `<container>` is a
container's name or id; `maizehost container` is the same command. Each command takes `--json`, which prints the API's
answer as it is.

| Command | What it does |
|---|---|
| `maizehost containers list` | The tenant's containers: status, copies running and wanted, size, image, region. |
| `maizehost containers sizes [--region R]` | The sizes, their CPU, memory and prices for one copy (an hour and a month), and the public address's price. |
| `maizehost containers deploy <name> --image IMG --port N (--size S \| --cpu N --memory MB) [--copies N] [--env K=V …] [--env-file F] [--region R] [--wait] [--yes]` | Prints the size and price (copies × the size, and the public address on its own line); with `--yes` deploys it. If it's already there, changes nothing and points to `update`. Images must be public for now. `--cpu` is in CPUs (e.g. 0.5), `--memory` in MB. |
| `maizehost containers show <container>` | Status, copies running of wanted, image, size, port, and the settings' names (never their values). |
| `maizehost containers update <container> [--image IMG] [--env K=V …] [--env-file F] [--unset-env K …] [--wait]` | A new image, or settings to add, change or remove; the others are kept. |
| `maizehost containers scale <container> --copies N [--wait]` | How many copies run, 0 to 20 (0 pauses it; it's kept). |
| `maizehost containers restart <container> [--wait]` | Starts fresh copies of the same image. |
| `maizehost containers logs <container> [--since 1h] [--search TEXT] [--limit N] [--follow]` | Its log lines, oldest first; `--follow` prints new ones every 3 seconds until Ctrl-C. |
| `maizehost containers delete <container> --yes` | Deletes it and stops every copy. |

`deploy` without `--yes` prints the price, changes nothing, and ends with exit code 2. `--wait` waits until every copy
is running (or, for 0 copies, until it's paused), for up to 10 minutes: it ends with exit code 1 on `FAILED` or
`STOPPED`, or if it isn't there by then.

### `maizehost version`

```sh
maizehost version
```

Prints the CLI's own version, and whether a newer one is out:

```
maizehost 0.3.1
A newer maizehost is available: v0.4.0 (you have v0.3.1). Update: curl -fsSL https://github.com/tekscopes/maizehost-cli/releases/latest/download/install.sh | sh
```

or `You have the latest version.` On Windows the update line is the PowerShell command (`irm …/install.ps1 | iex`). It
says nothing more when it can't tell (no network).

#### Newer-version notice

Other commands look for a newer release **at most once a day** and, when there is one, print the same one-line notice
on standard error after the command has finished. It never changes a command's output or exit code. It stays off with
`--json`, in pipelines (`CI=true`), when the output isn't a terminal, and when `MAIZEHOST_NO_UPDATE_CHECK=1`.

## Scopes

Each command needs the token to have a scope:

| Command | Scope |
|---|---|
| `login`, `functions list`, `functions show`, `versions`, `metrics`, `secrets list` | `functions:read` |
| `apis list`, `apis show`, `apis keys <slug>`, `apis usage` | `functions:read` |
| `deploy` (the function and its APIs), `rollback`, `delete`, `secrets set`, `secrets delete` | `functions:deploy` |
| `deploy` of a `maizehost.yaml` with `secrets:` (to check they're set) | `functions:read` as well |
| `apis delete`, `apis keys create`, `apis keys revoke` | `functions:deploy` |
| `alerts list` | `functions:read` |
| `alerts create`, `alerts delete`, `alerts test` | `functions:deploy` |
| `queues list`, `queues show` | `functions:read` |
| `queues create`, `queues delete`, `queues redrive`, `queues purge`, `deploy` of a file with `queues:` | `functions:deploy` |
| `queues send` | `functions:invoke` |
| `db list`, `db plans`, `db show`, `db connect`, `db snapshots`, `db users list` | `databases:read` |
| `db create`, `db resize`, `db restore`, `db allow`, `db snapshot`, `db reset-password`, `db delete`, `db users create`, `db users password`, `db users delete`, `db query`, `deploy` of a file with `databases:` | `databases:write` (and `databases:read`) |
| `storage drives`, `storage ls`, `storage cp` (download), `storage shares`, `storage usage` | `storage:read` |
| `storage create`, `storage delete`, `storage cp` (upload), `storage rm`, `storage mv`, `storage mkdir`, `storage share`, `storage unshare` | `storage:write` |
| `cache list`, `cache plans`, `cache show`, `cache connect` | `caches:read` |
| `cache create`, `cache allow`, `cache plan`, `cache token`, `cache delete` | `caches:write` (and `caches:read`) |
| `containers list`, `containers sizes`, `containers show`, `containers logs` | `containers:read` |
| `containers deploy`, `containers update`, `containers scale`, `containers restart`, `containers delete`, `deploy` of a file with `containers:` | `containers:write` (and `containers:read`) |
| `domains list`, `domains show` | `functions:read` |
| `domains add`, `domains remove` | `functions:deploy` |
| `invoke` | `functions:invoke` |
| `logs` | `functions:logs` |

A token without the scope gets a clear refusal, e.g. "This token can't deploy. It needs the functions:deploy scope."

For a pipeline that only deploys, `functions:deploy` is enough, APIs included. Add `functions:read` if the same token
also lists or checks functions or APIs, or if `maizehost.yaml` lists `secrets:` (deploy reads their names first).
