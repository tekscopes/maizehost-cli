# Caches: managed Redis

A **cache** is a Redis server we run for you, for sessions, queues of small jobs, rate limits and anything else you
keep in memory. Each is reached at **its own address** on port 6379, always over TLS, from the addresses you allow:

```
sessions-k2p9.cache.maizehost.com:6379
```

You pick a **plan** (its memory) and pay **monthly in advance**. The **first cache in a region** also starts that
region's **connection gateway**, billed monthly and shared by all your caches there; the price shows it on its own line.

You can manage caches in the console under **Caches**, or with the CLI (`maizehost cache …`).

## Your first cache

```sh
maizehost cache plans
```

```
Redis (--version): 7.1

PLAN          MEMORY  PER MONTH
cache-micro   0.5 GB  $…
cache-small   1.4 GB  $…
cache-medium  3 GB    $…
cache-large   6.4 GB  $…
```

Create one. The CLI prints the price first and changes nothing until you add `--yes` (the prices below are only an
example):

```sh
maizehost cache create sessions --plan cache-small
```

```
sessions: Redis, cache-small · $37.38 a month
  Connection gateway (shared by your caches in this region): $25.00 a month
  Together: $62.38 a month
  Pay now: $48.29, for the rest of this month
  Next charge on 2027-01-01
✗ Nothing was changed ($62.38 a month, $48.29 now). Run again with --yes to create it.
```

```sh
maizehost cache create sessions --plan cache-small --yes
```

```
✓ Cache sessions created · PROVISIONING (setting up, up to 15 minutes) · sessions-k2p9.cache.maizehost.com
Token: 7Hq…
Copy this token now. It won't be shown again; you can make a new one later.
```

The **token** is the cache's password: it's shown **once**. Keep it in your app's secrets (e.g.
`maizehost secrets set <function> REDIS_TOKEN`).

- `--allow` says who may connect: IPv4 addresses or ranges (comma-separated), `me` (this computer's address, the
  default) or `anywhere`.
- `--region` picks where it runs (default the workspace's); `--version` the Redis version (default the newest).
- A name is 3 to 40 lowercase letters, digits or `-`, starting with a letter.

## Connecting

```sh
maizehost cache connect sessions                         # redis-cli asks for the token
echo "$REDIS_TOKEN" | maizehost cache connect sessions --token-stdin
maizehost cache connect sessions -- --scan --pattern 'session:*'   # flags after -- go to redis-cli
```

`connect` runs `redis-cli` (version 6 or later) with TLS: `redis-cli --tls --sni <host> -h <host> -p 6379`. With
`--token-stdin`, the first line of standard input is the token; it's handed to `redis-cli` for that run only and
never stored or printed. Without `redis-cli`, `connect` says how to install it (macOS: `brew install redis`; Debian
or Ubuntu: `sudo apt install redis-tools`).

Apps connect with `rediss://` (two s: TLS):

```
rediss://default:<token>@sessions-k2p9.cache.maizehost.com:6379
```

`maizehost cache show sessions` prints the address, the port and the allowed IPs.

## Changing a cache

```sh
maizehost cache allow sessions me              # add this computer's address
maizehost cache allow sessions 203.0.113.0/24  # add a range
maizehost cache allow sessions 203.0.113.7 --remove
maizehost cache plan sessions --plan cache-medium        # prints the price of the change
maizehost cache plan sessions --plan cache-medium --yes
maizehost cache token sessions --yes           # a new token, printed once
```

- A bigger plan is charged now for the rest of the month; a smaller one applies now, for free.
- After `token`, the old token stops working within about 10 minutes: update your apps.
- An empty allowed list lets any address try to connect (with the token). `show` warns you when it's open.

## Deleting

```sh
maizehost cache delete sessions --yes                       # keeps a final snapshot
maizehost cache delete sessions --no-final-snapshot --yes   # its data is gone for good
```

## Statuses

| Status | Means |
|---|---|
| `AWAITING_PAYMENT` | Waiting for the first payment. |
| `PROVISIONING` | Being set up, up to 15 minutes. |
| `AVAILABLE` | Ready. |
| `MODIFYING` | Applying a change (still usable). |
| `PAUSED` | An unpaid invoice: connections are refused until it's paid. |

## Scopes

| Commands | Scope |
|---|---|
| `cache list`, `plans`, `show`, `connect` | `caches:read` |
| `cache create`, `allow`, `plan`, `token`, `delete` | `caches:write` (and `caches:read`) |
