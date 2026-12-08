# Databases: managed PostgreSQL and MySQL

A **managed database** is a PostgreSQL (16, 17) or MySQL (8.0, 8.4) server we run for you: backed up every day,
restorable to any minute of the last 7 days, and reached at **its own address**, always over SSL:

```
shop-x7k2.db.maizehost.com:5432   (PostgreSQL)
shop-x7k2.db.maizehost.com:3306   (MySQL)
```

You pick a **plan** (vCPU and memory) and a **disk** in GB (20 GB or more), and pay **monthly in advance**, like
servers. Only the addresses you allow can connect.

You can manage databases in the console under **Databases**, with the CLI (`maizehost db …`), or describe them in
`maizehost.yaml` so `maizehost deploy` creates them.

## Your first database

See the plans and their prices:

```sh
maizehost db plans
```

```
PostgreSQL (--engine postgres): 17, 16
MySQL (--engine mysql): 8.4, 8.0

PLAN       VCPU  MEMORY  PER MONTH
db-micro   2     1 GB    $…         burstable CPU, for development and small apps
db-small   2     2 GB    $…         burstable CPU, for development and small apps
db-medium  2     4 GB    $…         burstable CPU, for development and small apps
…

Disk: 20 to … GB, $… per GB a month.
```

Create one. The CLI prints the price first and changes nothing until you add `--yes` (the prices below are only
an example):

```sh
maizehost db create shop --engine postgres --plan db-small --disk 20
```

```
shop: PostgreSQL, db-small, 20 GB · $37.00 a month (plan $34.00 + disk $3.00)
  Pay now: $27.50, for the rest of this month
  Next charge on 2027-01-01
✗ Nothing was changed ($37.00 a month, $27.50 now). Run again with --yes to create it.
```

```sh
maizehost db create shop --engine postgres --plan db-small --disk 20 --yes
```

```
✓ Database shop created · PROVISIONING (setting up, up to 15 minutes) · shop-x7k2.db.maizehost.com
Password for dbadmin: 9fK…
Copy this password now. It won't be shown again; you can reset it later.
```

**Copy the password then**: it's never shown again, and we don't keep it anywhere you can read it. If you lose it,
`maizehost db reset-password shop --yes` makes a new one.

When your workspace needs to pay first, the answer gives a payment link instead, and the database is built once you
pay (`AWAITING_PAYMENT` until then). The first database in a new workspace can take a few extra minutes while your
cloud is set up: the CLI waits and tries again by itself.

| Flag | What it does |
|---|---|
| `--engine postgres\|mysql` | The engine. Required. |
| `--plan <code>` | A plan from `maizehost db plans`. Required. |
| `--version <v>` | `17` or `16` for PostgreSQL, `8.4` or `8.0` for MySQL. Default the newest. |
| `--disk <GB>` | 20 GB or more. Default 20. |
| `--auto-grow`, `--max-disk <GB>` | Let the disk grow by itself when nearly full, up to the ceiling (twice the disk by default). It's billed from when it grows. |
| `--region <code>` | Where to create it. Default the workspace's. |
| `--allow <list>` | Who may connect: IPv4 addresses or ranges, comma-separated; `me` (this computer's address, the default); or `anywhere`. |
| `--yes` | Create it. |

## Connecting

```sh
maizehost db show shop
```

```
Name                 shop
Engine               PostgreSQL 17
Plan                 db-small (2 vCPU, 2 GB)
Disk                 20 GB
Status               AVAILABLE
Host                 shop-x7k2.db.maizehost.com
Port                 5432
Database             defaultdb
User                 dbadmin
SSL                  required
Allowed IPs          198.51.100.4
Backups              daily, kept 7 days
Deletion protection  on

Connect: psql "host=shop-x7k2.db.maizehost.com port=5432 dbname=defaultdb user=dbadmin sslmode=require"
     or: maizehost db connect shop
```

**`maizehost db connect shop`** opens `psql` (PostgreSQL) or `mysql` (MySQL) on that database, with SSL required.
The client asks for the password itself. To give it without typing, put it on the first line of standard input with
`--password-stdin`: it goes to the client for this one run (in its environment) and is never stored or printed.
Anything after `--` goes to the client:

```sh
printf '%s\n' "$DB_PASSWORD" | maizehost db connect shop --password-stdin -- -c "select count(*) from orders"
maizehost db connect shop --user reader --database reports
```

From your app, use the address, port, database and user from `db show`, with SSL on:

```
postgresql://dbadmin:<password>@shop-x7k2.db.maizehost.com:5432/defaultdb?sslmode=require
mysql://dbadmin:<password>@shop-x7k2.db.maizehost.com:3306/defaultdb?ssl-mode=REQUIRED
```

`maizehost db show shop --json` gives ready connection strings for psql, a URL, Node, Python, Laravel, Prisma and
Django, each with a `<password>` placeholder.

Good to know:

- **PostgreSQL** needs a client from version 14 or later (2021 on). Every current driver is fine.
- **The `mysql` command-line tool** needs version 8.1 or later, with `--ssl-mode=REQUIRED --tls-sni-servername=<host>`
  (`db connect` adds both). The MariaDB `mysql` tool doesn't have these flags: use the MySQL one. App drivers (Node,
  Python, PHP, Go, Java) work as usual with SSL on.
