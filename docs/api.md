# The MaizeHost API (v1)

The CLI and the GitHub Action use this API. You can call it yourself from any language or script.

- **Address:** `https://api.maizehost.com/v1`
- **Full description (OpenAPI 3.1):** [`https://api.maizehost.com/v1/openapi.json`](https://api.maizehost.com/v1/openapi.json).
  No token needed. Load it into your API tool or generate a client from it.
- **Format:** JSON in and out, with real HTTP statuses.

Functions are addressed by **name** within your workspace. The token says which workspace, so there's nothing else to
send.

## Authentication

Send a workspace access token in the `Authorization` header:

```
Authorization: Bearer mzh_...
```

Make tokens in the console under **Settings → Access tokens**:

- A token is `mzh_` followed by 40 letters and digits. It's shown **once**, when you make it; we keep only a hash.
- Give it a name, the scopes it needs, and an expiry: 30, 90 or 365 days, or never.
- A workspace can have up to 20 working tokens. Revoke ones you no longer use.
- The console shows when each token was last used.
- A token acts as the person who made it, in the workspace it was made in. It stops working if it's revoked, if it
  expires, or if that person is no longer a member of the workspace (or can no longer do that there).

### Scopes

| Scope | Calls |
|---|---|
| `functions:read` | `GET /functions`, `GET /functions/{name}`, `GET /functions/{name}/versions`, `GET /deploys/{deployId}` |
| `functions:deploy` | `POST /functions/{name}/uploads`, `POST /functions/{name}/deploy`, `POST /functions/{name}/rollback`, `PUT /functions/{name}/env`, `DELETE /functions/{name}` |
| `functions:invoke` | `POST /functions/{name}/invoke` |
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
      "runtime": "Node.js 20",
      "url": "https://fn.maizehost.com/0f8d4b3e-b40d-4ce1-bb9d-5cb841cfbe07",
      "access": "public",
      "liveVersion": 7,
      "status": "ACTIVE",
      "updatedAt": "2026-12-05T09:41:12Z"
    }
  ]
}
```

- `url` is the function's address. A scheduled function has none (`null`). A private one needs an API key in the
  `X-Api-Key` header.
- `access` is `public` or `private` for an HTTP function, `null` for a scheduled one.
- `status` is, for example, `ACTIVE`, `PENDING`, `PAUSED` (the workspace has an unpaid invoice) or `FAILED`.

### Read a function

`GET /functions/{name}`

The list's fields, plus `handler`, `memoryMb`, `timeoutSec`, `trigger` (`http` or `schedule`), `schedule` (with a
plain description, e.g. "Every 5 minutes"), `region`, `regionName` and `envKeys`: the names of its settings, never
their values.

### Delete a function

`DELETE /functions/{name}` answers `204 No Content`. The function goes with all its versions, its schedule and its
API keys. This can't be undone.

## Deploying

A deploy **makes** the function when your workspace has none by that name, and **changes** it when it has. Every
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

`PUT` the zip to `uploadUrl` before `expiresAt` (15 minutes). It takes at most `maxBytes`, your workspace's code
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
| `env` | object | All the settings (environment variables) as names and text values. Leave it out to keep them. |
| `trigger` | text | `http` (default) or `schedule`. Can't be changed once made. |
| `access` | text | For `http`: `public`, or `private` (default; callers need an API key). Can't be changed once made. |
| `schedule` | object | `{ "every": 5, "unit": "minutes" }`, `{ "daily": "09:00", "timezone": "Africa/Lagos" }` or `{ "cron": "0 9 * * 1-5" }` (UTC). |
| `region` | text | Only used when making the function. |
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
  "url": "https://fn.maizehost.com/0f8d4b3e-b40d-4ce1-bb9d-5cb841cfbe07",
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
`source`, `message`, `commit`, `deployedBy` (`userId`, `name`) and `createdAt`.

### Roll back

`POST /functions/{name}/rollback` with `{ "version": 6, "message": "Back to 6" }` (`message` optional) answers
`{ "deployId": "…", "version": 6, "status": "LIVE" }`. No new version is made. See [Versions](versions.md).

### Replace the settings

`PUT /functions/{name}/env` with `{ "env": { "NODE_ENV": "production" }, "message": "…", "commit": "…" }`
(`message` and `commit` optional) answers `{ "deployId": "…", "version": 8 }`.

The settings become exactly `env`, as a new version. `{ "env": {} }` removes them all.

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
    { "at": "2026-12-05T09:41:20.114Z", "message": "Checking order A-1001" },
    { "at": "2026-12-05T09:41:20.127Z", "message": "Finished in 12.5 ms, used 64 MB of 128 MB" }
  ],
  "next": "MTczMzM5..."
}
```

- `since`: a time (`2026-12-05T10:00:00Z`) or a span back from now (`30s`, `15m`, `1h`, `2d`). Default `15m`.
- `limit`: lines per answer, 1 to 1000. Default 100.
- `next`: pass it back as `?next=` to carry on from where the last answer stopped. `null` when there's nothing more
  for now. To follow logs, call again with `next` every few seconds.

Lines are oldest first: what your code wrote, as written, and a summary line for each run.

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
| 402 | `payment_required` | The workspace is paused for an unpaid invoice, or isn't set up for billing yet. |
| 403 | `forbidden` | The token doesn't have the scope this call needs, or the workspace is suspended. |
| 404 | `not_found` | No function (or deploy) by that name or id in this workspace. |
| 409 | `conflict` | The function is busy with another change, or the workspace is still being set up. Try again shortly. |
| 429 | `rate_limited` | Too many requests with this token. Wait for the `Retry-After` seconds. |
| 500 | `internal` | Something went wrong on our side. The message has a reference you can quote to us. |

Messages are written for people: show them to your users or in your logs as they are. Branch on `code`, not on the
message text, which may change.

## Rate limits

Each token can make up to 120 requests a minute. Over that, calls answer `429` with a `Retry-After` header (seconds).

## Stability

Calls under `/v1` keep working as they are. We may add new calls, new optional fields and new fields in answers, so
ignore fields you don't know. Anything that would break a script will come as a new version of the API.
