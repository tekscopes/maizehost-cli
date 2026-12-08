# Containers: run your app from an image

A **container** runs your app from an image you've already built: a web app, an API, a worker. You pick a **size**
(its CPU and memory) and how many **copies** run side by side, and we run them for you.

For now, images must be **public**: anyone can pull them from Docker Hub, GitHub's registry or another registry.
Private images, and our own registry, are coming later.

A running container is **billed by the hour, for each copy**, plus its **public address**, billed once per container.
`maizehost containers sizes` lists the prices.

You can manage containers in the console under **Containers**, or with the CLI (`maizehost containers …`;
`maizehost container` is the same command).

## Your first container

```sh
maizehost containers sizes
```

```
SIZE    NAME    CPU              MEMORY  PER HOUR  PER MONTH
small   Small   0.25 CPU  512 MB  $…        $…
medium  Medium  0.5 CPU   1 GB    $…        $…

Prices are for one copy, billed by the hour while it runs.
Each container's public address adds $… a month ($… an hour).
```

Deploy one. The CLI prints the size and price first and changes nothing until you add `--yes` (the prices below are
only an example):

```sh
maizehost containers deploy web --image ghcr.io/acme/web:1.4 --port 8080 --size small --copies 2
```

```
web: ghcr.io/acme/web:1.4 · small (0.25 CPU, 512 MB) × 2 copies · about $18.26 a month ($0.01 an hour a copy, while it runs)
  Public address: $3.65 a month
  Together: about $21.91 a month
✗ Nothing was changed (about $21.91 a month). Run again with --yes to deploy it.
```

```sh
maizehost containers deploy web --image ghcr.io/acme/web:1.4 --port 8080 --size small --copies 2 --yes --wait
```

`--wait` waits until every copy is running (or it fails), for up to 10 minutes:

```
✓ web deployed · 2 of 2 running
```

- `--port` is the port your app listens on inside the container.
- `--size` is a code from `maizehost containers sizes`. Or give `--cpu` (CPUs: 0.25, 0.5, 1, 2 or 4) and `--memory`
  (MB) as the list shows them.
- `--copies` is how many copies run, 1 to 20 (default 1). Requests are shared between them.
- `--region` picks where it runs (default your workspace's).
- If a container with that name is already there, `deploy` changes nothing and tells you to use `update`.

## Settings

Give your app its settings (environment variables) with `--env NAME=value` (again for more) or `--env-file .env`
(lines of `NAME=value`; `#` comments; `--env` wins over the file):

```sh
maizehost containers deploy web … --env LOG_LEVEL=info --env-file prod.env --yes
```

Values are sent to the container and **never printed**: `maizehost containers show` lists the settings' names only.
Change them later with `update`; it adds or changes the ones you give and keeps the others:

```sh
maizehost containers update web --env LOG_LEVEL=debug
maizehost containers update web --unset-env OLD_FLAG
```

## Change, scale, restart

```sh
maizehost containers update web --image ghcr.io/acme/web:1.5 --wait   # a new version
maizehost containers scale web --copies 4                              # more copies (0 pauses it, still kept)
maizehost containers restart web                                       # fresh copies of the same image
maizehost containers show web
```

```
Name      web
Status    RUNNING
Copies    2 of 2 running
Image     ghcr.io/acme/web:1.5
Size      small (0.25 CPU, 512 MB)
Port      8080
Settings  DATABASE_URL, LOG_LEVEL
```

A change starts new copies and stops the old ones once the new ones are up. `update`, `scale` and `restart` take
`--wait`; for `scale --copies 0` it waits until the container is `PAUSED`.

The status is one of `PROVISIONING`, `RUNNING`, `UPDATING`, `UNHEALTHY` (copies aren't answering their checks),
`FAILED`, `PAUSED` (0 copies), `STOPPING`, `STOPPED` or `UNKNOWN`. `--wait` ends with exit code 1 on `FAILED` or
`STOPPED`, and keeps waiting through the others.

## Logs

```sh
maizehost containers logs web --since 1h
maizehost containers logs web --search ERROR
maizehost containers logs web --follow       # new lines every 3 seconds, until Ctrl-C
```

`--since` is a time (`2026-12-08T10:00:00Z`) or a span back from now (`30s`, `15m`, `1h`, `2d`). Lines from every copy
come together, oldest first.

## In `maizehost.yaml`

List containers under `containers:` and `maizehost deploy` makes the workspace match:

```yaml
containers:
  - name: web
    image: ghcr.io/acme/web:1.4
    port: 8080
    size: small
    copies: 2
    env: { LOG_LEVEL: info }
    secrets: [DATABASE_URL]
```

- A container that's missing is **created**: `deploy` prints its price first and creates nothing without `--yes`.
- A container that's there gets the file's **image**, **copies** and **settings** when they differ. Its size and port
  stay as they are (`deploy` says so when the file differs).
- `deploy` **never deletes** a container. One the workspace has that isn't in the file is left alone, with a hint.
- `secrets:` are **names only**. `deploy` reads each value from the environment of the machine it runs on (in a
  pipeline, from the pipeline's secrets) and stops before changing anything when one isn't set.
- When the file gives `env:` or `secrets:`, those are all the container's settings: a name the container has that
  the file doesn't is removed.
- `maizehost deploy --only containers` deploys only the containers; `--dry-run` prints what each would be, with the
  settings' names and never their values.
- `maizehost init --template container` writes a starting `maizehost.yaml`.

The [`maizehost.yaml` reference](maizehost-yaml.md#containers) has every key.

## A new image on every push

Build and push the image (public) tagged with the commit, then point the container at it:

```yaml
      - name: Build and push the image
        run: |
          echo "${{ secrets.GITHUB_TOKEN }}" | docker login ghcr.io -u "${{ github.actor }}" --password-stdin
          docker build -t ghcr.io/acme/web:${{ github.sha }} .
          docker push ghcr.io/acme/web:${{ github.sha }}

      - name: Install the MaizeHost CLI
        run: |
          curl -fsSL https://github.com/tekscopes/maizehost-cli/releases/latest/download/install.sh | sh
          echo "$HOME/.local/bin" >> "$GITHUB_PATH"

      - name: Deploy the new image
        run: maizehost containers update web --image ghcr.io/acme/web:${{ github.sha }} --wait
        env:
          MAIZEHOST_TOKEN: ${{ secrets.MAIZEHOST_TOKEN }}
```

The [GitHub Action's README](../action/README.md#a-container-a-new-image-on-each-push) shows the same with the Action
and `maizehost.yaml`.

## Delete

```sh
maizehost containers delete web --yes
```

Every copy stops and billing stops.

## Token scopes

| Scope | Lets the token |
|---|---|
| `containers:read` | list containers and sizes; show one; read its logs |
| `containers:write` | deploy, update, scale, restart and delete containers |
