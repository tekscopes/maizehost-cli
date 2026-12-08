# Deploy a MaizeHost function (GitHub Action)

This Action deploys a function to MaizeHost from your repository. It installs the `maizehost` CLI and runs
`maizehost deploy`. The CLI reads your `maizehost.yaml`, zips your code, uploads it and makes it live as a new version.

## Before you start

1. **Add a `maizehost.yaml`** to your repository. Run `maizehost init` to write one, or see
   [the maizehost.yaml reference](../docs/maizehost-yaml.md).
2. **Make an access token.** In the console, go to **Team → Access tokens** and create a token with the
   **functions:deploy** scope. Copy it now: it's shown only once.
3. **Save it as a secret.** In GitHub, go to **Settings → Secrets and variables → Actions → New repository secret**.
   Name it `MAIZEHOST_TOKEN` and paste the token.

## Usage

```yaml
name: Deploy

on:
  push:
    branches: [main]

jobs:
  deploy:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4

      # Build your code first, if it needs it (npm ci, npm run build, …).

      - uses: tekscopes/maizehost-cli/action@v1
        with:
          token: ${{ secrets.MAIZEHOST_TOKEN }}
```

That's it. On every push to `main`, the function in `maizehost.yaml` gets a new version.

## Inputs

| Input | Required | Default | What it does |
|---|---|---|---|
| `token` | yes | | Your access token (`mzh_…`). Always pass it from a secret. |
| `config` | no | `maizehost.yaml` | The config file, relative to `working-directory`. |
| `working-directory` | no | `.` | The folder to deploy from. Use it when the function lives in a sub-folder. |
| `message` | no | the last commit's subject | A note for this version, up to 200 characters. |
| `version` | no | `latest` | The CLI version to install, e.g. `1.2.0`. Pin it for repeatable builds. |
| `api` | no | `https://api.maizehost.com/v1` | The API address. You don't normally need this. |

## Outputs

| Output | Example | What it is |
|---|---|---|
| `version` | `7` | The function's version that is live now. |
| `url` | `https://fn.maizehost.com/0f8d4b3e-b40d-4ce1-bb9d-5cb841cfbe07` | The function's address. Empty for a scheduled function. |
| `deploy-id` | `3c1e…` | The deploy's id. Look it up with `GET /v1/deploys/{deployId}`. |
| `unchanged` | `false` | `true` when this commit was already live and nothing else changed, so no new version was made. |
| `apis` | `[{"slug":"shop","url":"https://shop.fn.maizehost.com","created":false,"changes":{…}}]` | The [APIs](../docs/apis.md) in the config, as JSON (`[]` when there are none). Read it with `fromJSON`. |

If the config has only `apis:` and no function, `version`, `url` and `deploy-id` are empty and `unchanged` is
`false`.

Note the two different "versions": the `version` **input** is the CLI's version; the `version` **output** is your
function's version number.

## Examples

### Use the outputs

```yaml
      - uses: tekscopes/maizehost-cli/action@v1
        id: maizehost
        with:
          token: ${{ secrets.MAIZEHOST_TOKEN }}

      - name: Check it answers
        if: steps.maizehost.outputs.url != ''
        run: curl -fsS "${{ steps.maizehost.outputs.url }}"

      - name: Say what happened
        run: |
          echo "Version ${{ steps.maizehost.outputs.version }} is live (unchanged: ${{ steps.maizehost.outputs.unchanged }})"
```

### APIs

If `maizehost.yaml` has an [`apis:`](../docs/apis.md) block, the Action deploys the function and then applies each
API, with the same token. Use an API's address in a later step:

```yaml
      - uses: tekscopes/maizehost-cli/action@v1
        id: maizehost
        with:
          token: ${{ secrets.MAIZEHOST_TOKEN }}

      - name: Check the API answers
        run: curl -fsS "${{ fromJSON(steps.maizehost.outputs.apis)[0].url }}/health"
```

If an API is refused, the step fails with "API shop: …". The function, deployed first, stays deployed.

