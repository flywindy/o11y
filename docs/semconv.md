# OpenTelemetry Semantic Conventions - v1.39.0 Catalog

This document is the single source of truth for which OTel attributes and
instruments the o11y SDK emits. Every PR that introduces a new attribute
key or instrument name MUST update this catalog in the same commit.

---

## Version Pin

- **Active version**: `v1.39.0`
- **Go package**: `go.opentelemetry.io/otel/semconv/v1.39.0`
- **Upstream spec**: <https://opentelemetry.io/docs/specs/semconv/>

### Upgrade Rule

Mixing semconv versions in SDK-owned code is forbidden. A version bump is
a single atomic change:

1. Replace every SDK-owned `semconv/v1.X.Y` import with the new version.
2. Re-map any renamed keys.
3. Update this document with the new version and any key deltas.
4. Run `go vet ./...` and `go test ./...` after the change.

Third-party instrumentation may import the same pinned semconv version, or
may emit documented string keys that match the pinned version after source
inspection. Any exception must be recorded in the integration ADR.

### Enforcement Rules

1. **No string literals for SDK-owned semconv keys.** Always reference the
   constant from the pinned semconv package where the package exposes one.
   `make semconv-check` (`scripts/check_semconv_literals.go`, run by the ADR
   Check workflow) rejects any string literal in SDK code that equals a key
   the pinned package declares. `_test.go` files, the root `examples/`
   directory and generated files are exempt: a test pins the wire string on
   purpose.
2. **A key in a semconv namespace is a pinned key or an SDK-owned one.**
   Rule 1 cannot see a key the pinned package does not declare — a spelling
   from an earlier semconv version (`db.statement`, `db.cassandra.table`) or
   a typo equals no pinned key, so the literal passes. `make semconv-check`
   therefore also looks at these attribute-key positions: `attribute.Key(k)`,
   `attribute.String(k, v)` and the other constructors, the key filters, a
   declaration typed `attribute.Key`, an `attribute.KeyValue{Key: k}` literal
   (also with its type elided in a slice or as a map value), and
   `attribute.Key` slices and maps. In those it resolves a literal, a
   concatenation, or a string constant declared in the same directory. It
   does not follow a variable, so a key assigned to one — including a later
   assignment to a variable typed `attribute.Key` — is not checked. Nor is a
   literal passed to a parameter, field or result of type `attribute.Key`, or
   compared against a key (`kv.Key == "…"`); the script header lists the
   other forms it leaves to review. A key found there whose first segment is
   a namespace the pinned package uses (`db`, `http`, `messaging`,
   `cassandra`, `app`, …) must be
   a key the pinned package declares, a key it builds from a prefix and a
   caller-supplied name (`db.operation.parameter.<key>`,
   `http.request.header.<key>` and the other helpers of that shape, which have
   no constant per key), or one this catalog marks as SDK-owned. Anything else
   is rejected: resolve the key with the
   [`verify-semconv-attributes`](../.agents/skills/verify-semconv-attributes/SKILL.md)
   skill. A metric name, a span name or any other string outside a key
   position is not checked, and neither is a key in a namespace the pinned
   package does not use (`object_store.*`, `redis.error.kind`). `app` is not
   one of those: the pinned package declares `app.installation.id`,
   `app.screen.name` and others, so an `app.*` key in SDK code is checked.
   The application-owned keys recommended to services (`app.order.id`) are
   written in application code, which the gate does not scan. The same
   exemptions as Rule 1 apply.

   **Marking a key SDK-owned.** The gate reads the allow-list from this file:
   in an attribute table — one whose first column is headed `Key` — a row
   whose last cell *begins with* `SDK-owned` marks every key written in
   backticks in its first cell (`cassandra.query.attempt` in the Cassandra
   span table, for one). A key without backticks is not read. A table is a
   header row followed by a delimiter row with as many cells, with or
   without outer pipes, and its rows are read in the header's columns as
   GitHub renders them (a short row has no last cell; a cell past the last
   column is dropped); one inside a fenced code block is an example and
   marks nothing. A key written as `prefix.*` marks every key under that
   prefix, so use it only for a namespace the SDK owns outright — on a
   semconv namespace it would switch the check off for every key in it. A
   key the SDK defines inside a semconv namespace therefore needs exactly the
   row Rule 3 asks for, worded that way, and nothing in the script. "SDK-owned"
   later in a cell does not count; it also describes wrappers and instruments
   in rows about semconv keys.

   Instrument tables (first column `Name`) and the Deviations table are not
   read, although they use the same wording for SDK-owned instrument names. An
   instrument name is not an attribute key, and the two can be one letter
   apart: `cassandra.query.attempts` is the counter, `cassandra.query.attempt`
   the span attribute. Keep that column heading when adding a table, or the
   keys in it will not be recognised.
3. **New attribute? Update this catalog.** The PR reviewer checks that this
   file lists any new key introduced in the diff.
4. **Deviations require explicit justification** in the "Deviations"
   section below. The default answer is "no deviation".

---

## Resource Attributes

Emitted once per process via `o11y.Init` / `buildResource` and attached to
every signal so that service identity is identical across backends.

| Key | Type | Source | Required |
|---|---|---|---|
| `service.name` | string | `WithServiceName` | yes |
| `service.version` | string | `WithServiceVersion` | yes |
| `service.namespace` | string | `WithServiceNamespace` | yes |
| `deployment.environment.name` | string | `WithEnvironment` (canonicalized: `production` / `staging` / `development` / `testing`) | yes |
| `host.*` | various | `resource.WithHost()` | detected |
| `process.pid` | int | `resource.WithProcessPID()` | detected |
| `process.executable.name` | string | `resource.WithProcessExecutableName()` | detected |
| `process.runtime.name` | string | `resource.WithProcessRuntimeName()` | detected |
| `process.runtime.version` | string | `resource.WithProcessRuntimeVersion()` | detected |
| `telemetry.sdk.name` / `.language` / `.version` | string | `resource.WithTelemetrySDK()` | detected |
| (caller-provided) | various | `WithResourceAttributes(...)`; rejected: the four identity keys above, every detected key above (`telemetry.sdk.*`, `process.*`, `host.name`) and the rest of the `telemetry.sdk.*` and `process.*` namespaces (`process.command_args` cannot be added back), any alias that renders as the same Prometheus label as one of those (`service_name`, `process_pid`, `host-name`), and any key that would render as an invalid label (`__meta__`) | optional |
| (env-provided) | various | `OTEL_RESOURCE_ATTRIBUTES` / `OTEL_SERVICE_NAME`, read as `resource.WithFromEnv()` does and passed through the same guard as `WithResourceAttributes` (an alias of an SDK-owned or caller-given key is dropped with a warning) | optional |

`process.command_args`, `process.owner`, `process.executable.path` and
`process.runtime.description` are deliberately not collected, because the
Resource is exported unfiltered (`target_info`, every span, every log record):
`process.command_args` can carry credentials passed on the command line;
`process.owner` reveals which account runs the service, which no backend
needs; the other two add only label bloat.

---

## HTTP Server (package `github.com/flywindy/o11y/http`)

### Instruments

| Name | Kind | Unit | Description |
|---|---|---|---|
| `http.server.request.duration` | Float64Histogram | `s` | Duration of HTTP server requests. `_count` doubles as traffic + error counter; no separate counter emitted. |
| `http.server.request.body.size` | Int64Histogram | `By` | Request body size, recorded by otelhttp and otelgin. No label allow-list: the instrument's own attributes are exported (on otelgin v0.72.0 that includes `server.address`, `url.scheme` and `network.protocol.*`) except `error.type`, which the SDK's default view drops. |
| `http.server.response.body.size` | Int64Histogram | `By` | Response body size; same attributes and the same view as `http.server.request.body.size`. |

The duration histogram's boundaries use the SDK's configured latency buckets
(`WithHistogramBuckets`), which default to
`[0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10]` seconds. The same
option shapes the HTTP client and datastore histograms below, and the
semconv RPC histograms (`rpc.server.call.duration`, `rpc.client.call.duration`,
unit `s`) that applications record.
The two body-size histograms are in bytes and keep the boundaries their
instrumentation gives them: their view sets no aggregation, so
`WithHistogramBuckets` does not reshape them. A per-instrument
`WithInstrumentHistogramBuckets` override still applies to them (ADR 0002 §9),
with boundaries in bytes.

### Attributes

