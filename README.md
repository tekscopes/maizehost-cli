# maizehost

The Maizehost command line: deploy and manage your Maizehost functions from your terminal and your pipelines.

```sh
curl -fsSL https://github.com/tekscopes/maizehost-cli/releases/latest/download/install.sh | sh
maizehost login --token mzh_…      # an access token from the console: Settings → Access tokens
maizehost init --runtime nodejs20  # writes maizehost.yaml and a hello handler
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
- [CI and pipelines](docs/ci.md)
- [The API](docs/api.md) (`https://api.maizehost.com/v1`)
- [Versions and rollback](docs/versions.md)
- [Limits](docs/limits.md)

## Building from source

```sh
go test ./...
./build.sh 0.0.0-dev     # all platforms into dist/, with checksums.txt
```

Releases are made by pushing a version tag such as `v0.2.0`; the [release workflow](.github/workflows/release.yml) tests, builds and
publishes them.
