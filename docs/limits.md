# Limits

Each tenant has limits on its functions. These are the standard ones. If you need more, contact us and we can
raise them for your tenant.

## Where to see yours

The console shows your tenant's function limits and how many functions you have. When something would go over a
limit, the deploy is refused before anything changes, and the message names the
limit:

```
✗ The timeout can be at most 300 seconds.
```

In the API, that's a `400` with the code `limit_reached`.

## Functions

| Limit | Standard | When you go over it |
|---|---|---|
| Functions per tenant | 50 | "You can have up to 50 functions. Delete one, or contact us to raise the limit." |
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

At `https://<shortId>.fn.maizehost.com`:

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
| APIs per tenant | 20 |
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
| Queues per tenant | 20 ("You can have up to 20 queues. Delete one, or contact us to raise the limit.") |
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
| Domains per tenant | 5 |
| A domain | 253 characters; no IP addresses, wildcards or names under `maizehost.com` |
| Time for it to point at us | 72 hours, then it fails |

## Access tokens and the API

| Limit | Value |
|---|---|
| Working access tokens per tenant | 20 ("A tenant can have up to 20 access tokens. Revoke one first.") |
| Token name | 60 characters |
| Token expiry | 30, 90 or 365 days, or never |
| API requests per token | 120 a minute (`429` with `Retry-After` when over) |
| Log lines per request | 1 to 1000 (100 by default) |

## Paused functions

A function can be paused for three reasons. While it's paused, calls to it answer `402` with the reason, changes are
refused, and scheduled runs are skipped (they aren't caught up later). It runs again once every reason is cleared.

| Reason | What the call answers | What brings it back |
|---|---|---|
| An unpaid invoice | "This function is paused. The account has an unpaid invoice." | Paying the invoice in the console |
| A day of function use couldn't be paid | "This function is paused because a day of function use couldn't be paid. …" | A top-up or a working card: within a minute |
| The tenant's daily spending limit was reached | "This function is paused for the rest of today: your functions reached the daily spending limit. …" | Raising the limit (at once), or midnight Lagos time |

## Function billing and limits

Where daily billing is on, functions are charged every night for the day before (Lagos time), from your balance, then
your saved card. Each tenant has a daily spending limit on functions (20 US dollars, or the same in naira, until you
change it in Billing); you're emailed at 80% of it. Each function runs at most 10 copies at once unless you ask for more
in the console.