| Key | Type | Notes |
|---|---|---|
| `http.request.method` | string | e.g. `GET`, `POST`. A method outside the standard set is recorded as `_OTHER` (otelhttp / otelgin v0.71.0 and later; v0.68.0 recorded `GET`), with the raw value in `http.request.method_original` on the span. |
| `http.route` | string | Normalized route template (e.g. `/users/:id`), never the raw URL path. Export cardinality is capped via `WithMaxUniqueRoutes` (default 1000); ordinary overflow collapses to `"other"`, while SDK aggregation overflow uses `otel.metric.overflow=true`. |
| `http.response.status_code` | int | Must be `attribute.Int`, not `attribute.String`. |
| `error.type` | string | Set by `otelgin` v0.72.0 on gin server spans when `c.Errors` is non-empty, or when the client disconnected mid-request and the handler pushed no error (see Gin Error Events below and Deviations). `otelgin` v0.72.0 records the same value on its three server metrics, which v0.71.0 did not; the SDK's default views keep it off all three (the allow-list on `http.server.request.duration`, a deny filter on the two body-size histograms), so it is a span attribute only in what the SDK exports. Two settings change that: `WithExtraHTTPServerAttributeKeys("error.type")` adds it to the request-duration allow-list, so that one histogram exports it, and `WithDisableDefaultViews()` exports it on all three. |
| `otel.metric.overflow` | bool | Emitted by the OTel SDK when the aggregation cardinality limit is reached. This is an SDK safety valve, not a semconv HTTP label. |

### Gin Error Events (package `github.com/flywindy/o11y/gin`)

The canonical `o11ygin.Middleware` chain records each entry of
`gin.Context.Errors` as one `exception` event (`span.RecordError`) carrying
the key below, in `c.Errors` order. `otelgin` records no exception event of
its own (v0.72.0); it sets the span status to Error with `c.Errors.String()`
and sets `error.type` on the span — for a single entry, the value of semconv's `ErrorType` helper (`go.opentelemetry.io/otel/semconv/v1.43.0`, which `otelgin` imports; its godoc defines the value — `*errors.errorString` for an `errors.New` error); `_OTHER` for several. A request the
chain's filter excludes (`WithFilter`, `WithSkipPaths`) gets no event.
`o11ygin.ErrorRecorder`, used on its own without `Middleware`, records the
same event and sets no `error.type`. `gin.error.type` is on the `exception`
event, not on the span itself, and never on a metric; `error.type` from
`otelgin` is on the span; `otelgin` v0.72.0 also records it on its metrics,
and the SDK's default views drop it there. See ADR
0010's 2026-09-26 amendment and 2026-10-20 note.

| Key | Type | Notes |
|---|---|---|
| `gin.error.type` | string | SDK-owned (see Deviations); one per `exception` event the gin wrapper records. Value is gin's own error classification rendered as text: `any` for the `ErrorTypeAny` sentinel, otherwise the names of the bits set, joined with a vertical bar — `bind`, `render`, `private`, `public` — with any remaining bits appended as `unknown:<n>` (`unknown:0` when the type is zero). Bounded by gin's own type set plus that escape hatch. |

The SDK's HTTP server view governs the metric label set (`http.request.method`,
`http.route`, `http.response.status_code`, plus
`WithExtraHTTPServerAttributeKeys`), so this key never becomes a metric label
however many error types an application defines.

---

## HTTP Client (packages `github.com/flywindy/o11y/http` and `github.com/flywindy/o11y/resty`)

### Instruments

| Name | Kind | Unit | Description |
|---|---|---|---|
| `http.client.request.duration` | Float64Histogram | `s` | Duration of outbound HTTP client requests. Emitted by the `http` otelhttp facade and by the SDK-owned `resty` wrapper. |

Histogram boundaries use the SDK's configured latency buckets.

### Attributes

| Key | Type | Notes |
|---|---|---|
| `http.request.method` | string | e.g. `GET`, `POST`. On the `http` otelhttp facade a method outside the standard set is recorded as `_OTHER` with the raw value in `http.request.method_original` on the span, and so is an empty `Request.Method` (without the original) — v0.68.0 recorded both as `GET`. The `resty` wrapper records the method upper-cased as given, an empty one as `GET`. |
| `http.route` | string | Resty only, opt-in through `resty.WithRouteFromContext` and `resty.WithMetricRouteEnabled(true)`. Must be a caller-supplied route template, never the raw URL path. Export cardinality is capped through `WithMaxUniqueRoutes`. |
| `http.response.status_code` | int | Response-path metric label and span attribute. |
| `http.request.resend_count` | int | Resty spans only; emitted on retry attempts after the first attempt. |
| `url.full` | string | Emitted by both facades, redacted differently. **`http`**: otelhttp strips the URL's userinfo and records everything else, query string included. **`resty`**: userinfo is replaced by `redacted` and the values of seven query parameters by `[redacted]`: the four semconv v1.39.0 names for this attribute (`AWSAccessKeyId`, `Signature`, `sig`, `X-Goog-Signature`), plus three the SDK adds — `X-Amz-Signature`, `X-Amz-Credential` and `X-Amz-Security-Token`. The specification's two AWS keys are the Signature Version 2 spellings; `minio-go` and the current AWS SDKs presign with Signature Version 4, which carries the signature, the access key ID and the session token under those three names, so the specification's list alone leaves such a URL replayable from a trace until it expires (the specification says its list "is subject to change over time"). Keys are matched case-insensitively and after percent-decoding; parameter order and escaping are otherwise preserved, so the attribute still matches the upstream's access log, and a URL whose credentials cannot be accounted for (an opaque one such as `http:user:pass@host`) is replaced wholesale. Any other secret a caller puts in a URL is still recorded by either facade. |
| `error.type` | string | Error-path metric label and span attribute. |
| `resty.error.kind` | string | SDK-owned closed enum, Resty spans only: `client_canceled`, `client_timeout`, `server_timeout`, `tls`, `transport`, `protocol`, `unknown`. |
| `resty.retry.exhausted` | bool | SDK-owned, Resty spans only: set on the last failed attempt when resty's retry budget is exhausted. |
| `server.address` | string | Upstream host. |
| `server.port` | int | Upstream port. |

### Explicitly NOT Emitted by Default

| Key | Reason |
|---|---|
| Raw URL path as `http.route` | High cardinality. Resty route metrics require explicit caller-provided templates. |

### Error Fields (package `github.com/flywindy/o11y/resty`)

A failed request also writes the error's text into the span's status
description and into the `exception.message` of its exception event. Both are
redacted before they are recorded, against the same rules as `url.full` plus
the credentials this SDK knows the request carried: the `Authorization: Basic …`
that `http.Client` derives from the URL's userinfo, and the values of any
credential-carrying header on the resolved request — `SetAuthToken`,
`SetBasicAuth`, a `Cookie`, an `Authorization` set directly, or the header a
client that sets its own `HeaderAuthorizationKey` puts its token in. A
transport, proxy wrapper or auth middleware that names the header it was given
therefore does not put its value on the span. Text holding a credential the
rules can recognise but cannot rewrite in place is replaced wholesale, and so is
a message naming the `Authorization` header `net/http` derived from a redirect's
`Location` — that password reaches the SDK masked, so the header cannot be
computed or matched, and reusing the request's own username does not account
for it. `url.full`, `server.address` and `error.type` still identify such a
request. Cookies the client's jar added to a redirected request are read from
the jar and replaced in place, so such a message keeps everything but the
cookie.

---

## Go Runtime (package `go.opentelemetry.io/contrib/instrumentation/runtime`)

Enabled by default via `WithRuntimeMetrics(true)`. The emitted metric set is
defined by the contrib package and covers the Saturation golden signal
(goroutines, GC pauses, heap allocations, scheduler latency).

This catalog does not duplicate the upstream metric list because the contrib
package is the authoritative source and changes across contrib versions.

---

## SDK Diagnostics (package `github.com/flywindy/o11y`, scope `github.com/flywindy/o11y`)

Emitted by the root package's exporter wrappers (`internal/exportstats`) on
the SDK's own MeterProvider, so they appear wherever the metrics pillar
exports (Prometheus pull or OTLP push) and not at all when it is off. The
meter carries the pinned semconv schema URL (`semconv.SchemaURL`, v1.39.0),
as the other SDK-owned instrumentation does, so a collector can tell which
schema governs the `otel.component.type` attribute.

### Instruments

| Name | Kind | Unit | Attributes |
|---|---|---|---|
| `o11y.export.failures` | Int64ObservableCounter | `{batch}` | SDK-owned name (see Deviations). `otel.component.type`. One Export call the OTLP exporter returned an error for: a rejected or undeliverable batch (items dropped), or a partial-success response (some items rejected, or a warning with none rejected). One data point per exporter the SDK built (none for a disabled pillar or, on the Prometheus pull path, for the metric exporter), zero when healthy. |

### Attributes

| Key | Type | Notes |
|---|---|---|
| `otel.component.type` | string | semconv v1.39.0 well-known values, one per OTLP/HTTP exporter the SDK builds: `otlp_http_span_exporter`, `otlp_http_log_exporter`, `otlp_http_metric_exporter`. Closed set; never a caller-supplied value. |

---

## Profiling (package `github.com/flywindy/o11y`)

