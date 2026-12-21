# Quick start: your first function in five minutes

You'll make an access token, install the `maizehost` CLI, write a tiny function and deploy it. Then you'll call it.

## 1. Make an access token

1. Sign in to the MaizeHost console and open the tenant you want to deploy to.
2. Go to **Team → Access tokens** and click **Create token**.
3. Give it a name (e.g. "My laptop") and pick the scopes. For this guide, tick the four `functions:` scopes; add the others for the products you use:

   | Scope | Lets the token |
   |---|---|
   | `functions:read` | list functions, read their details, versions, deploys and secrets' names |
   | `functions:deploy` | upload code, deploy, roll back, change settings and secrets, delete |
   | `functions:invoke` | run a function |
   | `functions:logs` | read a function's logs |
   | `databases:read` | list databases, their plans, prices, snapshots and users |
   | `databases:write` | create, resize, restore, delete databases; manage their users and allowed addresses; run SQL |
   | `storage:read` | list drives and their files, download files, see share links and usage |
   | `storage:write` | create and delete drives; upload, move and delete files; make and turn off share links |
   | `caches:read` | list caches, their plans and prices; show and connect to one |
   | `caches:write` | create, change and delete caches; their allowed addresses and tokens |
   | `containers:read` | list containers and their sizes; show one; read its logs |
   | `containers:write` | deploy, update, scale, restart and delete containers |

4. Copy the token. It starts with `mzh_` and is shown **only once**.

A token works in the tenant it was made in, and acts as you. Treat it like a password.

## 2. Install the CLI

On macOS or Linux:

```sh
curl -fsSL https://github.com/tekscopes/maizehost-cli/releases/latest/download/install.sh | sh
```

The script picks the right build for your machine, checks its checksum and installs `maizehost` to
`/usr/local/bin` (or `~/.local/bin` if it can't write there, adding that folder to your `PATH` in your shell's startup
file; open a new terminal window afterwards). On Windows, run this in PowerShell instead; it installs `maizehost.exe` and adds it to your `PATH`:

```powershell
irm https://github.com/tekscopes/maizehost-cli/releases/latest/download/install.ps1 | iex
```

Check it works:

```sh
maizehost version
```

## 3. Sign in

```sh
maizehost login --token mzh_your_token_here
```

The CLI checks the token and keeps it in your user config folder, readable only by you. (In CI, don't log in:
set `MAIZEHOST_TOKEN` instead. See [CI](ci.md).)

## 4. Write a function

```sh
mkdir hello && cd hello
maizehost init --runtime nodejs20 --name hello
```

`init` writes a `maizehost.yaml` with comments, and, because the folder is empty, a small hello handler. Open
`maizehost.yaml`. It looks like this:

```yaml
function: hello
runtime: nodejs20
handler: index.handler
size: small
timeout: 30
trigger:
  http: { public: true }
```

And the handler, `index.js`, looks like this:

```js
exports.handler = async (event) => {
  return {
    statusCode: 200,
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ message: "Hello from MaizeHost!" }),
  };
};
```

Prefer Python? Use `maizehost init --runtime python3.12 --name hello`.

Rather start from something that does more? `maizehost templates` lists the built-in templates (a webhook receiver
that checks signatures, a scheduled job, a queue worker), and `maizehost init --template webhook-node --name hooks`
writes one into the folder, ready to deploy.

## 5. Deploy

```sh
maizehost deploy
```

```
Packing 2 files (1.2 KB)
✓ hello version 1 is live · https://7k3x9p2mqa.fn.maizehost.com
```

The first deploy makes the function. Each deploy after that makes a new version and makes it live.

## 6. Call it

```sh
curl https://7k3x9p2mqa.fn.maizehost.com
```

```json
{"message":"Hello from MaizeHost!"}
```

Any path and query after the address reach your function too, e.g. `…/0f8d4b3e-…/orders?status=paid`.

**A private function?** If you set `trigger: { http: { apiKey: true } }`, callers need an API key. Make one in the
console (open the function → **API keys**) and send it in the `X-Api-Key` header:

```sh
curl -H "X-Api-Key: mzk_..." https://7k3x9p2mqa.fn.maizehost.com
```

## 7. Look around

```sh
maizehost invoke hello --data '{"name": "Ada"}'   # run it with a payload
maizehost logs hello --since 15m                  # its recent logs
maizehost logs hello -f                           # follow them as they come (Ctrl-C to stop)
maizehost versions hello                          # its versions
maizehost functions list                          # all your functions
```

Change `index.js`, commit, and run `maizehost deploy` again: you'll get version 2. Made a mistake?
`maizehost rollback hello 1` puts version 1 back.

## Next

- [maizehost.yaml reference](maizehost-yaml.md): every setting
- [CLI reference](cli.md): every command
- [APIs](apis.md): put several functions behind one address, with routes, keys and sign-in tokens
- [Queues](queues.md): hand work to a function that handles it in the background
- [Deploy from CI](ci.md): GitHub Actions, GitLab, Bitbucket, Azure Pipelines
- [Versions and rollback](versions.md)
- [Private networks](maizehost-yaml.md#private-networks): let a function reach your servers' private addresses
- [Limits](limits.md)
- [The API](api.md), if you'd rather call it yourself
