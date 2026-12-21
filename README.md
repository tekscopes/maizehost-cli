# maizehost

The Maizehost command line: deploy and manage your Maizehost functions, containers, databases, storage and caches from your
terminal and your pipelines.

## Install

Pick your system. Each way installs the newest version.

### macOS

Works on Apple silicon (M1 and later) and Intel Macs. Open **Terminal** and run:

```sh
curl -fsSL https://github.com/tekscopes/maizehost-cli/releases/latest/download/install.sh | sh
```

The script picks the right build for your Mac, checks its checksum and installs `maizehost` to `/usr/local/bin`
(or `~/.local/bin` if it can't write there). If that folder isn't on your `PATH`, it adds it for you in your shell's
startup file (`~/.zshrc` on a standard Mac), so **open a new Terminal window** and `maizehost` works from anywhere.

### Linux

Works on 64-bit Intel/AMD (`x86_64`) and ARM (`aarch64`, e.g. Raspberry Pi 4 and later, ARM servers). Needs `curl`
or `wget`. In a terminal, run:

```sh
curl -fsSL https://github.com/tekscopes/maizehost-cli/releases/latest/download/install.sh | sh
```

No `curl`? Use `wget -qO- https://github.com/tekscopes/maizehost-cli/releases/latest/download/install.sh | sh`.

It installs to `/usr/local/bin` when it can write there, otherwise to `~/.local/bin`, which it adds to your `PATH`
in your shell's startup file (`~/.bashrc`, `~/.zshrc`, fish's `config.fish` or `~/.profile`). **Open a new terminal**
afterwards. To leave your startup files alone, add `MAIZEHOST_NO_MODIFY_PATH=1` before `sh`. To choose the folder, set
`MAIZEHOST_INSTALL_DIR`:

```sh
curl -fsSL https://github.com/tekscopes/maizehost-cli/releases/latest/download/install.sh | MAIZEHOST_INSTALL_DIR="$HOME/bin" sh
```

### Windows

Works on Windows 10 and 11, Intel/AMD or ARM. Open **PowerShell** (no administrator rights needed) and paste:

```powershell
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$dir  = "$env:LOCALAPPDATA\maizehost\bin"
New-Item -ItemType Directory -Force $dir | Out-Null
Invoke-WebRequest "https://github.com/tekscopes/maizehost-cli/releases/latest/download/maizehost_windows_$arch.zip" -OutFile "$env:TEMP\maizehost.zip"
Expand-Archive "$env:TEMP\maizehost.zip" -DestinationPath $dir -Force
Remove-Item "$env:TEMP\maizehost.zip"
$path = [Environment]::GetEnvironmentVariable('Path', 'User')
if ($path -notlike "*$dir*") { [Environment]::SetEnvironmentVariable('Path', "$path;$dir", 'User') }
```

Then **close PowerShell and open a new one**, so it finds `maizehost`.

Prefer to do it by hand? Download `maizehost_windows_amd64.zip` (or `maizehost_windows_arm64.zip` on an ARM PC) from
[the releases page](https://github.com/tekscopes/maizehost-cli/releases/latest), unzip it and put `maizehost.exe` in a
folder on your `PATH`.

### Check it worked

On any system:

```sh
maizehost version
```

To update later, run the same install steps again.

## Get started

```sh
maizehost login --token mzh_…      # an access token from the console: Team → Access tokens
maizehost init --runtime nodejs20  # writes maizehost.yaml and a hello handler
                                   # (or: maizehost templates, then maizehost init --template webhook-node)
maizehost deploy                   # ✓ my-function version 1 is live · https://….fn.maizehost.com
```

See the [quick start](docs/quick-start.md) for the whole walk-through.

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