Emitted only when the profiling pillar started: `Init` wraps its
`TracerProvider` with `github.com/grafana/otel-profiling-go` (`otelpyroscope`,
pinned v0.5.1) *after* `pyroscope.Start` succeeds, so a span never carries the
attribute below when no profiler is running.

### Attributes

| Key | Type | Notes |
|---|---|---|
| `pyroscope.profile.id` | string | Owned by the upstream bridge, not by this SDK and not by semconv (see Deviations). Set on **root spans only** (the bridge's default `scopeRootSpan`), with the root span's own span id as the value. It marks a span that *can* have a profile: the bridge sets it whether or not samples were collected, and a span shorter than the CPU sampling interval will legitimately resolve to an empty profile. High cardinality by construction — a span id — so it is a span attribute only and must never be promoted to a metric label. |

Pyroscope samples are labelled to match, which is what lets Grafana open a CPU
profile from a Tempo span. See the guide's Profiling section for the
trace-to-profile caveats.

---

## Messaging - NATS (package `github.com/flywindy/o11y/nats`)

Spans are emitted by
`github.com/akira-core/instrumentation-go/otel-nats` v0.9.1 (Core Subscribe /
Publish / Request — including the requester-side reply-receive span — and
JetStream Consume / Messages / Next / Fetch / FetchBytes / FetchNoWait). The
upstream package imports `go.opentelemetry.io/otel/semconv/v1.39.0`.

**`Conn.Request`'s reply-receive span moved upstream in v0.6.0**: the
`recordReply` path inside `otel-nats` now emits it, replacing the o11y-owned
reply-link span (ADR 0022 amendment, 2026-07-01; superseded 2026-07-09). See
"Reply-Receive Span" below for the topology this implies.

**Span kinds (corrected in otel-nats v0.7.0)**: the reply-receive span and the
JetStream pull-**receive** spans (`Next` / `Messages` / `Fetch` / `FetchBytes` /
`FetchNoWait`) are `CLIENT` (they were `CONSUMER` in v0.6.0); `publish` is
`PRODUCER`. The JetStream `Consume` callback's `process` span — like a core
Subscribe `process` span — is and stays `CONSUMER` (it did **not** change):
`Consume` is a message-processing operation, not a synchronous receive.
Dashboards that filtered the pull-receive / reply spans by `CONSUMER` kind must
switch to `CLIENT`; filters for `Consume` (durable-consumer processing) spans
stay on `CONSUMER`.

### Span Names (upstream-owned; changed in otel-nats v0.9.0)

Span names follow the semconv v1.39.0 messaging shape
`{messaging.operation.name} {destination}` — operation first, and the
destination **only when a low-cardinality one exists**. They are emitted
entirely by the upstream layer: `otel-nats` exposes no span-name formatter, so
unlike the data-store integrations (ADR 0023, which explicitly scopes itself out
of messaging) the SDK neither sets nor rewrites them. This table is therefore
the baseline an upstream bump is diffed against, and `TestSpanNames_*` in
`nats/conn_test.go` pins it.

| Path | Span name | Destination used |
|---|---|---|
| `Publish` / `PublishMsg` (core and JetStream) | `publish {subject}` | The caller's concrete subject. |
| `Request` / `RequestMsg` (and their `WithContext` forms) | `request {subject}` | The caller's concrete subject. |
| Subscribe / QueueSubscribe handler | `process {subscription subject}` | The **registered** subject, so a wildcard subscription (`orders.*`) is what the name carries — not the delivered subject, which stays on `messaging.destination.name`. |
| JetStream `Consume` callback | `process {filter subject}` | The consumer's filter subject when single-valued; falls back to the concrete delivered subject when the consumer has no filter, several filters, or an unobservable filter configuration. |
| JetStream pull-receive (`Next` / `Messages` / `Fetch` / `FetchBytes` / `FetchNoWait`) | `receive {filter subject}` | Same resolution as `Consume`. |
| Reply-receive (`recordReply`) | `receive` | **None** — see below. |
| Any span whose resolved destination is a **reply inbox** | `publish` / `process` / `receive` | **None** — the inbox is auto-generated and single-use, so semconv directs omitting `{destination}` rather than substituting it. Covers a reply published via `conn.Publish(msg.Reply, …)` and a handler subscribed on an inbox, not just the reply-receive span. |
| NATS-server trace events (`Nats-Trace-Dest`) | `nats.{hop kind}.{hop type}` | Not a messaging span; carries no subject. |

One exception to the inbox rule: a subscription or consumer filter that is
*only* an inbox prefix plus wildcards (`_INBOX.>`) **keeps** its destination in
the name. It is a fixed low-cardinality string the subscriber declared, so it
qualifies as `messaging.destination.template` — semconv's first choice for
`{destination}` — while the temporary/anonymous exclusion applies to the second
choice (`messaging.destination.name`) only. A filter carrying a literal token
(`_INBOX.<nuid>.>`) is unbounded and still drops the destination.

**Migrating from otel-nats v0.8.0 and earlier**: publish spans were
`send {subject}`, request spans `{subject} request`, and every inbox-destination
span carried its inbox (`receive {inbox}`, `publish {inbox}`,
`process {inbox}`); JetStream consumer spans used the concrete delivered subject
rather than the filter. Update any dashboard, TraceQL query, alert or
`spanmetrics` rule keyed on those names.

### Core and JetStream Attributes

| Key | Type | Notes |
|---|---|---|
| `messaging.system` | string | Constant `"nats"`. |
| `messaging.destination.name` | string | NATS subject (e.g. `events.created`). Always the **concrete** subject, whatever the span name uses. |
| `messaging.destination.template` | string | The bounded destination the span name used, emitted only when it differs from the concrete subject — i.e. a wildcard subscription subject or a single-valued wildcard JetStream consumer filter. Added in otel-nats v0.9.0. |
| `messaging.destination.temporary` | boolean | `true` on every span whose destination is a request/reply inbox. This is the marker that explains an omitted destination in the span name, and the one to exclude on when building metric labels. Added in otel-nats v0.9.0. |
| `messaging.destination.anonymous` | boolean | `true` on the same spans — an inbox subject is auto-generated. Added in otel-nats v0.9.0. |
| `messaging.operation.type` | string | `send`, `receive`, or `process`. The JetStream pull-**receive** spans (`Next`/`Messages`/`Fetch`/`FetchBytes`/`FetchNoWait`) carry `receive` since otel-nats v0.7.0; the `Consume` callback span carries `process`. |
| `messaging.operation.name` | string | `publish`, `request`, `receive`, or `process`. `request` is emitted (with operation.type `send`) on `Conn.Request`'s producer span since otel-nats v0.6.0; plain publishes stay `publish`. |
| `messaging.message.body.size` | int | Emitted when payload is non-empty. |
| `messaging.message.conversation_id` | string | Request/reply inbox, on every span whose destination is an inbox (otel-nats v0.9.0 generalized it from the reply-receive span alone). On the requester's "send" span to an ordinary subject it is set (late) once a reply arrives; see the Reply-Receive Span section. |
| `messaging.consumer.group.name` | string | Queue group, and the JetStream consumer/durable name (otel-nats v0.7.0 moved the consumer name onto this standard key). |
| `server.address` | string | NATS endpoint host. |
| `server.port` | int | NATS endpoint port, omitted for default port 4222. |

As of otel-nats v0.7.0 the JetStream consumer/durable name is attached under
the semconv v1.39.0 key `messaging.consumer.group.name` (v0.6.0 used the
non-semconv literal `messaging.consumer.name`, which the SDK previously
documented as a deviation — that deviation is now resolved). Dashboards keyed
on the old `messaging.consumer.name` attribute must be updated.

### Reply-Receive Span (`Conn.Request`, upstream-owned since v0.6.0)

On every successful `Request`, upstream `recordReply` emits a short `receive`
span (`SpanKind` **CLIENT** since v0.7.0; was CONSUMER in v0.6.0). Since
otel-nats v0.9.0 the name is **bare** — the reply inbox is a temporary,
anonymous destination, so it is omitted from the name and carried on
`messaging.destination.name`, `messaging.message.conversation_id`,
`messaging.destination.temporary` and `messaging.destination.anonymous`
instead. Correlate by attribute, not by name. When the reply carries a trace
context (the responder replied via `Conn.Respond` or any traced publish
path), this span is **parented under the responder's remote reply-send context
and carries a link to it**, so it lands in the responder's trace; when the
reply has no trace context (raw `msg.Respond`, untraced responder) the span is
still emitted, parented on the caller's ctx, with no link.

Correlation across the exchange (v0.7.0): the requester's "send" span, this
reply-receive span, and the responder's process span are joinable by
`messaging.message.conversation_id` (the reply inbox) as well as by the span
link. On the "send" span the inbox is set **late** — after a reply arrives, via
a `SetAttributes` call before `End()` — so a request that times out or errors
never records `conversation_id`, and samplers (which only see span-start
attributes) never observe it. This is spec-conformant (the key is Recommended,
not Required).

JetStream spans omit `conversation_id` **for ordinary subjects**: a JetStream
message's `Reply` is the native `$JS.ACK.…` acknowledgement subject, not a
conversation ID. The exception, added in otel-nats v0.9.1, is a JetStream
message whose own **subject** is an inbox — a stream over `_INBOX.>`, which is
how request/reply-over-JetStream makes replies durable. Those spans are treated
exactly like the core NATS inbox paths: destination dropped from the name,
`conversation_id` / `temporary` / `anonymous` set. A request addressed *at* an
inbox keeps the `conversation_id` it recorded at span start (v0.9.1 stopped
`recordReply` overwriting it with the request's own reply inbox, which had left
the attribute holding a value no sampler ever observed); the nested conversation
stays on the reply-`receive` span, which is the span that reply belongs to.

`messaging.message.body.size` on the "send" span reports the **request**
payload size (v0.7.0 fixed a v0.6.0 bug where `recordReply` overwrote it with
the reply size). The reply size lives on this reply-receive span, where it
belongs.

Two changes from the pre-v0.6.0 o11y-owned reply-link span: the span now
lives in the responder's trace rather than the requester's (the link still
provides cross-trace correlation in both directions), and the facade's
variadic `attrs` injection point was removed — upstream offers no
caller-attribute hook on this span. Attach domain identifiers to your own
ambient span instead.

### Upstream NATS Trace-Event Attributes

`otel-nats` also emits NATS-server infrastructure trace-event spans when the
optional `Nats-Trace-Dest` flow is enabled. These use intentionally
NATS-specific keys such as `nats.server.name`, `nats.event.type`, and
`nats.subject`; they are listed as a documented deviation because OTel
semconv has no direct stable equivalent for the NATS server trace-event
payload.

### Known Cardinality Risks

- `messaging.destination.name` per raw subject can explode if applications
  publish to unbounded subject spaces (e.g. `events.user.<userID>`). Use
  bounded subject templates or hash the dynamic portion before publishing.
- **The same subject reaches the span name, where it costs more.** Trace
  backends turn span names into a dimension (Jaeger's operation list, the
  `spanmetrics` connector), so an unbounded name is an unbounded series, not
  merely a stored value. otel-nats v0.9.x bounds every case it can see —
  inbox destinations lose the segment, wildcard subscriptions and consumer
  filters supply a bounded one — but two cases remain, both structurally
  invisible to the library:
  - **Subjects that embed identifiers** (`orders.12345.created`) on paths with
    no subscription or filter to resolve against: every publish and request
    span, plus JetStream consumers with no filter or several wildcard filters.
    Upstream deliberately does not infer a template (semconv permits recording
    a *known* `messaging.destination.template`, never inferring one) and neither
    does the SDK.
  - **A peer on a custom inbox prefix this connection does not share**, seen
    only as a concrete subject — a manual `conn.Publish(peerInbox, …)` or a
    handler subscribed on a foreign-prefix inbox.

  Bound both in the collector, where the subject pattern is known, with the
  `span` processor's `name.to_attributes` rules — e.g.
  `^receive orders\.(?P<orderId>[^.]+)\.created$`. This rewrites the name only;
  `messaging.destination.name` stays concrete by design.

---

## Database - MongoDB

Spans and operation-duration metrics are emitted by the official contrib
`go.opentelemetry.io/contrib/instrumentation/go.mongodb.org/mongo-driver/v2/mongo/otelmongo`
CommandMonitor, wrapped by `github.com/flywindy/o11y/mongo`. Connection-pool
metrics are emitted by the SDK-owned PoolMonitor observer accepted in ADR 0014.
See ADR 0014 and ADR 0021.

`network.peer.address` and `network.peer.port` are derived by otelmongo from
`event.CommandStartedEvent.ConnectionID`. The v2 driver formats that identifier
as `"<host>:<port>[-<n>]"`, where `n` is a process-global counter incremented
for every connection the process opens, and otelmongo's `net.SplitHostPort` call
rejects the bracket and falls back to the whole identifier as the address plus a
hardcoded 27017 as the port. The `mongo` package therefore strips the counter
before otelmongo reads the event (`mongo.normalizeConnectionID`), on the span
and metric paths alike, so the address is bounded by the deployment's server
count and the port is the one the driver connected to. As a backstop against a
future upstream format change, the export boundary also caps the metric at 50
distinct `network.peer.address` values and collapses the rest to `other`; a real
topology never approaches that, so an `other` series there means the identifier
stopped being an address.

### Instruments

| Name | Kind | Unit | Attributes |
|---|---|---|---|
| `db.client.operation.duration` | Float64Histogram | `s` | `db.system.name`, `db.operation.name`, `network.peer.address`, `network.peer.port`, `error.type` |
| `db.client.connection.count` | Int64UpDownCounter | `{connection}` | `db.system.name`, `db.client.connection.pool.name`, `db.client.connection.state`, `server.address`, `server.port` |
| `db.client.connection.idle.min` | Int64UpDownCounter | `{connection}` | `db.system.name`, `db.client.connection.pool.name`, `server.address`, `server.port` |
| `db.client.connection.max` | Int64UpDownCounter | `{connection}` | `db.system.name`, `db.client.connection.pool.name`, `server.address`, `server.port` |
| `db.client.connection.pending_requests` | Int64UpDownCounter | `{request}` | `db.system.name`, `db.client.connection.pool.name`, `server.address`, `server.port` |
| `db.client.connection.timeouts` | Int64Counter | `{timeout}` | `db.system.name`, `db.client.connection.pool.name`, `server.address`, `server.port` |
| `db.client.connection.create_time` | Float64Histogram | `s` | `db.system.name`, `db.client.connection.pool.name`, `server.address`, `server.port` |

Histogram boundaries come from the SDK's configured latency buckets (`WithHistogramBuckets`, default `DefaultLatencyBuckets()`), shared with the HTTP histograms — the option is one knob for all of them.

### Expected Attributes

| Key | Type | Notes |
|---|---|---|
| `db.system.name` | string | Constant `"mongodb"`. |
| `db.namespace` | string | Database name. |
| `db.collection.name` | string | Collection name. |
| `db.operation.name` | string | Wire command name (`insert`, `find`, `getMore`, `createIndexes`, ...). |
| `network.peer.address` | string | MongoDB server address, parsed from the driver connection identifier after the SDK strips its per-connection counter (see the note above). |
| `network.peer.port` | int | MongoDB port, from the same identifier; 27017 when it carries none. |
| `network.transport` | string | Constant `"tcp"` on command spans; filtered out of the metric view. |
| `error.type` | string | Present on `db.client.operation.duration` when an operation fails. |
| `db.client.connection.pool.name` | string | Pool grouping label, derived as `mongo-<primary-host>-<n>` where `<n>` is a process-local sequence that keeps separate clients on the same host distinct, or set by `mongo.WithPoolName`. |
| `db.client.connection.state` | string | Present only on `db.client.connection.count`; values are `used` or `idle`. |
| `server.address` | string | MongoDB pool server address parsed from `event.PoolEvent.Address`. |
| `server.port` | int | MongoDB pool server port parsed from `event.PoolEvent.Address`, when present. |

### Explicitly NOT Emitted by Default

| Key | Reason |
|---|---|
| `db.query.text` | Query documents routinely contain PII and secrets. Future opt-in must carry an explicit warning. |
| Response document contents | Same rationale. |
| `db.client.connection.idle.max` | MongoDB exposes no max-idle pool option. |
| `db.client.connection.wait_time` | Not cleanly derivable from MongoDB v2 pool events. |
| `db.client.connection.use_time` | Not cleanly derivable from MongoDB v2 pool events. |

### Document Trace Propagation

The MongoDB facade does not inject `_oteltrace` into persisted business
documents. ADR 0021 directs asynchronous MongoDB-sourced workflows to carry
trace context on an explicitly modelled outbox/event envelope and message
headers instead.

---

## Database - Redis / Valkey

Spans and metrics are emitted by the SDK-owned
`github.com/flywindy/o11y/redis` wrapper for
`github.com/redis/go-redis/v9`. The wrapper does not call
`redisotel.InstrumentTracing` or `redisotel.InstrumentMetrics`; see ADR 0013.

### Span Attributes

| Key | Type | Notes |
|---|---|---|
| `db.system.name` | string | Constant `"redis"` for Redis and Valkey backends. |
| `db.operation.name` | string | Uppercase command name such as `GET`, or `pipeline` for batches. |
| `db.namespace` | string | Selected Redis DB number, when known. |
| `db.operation.batch.size` | int | Pipeline user-command count when the effective count is at least 2. |
| `db.query.text` | string | Only when `redis.WithCommandTextEnabled(true)` is used; truncated to 1 KiB. |
| `error.type` | string | Emitted for errors except `redis.Nil`, which is treated as a cache miss success. |
| `redis.error.kind` | string | SDK-owned closed enum: `pool_timeout`, `client_timeout`, `client_canceled`. |
| `server.address` | string | Redis endpoint host, or go-redis sentinel placeholder when that is all the client exposes. |
| `server.port` | int | Redis endpoint port when the address parses as `host:port`. |

### Instruments

| Name | Kind | Unit | Attributes |
|---|---|---|---|
| `db.client.operation.duration` | Float64Histogram | `s` | `db.system.name`, `db.operation.name`, `server.address`, `server.port`, `error.type` |
| `db.client.connection.count` | Int64ObservableUpDownCounter | `{connection}` | `db.system.name`, `db.client.connection.pool.name`, `db.client.connection.state`, `server.address`, `server.port` |
| `db.client.connection.idle.max` | Int64ObservableUpDownCounter | `{connection}` | `db.system.name`, `db.client.connection.pool.name`, `server.address`, `server.port` |
| `db.client.connection.idle.min` | Int64ObservableUpDownCounter | `{connection}` | `db.system.name`, `db.client.connection.pool.name`, `server.address`, `server.port` |
| `db.client.connection.max` | Int64ObservableUpDownCounter | `{connection}` | `db.system.name`, `db.client.connection.pool.name`, `server.address`, `server.port` |
| `db.client.connection.timeouts` | Int64ObservableCounter | `{timeout}` | `db.system.name`, `db.client.connection.pool.name`, `server.address`, `server.port` |
| `db.client.connection.create_time` | Float64Histogram | `s` | `db.system.name`, `db.client.connection.pool.name`, `server.address`, `server.port` |

Histogram boundaries come from the SDK's configured latency buckets (`WithHistogramBuckets`, default `DefaultLatencyBuckets()`), shared with the HTTP histograms — the option is one knob for all of them.

`db.client.connection.pool.name` is `redis.WithPoolName` when set. Otherwise
it is `<base>-<n>`: the base is `redis-<host>:<port>` for a single-node client,
`redis-<socket-path>` over a Unix socket, `redis-sentinel` for a Sentinel
failover client, and `redis` for any other address; `redis-cluster-<seed>` or
`redis-ring-<shard>` for a Cluster or Ring client (the first configured seed
address or shard name in string order), or `redis-cluster` / `redis-ring`
with none configured, which includes a Sentinel client go-redis builds as a
`ClusterClient`.
`<n>` is the lowest number whose name no other live pool holds. Cluster and
Ring append `/<shard-addr>` per shard. The `used` and `idle` states of
`db.client.connection.count` always sum to the pool total: idle is capped at
the total and used floored at zero.

### Explicitly NOT Emitted by Default

| Key | Reason |
|---|---|
| `db.connection_string` | May contain credentials in Redis URLs. |
| `db.system` | Legacy semconv key replaced by `db.system.name`. |
| `db.statement` | Legacy semconv key replaced by opt-in `db.query.text`. |
| `code.function`, `code.filepath`, `code.lineno` | Would describe instrumentation internals rather than application call sites. |

### Commands Not Instrumented

| Command class | Behavior |
|---|---|
| Pub/Sub (`PUBLISH`, `SUBSCRIBE`, `PUBSUB`, …) | Always skipped; belongs to the `messaging.*` model, not `db.*` (ADR 0013 §11). |
| Connection lifecycle (`AUTH`, `HELLO`, `SELECT`, `READONLY`, `CLIENT SETINFO` / `SETNAME`) | Always skipped; client-issued on connect. Skipping `AUTH` also keeps credentials out of `db.query.text`. `READONLY` is intentional control-plane suppression — a deliberate `ClusterClient.ReadOnly` call is also dropped (it cannot be distinguished by name from the auto-issued one). |
| Caller-listed commands | Skipped when passed to `redis.WithIgnoredCommands(...)` (matched by verb, case-insensitive). |
| Commands without a parent span | Skipped when `redis.WithRequireParentSpan(true)` is set. Off by default. |

Skipped commands emit neither a span nor a `db.client.operation.duration`
sample. Deliberate `CLIENT` subcommands (`LIST`, `KILL`, …) are still
instrumented.

---

## Database - Cassandra (package `github.com/flywindy/o11y/cassandra`)

Spans and metrics are emitted by the SDK-owned `cassandra` wrapper for
`github.com/gocql/gocql` via the driver's `QueryObserver` / `ConnectObserver`
seams and the SDK-owned `ExecuteBatch` batch seam. The wrapper imports no OTel
contrib instrumentation (the `otelgocql` contrib package was removed upstream);
see ADR 0019 for the design and the ADR 0008 §2 evaluation that justifies the
T3 sourcing. One CLIENT span is emitted per `ObserveQuery` callback — one per
driver attempt and per page (ADR 0019 §4).

### Span Attributes

| Key | Type | Notes |
|---|---|---|
| `db.system.name` | string | Constant `"cassandra"`. |
| `db.namespace` | string | Keyspace actually addressed: an explicit `keyspace.table` qualifier in the statement takes precedence (it overrides the session keyspace), otherwise `ObservedQuery.Keyspace` / `Batch.Keyspace()`. A batch that spans multiple keyspaces omits this attribute. |
| `db.operation.name` | string | Parsed statement verb (`SELECT`, `INSERT`, `UPDATE`, `DELETE`, …) or `BATCH`. |
| `db.collection.name` | string | Parsed table when a single table is addressed; for a batch, only when every statement targets the same table. |
| `db.operation.batch.size` | int | Statement count, on `ExecuteBatch*` spans only. |
| `db.query.text` | string | Only when `cassandra.WithQueryText(true)` is used; bound values are never captured. On batch spans this is the batch's statement texts joined with `; `. |
| `db.response.returned_rows` | int | Rows in the current page, from `ObservedQuery.Rows`. |
| `cassandra.coordinator.id` | string | Opt-In, only when `cassandra.WithHostAttributes(true)`. Coordinating node id from `ObservedQuery.Host`. |
| `cassandra.coordinator.dc` | string | Opt-In, only when `cassandra.WithHostAttributes(true)`. Coordinating node datacenter from `ObservedQuery.Host.DataCenter()`. |
| `cassandra.query.attempt` | int | SDK-owned. Driver-side attempt index (`ObservedQuery.Attempt`); span-only, never a metric label. |
| `network.peer.address` | string | Opt-In, only when `cassandra.WithHostAttributes(true)`. Actual contacted coordinator from `HostInfo` (useful under token-aware routing). |
| `network.peer.port` | int | Opt-In, only when `cassandra.WithHostAttributes(true)`. Actual contacted coordinator port. |
| `server.address` | string | On spans and the connection metrics: the node that served the operation (`ObservedQuery.Host` / `ObservedConnect.Host`), falling back to the configured contact point (batch spans use the contact point). On the query metrics: absent by default; the coordinator with `cassandra.WithCoordinatorMetricLabel(true)` — see § below. |
| `server.port` | int | On spans and the connection metrics: port of that node, falling back to the configured contact point port (defaulted from `ClusterConfig.Port`). On the query metrics: absent by default; the coordinator's port with `cassandra.WithCoordinatorMetricLabel(true)` — see § below. |
| `error.type` | string | Set on `ObservedQuery.Err` / batch error; Go type name or context sentinel. |

### Instruments

| Name | Kind | Unit | Attributes |
|---|---|---|---|
| `db.client.operation.duration` | Float64Histogram | `s` | `db.system.name`, `db.operation.name`, `db.namespace`, `db.collection.name` ‡, `server.address` §, `server.port` §, `error.type` |
| `cassandra.query.attempts` | Int64Counter | `{attempt}` | SDK-owned name. `db.system.name`, `db.operation.name`, `db.namespace`, `db.collection.name` ‡, `server.address` §, `server.port` §, `error.type`. Incremented by 1 per `ObserveQuery` callback (one per attempt and per page) — a client-side **round-trip** count covering retries, speculative executions, and paging, **not** a retries-only counter. See the note below the table. |
| `db.client.connection.create_time` | Float64Histogram | `s` | `db.system.name`, `db.client.connection.pool.name`, `server.address`, `server.port`. `server.*` is the node actually dialed (`ObservedConnect.Host`), not the contact point. |
| `cassandra.connection.attempts` | Int64Counter | `{attempt}` | SDK-owned name. `db.system.name`, `db.client.connection.pool.name`, `server.address`, `server.port`, `error.type`. |

The two histograms above (`db.client.operation.duration`, `db.client.connection.create_time`) take the SDK's configured latency buckets (`WithHistogramBuckets`), shared with the HTTP histograms.

`db.client.connection.pool.name` is the application pool label semconv
recommends on connection metrics (Recommended in v1.39.0, which asks
instrumentation lacking a pool name to synthesize a unique one). gocql exposes no
pool identifier, so it defaults to a stable value synthesized as
`cassandra/<server.address>:<server.port>/<keyspace>` — the `cassandra/` system
prefix plus semconv's suggested `server.address:server.port/db.namespace` shape
(e.g. `cassandra/10.0.0.1:9042/chat`). The keyspace suffix keeps sessions that share a
contact point but target different keyspaces distinct; sessions sharing both
should pass `cassandra.WithPoolName` to disambiguate.

**§ `server.address` / `server.port` on the query metrics.** These two labels
are **absent by default** (ADR 0019 §7, 2026-11-13 amendment). Token-aware
routing spreads queries over every node, so a per-coordinator label multiplies
the operation × keyspace × table × error series by the node count; the
configured contact point would avoid that but names a node that usually did not
serve the sample, and can differ between replicas of one service. semconv rates
`server.*` *Recommended* on `db.client.operation.duration`, so omitting it is
conformant. The span for the same attempt still reports the coordinator, and the
metric's exemplar links to it. `cassandra.WithCoordinatorMetricLabel(true)` puts
the coordinator on these two metrics; batch samples, which have no known
coordinator, stay unlabelled. With the label off nothing on these metrics
identifies the cluster, so sessions to two clusters sharing a keyspace name
report into the same series. The connection metrics are per-node regardless.

**‡ `db.collection.name` on the query metrics.** The addressed table is a metric
label on both query-path instruments, **on by default** (ADR 0019 §7,
2026-07-29 amendment). semconv v1.39.0 marks it *Conditionally Required* on
`db.client.operation.duration` — *"if readily available and if a database call is
performed on a single collection"* — and both conditions hold: the table is
already parsed for the span, and CQL has no joins. It is omitted per observation
when no single table resolves (an unparsed statement, or a batch spanning several
tables), which is that condition failing rather than a cardinality guard.

Two properties motivate it over reading table latency off spans: metrics are not
sampled (so per-table error rates and percentiles stay exact where traces would
be biased, especially under tail sampling), and the table dimension is what joins
these client-side series to the server-side `cassandra-exporter`, whose
table-level metrics carry `keyspace`/`table` labels. It also gives
`cassandra.query.attempts` a per-table breakdown of client-side round trips
(retries, speculative executions, and paging) — amplification no server-side
exporter can show, since those are driver decisions.

Note that `cassandra.query.attempts` counts round trips, **not retries**: the SDK
records one duration sample and one attempt per observer callback, so the two
advance together and their ratio is identically `1` for query traffic. Comparing
a table's attempt rate against its expected request rate surfaces amplification;
an exact per-table retry rate would need a counter restricted to non-zero attempt
indexes, which v1 does not provide.

Opt out per session with `cassandra.WithCollectionMetricLabel(false)`.

Cardinality is bounded by the `MetricViews()` allowlist installed via
`o11y.Init`'s `ExtraViews` (mirrors the redis/mongo pattern); every Cassandra
instrument above — both histograms and both attempt counters — has an allow-keys
view. Services that build their own MeterProvider must register the same views
via `sdkmetric.WithView(...)` at construction.

An allow-keys view bounds *which keys* appear, not how many values a key takes,
so `db.collection.name` additionally carries an export-boundary cap
(`o11y.WithMaxUniqueCollections`, default `200`) that collapses table values
beyond it to the literal `"other"` — the same mechanism `http.route` uses. Since
a Cassandra schema is DDL-fixed and normally in the tens of tables, an `"other"`
bucket appearing on these metrics indicates the SDK's CQL tokenizer mis-read a
statement shape and is worth investigating rather than raising the cap.

### Explicitly NOT Emitted

| Key | Reason |
|---|---|
| `cassandra.consistency.level`, `cassandra.page.size`, `cassandra.query.idempotent`, `cassandra.speculative_execution.count` | Per-query settings not exposed by the gocql v1.7.0 `ObservedQuery` payload (it has no `Query` field). Out of scope for v1; see ADR 0019 §5. |
| `db.cassandra.*` (e.g. `db.cassandra.table`, `db.cassandra.keyspace`) | Deprecated pre-stable namespace; replaced by `cassandra.*`, `db.collection.name`, and `db.namespace`. |
| `db.client.connection.count` and other pool gauges | gocql exposes no public pool-stats snapshot or pool lifecycle events; cluster/pool health comes from the server-side exporter (ADR 0019 §7). |

---

## User Identity Helpers (package `github.com/flywindy/o11y`)

ADR 0016 exposes explicit helpers and opt-in baggage materialization for the
acting user's login name. Explicit helpers are call-site controlled.
`ContextWithUser` propagates over W3C Baggage; `WithUserBaggage` materializes
the whitelisted baggage value onto this service's spans and SDK log records.

### Attributes

| Key | Type | Source | Notes |
|---|---|---|---|
| `user.name` | string | `SetUser(ctx, name)` span attribute; `UserName(name)` slog attribute; `ContextWithUser(ctx, name)` + `WithUserBaggage()` baggage materialization | Login/username of the acting user. Personal data / PII; allowed on traces and logs only, never as a metric label. |

---

## Application-Defined Baggage Attributes

ADR 0025 permits applications to register opaque W3C baggage keys through
`WithBaggageAttributes`. Each accepted key is emitted as a string attribute of
the same name on spans and SDK log records. These keys have no OpenTelemetry
semantic-convention constant: their name, meaning, and value source belong to
the application and should use an application-owned namespace such as
`app.order.id`.

Application baggage keys are never metric labels and their values never enter
span names. The SDK rejects keys owned by
the pinned semconv v1.39.0 catalog (including parameterized namespaces), keys
that can collide with Resource or log fields, and `user.name`, whose PII
contract remains under `WithUserBaggage`. See the
[Developer Guide](guide.md#application-defined-baggage-attributes) for trust
boundary, size-limit, and NATS propagation guidance.

---

## Object Storage - MinIO / S3 (package `github.com/flywindy/o11y/minio`)

Spans and metrics are emitted by the SDK-owned `minio` wrapper for
`github.com/minio/minio-go/v7`. The wrapper does not import any OTel
contrib instrumentation; per-operation spans and the duration histogram
come directly from this package. See ADR 0018 for the design and the
ADR 0008 §2 evaluation that justifies the T3 sourcing.

OTel object-store conventions are at status **Development** (only the
AWS S3 page exists, under the AWS-SDK framing), so the schema below is
package-local under the `object_store.*` namespace and shaped to mirror
current OTel naming (`db.system.name` client-perceived-dialect model,
`*.operation.name` form, snake_case-within-segment). When OTel mints a
vendor-neutral object-store convention, the migration is expected to be
a key rename, and the existing `WithAWSS3CompatAttributes` option
provides the dual-emit mechanism.

### Span Attributes

| Key | Type | Notes |
|---|---|---|
| `object_store.system.name` | string | Constant `"s3"` — the client-perceived dialect (parallel to `db.system.name="postgresql"` when pgx connects to CockroachDB). The actual backend identity comes from `server.address`, not from this key. |
| `object_store.operation.name` | string | Logical operation: `PutObject`, `FPutObject`, `FGetObject`, `GetObject`, `StatObject`, `RemoveObject`, `CopyObject`, `ListObjects`. |
| `object_store.bucket.name` | string | Bucket the operation targets. |
| `object_store.object.key` | string | Object key. Controlled by `minio.WithObjectKeyAttribute` (default on). Span attribute only — never a metric label. |
| `object_store.object.size` | int | Bytes. Set only when a real byte count is known: PutObject from caller-supplied size `>= 0`, or from `UploadInfo.Size` after a successful unknown-length upload (`-1` is never recorded as bytes); FPutObject from `UploadInfo.Size`; StatObject from `ObjectInfo.Size`. Downloads do not populate this in v1. |
| `error.type` | string | Go type name (e.g. `context.DeadlineExceeded`, `*net.OpError`) or the S3 wire code from `minio.ToErrorResponse(err).Code` (e.g. `NoSuchKey`). |
| `minio.error.kind` | string | SDK-owned closed enum: `client_canceled`, `client_timeout`, `not_found`, `access_denied`, `precondition`, `throttled`, `transport`, `server_error`, `unknown`. Span-only — never a metric label. |
| `aws.s3.bucket` | string | Opt-in via `minio.WithAWSS3CompatAttributes(true)`; dual-emitted alongside `object_store.bucket.name`. Sourced from `semconv.AWSS3BucketKey`. |
| `aws.s3.key` | string | Opt-in alias of `object_store.object.key`. Sourced from `semconv.AWSS3KeyKey`. |
| `server.address` | string | MinIO/S3 endpoint host from the caller-supplied endpoint. |
| `server.port` | int | Endpoint port; defaulted from `Options.Secure` (443/80) when the endpoint omits a port. |

### Instruments

| Name | Kind | Unit | Attributes |
|---|---|---|---|
| `minio.client.operation.duration` | Float64Histogram | `s` | `object_store.operation.name`, `object_store.bucket.name`, `server.address`, `server.port`, `error.type` |

Histogram boundaries come from the SDK's configured latency buckets
(`WithHistogramBuckets`), shared with the HTTP histograms.

Cardinality is bounded by the `MetricViews()` allowlist installed via
`o11y.Init`'s `ExtraViews` (mirrors the redis/mongo pattern). Services
that build their own MeterProvider must register the same views via
`sdkmetric.WithView(...)` at construction.

### Explicitly NOT Emitted

| Key | Reason |
|---|---|
| `cloud.provider` | The backend is not AWS; setting `aws` would be a lie. The endpoint host carries truthful backend identity. |
| `rpc.system=aws-api` / `Service.Operation` span name | The AWS-SDK RPC framing from the experimental AWS-S3 semconv is rejected — minio-go is not the AWS SDK. The compat option (§4) is scoped to attribute-key aliasing only. |
| `otel.status_code` metric label | Semconv defines values `OK`/`ERROR` only, with the attribute absent when status is `UNSET`; success/failure is encoded by the presence of `error.type` instead. |
| `object_store.multipart.upload_id` / `object_store.multipart.part_number` | Not emitted in v1: `minio-go`'s `UploadInfo` does not surface them and the optional HTTP child-span layer uses generic `otelhttp` with no S3-URL parser. Tracked under ADR 0018 Open Questions. |

---

## Database - Elasticsearch (package `github.com/flywindy/o11y/elasticsearch`)

Spans are emitted by the **first-party** OpenTelemetry instrumentation built
into `github.com/elastic/go-elasticsearch/v8` (in the shared
`github.com/elastic/elastic-transport-go/v8` transport, pinned at v8.8.0). The
SDK-owned `elasticsearch` facade wires the SDK `TracerProvider` into the client,
sets the search-body default, and normalizes span name and HTTP status (ADR
0020). The upstream is trace-only, so the **metric** below is SDK-owned: one
`db.client.operation.duration` sample per request, recorded under the
instrumentation scope `github.com/flywindy/o11y/elasticsearch` with the
**current** semconv v1.39.0 keys — it does not inherit the legacy spellings the
span carries (ADR 0027). See ADR 0020 for the span design and the ADR 0008 §2
evaluation that justifies the T2 sourcing, and ADR 0027 for the justified-T3
metric layer.

### Span Attributes (as emitted by the pinned upstream)

The pinned `elastic-transport-go/v8 v8.8.0` predates the DB semconv
stabilization and emits the **legacy** spellings. These keys are reproduced
verbatim and asserted by a compatibility test so an upstream bump that renames
them is caught (ADR 0006). The current-semconv target each one maps to is in
the right column.

| Emitted key (pinned upstream) | Type | Current-semconv target (v1.39.0) | Notes |
|---|---|---|---|
| `db.system` | string | `db.system.name` | Constant `"elasticsearch"`. |
| `db.operation` | string | `db.operation.name` | Endpoint id (e.g. `search`, `bulk`, `index`). |
| `db.statement` | string | `db.query.text` | Search-family request body. Only when `elasticsearch.WithSearchBody(true)`. |
| `db.elasticsearch.path_parts.<key>` | string | `db.operation.parameter.<key>` | Dynamic URL path segments (e.g. `path_parts.index`). |
| `db.elasticsearch.cluster.name` | string | `db.namespace` | Elastic Cloud cluster id, from response headers. |
| `db.elasticsearch.node.name` | string | `elasticsearch.node.name` | Routed node/instance, from response headers (Elastic Cloud). |
| `http.request.method` | string | (unchanged) | Underlying HTTP method. |
| `url.full` | string | (unchanged) | Request target URL. **Includes the query string**: a query-string search (e.g. `client.Search.WithQuery("...")`) puts user search terms in `?q=...`, which are recorded on the span regardless of `WithSearchBody`. `WithSearchBody` governs only the request *body* (`db.statement`). Same posture as the SDK's other `url.full`-emitting clients (http/resty); use the body DSL for sensitive search terms. |
| `server.address` | string | (unchanged) | ES host. |
| `server.port` | int | (unchanged) | ES port, when present. |
| `http.response.status_code` | int | (unchanged) | **SDK-owned (facade)** — not emitted by the upstream. Set by the facade at `Close` when the request returned a response (the terminal attempt's code across retries); omitted when the request ended in a transport error / product-check failure (see Span status). |

Span name follows the cross-package `{system.name}.{operation} {target}`
convention (ADR 0023): e.g. `elasticsearch.search my-index`. The bare upstream
names the span with just the endpoint id (`search`); the facade wraps the
`Instrumentation` `Start` (system prefix) and `RecordPathPart` (appends the
index target) to conform. A request with no index keeps the bare
`elasticsearch.{operation}` form. Applies to the supported `.Do(ctx)` /
low-level paths; typed `.Perform(ctx)` is uninstrumented upstream.

**Span status.** Transport errors and product-check failures set status = Error
via the upstream `RecordError` (with a recorded exception). HTTP error
*responses*, which the low-level API returns as `(*Response, nil)`, are
normalized by the facade at `Close` (after any `RecordError`): when the request
returned a response it records `http.response.status_code` and sets status =
Error for status `> 299` — the same boundary as the client's own
`esapi.Response.IsError`, so 3xx redirect/proxy errors are flagged alongside
4xx/5xx. Successful calls are left **UNSET** (no forced `Ok`); a request retried
from a 5xx to a 2xx is not marked Error. **Typed client:** the generated
endpoints accept some non-2xx statuses as normal results (a 404 from `Get`,
`Delete`, `Exists`, `ClearScroll`, … returns with a nil error) and surface only
rejected statuses through `RecordError` (a `*types.ElasticsearchError` from `Do`
terminators, the generated rejected-status error from `IsSuccess` terminators);
the facade follows that contract, so an accepted status is UNSET with
`http.response.status_code` recorded, and only a rejected one is Error
(ADR 0027 §3). When `RecordError` already fired (a
terminal transport error, cancellation, or product-check failure) the facade
defers to it and emits no status code, so a stale code from an earlier retried
attempt is never reported. `error.type` is not synthesized — classify failures
by status + `http.response.status_code`.

### Instruments

| Name | Kind | Unit | Attributes |
|---|---|---|---|
| `db.client.operation.duration` | Float64Histogram | `s` | `db.system.name`, `db.operation.name`, `db.collection.name` ‡, `server.address`, `server.port`, `error.type` (failures only), `db.response.status_code` (HTTP failures only). One sample per request, measured `Start → Close` (spans retries and the product check, like the span); scope `github.com/flywindy/o11y/elasticsearch`. |

- Histogram boundaries come from the SDK's configured latency buckets
  (`WithHistogramBuckets`), shared with the HTTP histograms.
- `db.operation.name` is the endpoint id the generated API passes to the
  instrumentation (`search`, `bulk`, `index`, `indices.create`, …) — a fixed set.
- `server.address` / `server.port` are the node the **terminal** attempt was
  routed to (the transport rewrites the request URL per attempt); omitted when
  the transport never selected a node.
- `error.type` follows the same terminal-outcome rule as the span status
  (ADR 0027 §3): the HTTP status code as a string (`"429"`, `"500"`, `"302"`)
  when the response is an HTTP failure under the client API's own contract —
  low-level: status `> 299` (`esapi.Response.IsError`); typed: the endpoint
  rejected it (an `ElasticsearchError` from a `Do` terminator, or the generated
  rejected-status error from an `IsSuccess` terminator), so a status the
  endpoint accepts (a `Get`/`Exists` 404) is **not** a failure — and, for a
  terminal failure
  with no usable response (transport failure, cancellation, product-check
  failure),
  `context.Canceled` / `context.DeadlineExceeded` or the Go error type. Absent
  on success. A status stashed from an earlier retried attempt is never used.
  Reported values (semconv asks for the list): `"300"`–`"599"`,
  `context.Canceled`, `context.DeadlineExceeded`, the terminal transport
  error's Go type unwrapped past `fmt` wrappers (`*net.OpError`,
  `*net.DNSError`, `*tls.CertificateVerificationError`, `*url.Error`),
  `*errors.errorString` (product-check failure), and typed-client decoder
  types such as `*json.SyntaxError`.
- `db.response.status_code` is the domain-specific status attribute semconv
  recommends alongside `error.type`: for Elasticsearch it is the HTTP status of
  the terminal response, recorded only when that response is an HTTP failure
  under the same rule (so its values equal the status branch of `error.type`,
  and successful requests — accepted typed 404s included — add no series).
- `db.namespace` is **not** a metric label: the cluster name is only available
  from Elastic Cloud response headers.

**‡ `db.collection.name` on the metric** (ADR 0027 §4) is the index path part,
**on by default**, emitted only when the request addresses exactly one index:
omitted when there is no index path part (cross-index `_search`,
`cluster.health`, a `bulk` whose index is set per action line) and for a
comma-separated multi-index list (`WithIndex("a", "b")`), which is semconv's
"single collection" condition failing. A wildcard or alias (`logs-*`) is one
addressed name and is kept as written. Opt out per client with
`elasticsearch.WithCollectionMetricLabel(false)` — advisable when index names
roll by date. Cardinality is bounded by the `MetricViews()` allow-keys view
installed via `o11y.Init`'s `ExtraViews`, and `o11y.WithMaxUniqueCollections`
(default `200`) collapses index values beyond the cap to `"other"` under an
Elasticsearch-specific budget, independent of the Cassandra one. Services that
build their own MeterProvider must register the views and a cap themselves.

### Explicitly NOT Emitted

| Key | Reason |
|---|---|
| `error.type` (on spans) | Neither the upstream nor the facade sets it on the span — the upstream supplies no value and the SDK does not synthesize one there. Span failures are classified by **status = Error** plus `http.response.status_code` (ADR 0020 §4 †). It **is** emitted on the metric (Instruments above). |
| `db.collection.name` (on spans) | The span records the index only as the `db.elasticsearch.path_parts.index` path variable; the transport never emits `db.collection.name` on the span (ADR 0020 §4 ‡). The metric derives it from that path part (ADR 0027 §4). |
| `db.system.name` / `db.operation.name` / `db.query.text` / `db.operation.parameter.*` (on spans) | The current-semconv spellings are not emitted on the span; the facade inherits the legacy keys above rather than normalizing at the boundary (ADR 0020 §4, option (a)). The SDK-owned metric uses the current spellings. |
| `db.namespace` (on the metric) | The cluster name is only available from Elastic Cloud response headers; not emitted as a metric label (ADR 0027 §3). |
| `db.response.status_code` (on spans) | The facade records the terminal HTTP status on the span as `http.response.status_code` (ADR 0020 §4); the metric carries `db.response.status_code` on failures (ADR 0027 §3). Successful responses carry no status on the metric. |
| Per-attempt / retry counter, transport gauges | Deferred with named triggers (ADR 0027 §8); `elasticsearch_exporter` covers server-side ES health. |

## Logs

All log records pass through the `otelslog` bridge, which applies OTel Log
Data Model attributes automatically.

### Per-Record Attributes Injected by the SDK

| Key | Source | Notes |
|---|---|---|
| `traceId` (stdout JSON) / `trace_id` (OTLP) | Active span from ctx | Via `OtelSlogHandler` on stdout path; via `otelslog` bridge on OTLP path. See ADR 0001. |
| `spanId` (stdout JSON) / `span_id` (OTLP) | Active span from ctx | Same mechanism as above. |
| `service.name` | Stdout JSON top-level field; OTLP Resource attribute | ADR 0001 Option B. |
| `environment` | Stdout JSON top-level field; OTLP Resource attribute `deployment.environment.name` | Legacy stdout name retained for backward compatibility. |

---

## Deviations / Exceptions

| Key family | Source | Reason |
|---|---|---|
| `nats.*` | `otel-nats` trace-event spans | NATS server trace-event payload fields have no direct stable OTel semconv equivalent. They are isolated to the optional infrastructure trace-event flow. |
| MongoDB operation metric `network.peer.*` labels | contrib `otelmongo` CommandMonitor | The maintained contrib instrumentation emits `network.peer.address` / `network.peer.port` for `db.client.operation.duration`; the SDK keeps those labels and filters out `network.transport` rather than forking the T2 dependency. Upstream derives both from the driver connection identifier without stripping its per-connection counter, which makes the address unbounded and the port always 27017; the SDK normalizes the identifier before otelmongo reads it rather than dropping the labels, so the peer dimension stays usable. See ADR 0014, ADR 0021 §Connection-identifier normalization, and the MongoDB section above. |
| `redis.error.kind` | `redis` wrapper | Redis-specific bounded error class that distinguishes pool exhaustion from caller cancellation/deadline without using it as a metric label. |
| `resty.error.kind`, `resty.retry.exhausted` | `resty` wrapper | Resty-specific bounded failure class and retry-budget marker. Standard `error.type` remains present; these keys preserve operator-facing retry and transport semantics without adding metric cardinality. |
| `object_store.*` namespace (`system.name`, `operation.name`, `bucket.name`, `object.key`, `object.size`) | `minio` wrapper | OTel object-store semconv is at status Development and only the AWS-S3 page exists, framed as AWS-SDK / `rpc.system=aws-api`. The SDK-owned `object_store.*` namespace is package-local but shaped to mirror current OTel naming patterns; future migration to a blessed convention is expected to be a key rename. See ADR 0018 §4 and References. |
| `minio.error.kind`, `minio.client.operation.duration` | `minio` wrapper | MinIO-specific bounded SRE classification (span-only) and per-operation duration histogram. No stable OTel object-store metric exists, so the instrument name stays package-local; standard `error.type` is co-emitted on spans and as the metric failure label. |
| Legacy ES keys (`db.system`, `db.operation`, `db.statement`, `db.elasticsearch.*`) | `go-elasticsearch/v8` first-party instrumentation | The pinned `elastic-transport-go/v8 v8.8.0` predates DB semconv stabilization and emits these deprecated spellings on its own span. A T2 facade has no seam to rewrite them, so the drift is accepted and documented (ADR 0020 §4, option (a)) rather than normalized via a span processor. A compatibility test pins the exact emitted keys; an upstream fix is inherited for free. The SDK-owned `db.client.operation.duration` (ADR 0027) is unaffected and uses the current keys. |
| `gin.error.type` | `gin` wrapper | SDK-owned rendering of gin's own error classification, which no semconv key describes: v1.39.0 has no `gin.*` namespace, and `error.type` names the error's type rather than the framework's bind/render/private/public bitmask. Carried on the `exception` event only, never as a metric label, so it adds no cardinality. Retire it if gin's classification ever gains a semconv equivalent. |
| `error.type` on gin server spans | `otelgin` v0.72.0, inherited through the `gin` facade | `otelgin` sets it whenever `gin.Context.Errors` is non-empty — on a 4xx too, where semconv's HTTP-server rule leaves it unset — to the first error's `ErrorType` (or `_OTHER` for several), where semconv would put the status code on a 5xx. The facade takes `otelgin`'s span as is rather than rewrite an upstream attribute. Since v0.72.0 `otelgin` records the same value on its server metrics; the SDK's default views drop it from all three, so the deviation stays on the span. Revisit if `otelgin` aligns with the semconv rule. |
| `pyroscope.profile.id` | `github.com/grafana/otel-profiling-go` (`otelpyroscope` v0.5.1) | Upstream-owned span attribute the SDK inherits by wrapping its TracerProvider; the SDK neither sets nor rewrites it. semconv v1.39.0 has a `profile.*` namespace (`profile.frame.type`) but nothing that identifies a profile from a span, so there is no current key to normalize to. A T2-style wrapper has no seam to rename it without also breaking Grafana's trace-to-profile lookup, which keys on this exact name. |
| `cassandra.query.attempts`, `cassandra.connection.attempts`, `cassandra.query.attempt` | `cassandra` wrapper | SDK-owned names for the client-side attempt/retry/speculative-execution signal, which server-side exporters cannot provide. semconv v1.39.0 defines no attempts metric or attribute; kept package-local (per ADR 0019 §7.B) so they are easy to retire/rename if semconv later standardizes one. |
| `o11y.export.failures` | root package exporter wrappers | SDK-owned instrument name. semconv v1.39.0 describes SDK self-metrics for exporters (`otel.sdk.exporter.span.exported`, `otel.sdk.exporter.log.exported`, `otel.sdk.exporter.metric_data_point.exported`, status Development) that count exported *items* and carry `error.type` on failure. The pinned OTLP/HTTP exporters (otlptracehttp / otlpmetrichttp v1.47.0, otlploghttp v0.23.0) already emit them, but only behind the experimental `OTEL_GO_X_OBSERVABILITY=true` opt-in and only on the **global** MeterProvider (`otel.GetMeterProvider()`), which this SDK never sets (ADR 0003); an application that wires the global to `sdk.MeterProvider()` and enables the flag gets both families on the same provider, item-level next to batch-level, with no name overlap. This counter needs no opt-in and keeps a package-local name so the two can coexist. Its attribute is the semconv `otel.component.type`. Mitigation: retire once the exporters' self-metrics are on by default and stable, at which point the item-level metrics cover the same alert. |

Any new deviation must list:

1. The non-standard key and type.
2. The reason no standard alternative works.
3. The mitigation plan or upstream spec issue link.
