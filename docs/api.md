# The MaizeHost API (v1)

The CLI and the GitHub Action use this API. You can call it yourself from any language or script.

- **Address:** `https://api.maizehost.com/v1`
- **Full description (OpenAPI 3.1):** [`https://api.maizehost.com/v1/openapi.json`](https://api.maizehost.com/v1/openapi.json).
  No token needed. Load it into your API tool or generate a client from it.
- **Format:** JSON in and out, with real HTTP statuses.

Functions are addressed by **name** within your tenant. The token says which tenant, so there's nothing else to
send.

## Authentication

Send a tenant access token in the `Authorization` header:

```
Authorization: Bearer mzh_...
```

Make tokens in the console under **Team → Access tokens**:

- A token is `mzh_` followed by 40 letters and digits. It's shown **once**, when you make it; we keep only a hash.
- Give it a name, the scopes it needs, and an expiry: 30, 90 or 365 days, or never.
- A tenant can have up to 20 working tokens. Revoke ones you no longer use.
- The console shows when each token was last used.
- A token acts as the person who made it, in the tenant it was made in. It stops working if it's revoked, if it
  expires, or if that person is no longer a member of the tenant (or can no longer do that there).

### Scopes

| Scope | Calls |
|---|---|
| `functions:read` | `GET /functions`, `GET /functions/{name}`, `GET /functions/{name}/versions`, `GET /functions/{name}/metrics`, `GET /deploys/{deployId}`, `GET /apis`, `GET /apis/{slug}`, `GET /apis/{slug}/keys`, `GET /apis/{slug}/usage`, `GET /functions/{name}/alerts`, `GET /functions/{name}/secrets`, `GET /templates`, `GET /queues`, `GET /queues/{name}`, `GET /domains`, `GET /domains/{domain}` |
| `functions:deploy` | `POST /functions/{name}/uploads`, `POST /functions/{name}/deploy`, `POST /functions/{name}/rollback`, `PUT /functions/{name}/env`, `DELETE /functions/{name}`, `PUT /apis/{slug}`, `DELETE /apis/{slug}`, `POST /apis/{slug}/keys`, `DELETE /apis/{slug}/keys/{keyId}`, `POST /functions/{name}/alerts`, `PUT /functions/{name}/alerts/{alertId}`, `DELETE /functions/{name}/alerts/{alertId}`, `POST /functions/{name}/alerts/{alertId}/test`, `PUT /functions/{name}/secrets/{key}`, `DELETE /functions/{name}/secrets/{key}`, `POST /queues`, `PUT /queues/{name}`, `DELETE /queues/{name}`, `POST /queues/{name}/redrive`, `POST /queues/{name}/purge`, `POST /domains`, `DELETE /domains/{domain}` |
| `functions:invoke` | `POST /functions/{name}/invoke`, `POST /queues/{name}/messages` |
| `functions:logs` | `GET /functions/{name}/logs` |

Give each token only the scopes it needs. A pipeline that deploys needs only `functions:deploy`.

### Where a call came from

Optionally, send `X-Maizehost-Client: cli` or `X-Maizehost-Client: ci`. Deploys are then recorded in the function's
history as coming from the CLI or from CI. Without it they're recorded as API.

## Functions

### List functions

`GET /functions`

```sh
curl -fsS https://api.maizehost.com/v1/functions -H "Authorization: Bearer $MAIZEHOST_TOKEN"
```

```json
{
  "functions": [
    {
      "name": "orders-webhook",
      "id": "0f8d4b3e-b40d-4ce1-bb9d-5cb841cfbe07",
      "shortId": "7k3x9p2mqa",
      "runtime": "Node.js 20",
      "url": "https://7k3x9p2mqa.fn.maizehost.com",
      "access": "public",
      "liveVersion": 7,
      "architecture": "x86",
      "status": "ACTIVE",
      "updatedAt": "2026-12-05T09:41:12Z"
    }
  ]
}
```

- `url` is the function's own address, `https://<shortId>.fn.maizehost.com`; any path and query after it reach the
  function. `shortId` never changes. A scheduled function has none (`null`). A private one needs an API key in the
  `X-Api-Key` header.
- `access` is `public` or `private` for an HTTP function, `null` for a scheduled one.
- `architecture` is the processor it runs on: `x86` or `arm`.
- `status` is, for example, `ACTIVE`, `PENDING`, `PAUSED` (the tenant has an unpaid invoice) or `FAILED`.

### Read a function

`GET /functions/{name}`

The list's fields, plus `handler`, `memoryMb`, `timeoutSec`, `trigger` (`http` or `schedule`), `schedule` (with a
plain description, e.g. "Every 5 minutes"), `region`, `regionName`, `envKeys`: the names of its plain settings,
`secrets`: the names of its secrets (never a value), and `network`: the [private network](maizehost-yaml.md#private-networks)
it's in, or `null`:

```json
"network": {
  "networkId": "5b9e0c1a-0d7e-4b8a-9f62-3a1d2c4e5f60",
  "name": "main",
  "subnets": ["6f1c2a3b-…", "9a2e4d5c-…"],
  "subnetType": "private",
  "securityGroupIds": null,
  "internet": "none",
  "warning": "This function can reach your servers but not the internet. Add an internet gateway to the network to change that."
}
```

`internet` is `via gateway` when the network has an internet gateway and the function is in its private subnets,
`none` otherwise (with `warning` saying why). `securityGroupIds` is `null` when the function has a firewall group of
its own.

### Delete a function

`DELETE /functions/{name}` answers `204 No Content`. The function goes with all its versions, its schedule and its
API keys. This can't be undone.

## Deploying

A deploy **makes** the function when your tenant has none by that name, and **changes** it when it has. Every
successful change is a new version, made live straight away. See [Versions](versions.md).

### Get an upload link

`POST /functions/{name}/uploads`

Optional body: `{ "region": "…" }`, where a function that isn't made yet will run.

```json
{
  "uploadId": "b7a3c9e2-5d41-4f0e-9c8a-61f2d3e4a5b6",
  "uploadUrl": "https://upload.maizehost.com/v1/code/b7a3c9e2-5d41-4f0e-9c8a-61f2d3e4a5b6?token=…",
  "maxBytes": 104857600,
  "expiresAt": "2026-12-05T10:15:00Z"
}
```

`PUT` the zip to `uploadUrl` before `expiresAt` (15 minutes). It takes at most `maxBytes`, your tenant's code
limit. The link carries its own permission, so don't send your token to it. Then deploy with the `uploadId`.

### Deploy

`POST /functions/{name}/deploy`, in one of two forms:

- **JSON** (`Content-Type: application/json`) with an `uploadId` from the upload link;
- **multipart** (`multipart/form-data`) with the zip, at most 5 MB, in a part named `code`, and the settings as
  JSON in a part named `settings` (without `uploadId`).

The settings:

| Field | Type | Notes |
|---|---|---|
| `uploadId` | text | JSON form only. Needed to make a function. |
| `runtime` | text | Our name, e.g. `"Node.js 20"`, `"Python 3.12"`. Needed to make a function. |
| `handler` | text | E.g. `"index.handler"`. Needed to make a function. |
| `size` | text | A function size's code from the console's list. Sets the memory. |
| `memoryMb` | number | Memory in MB, instead of `size`. Default 128 for a new function. |
| `timeoutSec` | number | Seconds. Default 30 for a new function. |
| `env` | object | All the plain settings (environment variables) as names and text values. Leave it out to keep them. Secrets are always kept; a secret's name here is refused. |
| `architecture` | text | `x86` (default) or `arm`, about 20% cheaper run time. Changing it needs the code in the same deploy: "Send the code again to change the architecture." |
| `trigger` | text | `http` (default), `schedule` or `queue` (the default when `queue` is given). Can't be changed once made. |
| `queue` | object | For `queue`: `{ "name": "orders", "batchSize": 10, "maxWaitSec": 0 }`. The queue must exist, in the function's region, with a visibility timeout at least the function's `timeoutSec`. Can be changed on later deploys. See [Queues](queues.md). |
| `access` | text | For `http`: `public`, or `private` (default; callers need an API key). Can't be changed once made. |
| `schedule` | object | `{ "every": 5, "unit": "minutes" }`, `{ "daily": "09:00", "timezone": "Africa/Lagos" }` or `{ "cron": "0 9 * * 1-5" }` (UTC). |
| `region` | text | Only used when making the function. |
| `network` | object or `null` | A [private network](maizehost-yaml.md#private-networks) to join: `{ "name": "main", "subnets": "private" }` (`networkId` instead of `name` works too; `subnets` is `private`, the default, `public` or a list of subnet ids; `securityGroupIds`, a list of the network's security group ids, replaces the function's own firewall group). `null` leaves the network. Leave it out to keep what the function has. Each change is a new version. |
| `commit` | text | Up to 64 characters, no spaces, e.g. a git commit id. |
| `message` | text | Up to 200 characters. |

To change a function, send only what changes: new code (`uploadId` or the `code` part), settings, or both.

The answer is `201 Created` when the function was made, `200 OK` when it was changed:

```json
{
  "deployId": "3c1e5f0a-9a57-4c55-8f3e-2b0f1d6c7e11",
  "function": "orders-webhook",
  "version": 7,
  "status": "LIVE",
  "url": "https://7k3x9p2mqa.fn.maizehost.com",
  "unchanged": false
}
```

**Safe to repeat.** A deploy whose `commit` is the live version's commit, and that changes nothing else, makes no new
version: it answers `200` with the live version and `"unchanged": true`. The commit stands for the code, so a new
upload with the same commit counts as no change.

**Safe to fail.** A deploy that fails leaves the live version where it was. Its error names the `deployId`, so you
can look it up.

Worked examples with `curl`: [templates/curl.md](../templates/curl.md).

### Read a deploy

`GET /deploys/{deployId}`

```json
{
  "deployId": "3c1e5f0a-9a57-4c55-8f3e-2b0f1d6c7e11",
  "function": "orders-webhook",
  "kind": "UPDATE",
  "version": 7,
  "fromVersion": 6,
  "status": "LIVE",
  "error": null,
  "message": "Fix totals",
  "commit": "9fceb02d0ae598e95dc970b74767f19372d61af8",
  "source": "CI",
  "createdAt": "2026-12-05T09:41:12Z"
}
```

- `kind`: `CREATE`, `UPDATE` or `ROLLBACK`.
- `status`: `LIVE` (its version is live now), `SUPERSEDED` (another version is live now) or `FAILED` (it didn't
  happen; `error` says why).
- `source`: `CONSOLE`, `API`, `CLI` or `CI`.

### List versions

`GET /functions/{name}/versions` answers `{ "versions": [...] }`, the kept versions, newest first. Each has `number`,
`live`, `status` (`LIVE` or `AVAILABLE`), `codeSize`, `codeSha256`, `runtime`, `handler`, `memoryMb`, `timeoutSec`,
`architecture`, `secrets` (the names that were secrets in it, never their values), `source`, `message`, `commit`,
`deployedBy` (`userId`, `name`) and `createdAt`.

### Roll back

`POST /functions/{name}/rollback` with `{ "version": 6, "message": "Back to 6" }` (`message` optional) answers
`{ "deployId": "…", "version": 6, "status": "LIVE" }`. No new version is made. See [Versions](versions.md).

### Replace the settings

`PUT /functions/{name}/env` with `{ "env": { "NODE_ENV": "production" }, "message": "…", "commit": "…" }`
(`message` and `commit` optional) answers `{ "deployId": "…", "version": 8 }`.

The plain settings become exactly `env`, as a new version. `{ "env": {} }` removes them all. The function's secrets
are kept, and a secret's name in `env` is refused.

## Secrets

A **secret** is a setting whose value is write-only: the function reads it like any other setting, but no answer
ever returns it. Not this API, the console, versions, the deploy history or logs. Setting or removing one is a new
version, recorded in the deploy history as "secret STRIPE_KEY set" or "secret STRIPE_KEY removed".

### List secrets

`GET /functions/{name}/secrets` (`functions:read`)

```json
{
  "secrets": [
    { "name": "STRIPE_KEY", "updatedAt": "2026-12-06T08:31:12Z", "updatedBy": { "userId": "…", "name": "Ada Obi" } }
  ]
}
```

### Set a secret

`PUT /functions/{name}/secrets/{key}` (`functions:deploy`) with `{ "value": "…" }` answers
`{ "deployId": "…", "version": 8 }`.

```sh
jq -n --arg value "$STRIPE_KEY" '{value: $value}' |
  curl -fsS -X PUT "https://api.maizehost.com/v1/functions/orders-webhook/secrets/STRIPE_KEY" \
    -H "Authorization: Bearer $MAIZEHOST_TOKEN" -H "Content-Type: application/json" --data-binary @-
```

The value goes in the body from standard input, so it isn't in your shell history or the process list.

- `key`: capital letters, digits and `_`, not starting with a digit, at most 64 characters.
- `value`: at most 4 KB. A function's settings and secrets together can be at most 4 KB and count together
  towards its settings limit.
- A plain setting of the same name becomes the secret.

### Remove a secret

`DELETE /functions/{name}/secrets/{key}` (`functions:deploy`) answers `{ "deployId": "…", "version": 9 }`.

A failed set or remove leaves the live version where it was; its error names the `deployId`, like a failed deploy.

## Running

### Run a function

`POST /functions/{name}/invoke` with any JSON body, the payload (none means `{}`):

```sh
curl -fsS -X POST https://api.maizehost.com/v1/functions/orders-webhook/invoke \
  -H "Authorization: Bearer $MAIZEHOST_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"orderId": "A-1001"}'
```

```json
{
  "statusCode": 200,
  "body": "{\"ok\":true}",
  "logTail": "Checking order A-1001\nFinished in 12.5 ms, used 64 MB of 128 MB",
  "durationMs": 12.5
}
```

It runs the live version once. If your function answers in the HTTP form (`{ "statusCode": 201, "body": "…" }`),
`statusCode` and `body` are its own. Any other answer is `200` with the answer as `body`. A run that failed is
`500` with its error as `body`. The call itself answers `200` either way: look at `statusCode`.

### Read logs

`GET /functions/{name}/logs?since=15m&limit=100`

```json
{
  "lines": [
    { "at": "2026-12-05T09:41:20.114Z", "requestId": "8f5c2b1e-4d3a-4f7e-9c2d-1a2b3c4d5e6f", "level": "INFO", "message": "Checking order A-1001" },
    { "at": "2026-12-05T09:41:20.120Z", "requestId": null, "level": null, "message": "printed without a run" },
    { "at": "2026-12-05T09:41:20.127Z", "requestId": "8f5c2b1e-4d3a-4f7e-9c2d-1a2b3c4d5e6f", "level": "INFO", "message": "Finished in 12.5 ms, used 64 MB of 128 MB" }
  ],
  "next": "MTczMzM5..."
}
```

- `since`: a time (`2026-12-05T10:00:00Z`) or a span back from now (`30s`, `15m`, `1h`, `2d`). Default `15m`, or
  `24h` with `requestId`.
- `limit`: lines per answer, 1 to 1000. Default 100.
- `requestId`: only the lines of that run (letters, digits and hyphens).
- `next`: pass it back as `?next=` to carry on from where the last answer stopped. `null` when there's nothing more
  for now. To follow logs, call again with `next` every few seconds; when it's `null`, call again with `since` set to
  the last line's `at`. A `next` remembers the `requestId` it was given with.

Lines are oldest first: what your code wrote and a summary line for each run. When a line says which run wrote it and
how serious it is, they're in `requestId` and `level` (`INFO`, `WARN` or `ERROR`), and taken off the front of
`message`. Lines written with `console.log` and friends (Node.js) or the `logging` module (Python) say both; a plain
`print()` says neither, so it isn't found by `requestId`. `DEBUG` and `TRACE` lines count as `INFO`. A run that
failed, timed out or ran out of memory has an `ERROR` summary line.

### Read metrics

`GET /functions/{name}/metrics?range=24h&version=3`

```json
{
  "range": "24h",
  "version": 3,
  "step": "5m",
  "stepSeconds": 300,
  "summary": {
    "invocations": 1234, "errors": 12, "errorRate": 0.97, "throttles": 0,
    "durationP50": 12.5, "durationP95": 80.1, "durationMax": 312
  },
  "series": [
    { "at": "2026-12-05T10:10:00Z", "invocations": 4, "errors": 0, "throttles": 0, "durationP50": 11.2, "durationP95": 40.3 },
    { "at": "2026-12-05T10:15:00Z", "invocations": 0, "errors": 0, "throttles": 0, "durationP50": 0, "durationP95": 0 }
  ]
}
```

- `range`: `1h`, `24h`, `7d` or `30d`, with a point every `1m`, `5m`, `1h` or `6h` (60, 288, 168 or 120 points).
  Default `24h`. The last point is the step you're in now, still filling.
- `version`: only that version's runs. Leave it out for every run. Throttled runs never started, so with a
  `version` they're 0.
- Every step has a point, oldest first, with 0 where nothing ran. `at` is the step's start, in UTC.
- `invocations` are runs, `errors` runs that failed, `throttles` runs turned away because too many were already
  running at once. `errorRate` is errors as a percentage of runs (`0.97` means 0.97%).
- Run times are in milliseconds: half the runs took at most `durationP50`, 95 in 100 at most `durationP95`, and the
  longest `durationMax`.

Figures can take a minute or two to arrive after a run.

## APIs

An API puts routes to your functions behind one address, `https://<slug>.fn.maizehost.com`. See the
[APIs guide](apis.md) for what each setting does. APIs are addressed by their **slug**.

### List APIs

`GET /apis`

```json
{
  "apis": [
    {
      "slug": "shop",
      "name": "Shop API",
      "status": "ACTIVE",
      "url": "https://shop.fn.maizehost.com",
      "stagingUrl": "https://staging-shop.fn.maizehost.com",
      "routes": 4,
      "updatedAt": "2026-12-05T09:41:12Z"
    }
  ]
}
```

`routes` is how many routes it has. `status` is `ACTIVE` or `DISABLED`.

### Read an API

`GET /apis/{slug}`

```json
{
  "slug": "shop",
  "name": "Shop API",
  "status": "ACTIVE",
  "url": "https://shop.fn.maizehost.com",
  "stagingUrl": "https://staging-shop.fn.maizehost.com",
  "cors": { "allowOrigins": ["https://shop.example"], "allowMethods": ["GET", "POST", "PUT", "PATCH", "DELETE"],
            "allowHeaders": ["Content-Type", "Authorization", "X-Api-Key"], "exposeHeaders": [],
            "allowCredentials": false, "maxAgeSec": 600 },
  "ipAllow": ["41.58.0.0/16"],
  "ipDeny": [],
  "jwt": { "issuer": "https://login.example.com/", "audiences": ["shop"], "jwksUrl": "https://login.example.com/.well-known/jwks.json" },
  "rateLimitRps": 100,
  "routes": [
    { "method": "GET", "path": "/orders/{id}", "function": "orders-read", "target": "live", "stagingTarget": null,
      "auth": "key", "scopes": [], "rateLimitRps": null, "problem": null },
    { "method": "POST", "path": "/orders", "function": "orders-create", "target": "3", "stagingTarget": "live",
      "auth": "jwt", "scopes": ["orders:write"], "rateLimitRps": 20, "problem": null }
  ],
  "updatedAt": "2026-12-05T09:41:12Z"
}
```

- `cors` and `jwt` are `null` when they're off; `rateLimitRps` is `null` for the platform's default.
- A route's `target` and `stagingTarget` are `live` or a version number; `stagingTarget` is `null` when staging runs
  `target`.
- `problem` says what's wrong with a route that can't run, e.g. its function was deleted; otherwise `null`.

### Apply an API

`PUT /apis/{slug}` makes the API if your tenant has none by that slug, and otherwise changes it to match the body.
This is what `maizehost deploy` does for each API in `maizehost.yaml`.

```json
{
  "name": "Shop API",
  "rateLimitRps": 100,
  "cors": { "allowOrigins": ["https://shop.example"] },
  "routes": [
    { "method": "GET", "path": "/orders/{id}", "function": "orders-read", "auth": "key" },
    { "method": "POST", "path": "/orders", "function": "orders-create", "auth": "jwt", "scopes": ["orders:write"] },
    { "method": "GET", "path": "/v2/orders/{id}", "function": "orders-read", "target": 3, "stagingTarget": "live", "rateLimitRps": 20 }
  ]
}
```

| Field | Type | Notes |
|---|---|---|
| `name` | text | Up to 60 characters. Default for a new API: the slug. |
| `status` | text | `ACTIVE` or `DISABLED`. |
| `cors` | object or `null` | `{ allowOrigins, allowMethods, allowHeaders, exposeHeaders, allowCredentials, maxAgeSec }`; `null` turns CORS off. |
| `ipAllow`, `ipDeny` | list | Addresses or ranges, IPv4 or IPv6. |
| `jwt` | object or `null` | `{ issuer, audiences, jwksUrl }`; `null` turns sign-in tokens off. |
| `rateLimitRps` | number or `null` | Calls a second for the API; `null` for the platform's default. |
| `routes` | list | The **whole** set of routes (see below). |

**A field left out keeps its value; `null` clears it.** So you can send only `routes` and keep settings made in the
console.

**`routes` is the whole set.** Routes are matched by method and path: ones in both are updated, ones in the body
only are added, and the API's routes missing from the body are removed. Leave `routes` out to keep them as they are.
Each route:

| Field | Type | Notes |
|---|---|---|
| `method` | text | `GET`, `POST`, `PUT`, `PATCH`, `DELETE` or `ANY`. |
| `path` | text | `/orders/{id}`; `{name+}` takes the rest of the path, last part only. Up to 200 characters. |
| `function` | text | A function's **name** in your tenant. |
| `target` | text or number | `live` (default) or a kept version's number. |
| `stagingTarget` | text, number or `null` | What the staging address runs; `null` (default) runs `target`. |
| `auth` | text | `none` (default), `key` or `jwt` (needs the API's `jwt`). |
| `scopes` | list | For `jwt`: scopes the token must have. |
| `rateLimitRps` | number or `null` | Calls a second for this route. |

**All or nothing.** Every check runs before anything changes. If one route is wrong (an unknown function, a version
that isn't kept, a bad path), nothing changes and the answer is `400` naming the route.

The answer is `201 Created` when the API was made, `200 OK` when it was changed (or already matched):

```json
{
  "slug": "shop",
  "url": "https://shop.fn.maizehost.com",
  "stagingUrl": "https://staging-shop.fn.maizehost.com",
  "created": false,
  "changes": { "added": 1, "updated": 1, "removed": 0, "settings": true },
  "api": { "slug": "shop", "name": "Shop API", "…": "the same as Read an API" }
}
```

`changes` all zero and `false` means nothing needed doing, so applying the same body again is safe.

### Delete an API

`DELETE /apis/{slug}` answers `204 No Content`. The API goes with its routes and keys, and its addresses stop
answering. The functions behind it aren't touched.

### API keys

`GET /apis/{slug}/keys`:

```json
{
  "keys": [
    { "keyId": "5b0c…", "name": "Mobile app", "prefix": "mzk_8Hq2", "quotaPerDay": 10000, "rateLimitRps": null,
      "callsToday": 412, "createdAt": "2026-12-01T08:00:00Z", "lastUsedAt": "2026-12-05T09:40:58Z", "status": "ACTIVE" }
  ]
}
```

`POST /apis/{slug}/keys` with `{ "name": "Mobile app", "quotaPerDay": 10000, "rateLimitRps": 20 }` (`quotaPerDay` and
`rateLimitRps` optional) answers `201`:

```json
{ "keyId": "5b0c…", "name": "Mobile app", "key": "mzk_…", "prefix": "mzk_8Hq2", "quotaPerDay": 10000, "rateLimitRps": 20 }
```

`key` is in this answer only: we keep a hash. Callers send it in the `X-Api-Key` header.

`DELETE /apis/{slug}/keys/{keyId}` revokes a key and answers `204`.

### Usage

`GET /apis/{slug}/usage?from=2026-12-01&to=2026-12-05&by=route`

```json
{
  "from": "2026-12-01T00",
  "to": "2026-12-05T23",
  "by": "route",
  "totals": { "calls": 11224, "errors": 3, "throttled": 27 },
  "rows": [
    { "method": "GET", "path": "/orders/{id}", "deleted": false, "calls": 10412, "errors": 3, "throttled": 27 },
    { "method": "POST", "path": "/orders", "deleted": false, "calls": 812, "errors": 0, "throttled": 0 }
  ]
}
```

- `from`, `to`: a UTC day (`2026-12-05`) or hour (`2026-12-05T14`). Default: the last 7 days.
- `by`: `hour` (default; rows have `hour`), `route` (rows have `method` and `path`) or `key` (rows have `keyId`,
  `name`, `prefix` and `status`).
- `errors` are answers with a `5xx` status; `throttled` are `429`s.

## Alerts

An alert watches one of a function's metrics over a window and tells people when it goes wrong, and again when it's
fine. Alerts are checked every 5 minutes:

- When the metric **reaches** the threshold (value ≥ threshold), the alert goes from `OK` to `FIRING` and we tell
  people once. Nothing more is sent while it stays over.
- When it's back **under**, it goes back to `OK` and we tell them it's resolved.

| Metric | What it is | Threshold |
|---|---|---|
| `errors` | Runs that failed in the window | A whole number, 1 or more |
| `error_rate` | Failed runs as a percentage of all runs (0 when it didn't run) | More than 0, up to 100 |
| `duration_p95` | The 95th percentile run time, in milliseconds | More than 0, up to 900000 |
| `throttles` | Runs turned away for being over the function's limit | A whole number, 1 or more |

The window is 5, 15 (default) or 60 minutes. A function can have up to 10 alerts.

Who's told: the tenant owner always gets a notice in the console (and by email, as their notification settings
say); each address in `emails` gets an email; and the `webhookUrl`, if there is one, gets a signed POST.

### List alerts

`GET /functions/{name}/alerts`:

```json
{
  "alerts": [
    { "alertId": "5b0c…", "functionId": "9e1f…", "function": "orders", "name": "Checkout errors", "metric": "errors",
      "threshold": 5, "windowMin": 15, "emails": ["ops@example.com"], "webhookUrl": "https://hooks.example.com/alerts",
      "status": "ACTIVE", "state": "FIRING", "lastValue": 7, "lastFiredAt": "2026-12-06T10:05:00Z",
      "lastCheckedAt": "2026-12-06T10:10:00Z", "createdAt": "2026-12-06T09:00:00Z", "updatedAt": "2026-12-06T09:00:00Z" }
  ]
}
```

`lastValue` is the metric at the last check. The webhook's secret is never listed.

### Make an alert

`POST /functions/{name}/alerts` with:

```json
{ "metric": "errors", "threshold": 5, "windowMin": 15, "name": "Checkout errors",
  "emails": ["ops@example.com"], "webhookUrl": "https://hooks.example.com/alerts" }
```

`metric` and `threshold` are required; the rest are optional (`status` is `ACTIVE` by default, or `PAUSED`). It answers
`201` with the alert. With a webhook, the answer also has `webhookSecret` (`whsec_…`): **shown this once**. An alert
beyond the function's 10 is refused with `limit_reached`.

`webhookUrl` must be a public `https` address: not an IP address, `localhost` or an internal name. When we call it, the
name must lead to public addresses only, and redirects aren't followed.

### Change an alert

`PUT /functions/{name}/alerts/{alertId}` with only what changes; the rest stays. `"webhookUrl": null` removes the
webhook and its secret. A webhook added to an alert that had none gets a secret, and `"rotateSecret": true` makes a
new one: either is in this answer only, as `webhookSecret`. Changing the metric, threshold, window or status starts
the alert again from `OK`, without telling anyone.

### Delete an alert

`DELETE /functions/{name}/alerts/{alertId}` answers `204`. It's no longer checked.

### Test an alert

`POST /functions/{name}/alerts/{alertId}/test` sends a notice on every channel the alert has, with state `TEST`, and
answers:

```json
{ "alertId": "5b0c…", "state": "TEST", "emailsSent": 1, "ownerNotified": true,
  "webhook": { "delivered": true, "status": 200, "attempts": 1, "reason": null } }
```

`webhook` is `null` when the alert has none. The alert's state doesn't change.

### The webhook

Each alert that fires or is resolved (and each test) is a `POST` with `Content-Type: application/json`:

```json
{
  "id": "c3d4a1f0-…",
  "alert": { "id": "5b0c…", "name": "Checkout errors" },
  "function": { "id": "9e1f…", "name": "orders" },
  "metric": "errors",
  "value": 7,
  "threshold": 5,
  "window": 15,
  "state": "FIRING",
  "at": "2026-12-06T10:05:00Z"
}
```

`state` is `FIRING`, `OK` (resolved) or `TEST`; `window` is in minutes. Answer with any `2xx` status within 5 seconds.
Anything else (or no answer) is tried once more; a redirect isn't followed.

**The same notice can arrive twice.** When your first answer doesn't reach us (it was slow, or the connection
dropped), we send the notice again. `id` is the notice's own id, the same on the second try, and it's also sent as
the `X-Maizehost-Delivery` header. Keep the ids you've handled for a day or so and ignore one you've seen:

```js
if (await seen.has(body.id)) return { statusCode: 204 }; // handled already: answer 2xx, do nothing
await seen.add(body.id);
```

Each new notice (a new firing, its resolution, each test) has a new `id`.

Each POST is signed: `X-Maizehost-Signature: sha256=<hex>`, the HMAC-SHA256 of the raw body with the alert's
`webhookSecret`. Check it before you trust the body, for example in Node.js:

```js
const crypto = require("crypto");

function fromMaizehost(rawBody, header, secret) {
  const expected = "sha256=" + crypto.createHmac("sha256", secret).update(rawBody).digest("hex");
  return header && header.length === expected.length &&
    crypto.timingSafeEqual(Buffer.from(header), Buffer.from(expected));
}
```

## Templates

`GET /templates` lists the built-in function templates: hello world, webhook receiver, scheduled job and queue worker,
each for Node.js 20 and Python 3.12. The CLI has the same files inside it: `maizehost init --template <id>` writes one
into a folder, ready to deploy.

```json
{
  "templates": [
    {
      "id": "webhook-node",
      "name": "Webhook receiver (Node.js)",
      "description": "Takes POSTs from another service and answers 204. With a WEBHOOK_SECRET setting, it checks each request's signature first.",
      "runtime": "nodejs20",
      "runtimeName": "Node.js 20",
      "handler": "index.handler",
      "trigger": "http",
      "access": "public",
      "schedule": null,
      "queue": null,
      "files": ["index.js", "maizehost.yaml"]
    }
  ]
}
```

`trigger` is `http`, `schedule` (with the template's `schedule`) or `queue` (with an example `queue`:
`{ "name": "jobs", "batchSize": 10 }`).

## Queues

A queue holds messages until a function handles them; a message that keeps failing moves to the queue's holding
queue. See the [Queues guide](queues.md). Queues are addressed by their **name**.

### List queues

`GET /queues`

```json
{
  "queues": [
    {
      "name": "orders",
      "id": "4d8e…",
      "region": "…",
      "regionName": "Lagos",
      "visibilityTimeoutSec": 90,
      "retentionHours": 96,
      "maxReceives": 5,
      "fifo": false,
      "status": "ACTIVE",
      "functions": ["orders-worker"],
      "createdAt": "2026-12-06T09:41:12Z",
      "updatedAt": "2026-12-06T09:41:12Z"
    }
  ]
}
```

`functions` are the functions that run on it.

### Make a queue

`POST /queues` with `{ "name": "orders", "visibilityTimeoutSec": 90, "retentionHours": 96, "maxReceives": 5,
"region": "…" }` (all but `name` optional) → `201` and the queue, as in the list.

| Field | Range | Default |
|---|---|---|
| `name` | 1 to 64 lowercase letters, digits, `-` and `_`; unique in the tenant | |
| `visibilityTimeoutSec` | 0 to 43200: seconds a message being handled is hidden from others | 30 |
| `retentionHours` | 1 to 336: hours an unhandled message is kept | 96 |
| `maxReceives` | 1 to 50: failed tries before a message is held | 5 |
| `region` | a region from the console's list | the tenant's |

### Read a queue

`GET /queues/{name}`: the queue, plus its messages now and the last 24 hours:

```json
{ "name": "orders", "…": "…", "messages": 12, "inFlight": 3, "held": 2, "processed24h": 400, "failed24h": 7 }
```

`messages` are waiting (delayed ones too), `inFlight` are being handled, `held` are in the holding queue; each is
`null` when it couldn't be read just now. `failed24h` counts each failed try.

### Apply a queue

`PUT /queues/{name}` with any of `{ "visibilityTimeoutSec", "retentionHours", "maxReceives", "region" }`: makes the
queue when there's none by that name (`201`), otherwise sets what's sent (`200`); a setting left out keeps its value,
and `region` only counts when making it. This is what `maizehost deploy` sends for each queue under `queues:`.

```json
{ "name": "orders", "created": false, "changed": true, "queue": { "…": "…" } }
```

`created` and `changed` both `false`: it already matched. A visibility timeout shorter than the timeout of a function
on the queue is refused: "The function can run for up to 120 seconds, but the queue hands a message to someone else
after 30 seconds. Set the queue's visibility timeout to at least 120 seconds."

### Delete a queue

`DELETE /queues/{name}` → `204`. The holding queue and every message go with it. Refused (`400`) while a function
runs on it: "Detach it from orders-worker first: that function runs on this queue."

### Send messages

`POST /queues/{name}/messages` (scope `functions:invoke`), one message or up to 10:

```json
{ "body": "{\"id\": \"A-1001\"}", "delaySec": 0 }
```

```json
{ "messages": [{ "body": { "id": "A-1001" } }, { "body": "plain text", "delaySec": 30 }] }
```

→ `{ "sent": 2, "ids": ["6c1d9a3e-…", "a07f1b52-…"] }`. A `body` that isn't text is sent as its JSON text. Each
body is at most 256 KB; `delaySec` is 0 to 900. Messages are sent in order; if one is refused, the error says how
many went in before it.

### Move held messages back

`POST /queues/{name}/redrive` → `{ "name": "orders", "id": "4d8e…", "held": 2, "moving": true }`. The held messages
go back to the queue, in the background, to be handled again. Refused when none are held.

### Empty a queue

`POST /queues/{name}/purge` → `{ "name": "orders", "id": "4d8e…", "purged": true }`. Every waiting and in-flight
message is deleted (held ones stay). It can't be undone, and works once a minute at most.

## Custom domains

Serve an API or an HTTP function on a domain you own (see [Custom domains](domains.md)). Domains are addressed by
**name**, e.g. `api.example.com`.

A domain looks like this:

```json
{
  "domain": "api.example.com",
  "status": "PENDING_DNS",
  "url": "https://api.example.com",
  "api": "shop",
  "function": null,
  "records": [
    { "type": "CNAME", "name": "api.example.com", "value": "domains.fn.maizehost.com", "purpose": "points the domain at Maizehost" }
  ],
  "note": null,
  "error": null,
  "problem": null,
  "createdAt": "2026-12-06T10:00:00Z",
  "activatedAt": null,
  "checkedAt": "2026-12-06T10:05:00Z",
  "certificateExpiresAt": null
}
```

| Field | Means |
|---|---|
| `status` | `PENDING_DNS` (waiting for the domain to point at us), `ISSUING` (it does; the certificate is on its way), `ACTIVE` (serving) or `FAILED` (`error` says why). |
| `api` / `function` | What it serves: an API's slug or a function's name (the other is `null`). |
| `records` | The one DNS record to add: the domain as a CNAME to `domains.fn.maizehost.com`. |
| `note` | Set when the domain looks bare (`example.com`): use your DNS host's ALIAS, ANAME or CNAME-flattening record instead of a CNAME. |
| `certificateExpiresAt` | When its certificate (ours, from Let's Encrypt) expires. It renews by itself 30 days before, while the domain points at us. |
| `problem` | Set when the API or function it serves was deleted. |
| `checkedAt` | When we last checked. Waiting domains are checked every 5 minutes; one not pointing at us within 72 hours fails. |

### List domains

`GET /domains`: `{ "domains": [ <domain>, … ] }`, by name, failed ones too.

### Add a domain

`POST /domains` with `{ "domain": "api.example.com", "api": "shop" }` or
`{ "domain": "hooks.example.com", "function": "hook" }` (an HTTP function). Answers `201` with the domain and its record.

- The domain: up to 253 characters, without `https://`, a path or a port; not an IP address; no wildcards; not under
  `maizehost.com`. It's kept in lowercase.
- `409` `conflict` when the domain is already added, in this tenant or another.
- `400` `invalid_request` past 5 domains in the tenant, or for a function that isn't an HTTP function.

### Read a domain

`GET /domains/{domain}`: the domain, with its record.

### Remove a domain

`DELETE /domains/{domain}`: `204`. It stops answering within a minute, and the name can be added again.

## Errors

Every error has a real HTTP status and this body:

```json
{ "error": { "code": "forbidden", "message": "This token can't deploy. It needs the functions:deploy scope." } }
```

A deploy, rollback or settings change that failed after it was recorded also has `"deployId"` in `error`.

| Status | `code` | Means |
|---|---|---|
| 400 | `invalid_request` | The request was refused; `message` says why. |
| 400 | `limit_reached` | It would go over a limit, e.g. "You can have up to 50 functions." See [Limits](limits.md). |
| 401 | `unauthorized` | No token, or one that's unknown, revoked or expired. |
| 402 | `payment_required` | The tenant is paused for an unpaid invoice, or isn't set up for billing yet. |
| 403 | `forbidden` | The token doesn't have the scope this call needs, or the tenant is suspended. |
| 404 | `not_found` | No function, deploy, API or key by that name, id or slug in this tenant. |
| 409 | `conflict` | The function is busy with another change, or the tenant is still being set up. Try again shortly. |
| 429 | `rate_limited` | Too many requests with this token. Wait for the `Retry-After` seconds. |
| 500 | `internal` | Something went wrong on our side. The message has a reference you can quote to us. |

Messages are written for people: show them to your users or in your logs as they are. Branch on `code`, not on the
message text, which may change.

## Rate limits

Each token can make up to 120 requests a minute. Over that, calls answer `429` with a `Retry-After` header (seconds).

## Stability

Calls under `/v1` keep working as they are. We may add new calls, new optional fields and new fields in answers, so
ignore fields you don't know. Anything that would break a script will come as a new version of the API.
