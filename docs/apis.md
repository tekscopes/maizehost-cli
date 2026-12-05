# APIs: one address for many functions

An **API** puts several functions behind one address of your own, **`https://<slug>.fn.maizehost.com`**, with
routes, API keys with daily quotas, sign-in tokens (JWT), CORS, IP address lists, rate limits, a staging address and
usage figures.

```
https://shop.fn.maizehost.com/orders/A-1001   →  GET  /orders/{id}  →  orders-read
https://shop.fn.maizehost.com/orders          →  POST /orders       →  orders-create
https://shop.fn.maizehost.com/health          →  GET  /health       →  orders-read
```

You describe an API in your repository, next to your function, under `apis:` in `maizehost.yaml`. `maizehost deploy`
deploys the function, then makes each API match the file. You can also manage APIs in the console.

## Your first API

```yaml
function: orders-read
runtime: nodejs20
handler: index.handler

apis:
  shop:                                   # the address: https://shop.fn.maizehost.com
    name: Shop API
    routes:
      "GET /orders/{id}": {}              # runs this file's function
      "POST /orders": { function: orders-create }
```

```sh
maizehost deploy
```

```
Packing 2 files (1.2 KB)
✓ orders-read version 3 is live · https://fn.maizehost.com/0f8d4b3e-b40d-4ce1-bb9d-5cb841cfbe07
✓ API shop made · https://shop.fn.maizehost.com · 2 routes added, settings changed
```

```sh
curl https://shop.fn.maizehost.com/orders/A-1001
```

The first deploy makes the API. Later deploys change it to match the file, and say what changed:

```
✓ API shop · https://shop.fn.maizehost.com · 1 route added, 1 updated
✓ API shop unchanged
```

