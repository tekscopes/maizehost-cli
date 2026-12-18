# Custom domains: your own address

Serve one of your [APIs](apis.md), or an HTTP function, on a domain you own, such as **`api.example.com`**, instead of
its `fn.maizehost.com` address. You add **one DNS record**; we make the domain's certificate (HTTPS, from
Let's Encrypt) and renew it for you.

```
https://api.example.com/orders/A-1001    →  the API shop, as at https://shop.fn.maizehost.com/orders/A-1001
https://hooks.example.com/stripe         →  the function hook, as at https://<shortId>.fn.maizehost.com/stripe
```

## Add a domain

With the CLI:

```sh
maizehost domains add api.example.com --api shop          # serves the API shop
maizehost domains add hooks.example.com --function hook   # serves the HTTP function hook
```

Or with the API (`POST /domains`, see [The API](api.md#custom-domains)), or in the console under the API or function.

The answer is the DNS record to add where your domain's DNS is managed (your registrar or DNS host):

```
✓ Added api.example.com (API shop) · PENDING_DNS (waiting for the domain to point at MaizeHost)

Add this DNS record at your DNS host:
  TYPE   NAME             VALUE                     WHY
  CNAME  api.example.com  domains.fn.maizehost.com  points the domain at Maizehost
```

Some DNS hosts add your domain to the name for you: for them, enter only the part before your domain (`api`). If your
DNS host can put its own proxy in front of a record, turn that off for this one: we need requests to reach us
directly.

**A bare domain** (`example.com`, with nothing before it) can't have a CNAME at most DNS hosts. Use your DNS host's
**ALIAS**, **ANAME** or **CNAME flattening** record pointing at `domains.fn.maizehost.com` instead (the answer's `note`
says so), or use a subdomain such as `www.example.com`.

## From added to active

| Status | What it means |
|---|---|
| `PENDING_DNS` | We're waiting to see the domain point at us. |
| `ISSUING` | It does; its certificate is on its way (usually a few minutes). |
| `ACTIVE` | The domain serves your API or function. |
| `FAILED` | It didn't work out; `error` says why. Delete the domain, fix the record, and add it again. |

We check waiting domains **every 5 minutes**; most are active within an hour of the record being added. DNS changes
can take a while to be seen everywhere. A domain still not pointing at us **72 hours** after it was added fails.

See where a domain is up to, and the record again, with:

```sh
maizehost domains show api.example.com
```

`Last checked` says when we last looked. In the console, **Check now** looks straight away.

## The certificate

We make it once the domain points at us, and **renew it by itself** about 30 days before it expires
(`certificateExpiresAt` says when). That only needs the DNS record to stay as it is. If the domain stops pointing at
us, the renewal can't happen, and when the certificate expires the domain fails.

## How requests are served

- **An API** answers on your domain exactly as on its production address (`https://<slug>.fn.maizehost.com`): the
  same routes, keys, sign-in tokens, CORS, address lists and rate limits, and its calls count in its usage. The
  staging address has no custom domain.
- **A function** gets the whole path: `https://hooks.example.com/stripe?x=1` reaches the function as `/stripe?x=1`,
  as `https://<shortId>.fn.maizehost.com/stripe?x=1` does. A private function still needs its API key in `X-Api-Key`.
  Only HTTP functions can have a domain; put any other function behind an API.
- Plain `http://` requests are sent on to `https://`.
- An address we don't serve answers `404` "There's no function or API at this address." That's also the answer
  while a domain isn't active yet, and after it's removed.

If the API or function a domain serves is deleted, the domain stops answering and `problem` says so. Remove the
domain, or add it again for something else.

## Remove a domain

```sh
maizehost domains remove api.example.com --yes
```

It stops answering within a minute and its certificate is removed. Then remove its DNS record at your DNS host. The
name can be added again at any time.

## Rules and limits

| | |
|---|---|
| Domains per tenant | 5 (contact us for more) |
| A domain | Up to 253 characters: letters, digits and `-`, in parts joined by dots; given without `https://`, a path or a port |
| Not allowed | IP addresses, wildcards (`*.example.com`) for now, and anything under `maizehost.com` |
| One place at a time | A domain can be added to one tenant only. "already in use" means it's added elsewhere: if it's yours, contact us. |

## When it fails

| `error` says | What to do |
|---|---|
| "We didn't see your domain point at Maizehost within 72 hours." | Check the CNAME record at your DNS host (name and value exactly as given, no proxy), then delete the domain and add it again. |
| "The certificate authority couldn't reach this domain through Maizehost." | The record points elsewhere, or something sits in front of it (a proxy, a firewall). Fix it, then delete the domain and add it again. |
| "Your domain's CAA records don't allow Let's Encrypt, the certificate authority we use." | Add a CAA record allowing `letsencrypt.org` (or remove the CAA records), then add the domain again. |
| "Its certificate expired: we couldn't renew it, because the domain no longer reaches Maizehost." | Point the domain at us again, then delete it and add it again. |
| "We couldn't get a certificate for this domain." | Delete the domain and add it again; if it fails again, contact us. |
