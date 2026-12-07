# Deploy from CI

Deploy your function every time you push. Each platform below runs the same two steps: install the `maizehost` CLI,
then run `maizehost deploy` with your access token in the `MAIZEHOST_TOKEN` environment variable.

The full, commented files are in [`templates/`](../templates/).

## Before you start (every platform)

1. **Commit a `maizehost.yaml`** next to your function's code. `maizehost init` writes one. See
   [the reference](maizehost-yaml.md).
2. **Make an access token for the pipeline.** In the console, go to **Settings → Access tokens** and create one with
   the **functions:deploy** scope (and **functions:read** too if `maizehost.yaml` lists `secrets:`, so the deploy can
   check they're set). Name it after the pipeline (e.g. "GitHub: orders-service") so you know what to
   revoke later. Copy it: it's shown only once.
3. **Store the token in your platform's secret store** as `MAIZEHOST_TOKEN`. Never commit it.

Good to know:

- **Safe to re-run.** The CLI sends the current git commit. If that commit is already live and nothing else
  changed, no new version is made.
- **A failed deploy changes nothing**: the live version stays live, and the step fails with the reason.
- **Deploys from CI are marked as such** in the function's deploy history (when the platform sets `CI=true`, as all
  of these do or are told to).
- **APIs deploy with the function.** If `maizehost.yaml` has an [`apis:`](apis.md) block, the same `maizehost deploy`
  deploys the function and then makes each API match the file, with the same token (`functions:deploy` covers
  both). A refused API fails the step and names the API. Use `--only function` or `--only apis` to split them into
  separate steps.
- **Build first.** If your code needs building (`npm ci && npm run build`, `pip install -r requirements.txt -t .`),
  do it in a step before the deploy, and point `include` at what the build produced.
- **Tokens act as the person who made them.** If that person leaves the workspace, the token stops working. Make
  pipeline tokens from an account that will stay, and give them an expiry you'll remember to renew.

## GitHub Actions

The simplest way is the MaizeHost Action. Save this as `.github/workflows/maizehost.yml`:

```yaml
name: Deploy to MaizeHost

on:
  push:
    branches: [main]

jobs:
  deploy:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4

      # Build your code here first, if it needs it.

      - uses: tekscopes/maizehost-cli/action@v1
        with:
          token: ${{ secrets.MAIZEHOST_TOKEN }}
```

Add the secret under **Settings → Secrets and variables → Actions → New repository secret**, named
`MAIZEHOST_TOKEN`.