### Several functions in one repository

Give each function its own folder and `maizehost.yaml`, and deploy each one in its own step:

```yaml
      - uses: tekscopes/maizehost-cli/action@v1
        with:
          token: ${{ secrets.MAIZEHOST_TOKEN }}
          working-directory: functions/orders-webhook

      - uses: tekscopes/maizehost-cli/action@v1
        with:
          token: ${{ secrets.MAIZEHOST_TOKEN }}
          working-directory: functions/nightly-report
```

### A config per environment

```yaml
      - uses: tekscopes/maizehost-cli/action@v1
        with:
          token: ${{ secrets.MAIZEHOST_TOKEN }}
          config: maizehost.staging.yaml
          message: "Staging build ${{ github.run_number }}"
```

### A container, a new image on each push

With a [container](../docs/containers.md) in `maizehost.yaml`, build and push the image tagged with the commit, point
the file at it, and deploy. Its `secrets:` come from the step's environment:

```yaml
      - name: Build and push the image
        run: |
          echo "${{ secrets.GITHUB_TOKEN }}" | docker login ghcr.io -u "${{ github.actor }}" --password-stdin
          docker build -t ghcr.io/acme/web:${{ github.sha }} .
          docker push ghcr.io/acme/web:${{ github.sha }}

      - name: Use the new image
        run: sed -i "s|image: ghcr.io/acme/web:.*|image: ghcr.io/acme/web:${{ github.sha }}|" maizehost.yaml

      - uses: tekscopes/maizehost-cli/action@v1
        with:
          token: ${{ secrets.MAIZEHOST_TOKEN }}
          message: "web ${{ github.sha }}"
        env:
          DATABASE_URL: ${{ secrets.DATABASE_URL }}   # for secrets: [DATABASE_URL]
```

The Action doesn't confirm prices, so it never creates a container: deploy it once first, with
`maizehost deploy --yes` on your computer. Images must be public for now.
After that, each push only changes the image, and the Action's step fails if the container is missing. A token for
this needs `containers:write` and `containers:read`.

### Pin the CLI version

```yaml
      - uses: tekscopes/maizehost-cli/action@v1
        with:
          token: ${{ secrets.MAIZEHOST_TOKEN }}
          version: 1.2.0
```

## How it works

1. Installs the CLI with the install script (`MAIZEHOST_VERSION` set from the `version` input).
2. Runs `maizehost deploy --json -f <config>` in `working-directory`: the function, then the config's APIs. The
   token goes to the CLI in the `MAIZEHOST_TOKEN` environment variable only. It is never on the command line, and
   it's masked in the log.
3. Reads the CLI's JSON answer and sets the outputs.

The CLI uses the checked-out commit (`git rev-parse HEAD`) as the version's commit. If that commit is already live
and nothing else changed, no new version is made and `unchanged` is `true`. So re-running a workflow is safe.

## When a deploy fails

The step fails with the CLI's message, for example:

```
Error: MaizeHost deploy failed: This token can't deploy. It needs the functions:deploy scope.
```

A failed deploy never changes what's live: the version that was live stays live.

Common causes:

| Message | What to do |
|---|---|
| "The token input is empty." | Add the `MAIZEHOST_TOKEN` secret. Workflows run from forks don't get secrets. |
| "This access token isn't valid…" / "…has expired." | Make a new token in the console and update the secret. |
| "This token can't deploy. It needs the functions:deploy scope." | Make a token with the `functions:deploy` scope. |
| "maizehost.yaml line 4: …" | Fix that line of your config. |

## Runners

The Action runs on Linux and macOS runners (`ubuntu-latest`, `macos-latest`). It needs `bash` and `curl`, which
GitHub's runners have.

## More

- [Quick start](../docs/quick-start.md)
- [maizehost.yaml reference](../docs/maizehost-yaml.md)
- [CLI reference](../docs/cli.md)
- [Other CI platforms](../docs/ci.md)
