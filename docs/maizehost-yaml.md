# maizehost.yaml reference

`maizehost.yaml` describes one function: its name, how it runs and which files are its code. It can also describe
[APIs](#apis) that put functions behind one address, and the [queues](#queues) your code sends messages to. Keep it in your repository, next to the code.
`maizehost deploy` and the GitHub Action read it.

`maizehost init` writes one with comments. A full example:

```yaml
function: orders-webhook        # the function's name in your tenant
runtime: nodejs20               # or "Node.js 20"
handler: index.handler
size: small                     # or memory: 256 (not both)
timeout: 30                     # seconds
architecture: arm               # or x86 (the default)
trigger:
  http: { public: true }
env:
  NODE_ENV: production
  LOG_LEVEL: info
secrets: [STRIPE_KEY]           # names only: set the value with maizehost secrets set
include: [dist/**, package.json, node_modules/**]
exclude: ["*.zip", .env*]
```

## The keys

| Key | Required | Example | What it is |
|---|---|---|---|
| [`function`](#function) | unless the file has only `apis`, `queues`, `databases` and `containers` | `orders-webhook` | The function's name. |
| [`runtime`](#runtime) | first deploy | `nodejs20` | The language and version it runs on. |
| [`handler`](#handler) | first deploy | `index.handler` | The code it calls on each request or run. |
| [`size`](#size-and-memory) | no | `small` | A size from the list. Sets the memory. |
| [`memory`](#size-and-memory) | no | `256` | Memory in MB, instead of a size. |
| [`timeout`](#timeout) | no | `30` | Seconds a run may take. |
| [`architecture`](#architecture) | no | `arm` | The processor: `x86` (the default) or `arm`, about 20% cheaper. |
| [`region`](#region) | no | | Where the function runs. First deploy only. |
| [`network`](#network) | no | `{ name: main, subnets: private }` | One of your private networks to join; `null` leaves it. |
| [`trigger`](#trigger) | no | `http: { public: true }` | What runs it: HTTP requests, a schedule or a queue's messages. |
| [`env`](#env) | no | `NODE_ENV: production` | Its settings (environment variables). |
| [`secrets`](#secrets) | no | `[STRIPE_KEY, DB_URL]` | The secrets it needs, by name. Values never go in the file. |
| [`include`](#include-and-exclude) | no | `[dist/**, package.json]` | The files that make up the code. |
| [`exclude`](#include-and-exclude) | no | `[.env*]` | Files to leave out. |
| [`apis`](#apis) | no | `shop: { routes: … }` | APIs: one address, with routes to functions. |
| [`queues`](#queues) | no | `orders: { maxReceives: 5 }` | Queues, made or changed before the function. |
| [`databases`](#databases) | no | `shop: { engine: postgres, plan: db-small }` | Managed databases, created first when missing (with `--yes`). |
| [`containers`](#containers) | no | `- { name: web, image: …, port: 8080, size: small }` | Containers: created when missing (with `--yes`), else updated. Never deleted. |

"First deploy" means the key is needed to **make** the function. After that, leave a key out to keep what the
function has, or change it to change the function.

Unknown keys are an error, so a typo doesn't go unnoticed. Errors name the line:

```
✗ maizehost.yaml line 4: timeout must be a number of seconds
```

### `function`

The function's name in your tenant: 1 to 64 letters, digits, hyphens (`-`) or underscores (`_`).

The name is how the CLI and the API find the function. If the tenant has no function by this name, the first
deploy makes it. If it has one, the deploy changes it. Renaming in the file means a **new** function.

### `runtime`

Our id or our name, from this list (your tenant may offer fewer):

| id | name |
|---|---|
| `nodejs20` | Node.js 20 |
| `nodejs18` | Node.js 18 |
| `python3.12` | Python 3.12 |
| `python3.11` | Python 3.11 |
| `python3.10` | Python 3.10 |
| `python3.9` | Python 3.9 |
| `java21` | Java 21 |
| `java17` | Java 17 |
| `java11` | Java 11 |
| `dotnet8` | .NET 8 |
| `dotnet6` | .NET 6 |
| `ruby3.3` | Ruby 3.3 |
| `ruby3.2` | Ruby 3.2 |

Both forms work: `runtime: nodejs20` or `runtime: "Node.js 20"`. Quote a name that has spaces.

### `handler`

The function your code exports, as `<file>.<function>`, with the file path from the top of the zip and no
extension:

| Runtime | File | Handler |
|---|---|---|
| Node.js | `index.js` with `exports.handler = async (event) => …` | `index.handler` |
| Node.js | `dist/server.js` with `exports.main = …` | `dist/server.main` |
| Python | `main.py` with `def handler(event, context):` | `main.handler` |
| Ruby | `app.rb` with `def handler(event:, context:)` | `app.handler` |

### `size` and `memory`

Give one of them, not both. Without either, a new function gets 128 MB.

| `size` | Memory |
|---|---|
| `tiny` | 128 MB |
| `small` | 256 MB |
| `medium` | 512 MB |
| `large` | 1 GB |
| `x-large` | 2 GB |

These are the standard sizes; the console's size list shows the ones your tenant offers. Or set the memory
directly in MB:

```yaml
memory: 768
```

More memory also means more CPU, so a function that does heavy work often finishes faster with more. The most a
function can have is 3008 MB unless your tenant's limit says otherwise (see [Limits](limits.md)).

### `timeout`

How many seconds one run may take before it's stopped. A whole number. A new function gets 30 seconds. The most is
300 seconds unless your tenant's limit says otherwise.

### `architecture`

The processor the function runs on: `x86` (the default) or `arm`. Run time on `arm` costs about 20% less than on
`x86`; requests cost the same. Most Node.js and Python code runs on either without changes. Code with compiled parts
(native modules, binary packages) must be built for the processor it runs on.

Changing it on a function that exists deploys its code again with the change, as a new version, so the code you deploy
must be built for the new processor. `maizehost functions show` and `maizehost versions` show what each runs on.
Leave it out to keep what the function has (`x86` for a new one).

### `region`

Where a new function runs: a region's code from the console's region list. Leave it out to use your tenant's
default region.

The region is only used when the function is **made**. Changing it later has no effect. To move a function, delete
it and deploy it again.

### `network`

```yaml
network:
  name: main          # one of your networks, in the function's region
  subnets: private    # private (the default), public, or a list of the network's subnet ids
```

Puts the function in one of your private networks, so it can reach your servers, databases and apps there by their
private addresses. Leave `network` out to keep what the function has; `network: null` takes it out of the network.
See [Private networks](#private-networks).

## Private networks

A function normally runs outside your networks: it reaches the internet, but not your servers' private addresses. To
reach them, have it join the network they're in:

```yaml
function: orders-api
runtime: nodejs20
handler: index.handler
network: { name: main, subnets: private }
```

- **Which network.** One of your tenant's networks (Networks in the console), by name, in the same region as
  the function. Two networks with the same name? Use the API with the network's id instead.
- **Which subnets.** `private` puts the function in every private subnet of the network, `public` in every public
  one, or list the subnets' ids: `subnets: [6f1c…, 9a2e…]`. Two or more subnets in different zones keep it running if
  one zone has trouble.
- **Its firewall.** The function gets a firewall group of its own in the network: it can reach anything, and nothing
  can reach it (nothing needs to: it's started by its trigger). For your servers to accept it, allow the network's
  address range (or the function's subnets) in their security groups. With the API you can give the function your
  own security groups instead (`securityGroupIds`).
- **The internet.** From inside a network, a function reaches the internet only through the network's **internet
  gateway**, and only from private subnets. Without one it reaches your servers but not the internet, and
  `maizehost functions show` and the console say so:

  > This function can reach your servers but not the internet. Add an internet gateway to the network to change that.

  The internet gateway is priced by the hour and by the data that goes through it; turn it on for the network in
  the console. Functions in public subnets never reach the internet, gateway or not.
- **Versions.** Joining a network, moving to other subnets and leaving are each a new
  [version](versions.md), like any other settings change. A rollback runs the older version in the network it was
  made with; the function's details keep showing the network it was last deployed with until you deploy again.
- **Deleting.** A network or subnet that a function is in can't be deleted. Take the function out first
  (`network: null` and deploy) or delete it. After a function leaves, its place in the network can take some minutes
  to be cleared up, so deleting the network straight away may need a second try.
- **Leaving.** `network: null` and deploy. Its own firewall group goes with it.

### `trigger`

What runs the function. Give exactly one of these.

**A public address.** Anyone with the address can call it:

```yaml
trigger:
  http: { public: true }
```

**A private address.** Callers must send an API key in the `X-Api-Key` header. Make keys in the console: open the
function, then **API keys**.

```yaml
trigger:
  http: { apiKey: true }
```

Both give the function its own address, like `https://7k3x9p2mqa.fn.maizehost.com`: its `shortId` (10 lowercase
letters and digits, starting with a digit) in front of `fn.maizehost.com`. It never changes. Any path and query after
it reach your function: `https://7k3x9p2mqa.fn.maizehost.com/orders?status=paid`.

**A schedule.** The function runs on a timer and has no address. Give one of:

```yaml
trigger:
  schedule: { every: 5, unit: minutes }            # minutes, hours or days
```

```yaml
trigger:
  schedule: { daily: "09:00", timezone: Africa/Lagos }   # timezone defaults to UTC
```

```yaml
trigger:
  schedule: { cron: "0 9 * * MON-FRI" }            # 5 fields, in UTC
```

- `every` runs at most once a minute and at least once a year.
- `daily` takes `HH:MM` (24-hour) and a time zone name like `Africa/Lagos` or `Europe/London`. The time is turned
  into UTC on the day you deploy. In a zone whose clocks change, the run stays at that UTC time all year, so it moves
  by an hour against local clocks when they change.
- `cron` is standard 5-field cron in UTC: minute, hour, day of month, month, day of week. Names (`MON`, `JAN`),
  ranges (`1-5`), lists (`1,3,5`) and steps (`*/15`) work, but not steps in the day of week. Set either the day of
  month or the day of week to `*`, not both to something else.

**A queue's messages.** The function has no address; it's run with batches of messages from a queue (see
[Queues](queues.md)):

```yaml
trigger:
  queue: { name: orders, batchSize: 10, maxWaitSec: 0 }
```

```yaml
trigger:
  queue: orders                                    # the same, with the defaults
```

- `name` is the queue's name. It must exist when the function is deployed: list it under [`queues`](#queues) (made
  first) or make it before. It's in the function's region.
- `batchSize` (1 to 10, default 10) is the most messages one run gets; `maxWaitSec` (0 to 20, default 0) is how long
  to wait to fill a batch.
- The queue's visibility timeout must be at least the function's `timeout`.

If you leave `trigger` out, a new function is an HTTP function with a **private** address.

You can change a schedule, or a queue function's queue, `batchSize` and `maxWaitSec`, at any time. You **can't**
change a function from HTTP to schedule or queue (or back), or from public to private (or back), once it's made. To
do that, delete the function and deploy it again.

### `env`

The function's settings (environment variables), as names and values:

```yaml
env:
  NODE_ENV: production
  PAYMENTS_URL: https://pay.example.com
  RETRIES: "3"
```

- When `env` is in the file, it **replaces** all the function's settings: a name you take out of the file is removed
  from the function.
- Leave `env` out to keep the settings the function has (for example ones you set in the console).
- A function can have up to 50 settings unless your tenant's limit says otherwise.
- Values are text. Quote numbers and `true`/`false` if you want them kept exactly as written.

Every change to `env` makes a new version.

**Don't put passwords or keys in `maizehost.yaml`**: it's in your repository. Make them [secrets](#secrets) instead.
`env` replaces the plain settings only: the function's secrets are always kept. A name can't be both: a secret's name
in `env` is refused.

### `secrets`

The names of the secrets the function needs. A **secret** is a setting whose value is never shown again: the function
reads it like any other setting (for example `process.env.STRIPE_KEY`), but no answer, version, log or output of the
CLI holds its value. The file holds names only:

```yaml
secrets: [STRIPE_KEY, DB_URL]
```

Set each value once, from your machine or your pipeline's secret store (it's never an argument, so it stays out of
your shell history):

```sh
printf '%s' "$STRIPE_KEY" | maizehost secrets set orders-webhook STRIPE_KEY
```

- Before it changes anything, `maizehost deploy` checks each name is set on the function, and stops at the first one
  that isn't: `✗ STRIPE_KEY isn't set. Run: maizehost secrets set orders-webhook STRIPE_KEY`.
- A function that doesn't exist yet can't hold secrets. Its first deploy goes ahead and lists the secrets still to
  set (`secretsToSet` with `--json`); set them, and the next deploy checks them.
- `--dry-run` checks the names but doesn't ask whether they're set.
- Names: capital letters, digits and `_`, not starting with a digit, at most 64 characters. Values: at most 4 KB.
  A function's settings and secrets together can be at most 4 KB, and count together towards its 50 settings.
- Setting or deleting a secret makes a new version, shown in the deploy history as "secret STRIPE_KEY set" or
  "secret STRIPE_KEY removed" (never the value). After a rollback, the next change keeps today's secrets (see [Versions](versions.md)).
- A secret's value of 4 characters or more is shown as `****` in a test run's answer and in the logs.

See [Secrets](cli.md#maizehost-secrets) in the CLI reference.

### `include` and `exclude`

Which files from the folder go into the code zip. Both are lists of patterns, relative to the folder that holds
`maizehost.yaml`:

- `*` matches within one folder level: `*.js`
- `**` matches any number of folders: `dist/**`
- A plain folder or file name: `package.json`. A folder name takes everything in it.

Patterns start at the folder that holds `maizehost.yaml`, so `*.zip` only matches zips in that folder, not in the
folders below it. To match at any depth, start with `**/`: `**/*.zip`.

Without `include`, everything in the folder goes in. `exclude` takes files out of what `include` picked.

Always left out: `.git/`, `.maizehost/` and the config file itself.

```yaml
include: [dist/**, package.json, node_modules/**]
exclude: ["**/*.test.js", "*.zip", .env*]
```

Quote patterns that start with `*`. In YAML, a value starting with `*` means something else.

Run `maizehost deploy --dry-run` to see how many files go in and how big the zip is, without deploying. It writes the
zip to `.maizehost/build.zip` so you can look inside.

The same files always give the same zip, so you can compare builds.

### `apis`

APIs that put functions behind one address, `https://<slug>.fn.maizehost.com`. `maizehost deploy` deploys the
function first, then makes each API match the file, in the file's order. The guide is [APIs](apis.md).

```yaml
function: orders-read
# … the function as above …
apis:
  shop:                                  # the API's slug: https://shop.fn.maizehost.com (made if it doesn't exist)
    name: Shop API                       # optional (default: the slug)
    rateLimit: 100                       # calls a second for the whole API (optional)
    cors: { allowOrigins: [https://shop.example], allowCredentials: false }
    ipAllow: [41.58.0.0/16]              # optional; ipDeny likewise
    jwt: { issuer: https://login.example.com/, audiences: [shop], jwksUrl: https://login.example.com/.well-known/jwks.json }
    routes:                              # the whole set of the API's routes
      "GET /orders/{id}": { auth: key }                       # function defaults to this file's function
      "POST /orders": { function: orders-create, auth: jwt, scopes: [orders:write] }
      "GET /health": {}                                       # open, this file's function
      "GET /v2/orders/{id}": { target: 3, staging: live, rateLimit: 20 }
```

Each key under `apis` is an API's **slug**: 3 to 40 lowercase letters, digits and hyphens, starting with a letter,
no `--`, not ending with `-`, not starting with `staging-`, and not one of the words we keep (see
[the guide](apis.md#the-address-slug)). List as many APIs as you like.

An API's keys:

| Key | Example | What it is |
|---|---|---|
| `routes` | see below | **Required.** The API's whole set of routes. `routes: {}` for none. |
| `name` | `Shop API` | Up to 60 characters. Default: the slug. |
| `rateLimit` | `100` | Calls a second for the whole API. Default: the platform's (50). |
| `cors` | `{ allowOrigins: [https://shop.example] }` | CORS: `allowOrigins` (required), `allowMethods`, `allowHeaders`, `exposeHeaders`, `allowCredentials`, `maxAgeSec`. See [CORS](apis.md#cors). |
| `ipAllow` | `[41.58.0.0/16]` | Only these addresses or ranges (IPv4 or IPv6) may call. |
| `ipDeny` | `[203.0.113.7]` | These may never call. |
| `jwt` | `{ issuer, audiences, jwksUrl }` | How sign-in tokens are checked, for `auth: jwt` routes. All three are required; the addresses are `https://`. |

**Left out keeps, `null` clears.** Leave `name`, `rateLimit`, `cors`, `ipAllow`, `ipDeny` or `jwt` out of the file and
the API keeps what it has (for example a setting made in the console). Give it and the API gets exactly that. Write
`null` to clear it: `cors: null` turns CORS off.

**Routes.** Each route's key is `"<METHOD> <path>"`:

- the method is `GET`, `POST`, `PUT`, `PATCH`, `DELETE` or `ANY`;
- the path starts with `/`, and each part is plain text (letters, digits and `. _ ~ -`) or a whole `{name}`;
  `{name+}` takes the rest of the path and can only be the last part. Up to 200 characters.

Quote the key if you like (`"GET /orders/{id}":`); it's needed only if the path holds characters YAML treats
specially. A route's settings:

| Key | Default | What it is |
|---|---|---|
| `function` | this file's `function` | The function that answers, by name, in the same tenant. **Required** when the file has no `function`. |
| `auth` | `none` | `none`, `key` (an API key in `X-Api-Key`) or `jwt` (a sign-in token; needs the API's `jwt`). |
| `scopes` | none | With `auth: jwt`: scopes the token must have, e.g. `[orders:write]`. |
| `target` | `live` | Which version runs: `live` or a kept version's number, e.g. `3`. |
| `staging` | none | Which version runs at the staging address (`live` or a number). Without it, staging runs `target`. |
| `rateLimit` | none | Calls a second for this route. |

`routes` is always the whole set: routes not in the file are removed from the API, and each route is exactly what the
file says (a setting left out of a route takes its default). `{}` (or nothing) after a route's key means all the
defaults.

**A file of only APIs.** A `maizehost.yaml` may have `apis:` and no `function:`. Then it describes no function (no
`runtime`, `handler`, `trigger` and so on, and nothing is packed), and every route must name its `function`:

```yaml
apis:
  shop:
    routes:
      "GET /orders/{id}": { function: orders-read }
      "POST /orders": { function: orders-create }
```

Problems are named by their line, like everything else in the file:

```
✗ maizehost.yaml line 12: apis.shop.routes: "GTE /orders": the method must be one of GET, POST, PUT, PATCH, DELETE, ANY (did you mean GET?)
✗ maizehost.yaml line 14: unknown key apis.shop.routes."GET /health".rateLimt (did you mean apis.shop.routes."GET /health".rateLimit?)
```

`maizehost deploy --dry-run` checks the block and prints what each API would be, without changing anything.

### `queues`

Queues the tenant should have. `maizehost deploy` makes each one that doesn't exist, and changes each one that
does to match the file, **before** the function, in the file's order. The guide is [Queues](queues.md).

```yaml
function: orders-worker
# … the function as above …
trigger:
  queue: { name: orders }

queues:
  orders:                       # the queue's name: 1 to 64 lowercase letters, digits, - or _
    visibilityTimeout: 90       # seconds a message being handled is hidden (0 to 43200, default 30)
    retentionHours: 96          # hours an unhandled message is kept (1 to 336, default 96)
    maxReceives: 5              # failed tries before a message is held (1 to 50, default 5)
  audit: {}                     # the defaults
```

- A setting left out keeps the queue's value (a new queue gets the default).
- Leaving a queue out of the file doesn't delete it. Delete it with `maizehost queues delete <name> --yes`.
- A new queue is made in the file's `region`, or the tenant's.
- A file may have only `queues:` (and `apis:`), with no function.
- `maizehost deploy --only queues` applies only the queues; `--dry-run` prints what each would be.

### `databases`

Managed PostgreSQL and MySQL databases the tenant should have. `maizehost deploy` creates each one that doesn't
exist yet, **before anything else**, in the file's order. It prints each one's monthly price first and creates
nothing without `--yes` (add it in a pipeline). The guide is [Databases](databases.md).

```yaml
databases:
  shop:                         # the name: 3 to 40 lowercase letters, digits or -, starting with a letter
    engine: postgres            # postgres or mysql (required)
    version: "17"               # postgres 17 or 16, mysql 8.4 or 8.0 (default the newest)
    plan: db-small              # required: a plan from maizehost db plans
    disk: 20                    # GB, 20 or more (default 20)
    autoGrow: true              # let the disk grow by itself when nearly full
    maxDisk: 100                # ...up to this many GB (default twice the disk)
    region: <code>              # where to create it (default the file's region, else the tenant's)
    allowedIps: [me, 203.0.113.0/24]   # who may connect; left out or [] means any address
```

- `allowedIps` takes IPv4 addresses and ranges, and `me`: the address `deploy` runs from. In a pipeline that's the
  runner's address, which usually changes from run to run: list your own addresses instead.
- An existing database is **never changed or deleted** by `deploy`, even when the file says otherwise (it says so).
  Use `maizehost db resize` and `maizehost db delete`.
- `deploy` never prints a database's password. Get one with `maizehost db reset-password <name> --yes` on your own
  computer. A password never goes in the file.
- A file may have only `databases:` (with `apis:` and `queues:`), with no function.
- `maizehost deploy --only databases` creates only the databases; `--dry-run` prints what each would be, without
  calling the API.

### `containers`

Apps that run from an image, as one or more copies of a size. `maizehost deploy` creates each one that's missing
(after the databases), printing its price first and creating nothing without `--yes`, and changes the image, copies
and settings of each one that's there. It never deletes a container. The guide is [Containers](containers.md).

```yaml
containers:
  - name: web                   # 2 to 40 lowercase letters, digits or -, starting with a letter
    image: ghcr.io/acme/web:1.4 # required: a public image to run
    port: 8080                  # required: the port the app listens on
    size: small                 # a size from maizehost containers sizes (or cpu: 0.5 and memory: 1024 (MB), not both)
    copies: 2                   # how many copies run, 0 to 20 (left out: kept; 1 for a new one)
    env: { LOG_LEVEL: info }    # settings, with their values
    secrets: [DATABASE_URL]     # names only: deploy reads each value from its own environment
    region: <code>              # where to create it (default the file's region, else the tenant's)
```

- `secrets:` are never values. In a pipeline, give each one to the deploy step as an environment variable from the
  pipeline's secrets. `deploy` stops before changing anything when one isn't set, and never prints a value.
- When `env:` or `secrets:` is given, they're **all** the container's settings: a name the container has that the
  file doesn't is removed. Leave both out to keep the settings it has.
- The size, port and region are used when the container is created. `deploy` doesn't change them on an existing one
  (it says so when the file differs).
- Images must be public for now; private images and our own registry are coming later.
- The same list can be written by name, like `databases:`: `containers: { web: { image: …, port: 8080, size: small } }`.
- A file may have only `containers:`, with no function. `maizehost deploy --only containers` deploys only them.

## More than one function

Use one folder and one `maizehost.yaml` per function, and deploy each from its folder:

```
functions/
  orders-webhook/
    maizehost.yaml
    index.js
  nightly-report/
    maizehost.yaml
    main.py
```

```sh
(cd functions/orders-webhook && maizehost deploy)
(cd functions/nightly-report && maizehost deploy)
```

Or keep several config files in one folder and pick one with `-f`:

```sh
maizehost deploy -f maizehost.staging.yaml
```
