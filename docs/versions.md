# Versions, rollback and deploy history

Every change to a function makes a numbered **version**: 1, 2, 3 and so on. One version is **live**: that's the one
that answers requests, runs on its schedule and runs when you invoke it. You can put an older version back with one
command.

## What makes a version

A new version is made, and made live straight away, by every successful:

- first deploy (version 1);
- deploy with new code;
- change of settings: runtime, handler, size or memory, timeout, `env` or `architecture`;
- secret set or removed (`maizehost secrets set` / `delete`), recorded as "secret STRIPE_KEY set" or "removed",
  never with its value.

A version holds the code and those settings together. So rolling back brings back both, as they were: the version
runs with the secret values it was saved with. What comes next is different for secrets: the function's secrets stay
the ones it has today, at today's values, and a secret you've removed doesn't come back, so the next change (a deploy,
a setting, a secret) makes a version with today's secrets.

A change to a schedule alone doesn't make a new version: the schedule belongs to the function, not to a version.

## The same commit makes no new version

Each version can carry the **commit** it came from (the CLI sends your current git commit) and a **message** (the
CLI uses the commit's subject).

If you deploy the commit that is already live, and nothing else in the deploy changes, no new version is made. The
deploy answers with the live version:

```
✓ unchanged (version 7 is live)
```

This makes re-running a pipeline safe: it won't pile up identical versions.

The commit stands for the code. If you change files but don't commit, the commit is the same, so the deploy counts as
unchanged. Commit first, or pass a new `--commit`.

Deploys without a commit (for example from a folder that isn't a git repository) always make a new version.

## A failed deploy changes nothing

If a deploy fails, the version that was live stays live, and nothing about the function changes. The failure is
recorded in the deploy history with the reason, in plain words.

## Seeing versions

```sh
maizehost versions orders-webhook
```

```
VERSION  LIVE  WHEN              BY          FROM     COMMIT   MESSAGE
7        ✓     2026-12-05 09:41  Ada Obi     CI       9fceb02  Fix totals
6              2026-12-04 16:02  Ada Obi     CLI      a1b2c3d  Add refunds
5              2026-12-03 11:20  Tunde Bello CONSOLE           Bigger timeout
```

`FROM` is where the change came from: the console, the CLI, CI or the API. The console shows the same list on the
function's page. Through the API: `GET /v1/functions/{name}/versions`.

## Rolling back

```sh
maizehost rollback orders-webhook 6 --message "Back to 6: totals bug in 7"
```

- Version 6 becomes live again, with its code and its settings. **No new version is made.**
- The next deploy starts from what's live (version 6) and makes version 8.
- You can roll back to any kept version, and forward again: `maizehost rollback orders-webhook 7`.

A rollback is refused, in plain words, when:

- the version doesn't exist: "There's no version 9 of this function.";
- it's no longer kept: "Version 2 is no longer kept, so it can't be rolled back to. We keep the newest 10 versions.";
- it's already live: "Version 6 is already live.";
- the function is paused for an unpaid invoice.

Through the API: `POST /v1/functions/{name}/rollback` with `{ "version": 6 }`.

## Which versions are kept

Each function keeps its newest 10 versions, plus the live one if it's older. When a new version is made, the oldest
beyond that are no longer kept and can't be rolled back to. (Your workspace's number may differ: see
[Limits](limits.md).)

## Deploy history

Every deploy, rollback and settings change is recorded in the function's deploy history, whether it worked or not:

- what happened: made (`CREATE`), changed (`UPDATE`) or rolled back (`ROLLBACK`);
- the version it made live, and the one live before;
- who, from where (console, CLI, CI or API), the commit and the message;
- whether it worked and, if not, why.

The console shows the history on the function's page. Each deploy through the CLI or the API has a **deploy id**
(`--json` shows it as `deployId`). Look one up with:

```sh
curl -fsS https://api.maizehost.com/v1/deploys/3c1e5f0a-9a57-4c55-8f3e-2b0f1d6c7e11 \
  -H "Authorization: Bearer $MAIZEHOST_TOKEN"
```

Its `status` is `LIVE` (its version is live now), `SUPERSEDED` (another version is live now) or `FAILED`.

## Functions made before versions

A function made before versions existed has no version number yet. Its first change (or rollback) saves what it
already has as version 1, then carries on as usual.