Every key of `apis:` is in the [`maizehost.yaml` reference](maizehost-yaml.md#apis).

## The address (slug)

The key under `apis:` is the API's address, its **slug**: `shop` gives `https://shop.fn.maizehost.com`.

- 3 to 40 characters: lowercase letters, digits and hyphens, starting with a letter. No `--`, and not ending with `-`.
- It can't start with `staging-` (that's for [the staging address](#staging)), and some words are kept for us:
  `www`, `api`, `app`, `admin`, `console`, `docs`, `status`, `mail`, `fn`, `staging`, `test`, `internal`,
  `maizehost`.
- Slugs are unique across MaizeHost. If yours is taken, the deploy says so; pick another.
- The slug can't be changed once the API is made. To move to a new address, add the new API, move your callers over,
  then take the old one out of the file and delete it with `maizehost apis delete <slug> --yes`.

## Routes

A route is `"<METHOD> <path>"` and the function that answers it:

```yaml
    routes:
      "GET /orders/{id}": { auth: key }
      "POST /orders": { function: orders-create, auth: jwt, scopes: [orders:write] }
      "GET /files/{path+}": { function: files }
      "ANY /legacy/{path+}": { function: legacy }
      "GET /health": {}
```

- **Methods:** `GET`, `POST`, `PUT`, `PATCH`, `DELETE`, or `ANY`.
- **Paths** start with `/`. Each part is plain text (letters, digits and `. _ ~ -`) or a whole `{name}`, which matches
  one part of the request's path. `{name+}` matches the rest of the path, slashes and all, so it can only be the last
  part. `/` alone is the root.
- **Which route wins:** plain text beats `{name}`, which beats `{name+}`; a route with the request's method beats
  `ANY`. `/orders/{id}` and `/orders/{orderId}` are the same route, so only one of them can be in the file.
- A path that matches no route answers `404` "No route matches GET /x."; a path whose routes take other methods
  answers `405`, with an `Allow` header.
- **The function** is a function in the same workspace, by name. Leave it out to use the file's own `function`. Any
  function works, whatever its own access setting: callers reach it through the API's rules, not its own address.
- **`routes` is the whole set.** Each deploy makes the API's routes exactly the file's: routes in the file and not
  in the API are added, routes in both are updated, and routes in the API but not in the file are **removed**.
  `routes: {}` removes them all.
- A route's settings are exactly what the file says: a setting you leave out of a route takes its default (`auth:
  none`, `target: live`, no staging target, no scopes, no rate limit of its own).

## Who can call a route: `auth`

| `auth` | Callers send | Refused with |
|---|---|---|
| `none` (default) | nothing | |
| `key` | an API key in the `X-Api-Key` header | `401` or `403` without a working key of this API, `429` "This key has used its quota for today." |
| `jwt` | a sign-in token: `Authorization: Bearer <token>` | `401` "This API needs a valid sign-in token.", `403` "This token can't call this route." |

### API keys

```sh
maizehost apis keys create shop --name "Mobile app" --quota-per-day 10000 --rate-limit 20
```

The key (`mzk_…`) is printed **once**, alone on its own line, so you can capture it:

```sh
KEY=$(maizehost apis keys create shop --name ci)
curl -H "X-Api-Key: $KEY" https://shop.fn.maizehost.com/orders/A-1001
```

We keep only a hash of it. If you lose it, revoke it and make another.

- `--quota-per-day`: calls the key may make each day (UTC). Over it, calls answer `429` until midnight UTC.
- `--rate-limit`: calls a second the key may make.
- `maizehost apis keys shop` lists the keys with their calls today and when they were last used (never the key
  itself). `maizehost apis keys revoke shop <keyId>` stops one working.

Keys belong to the API, not to a route: one key works on every `auth: key` route of its API.

### Sign-in tokens (JWT)

If your users sign in with an identity provider that issues JSON Web Tokens, the API can check their tokens for you:

```yaml
  shop:
    jwt:
      issuer: https://login.example.com/
      audiences: [shop]
      jwksUrl: https://login.example.com/.well-known/jwks.json
    routes:
      "POST /orders": { function: orders-create, auth: jwt, scopes: [orders:write] }
```

For each `auth: jwt` call, the token's signature is checked against the issuer's keys at `jwksUrl` (RS256 or ES256),
then its issuer (`iss`), audience (`aud`, any of `audiences`), and its expiry and start time (`exp`, `nbf`, with 60
seconds' leeway). With `scopes`, the token must have each of them, in its `scope` (space-separated) or `scp` (a list)
claim.

Your function gets the token's claims (see [What your function receives](#what-your-function-receives)); the token
itself isn't passed on.

## CORS

To call the API from web pages on other sites, list the sites:

```yaml
    cors:
      allowOrigins: [https://shop.example, http://localhost:3000]
      allowCredentials: true
```

The API answers browsers' preflight (`OPTIONS`) requests itself, and adds the CORS headers to answers to the origins
you allow. The full form:

| Key | Default | What it is |
|---|---|---|
| `allowOrigins` | (required) | `https://host` (with a port if needed), `http://localhost:port`, or `*` alone for any site. |
| `allowMethods` | `GET, POST, PUT, PATCH, DELETE` | From `GET`, `POST`, `PUT`, `PATCH`, `DELETE`, `HEAD`, `OPTIONS`. |
| `allowHeaders` | `Content-Type, Authorization, X-Api-Key` | Request headers pages may send; `*` for any. |
| `exposeHeaders` | none | Answer headers pages may read. |
| `allowCredentials` | `false` | Let pages send cookies and sign-in headers. Not with `*`. |
| `maxAgeSec` | `600` | How long browsers may remember a preflight answer, up to 86400. |

`cors: null` turns CORS off.

## IP address lists

```yaml
    ipAllow: [41.58.0.0/16, 197.210.0.0/16]   # only these may call
    ipDeny: [203.0.113.7]                     # never these
```

Addresses or ranges, IPv4 or IPv6. With `ipAllow`, only callers from those addresses get through; `ipDeny` refuses
its addresses whatever `ipAllow` says. Refused calls answer `403` "Your address isn't allowed to call this API."
`ipAllow: null` (or `[]`) lets everyone through again.

## Rate limits

`rateLimit` on the API, and on a route, is the most calls a second it takes. Without one, the API takes up to 50 calls
a second. The most you can set is 1000. Keys have their own (`--rate-limit`). Over any of them, calls answer `429`
"Too many requests. Try again shortly."

```yaml
  shop:
    rateLimit: 200
    routes:
      "POST /orders": { function: orders-create, rateLimit: 20 }
```

## Versions: `target`

A route runs the function's **live** version unless you pin it to a kept version:

```yaml
      "GET /v1/orders/{id}": { target: 6 }      # always version 6, whatever is live
      "GET /v2/orders/{id}": {}                 # the live version
```

The version must be one the function keeps (see [Versions](versions.md)). A pinned route stays on its version when you
deploy new code, so pin only what must not change, and move it on when you're ready.

## Staging

Every API also answers at **`https://staging-<slug>.fn.maizehost.com`**: the same routes, keys and rules, but each
route runs its `staging` target when it has one, and its normal target otherwise.

```yaml
      "GET /orders/{id}": { target: 6, staging: live }
```

Here, `https://shop.fn.maizehost.com/orders/1` runs version 6 and `https://staging-shop.fn.maizehost.com/orders/1` runs
the live version. Try a new version on staging, then move `target` on when it's good. Your function can tell which
address it was called on from `requestContext.stage`.

## What your function receives

Your function gets the same event as when it's called at its own address, plus:

| Field | Example | What it is |
|---|---|---|
| `routeKey` | `"GET /orders/{id}"` | The route that matched. |
| `pathParameters` | `{ "id": "A-1001" }` | The `{name}` parts of the path. `{path+}` gives the rest of the path under `path`. |
| `rawPath` | `"/orders/A-1001"` | The request's whole path. |
| `requestContext.stage` | `"$default"` or `"staging"` | Which address was called. |
| `requestContext.authorizer.jwt.claims` | `{ "sub": "user-1", … }` | For `auth: jwt`: the token's claims. |
| `requestContext.authorizer.jwt.scopes` | `["orders:write"]` | For `auth: jwt`: the token's scopes. |

The `X-Api-Key` header, and the `Authorization` header of `auth: jwt` routes, are not passed on.

Your function answers in the usual form (`{ "statusCode": 200, "headers": {…}, "body": "…" }`).

## Settings you leave out

`name`, `rateLimit`, `cors`, `ipAllow`, `ipDeny` and `jwt` work like this in the file:

- **Left out:** the API keeps what it has. So you can set CORS in the console and leave `cors` out of the file.
- **Given:** the API gets exactly that.
- **`null`:** the API's setting is cleared (`cors: null` turns CORS off).

`routes` is different: it's always the whole set (see [Routes](#routes)).

## Checking before you deploy

```sh
maizehost deploy --dry-run
```

checks the `apis:` block (slugs, route keys, methods, paths, settings) and prints what each API would be, without
changing anything:

```
API shop · 3 routes (the whole set: routes not listed are removed)
  GET   /orders/{id}     orders-read    live              key               -
  POST  /orders          orders-create  live              jwt orders:write  -
  GET   /v2/orders/{id}  orders-read    3 (staging live)  none              20/s
  sets: name, rateLimit, cors
  keeps as they are: ipAllow, ipDeny, jwt
```

The deploy itself checks everything for an API before it changes anything: if one route is wrong (say, its function
doesn't exist), the deploy stops with `✗ API shop: …`, and that API stays as it was.

## Deploying only the function, or only the APIs

```sh
maizehost deploy --only function
maizehost deploy --only apis
```

A `maizehost.yaml` can also hold **only** `apis:`, with no function. Then every route must name its `function`. This
suits a repository (or a folder) that describes the API over functions deployed from elsewhere:

```yaml
apis:
  shop:
    routes:
      "GET /orders/{id}": { function: orders-read }
      "POST /orders": { function: orders-create }
```

When the file lists several APIs, they're applied in the file's order. The first that's refused stops the deploy;
the message says which APIs were applied before it.

## Usage

```sh
maizehost apis usage shop                       # the last 7 days, by hour
maizehost apis usage shop --by route
maizehost apis usage shop --by key --from 2026-12-01 --to 2026-12-05
```

Calls, errors (answers with a `5xx` status) and throttled calls (`429`), counted per hour, route and key. Times are
UTC: `--from` and `--to` take a day (`2026-12-05`) or an hour (`2026-12-05T14`). The figures are up to a minute or
so behind.

## Billing

API calls are billed **per million calls**, on top of the functions they run (which are billed as usual). The price is
in the console's price list. A workspace with an unpaid invoice has its APIs paused: calls answer `402` until the
invoice is paid.

## Disabling and deleting

You can disable an API in the console: its addresses answer `404` "There's no API here." until you enable it again.

```sh
maizehost apis delete shop --yes
```

deletes the API with its routes and keys. Its addresses stop answering. The functions behind it aren't touched. Take
it out of `maizehost.yaml` too, or the next deploy makes it again.

## Limits

| Limit | Standard |
|---|---|
| APIs per workspace | 20 |
| Routes per API | 100 |
| Keys per API | 50 |
| Rate limit when none is set | 50 calls a second |
| Highest rate limit you can set | 1000 calls a second |
| Path | 200 characters |
| API name | 60 characters |

Ask us if you need more. See also [Limits](limits.md).

## Tokens and scopes

The CLI's `apis` commands, and the deploy of `apis:`, use your access token's existing scopes: `functions:read` to
read APIs, keys and usage, and `functions:deploy` to apply, delete, and make or revoke keys. See
[the API](api.md#apis).
