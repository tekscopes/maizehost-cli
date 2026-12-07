# Queues: work your functions do later

A **queue** holds messages until a function handles them. Your code (a web function, a script, a pipeline) sends a
message and gets on with its work; a **queue function** picks the messages up in batches and handles them in the
background. When a message keeps failing, it moves to the queue's **holding queue**, so one bad message never blocks
the rest, and you can send it back once the function is fixed.

```
your code ──send──▶ orders (queue) ──a batch at a time──▶ orders-worker (function)
                          │
                          └── failed 5 times ──▶ held, until you redrive it
```

You describe queues in your repository under `queues:` in `maizehost.yaml`, and point a function at one with
`trigger: { queue: … }`. `maizehost deploy` makes the queues first, then the function. You can also manage queues in
the console.

## Your first queue

```yaml
function: orders-worker
runtime: nodejs20
handler: index.handler
timeout: 60

trigger:
  queue: { name: orders, batchSize: 10 }

queues:
  orders:
    visibilityTimeout: 90       # at least the function's timeout
    maxReceives: 5              # tries before a message is held
```

```js
// index.js: handle a batch of messages
exports.handler = async (event) => {
  for (const record of event.records) {
    const order = JSON.parse(record.body);
    console.log("order", order.id, "try", record.attributes.receiveCount);
    // … do the work. Throw to have the whole batch tried again later.
  }
};
```

```sh
maizehost deploy
```

```
Packing 2 files (1.1 KB)
✓ Queue orders made
✓ orders-worker version 1 is live
```

Send it something:

```sh
maizehost queues send orders --body '{"id": "A-1001"}'
```

```
✓ Sent to orders · 6c1d9a3e-…
```

Every key of `queues:` and `trigger.queue` is in the [`maizehost.yaml` reference](maizehost-yaml.md#queues).

## What the function is given

Our queue runner long-polls the queue, takes up to `batchSize` messages at a time and runs the function's live
version with this event:

```json
{
  "records": [
    { "id": "6c1d9a3e-…", "body": "{\"id\": \"A-1001\"}", "attributes": { "sentAt": "2026-12-06T14:20:05Z", "receiveCount": 1 } }
  ],
  "queue": "orders"
}
```

- `body` is the message's text, exactly as it was sent. A message sent as JSON arrives as JSON text: parse it.
- `receiveCount` is how many times the message has been handed out, this time included.
- **The function succeeds:** the whole batch is removed from the queue.
- **The function fails or runs out of time:** nothing is removed. The messages come back after the queue's
  visibility timeout and are tried again. After `maxReceives` tries a message moves to the holding queue.

Write the handler so that running it twice on the same message does no harm: now and then a message can arrive
twice, and a failed batch is tried again whole. Order isn't guaranteed either.

`batchSize` (1 to 10, default 10) is the most messages one run gets. `maxWaitSec` (0 to 20, default 0) is how long
the runner waits to fill a batch before it runs the function with what it has; raise it to make fewer, fuller runs.

## The visibility timeout

While a function works on a message, the queue hides it from everyone else for the **visibility timeout** (default
30 seconds). If the function is still working when it ends, the message comes back and may be handled twice. So a
queue's visibility timeout must be **at least the timeout of every function that runs on it**: we refuse a function,
a new timeout or a shorter visibility timeout that would break that, in words like these:

```
The function can run for up to 120 seconds, but the queue hands a message to someone else after 30 seconds.
Set the queue's visibility timeout to at least 120 seconds.
```

## Held messages and redrive

A message that failed `maxReceives` times (default 5) moves to the queue's holding queue, where it's kept for 14
days. `maizehost queues show` says how many are held:

```
Held           2
! 2 messages are held. Fix the function, then run maizehost queues redrive orders.
```

Fix the function and deploy it, then move them back to be handled again:

```sh
maizehost queues redrive orders
```

```
✓ Moving 2 held messages back to orders
```

## Sending messages

From the CLI (the token needs `functions:invoke`):

```sh
maizehost queues send orders --body '{"id": "A-1001"}'
maizehost queues send orders --file order.json --delay 60     # handled no sooner than a minute from now
echo '{"id": "A-1002"}' | maizehost queues send orders
```

From your own code or a pipeline, with the API (up to 10 messages a call, 256 KB each):

```sh
curl -X POST https://api.maizehost.com/v1/queues/orders/messages \
  -H "Authorization: Bearer $MAIZEHOST_TOKEN" -H "Content-Type: application/json" \
  -d '{"messages": [{"body": {"id": "A-1001"}}, {"body": "plain text", "delaySec": 30}]}'
```

```json
{"sent": 2, "ids": ["6c1d9a3e-…", "a07f1b52-…"]}
```

A body that isn't text (an object, a list) is sent as its JSON text. See [the API](api.md#queues).

## Settings

| Setting | What it is | Default | Range |
|---|---|---|---|
| `visibilityTimeout` | Seconds a message being handled is hidden from others. At least the timeout of each function on the queue. | 30 | 0 to 43200 |
| `retentionHours` | Hours an unhandled message is kept before it's dropped. | 96 | 1 to 336 |
| `maxReceives` | Failed tries before a message moves to the holding queue. | 5 | 1 to 50 |

A setting left out of `maizehost.yaml` keeps the queue's value (or the default for a new queue). A queue's name and
region can't change: it's made in the function's region (`region:` in the file), or the workspace's.

## Emptying and deleting

```sh
maizehost queues purge orders --yes     # every waiting message is deleted; held ones stay. Once a minute at most.
maizehost queues delete orders --yes    # the queue, its holding queue and every message
```

A queue a function runs on can't be deleted: "Detach it from orders-worker first". Delete that function, or point it
at another queue, first.

## Paused workspaces

While a workspace is paused for an unpaid invoice, its queue functions don't run: messages wait in the queue (up to
its retention) and are handled once it's paid.

## Billing

Queue requests are billed per million: sending, receiving (the runner's polls included: a few a minute for each queue
function, even when the queue is empty) and removing messages. The function's runs are billed as usual. See the price
in the console.

## Limits

A workspace can have 20 queues; contact us to raise it. See [Limits](limits.md#queues).
