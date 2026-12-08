# Storage: drives of files

A **drive** keeps files for your workspace: uploads from your apps, backups, downloads for your customers. You pick
how much storage the workspace has (in GB) and pay per GB a month; **5 GB are free** for every workspace. Each month
you can download as much as your size for free.

You can manage drives in the console under **Storage**, or with the CLI (`maizehost storage …`).

When storage is full, uploads stop and downloads keep working. Choose a bigger size in the console under
**Storage → Usage & plan**.

## Your first drive

```sh
maizehost storage create shop
```

```
✓ Drive shop created · ACTIVE
```

A drive's name is 3 to 63 lowercase letters, digits or `-`, unique in the workspace. A workspace's very first drive
can take a few minutes to set up (`PROVISIONING`); uploads work once `maizehost storage drives` shows it `ACTIVE`.

## Paths

A file in a drive is `<drive>/<key>`, e.g. `shop/photos/a.jpg`. A **folder** is a key ending in `/`, e.g.
`shop/photos/`. Commands that take a drive take its name or its id.

## Uploading

```sh
maizehost storage cp report.pdf shop/docs/        # → docs/report.pdf
maizehost storage cp report.pdf shop/latest.pdf   # → latest.pdf
maizehost storage cp -r site shop/                # → site/index.html, site/css/app.css, …
maizehost storage cp -r site shop/www             # → www/index.html, www/css/app.css, …
```

- A path that is empty or ends in `/` keeps the file's (or folder's) own name; any other path is the new name.
- `cp` uploads when the first path is a file or folder on your computer, and downloads otherwise.
- Files are read from disk as they're sent, never all at once, so any size works (up to 5 TB a file).
- Files over 100 MB go up **in parts, 4 at a time**; a part that fails is tried again up to 3 times.
- **Ctrl-C** stops an upload, and the parts already sent are thrown away.
- Progress shows on the terminal (not in pipelines or with `--json`).
- An upload that doesn't fit in the space left is refused before anything is sent.

## Downloading

```sh
maizehost storage cp shop/docs/report.pdf .            # → ./report.pdf
maizehost storage cp shop/docs/report.pdf copy.pdf     # → ./copy.pdf
maizehost storage cp shop/backups/db.sql.gz - | gunzip  # to standard output
```

Downloads are written to disk as they arrive. A download that stops leaves nothing behind under the file's name.

## Listing, moving and deleting

```sh
maizehost storage ls shop                     # the top of the drive
maizehost storage ls shop/photos/ --search 2026
maizehost storage mkdir shop/invoices/
maizehost storage mv shop/photos/a.jpg shop/archive/   # → archive/a.jpg
maizehost storage mv shop/photos/ shop/pictures/       # a whole folder
maizehost storage rm shop/archive/a.jpg --yes
maizehost storage rm -r shop/archive/ --yes            # a folder and everything in it
```

```
NAME    SIZE    MODIFIED
2026/   -       -
a.jpg   2.1 MB  2026-12-08T10:00:00Z
```

- `mv` works inside one drive, and refuses to overwrite a file that's already there.
- `rm` deletes for good, and needs `--yes`. Deleting works even when storage is full, since it frees space.

## Share links

A share link lets anyone download one file without signing in, for 1 hour to 7 days:

```sh
maizehost storage share shop/docs/report.pdf --hours 72
```

```
✓ Share link for shop/docs/report.pdf (id 5b1e…)
https://upload.maizehost.com/v1/storage/s/…
Anyone with this link can download the file until 2026-12-11T10:00:00Z. Copy it now: it can't be shown again.
```

```sh
maizehost storage shares shop                    # every link in the drive, active ones first
maizehost storage shares shop/docs/report.pdf    # the links to one file
maizehost storage unshare 5b1e…                  # turn a link off (within a minute)
```

## Usage

```sh
maizehost storage usage
```

```
Storage: 1.2 GB of 5 GB (24%), 5 GB of it free
Downloads this month (2026-12): 300 MB of 5 GB free
Files: 412

DRIVE  REGION  STATUS  USED    FILES
shop   lagos   ACTIVE  1.2 GB  412
```

## Deleting a drive

```sh
maizehost storage delete shop --yes          # only when it's empty
maizehost storage delete shop --force --yes  # with every file in it
```

A drive with files is refused (with how many) unless you add `--force`. Its files are then deleted in the
background.

## Statuses

| Status | Means |
|---|---|
| `ACTIVE` | Ready. |
| `PROVISIONING` | Being set up: uploads are refused until it's `ACTIVE`. |
| `READ_ONLY` | Uploads are paused (storage full or an unpaid invoice). Downloads and deleting still work. |
| `SUSPENDED` | Nothing works until the invoice is paid. |
| `DELETING` | Its files are being deleted. |

## Scopes

| Commands | Scope |
|---|---|
| `storage drives`, `ls`, `cp` (download), `shares`, `usage` | `storage:read` |
| `storage create`, `delete`, `cp` (upload), `rm`, `mv`, `mkdir`, `share`, `unshare` | `storage:write` |
