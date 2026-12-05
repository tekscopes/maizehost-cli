# Deploy with curl

Use these when you can't install the CLI: any shell, any CI system. All you need is `curl`, `zip` and, for the
two-call example, `jq` to read the answers.

Before you start:

- **Make an access token** in the console: **Settings → Access tokens**, with the **functions:deploy** scope.
- **Keep it in an environment variable**, from your CI system's secret store. Don't paste it into scripts.

```sh
export MAIZEHOST_TOKEN=mzh_...        # from your secret store
API=https://api.maizehost.com/v1
NAME=orders-webhook                   # your function's name: letters, digits, - or _
```

Zip your code so the handler file sits at the top of the zip (not inside a folder):

```sh
cd dist && zip -qr ../build.zip . && cd ..
```

There are two ways to deploy. Both make the function if it doesn't exist yet, or give it a new version if it does.

| | One call | Two calls |
|---|---|---|
| Zip size | up to 5 MB | up to 100 MB (your workspace's code limit) |
| How | the zip and the settings in one multipart request | get an upload link, upload the zip, then deploy |

## One call (zips up to 5 MB)

Send the zip in the `code` part and the settings as JSON in the `settings` part:

```sh
curl -fsS -X POST "$API/functions/$NAME/deploy" \
  -H "Authorization: Bearer $MAIZEHOST_TOKEN" \
  -H "X-Maizehost-Client: ci" \
  -F "code=@build.zip;type=application/zip" \
  --form-string 'settings={"runtime": "Node.js 20", "handler": "index.handler", "access": "public", "commit": "'"$(git rev-parse HEAD)"'", "message": "Deployed with curl"}'
```

You can also keep the settings in a file and send it as a part: `-F "settings=@settings.json;type=application/json"`.

The answer is `201 Created` when the function was made, or `200 OK` when it was changed:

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

## Two calls (any size up to your code limit)

**1. Get an upload link.** For a function that doesn't exist yet, you can say which region it will be in (a region
from the console's list). Leave the body out to use your workspace's default region.

```sh
UPLOAD=$(curl -fsS -X POST "$API/functions/$NAME/uploads" \
  -H "Authorization: Bearer $MAIZEHOST_TOKEN")
echo "$UPLOAD"
```

```json
{
  "uploadId": "b7a3c9e2-5d41-4f0e-9c8a-61f2d3e4a5b6",
  "uploadUrl": "https://upload.maizehost.com/v1/code/b7a3c9e2-5d41-4f0e-9c8a-61f2d3e4a5b6?token=…",
  "maxBytes": 104857600,
  "expiresAt": "2026-12-05T10:15:00Z"
}
```

The link works for 15 minutes and takes a zip of at most `maxBytes` bytes.

**2. PUT the zip to `uploadUrl`.** No token is needed here: the link carries its own.

```sh
curl -fsS -X PUT "$(echo "$UPLOAD" | jq -r .uploadUrl)" \
  -H "Content-Type: application/zip" \
  --data-binary @build.zip
```

**3. Deploy with the `uploadId`.**

```sh
curl -fsS -X POST "$API/functions/$NAME/deploy" \
  -H "Authorization: Bearer $MAIZEHOST_TOKEN" \
  -H "Content-Type: application/json" \
  -H "X-Maizehost-Client: ci" \
  -d '{
    "uploadId": "'"$(echo "$UPLOAD" | jq -r .uploadId)"'",
    "runtime": "Node.js 20",
    "handler": "index.handler",
    "memoryMb": 256,
    "timeoutSec": 30,
    "access": "public",
    "env": { "NODE_ENV": "production" },
    "commit": "'"$(git rev-parse HEAD)"'",
    "message": "Deployed with curl"
  }'
```

The answer is the same as for one call.

## A scheduled function

Send `"trigger": "schedule"` and a `schedule` instead of `access`:

```json
{
  "uploadId": "…",
  "runtime": "Python 3.12",
  "handler": "main.handler",
  "trigger": "schedule",
  "schedule": { "every": 5, "unit": "minutes" }
}
```

A schedule is one of:

- `{ "every": 5, "unit": "minutes" }` (`minutes`, `hours` or `days`)
- `{ "daily": "09:00", "timezone": "Africa/Lagos" }` (timezone defaults to UTC)
- `{ "cron": "0 9 * * 1-5" }` (5 fields, in UTC)

## The settings you can send

| Field | Example | Notes |
|---|---|---|
| `runtime` | `"Node.js 20"` | Our name from the runtime list. Needed to make a function. |
| `handler` | `"index.handler"` | Needed to make a function. |
| `memoryMb` | `256` | Memory in MB. Or `size`: a function size's code from the console's list. |
| `timeoutSec` | `30` | Seconds. |
| `env` | `{"NODE_ENV": "production"}` | All the function's settings (environment variables). Leave it out to keep them. |
| `trigger` | `"http"` | `http` (default) or `schedule`. Can't be changed later. |
| `access` | `"public"` | For `http`: `public`, or `private` (the default: callers need an API key). Can't be changed later. |
| `schedule` | `{"every": 5, "unit": "minutes"}` | For `schedule`. |
| `region` | | Only used when the function is made. |
| `commit` | `"9fceb02"` | Up to 64 characters, no spaces. |
| `message` | `"Fix totals"` | Up to 200 characters. |
| `uploadId` | | Two calls only: from step 1. Leave it out of the one-call `settings`. |

To make a new function you need the code, `runtime` and `handler`. To change one, send only what changes.

## Safe to repeat

If you send the commit that is already live and nothing else changes, no new version is made. The answer has
`"unchanged": true` and the live version.

## When it fails

Errors come back with a real HTTP status and a body like this:

```json
{ "error": { "code": "forbidden", "message": "This token can't deploy. It needs the functions:deploy scope." } }
```

A deploy that failed after it started also names its `deployId`. The version that was live stays live.

`curl -fsS` makes curl exit with an error on these, which fails your CI step. To see the message as well, use
`curl -sS --fail-with-body` (curl 7.76 or newer).

## Apply an API

An [API](../docs/apis.md) puts routes to your functions behind one address, `https://<slug>.fn.maizehost.com`.
`PUT` the API you want; it's made if your workspace has none by that slug, and changed to match otherwise. This
needs the **functions:deploy** scope.

```sh
SLUG=shop
curl -sS --fail-with-body -X PUT "$API/apis/$SLUG" \
  -H "Authorization: Bearer $MAIZEHOST_TOKEN" \
  -H "Content-Type: application/json" \
  -H "X-Maizehost-Client: ci" \
  -d '{
    "name": "Shop API",
    "cors": { "allowOrigins": ["https://shop.example"] },
    "routes": [
      { "method": "GET",  "path": "/orders/{id}", "function": "orders-read",   "auth": "key" },
      { "method": "POST", "path": "/orders",      "function": "orders-create", "auth": "none" },
      { "method": "GET",  "path": "/health",      "function": "orders-read" }
    ]
  }'
```

- `routes` is the **whole** set: routes the API has that aren't in the body are removed.
- A setting you leave out (`name`, `cors`, `ipAllow`, `ipDeny`, `jwt`, `rateLimitRps`) keeps its value; `null`
  clears it.
- Everything is checked first: one bad route and nothing changes (`400`, naming the route).

The answer is `201 Created` when the API was made, `200 OK` otherwise:

```json
{
  "slug": "shop",
  "url": "https://shop.fn.maizehost.com",
  "stagingUrl": "https://staging-shop.fn.maizehost.com",
  "created": true,
  "changes": { "added": 3, "updated": 0, "removed": 0, "settings": true },
  "api": { "slug": "shop", "…": "the API as GET /apis/shop gives it" }
}
```

Sending the same body again answers `200` with all `changes` zero and `false`, so it's safe to run on every build.

To make an API key for `auth: key` routes (shown once, so store it straight away):

```sh
curl -fsS -X POST "$API/apis/$SLUG/keys" \
  -H "Authorization: Bearer $MAIZEHOST_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"name": "Mobile app", "quotaPerDay": 10000}' | jq -r .key
```

## Check a deploy

```sh
curl -fsS "$API/deploys/3c1e5f0a-9a57-4c55-8f3e-2b0f1d6c7e11" \
  -H "Authorization: Bearer $MAIZEHOST_TOKEN"
```

This needs the `functions:read` scope. `status` is `LIVE` (its version is live now), `SUPERSEDED` (another version is
live now) or `FAILED`.

See [the API reference](../docs/api.md) for every call.