The Action gives you the outputs `version`, `url`, `deploy-id`, `unchanged` and `apis`, and takes the inputs `config`,
`working-directory`, `message`, `version` (the CLI's) and `api`. See [its README](../action/README.md).

Without the Action, install and run the CLI yourself
([templates/github-actions.yml](../templates/github-actions.yml)):

```yaml
      - name: Install the MaizeHost CLI
        run: |
          curl -fsSL https://github.com/tekscopes/maizehost-cli/releases/latest/download/install.sh | sh
          echo "$HOME/.local/bin" >> "$GITHUB_PATH"

      - name: Deploy
        run: maizehost deploy
        env:
          MAIZEHOST_TOKEN: ${{ secrets.MAIZEHOST_TOKEN }}
```

## GitLab CI/CD

Add this job to `.gitlab-ci.yml` ([templates/gitlab-ci.yml](../templates/gitlab-ci.yml)):

```yaml
stages:
  - deploy

maizehost-deploy:
  stage: deploy
  image: node:20
  resource_group: maizehost
  rules:
    - if: $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH
  before_script:
    - curl -fsSL https://github.com/tekscopes/maizehost-cli/releases/latest/download/install.sh | sh
    - export PATH="$HOME/.local/bin:$PATH"
  script:
    - maizehost deploy
```

Add the token under **Settings → CI/CD → Variables**: key `MAIZEHOST_TOKEN`, with **Mask variable** and
**Protect variable** ticked. A protected variable is only given to jobs on protected branches (like `main`), so
deploys from other branches won't have it.

Any image with `sh`, `curl` and `git` works; pick one that can also build your code.

## Bitbucket Pipelines

Save as `bitbucket-pipelines.yml` ([templates/bitbucket-pipelines.yml](../templates/bitbucket-pipelines.yml)):

```yaml
image: node:20

pipelines:
  branches:
    main:
      - step:
          name: Deploy to MaizeHost
          deployment: production
          script:
            - curl -fsSL https://github.com/tekscopes/maizehost-cli/releases/latest/download/install.sh | sh
            - export PATH="$HOME/.local/bin:$PATH"
            - maizehost deploy
```

Add the token under **Repository settings → Pipelines → Repository variables**: name `MAIZEHOST_TOKEN`, with
**Secured** ticked. Or add it to the Production environment under **Repository settings → Deployments**.

## Azure Pipelines

Save as `azure-pipelines.yml` ([templates/azure-pipelines.yml](../templates/azure-pipelines.yml)):

```yaml
trigger:
  branches:
    include:
      - main

pr: none

pool:
  vmImage: ubuntu-latest

steps:
  - checkout: self

  - script: |
      curl -fsSL https://github.com/tekscopes/maizehost-cli/releases/latest/download/install.sh | sh
      echo "##vso[task.prependpath]$HOME/.local/bin"
    displayName: Install the MaizeHost CLI

  - script: maizehost deploy
    displayName: Deploy to MaizeHost
    env:
      MAIZEHOST_TOKEN: $(MAIZEHOST_TOKEN)
      CI: 'true'
```

Add the token as a pipeline variable (**Edit → Variables → New variable**) named `MAIZEHOST_TOKEN`, with
**Keep this value secret** ticked, or in a variable group under **Pipelines → Library**.

Azure Pipelines doesn't hand secret variables to scripts on its own, so the deploy step maps it in `env`. It also
doesn't set `CI`, so the step sets `CI: 'true'` to mark the deploy as coming from CI.

## Anything else

Any system that can run a shell script can use the same two lines:

```sh
curl -fsSL https://github.com/tekscopes/maizehost-cli/releases/latest/download/install.sh | sh
MAIZEHOST_TOKEN="$YOUR_SECRET" CI=true "$HOME/.local/bin/maizehost" deploy
```

(Use `maizehost` on its own if the installer put it in `/usr/local/bin`.)

Can't install anything? Call the API with `curl`: see [templates/curl.md](../templates/curl.md).

## Recipes

**Pin the CLI version**, so a new release can't change your builds:

```sh
curl -fsSL https://github.com/tekscopes/maizehost-cli/releases/latest/download/install.sh | MAIZEHOST_VERSION=1.2.0 sh
```

With the GitHub Action: `version: 1.2.0`.

**A function in a sub-folder:** run the deploy from there (`cd functions/orders-webhook && maizehost deploy`), or
use the Action's `working-directory`.

**Staging and production:** keep a config per environment, each with its own function name
(`function: orders-webhook-staging`), and deploy with `maizehost deploy -f maizehost.staging.yaml` from your
staging branch.

**Your own message:** `maizehost deploy --message "Release $VERSION"`. Without it, the CLI uses the last commit's
subject.

**Use the result in a later step:** `maizehost deploy --json` prints
`{"function", "version", "url", "deployId", "unchanged", "apis"}` as one JSON line, where `apis` lists each API
applied as `{"slug", "url", "created", "changes"}` (see [the CLI reference](cli.md#maizehost-deploy)):

```sh
maizehost deploy --json > deploy.json
curl -fsS "$(jq -r .url deploy.json)"
curl -fsS "$(jq -r '.apis[] | select(.slug == "shop") | .url' deploy.json)/health"
```

**An API's routes in a separate repository:** a `maizehost.yaml` with only `apis:` (every route naming its
`function`) deploys no code. Run `maizehost deploy` from that repository's pipeline as for a function.
