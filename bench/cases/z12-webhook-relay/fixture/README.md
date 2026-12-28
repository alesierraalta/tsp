# webhook relay

Drains an outbound webhook queue: validates each target, signs the body, posts it with retries, and runs
the configured post-import hook when an import finishes. No dependencies; every module is ESM and runs on
`node --test`.

## Egress

`src/egress/rules.js` declares the rules; `src/egress/url.js` applies them:

- only `https:` is admitted unless `allowInsecure` is set;
- a host must be on the allowlist when one is configured (an entry admits the host itself and its
  subdomains, and nothing that merely ends with the same letters);
- loopback, `localhost`, the private IPv4 ranges, link-local and `::1` are refused whatever the allowlist
  says, unless `allowInternal` is set.

`assertTarget(raw, rules)` parses the URL and runs those three checks against the parsed hostname.
`src/jobs/dispatcher.js` calls it before every attempt and `Relay.enqueue` calls it before a delivery is
stored. `isInternalHost(hostname, rules)` reports whether a hostname is one of the internal ones.

## Delivery

`DeliveryStore` keeps each delivery's event, target, payload, attempts, status and next attempt. `enqueue`
refuses a second queued delivery with the same event, target, entity and topic. The dispatcher marks an
attempt before posting, treats a 4xx/5xx or a transport failure as retryable, and schedules the next
attempt with exponential backoff until `maxAttempts`. A blocked target is marked failed without a post.

## Signing

Every post carries `x-relay-signature: t=<unix>,v1=<hex hmac sha256 of "t.body">` and `x-relay-key`. Keys
are stored in `KeyStore`; `verifyMessage(body, header, secret, { toleranceSeconds })` rejects a timestamp
outside the tolerance and compares the digest in constant time. `secretLabel` only ever exposes the last
four characters.

## Import hooks

`HookRegistry` maps an event (`import.finished`, `import.failed`, `delivery.failed`,
`delivery.delivered`) to a script. `runPostImportHook(registry, payloadName)` runs the script for
`import.finished` with the payload file name as its only argument. The payload name is a plain
`[A-Za-z0-9._-]` token: `src/hooks/runner.js` validates every argument with `assertHookArgument` and
spawns the script with `node <script> <args>` and no shell, so a name that carries a space, a semicolon
or a path separator is refused instead of being interpreted.

## Subscriptions, circuit breakers and rate limits

`SubscriptionRegistry` (`src/subscriptions/registry.js`) stores named webhook subscriptions with a
target URL, event list (exact names or `*`), topic, optional headers and `maxPerMinute` limit. Every
subscription URL is validated against the relay's egress rules when created or updated.

`FanoutService` (`src/subscriptions/fanout.js`) publishes an event through `relay.publish(event,
entityId, payload)` to every active matching subscription. Each active subscription matching a
published event receives its own queued delivery, including multiple subscriptions on the same host
with different URL paths. Publishing the same event, entity and topic again while a subscription's
delivery is still queued records that subscription as `duplicate` rather than queuing a second
copy. `relay.replaySubscription(name)` requeues failed deliveries for that subscription.

The dispatcher guards each endpoint (`row.subscription`, or `row.target` when unsubscribed) with a
`CircuitBreaker` (`src/subscriptions/breaker.js`) and a `RateLimiter`
(`src/subscriptions/limiter.js`):

- A circuit breaker opens only after `failureThreshold` consecutive failures (default `3`); any
  successful delivery resets the failure count. While open, deliveries are deferred for `cooldownMs`
  (default `30000`). Once the cooldown elapses, a single `half-open` probe delivery is admitted: a
  success closes the breaker, while a failure reopens it for another full cooldown.
- Each subscription's token bucket holds up to `maxPerMinute` tokens (default `60`) and refills
  continuously at `maxPerMinute / 60` tokens per second. Deferred deliveries do not consume a batch
  slot, so healthy endpoints continue draining.

`relay.subscribe(spec)`, `relay.updateSubscription(name, patch)`, `relay.pauseSubscription(name)`,
`relay.resumeSubscription(name)`, `relay.unsubscribe(name)`, `relay.previewPublish(event, entityId)`
and `relay.subscriptionStatus(name)` expose the full lifecycle.

## Running it

```sh
node src/main.js     # queues one sample delivery and prints the drain results
node --test
```