- If someone changes the admin password with SQL, connections fail until you reset it here.

## Who may connect

Only the addresses on the database's **allowed IPs** list can connect. An empty list means any address may try
(the password still guards it).

```sh
maizehost db allow shop me                       # add this computer's address
maizehost db allow shop 203.0.113.0/24           # add a range
maizehost db allow shop 203.0.113.0/24 --remove  # take it off
```

Changes take effect within a minute. Adding an address to an empty list closes the database to every other address:
the CLI says so.

## Backups and restores

- **Daily backups** run by themselves and are kept 7 days (1 to 35, in the console). You can restore to any minute
  in that window.
- **Snapshots** are kept until you delete them:

```sh
maizehost db snapshot shop --name "before launch"
maizehost db snapshots shop
```

```
SNAPSHOT  NAME           KIND    STATUS     SIZE   CREATED
snap-1    before launch  MANUAL  AVAILABLE  20 GB  2026-12-08T09:30:00Z
```

`maizehost db snapshots` with no database lists every snapshot, including the **final snapshots** of deleted
databases, so you can bring one back.

A restore always makes a **new** database, billed as a new one, with the same admin user and password as the one it
came from. Like create, it shows the price and needs `--yes`:

```sh
maizehost db restore snap-1 --name shop-copy --yes                                   # from a snapshot
maizehost db restore --from shop --at 2026-12-08T09:30:00Z --name shop-copy --yes    # as it was at a time
```

`--plan` and `--disk` set the new database's size; by default it's the source's.

Backups up to the size of the disk are free; beyond that they're billed per GB-month, after the month.

## Changing the size

```sh
maizehost db resize shop --plan db-medium --disk 40 --yes
```

It prints the price of the change first (bigger now, prorated for the rest of the month; smaller from next month)
and changes nothing without `--yes`. The disk only grows, by at least 10%. **Changing the plan restarts the database:
a minute or two of downtime.** `--auto-grow` / `--no-auto-grow` and `--max-disk` change auto-grow.

## Users and SQL

The admin user (`dbadmin`) is made with the database. Add others with their own password and role:

```sh
maizehost db users create shop reader --role read-only --databases defaultdb
maizehost db users list shop
maizehost db users password shop reader --yes
maizehost db users delete shop reader --yes
```

`read-only` can read the databases it's given; `read-write` can change them and their tables. A new user's
password is shown once.

Run one statement and see the rows (at most 1,000, for at most 30 seconds), as the admin:

```sh
maizehost db query shop "select id, total from orders order by id desc limit 5"
maizehost db query shop "update orders set status = 'paid' where id = 42" --write
```

Queries are read-only unless you add `--write`. `--database` picks another database on the same server, and
`--file` reads the SQL from a file.

These commands arrive with our next update; until then the CLI says they aren't available yet, and the console has
them.

## In `maizehost.yaml`

Describe the databases your app needs, and `maizehost deploy` creates the ones your workspace doesn't have yet,
before anything else:

```yaml
function: shop-api
# … the function …

databases:
  shop:                         # the name: 3 to 40 lowercase letters, digits or -, starting with a letter
    engine: postgres            # postgres or mysql (required)
    version: "17"               # default the newest
    plan: db-small              # required: maizehost db plans
    disk: 20                    # GB, 20 or more (default 20)
    autoGrow: true
    maxDisk: 100
    allowedIps: [me, 203.0.113.0/24]
```

`deploy` prints each new database's price and **creates nothing without `--yes`** (in a pipeline, add `--yes`).
It never changes or deletes a database that's already there: use `maizehost db resize` and `maizehost db delete`.
It doesn't print the admin password either, because pipeline output is often kept: get one with
`maizehost db reset-password shop --yes` on your own computer. Every key is in the
[`maizehost.yaml` reference](maizehost-yaml.md#databases).

## Deleting

```sh
maizehost db delete shop --yes
```

A final snapshot is kept, so you can restore it later (`--no-final-snapshot` skips it, and then the data is gone for
good). A database with **deletion protection** on (the default) is refused: turn it off in the console's Settings
tab first.

## What the statuses mean

| Status | What it means |
|---|---|
| `AVAILABLE` | Ready. |
| `AWAITING_PAYMENT` | Waiting for payment; built once paid. |
| `PROVISIONING` | Being set up, up to 15 minutes. |
| `MODIFYING` | Applying a change. |
| `BACKING_UP` | Taking a backup; still usable. |
| `RESTORING` | Being restored. |
| `STOPPED` | Stopped. Stopped for an unpaid invoice: pay to start it again. |
| `PAUSED` | Connections are refused because of an unpaid invoice. Paying restores access straight away. |
| `SUSPENDED` | Suspended. |
| `DELETING` | Being deleted. |
| `FAILED` | Something went wrong; `db show` says what. |

Every command takes `--json`, which prints the API's answer as it is.
