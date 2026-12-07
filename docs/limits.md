# Limits

Each workspace has limits on its functions. These are the standard ones. If you need more, contact us and we can
raise them for your workspace.

## Where to see yours

The console shows your workspace's function limits and how many functions you have. When something would go over a
limit, the deploy is refused before anything changes, and the message names the
limit:

```
✗ The timeout can be at most 300 seconds.
```

In the API, that's a `400` with the code `limit_reached`.

## Functions

| Limit | Standard | When you go over it |
|---|---|---|
| Functions per workspace | 50 | "You can have up to 50 functions. Delete one, or contact us to raise the limit." |
| Timeout | 300 seconds | "The timeout can be at most 300 seconds." |
| Memory | 3008 MB | "Memory can be at most 3008 MB." |
| Code (the zip) | 100 MB | The upload is refused. |
| Settings (environment variables) per function | 50 | "A function can have at most 50 settings." |
| Versions kept per function | 10, plus the live one | Older versions are no longer kept. See [Versions](versions.md#which-versions-are-kept). |
| [Alerts](api.md#alerts) per function | 10 | "A function can have at most 10 alerts. Delete one you no longer need first." |

A deleted function doesn't count towards the functions limit.

## Deploying

| Limit | Value |
|---|---|
| A zip sent in one request (multipart deploy; the CLI does this for small zips) | 5 MB |
| A zip sent through an upload link | your code limit (100 MB as standard) |
| How long an upload link works | 15 minutes |
| Function name | 1 to 64 letters, digits, `-` or `_` |
| Version message | 200 characters |
| Commit | 64 characters, no spaces |

The CLI picks the right way to upload for you.

## Schedules

| Limit | Value |
|---|---|
| Most often | every minute |
| Least often | once a year |

## Calling your functions

At `https://fn.maizehost.com/<id>`:

| Limit | Value | Answer when over |
|---|---|---|
| Request body | 6 MB | `413` "The request is too big (6 MB at most)." |
| How long a call waits | the function's timeout | `504` "The function took too long to answer." |
| Requests per function | 100 a second (bursts up to 200) | `429` "Too many requests. Try again shortly." |
| Requests from one client address | 50 a second (bursts up to 100) | `429` "Too many requests. Try again shortly." |
| API keys per function | 20 | |

## APIs

At `https://<slug>.fn.maizehost.com` (see [APIs](apis.md)):

| Limit | Standard |
|---|---|
| APIs per workspace | 20 |
| Routes per API | 100 |
| Keys per API | 50 |
| Calls a second, when the API sets no rate limit | 50 (`429` "Too many requests. Try again shortly.") |
| Highest rate limit an API, route or key can set | 1000 calls a second |
| Slug | 3 to 40 lowercase letters, digits and `-` |
| Path | 200 characters |

## Queues

See [Queues](queues.md):

| Limit | Standard |
|---|---|
| Queues per workspace | 20 ("You can have up to 20 queues. Delete one, or contact us to raise the limit.") |
| Queue name | 1 to 64 lowercase letters, digits, `-` and `_` |
| Message | 256 KB of text |
| Messages per send | 10 |
| Delay | 0 to 900 seconds |
| Visibility timeout | 0 to 43200 seconds, and at least the timeout of each function on the queue |
| Retention | 1 to 336 hours |
| Tries before a message is held | 1 to 50 |
| Held messages are kept | 14 days |
| Messages per run (`batchSize`) | 1 to 10 |
| Wait to fill a batch (`maxWaitSec`) | 0 to 20 seconds |
| Emptying a queue | once a minute |

## Custom domains

Your own domains for APIs and functions (see [Custom domains](domains.md)):

| Limit | Standard |
|---|---|
| Domains per workspace | 5 |
| A domain | 253 characters; no IP addresses, wildcards or names under `maizehost.com` |
| Time for it to point at us | 72 hours, then it fails |

## Access tokens and the API

| Limit | Value |
|---|---|
| Working access tokens per workspace | 20 ("A workspace can have up to 20 access tokens. Revoke one first.") |
| Token name | 60 characters |
| Token expiry | 30, 90 or 365 days, or never |
| API requests per token | 120 a minute (`429` with `Retry-After` when over) |
| Log lines per request | 1 to 1000 (100 by default) |

## A paused workspace

If a workspace has an unpaid invoice, its functions are paused: calls to them answer `402` "This function is paused.
The account has an unpaid invoice." and changes are refused. Paying the invoice in the console brings them back.
