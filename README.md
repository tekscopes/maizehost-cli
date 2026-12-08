# maizehost

The Maizehost command line: deploy and manage your Maizehost functions, containers, databases, storage and caches from your
terminal and your pipelines.

```sh
curl -fsSL https://github.com/tekscopes/maizehost-cli/releases/latest/download/install.sh | sh
maizehost login --token mzh_…      # an access token from the console: Team → Access tokens
maizehost init --runtime nodejs20  # writes maizehost.yaml and a hello handler
                                   # (or: maizehost templates, then maizehost init --template webhook-node)
maizehost deploy                   # ✓ my-function version 1 is live · https://fn.maizehost.com/…
```

Windows: download `maizehost_windows_amd64.zip` (or `_arm64`) from
[the releases page](https://github.com/tekscopes/maizehost-cli/releases) and put `maizehost.exe` on your `PATH`.

## Deploy from GitHub Actions

```yaml
- uses: tekscopes/maizehost-cli/action@v1
  with:
    token: ${{ secrets.MAIZEHOST_TOKEN }}
```

Templates for GitLab CI, Bitbucket Pipelines and Azure Pipelines are in [`templates/`](templates), with plain
`curl` examples for anything else.

## Docs

- [Quick start](docs/quick-start.md)
- [`maizehost.yaml` reference](docs/maizehost-yaml.md)
- [CLI reference](docs/cli.md)
- [APIs: one address for many functions](docs/apis.md)
- [Queues: work your functions do later](docs/queues.md)
- [Custom domains: your own address](docs/domains.md)
- [Databases: managed PostgreSQL and MySQL](docs/databases.md)
- [Storage: drives of files](docs/storage.md)
- [Caches: managed Redis](docs/caches.md)
- [Containers: run your app from an image](docs/containers.md)
- [CI and pipelines](docs/ci.md)
- [The API](docs/api.md) (`https://api.maizehost.com/v1`)
- [Alerts: errors, error rate, run time and throttled runs](docs/api.md#alerts)
- [Versions and rollback](docs/versions.md)
- [Private networks: reach your servers from a function](docs/maizehost-yaml.md#private-networks)
- [Templates: hello world, webhooks, scheduled jobs, queue workers](docs/cli.md#maizehost-templates)
- [Limits](docs/limits.md)

## Building from source

```sh
go test ./...
./build.sh 0.0.0-dev     # all platforms into dist/, with checksums.txt
```

Releases are made by pushing a version tag such as `v0.2.0`; the [release workflow](.github/workflows/release.yml) tests, builds and
publishes them.
