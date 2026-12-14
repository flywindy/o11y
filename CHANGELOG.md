# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

While the project is pre-1.0 (no `v1.x.x` tag yet), breaking changes are
permitted between minor versions but are still listed here so external
adopters can plan their upgrades.

---

## [Unreleased]

### Upgrade notes

- **`o11yminio.New` returns an error for a nil tracer provider or meter
  provider.** It used to replace either with a no-op and return a client that
  recorded nothing. A service that passes nil now fails at construction with
  `minio new: tracer provider must not be nil` or `minio new: meter provider
  must not be nil`. Pass `obs.TracerProvider()` and `obs.MeterProvider()`,
  which are never nil (they are no-op providers when the signal is disabled).
  A nil propagator is still accepted; the wrapper does not use it.
- **`o11yresty.Wrap` / `NewClient` with a nil propagator no longer send
  `traceparent`.** A nil propagator used to be replaced by W3C Trace Context;
  it is now replaced by one that writes nothing. A service that relied on
  that default loses trace propagation on its Resty calls until it passes
  `obs.Propagator`.
- **`o11ygin.Middleware`, `o11yhttp.NewServerHandler` and
  `o11yhttp.NewTransport` with a nil argument no longer use the OpenTelemetry
  globals.** A service that passed nil and had a global tracer provider, meter
  provider or propagator installed (by its own `main` or by another library)
  got spans, metrics and propagation through those globals; it now gets none
  for the nil argument. Pass the SDK's values explicitly.

Nothing changes for a service that passes `obs.TracerProvider()`,
`obs.MeterProvider()` and `obs.Propagator`.

- **OpenTelemetry v1.47** (see Security) changes little output: a gin
  server span whose client disconnected is now marked Error with
  `error.type`, even when the response status is 2xx, so it counts in
  span-error queries. Under the SDK's default views, server metric label
  sets are unchanged unless `WithExtraHTTPServerAttributeKeys` lists
  `error.type`: `otelgin` v0.72.0 records it on its server metrics, so
  that key, absent with v0.71.0, now reaches
  `http.server.request.duration`. With `WithDisableDefaultViews()` it
  reaches all three server metrics. Separately, `otelhttp` v0.72.0 no
  longer reads a Labeler stored with `otelhttp.ContextWithLabeler` (or
  the one an `o11yhttp.NewServerHandler` request context carries) on
  outbound requests: client metrics take attributes only from
  `otelhttp.ContextWithClientLabeler`. A client call that inherited
  labels from the server Labeler loses them until it switches; the
  default client view keeps keys it allows, such as `http.route`, so
  this applies with default views too.

### Added

- **Docs**: the Developer Guide has an "Integration contract" section with the
  rules every integration package shares: providers come from the SDK and
  never from the OpenTelemetry globals; a nil tracer or meter provider is
  rejected by a constructor that can return an error and becomes a no-op in
  one that cannot; and how each package treats a nil propagator, which is not
  uniform. It also has a "Custom metrics" section, linked from the README:
  the SDK's `/metrics` serves a private registry, so collectors registered on
  the default Prometheus registry do not appear there; the Prometheus pull
  path renames instruments (`orders.processed` becomes
  `orders_processed_total`, a seconds histogram gains `_seconds`); and a
  histogram outside the SDK's views gets the OpenTelemetry default
  boundaries, shaped for milliseconds, unless it advises its own.
  `examples/metrics` now records a counter and a seconds histogram with
  explicit boundaries.

### Changed

- ADR 0003 gate (`make adr-check`): it now also rejects
  `otel.SetLoggerProvider`, which OpenTelemetry Go v1.47.0 added to the root
  package beside the deprecated `log/global.SetLoggerProvider`. A call to it
  in SDK code resolved to no gated entry and passed. No SDK code calls it.
- **Breaking** — `minio`: `New` rejects a nil tracer provider or meter
  provider instead of substituting a no-op, matching `redis.Wrap`,
  `cassandra.NewSession` and `elasticsearch.NewClient`. A nil propagator stays
  accepted, and the godoc no longer calls it required: the wrapper never
  injects trace context toward the storage backend (ADR 0018 §7).
- `resty`: `Wrap` / `NewClient` replace a nil propagator with an empty one
  rather than `propagation.TraceContext{}`. The old default sent `traceparent`
  for a caller who had passed no propagator, and without the baggage the SDK's
  own propagator carries.
- CI gate for `docs/semconv.md` (`make semconv-check`,
  `scripts/check_semconv_literals.go`): it now also rejects an attribute key
  that sits in a semconv namespace without being a key of the pinned
  `semconv/v1.39.0` package. The gate compared string literals against the
  pinned key set, so a key the pinned package does not declare — a spelling
  from an earlier semconv version such as `db.statement` or
  `db.cassandra.table`, or a typo — equalled nothing and passed; that is the
  mistake Core Principle 5 describes.
  - Only attribute-key positions are checked (`attribute.Key(k)`, the
    `attribute.String(k, v)` family, the key filters, declarations typed
    `attribute.Key`, `attribute.KeyValue{Key: k}` — also with its type
    elided in a slice or as a map value — and `attribute.Key` slices and
    maps, with or without parentheses around the called function), so metric
    names, span names and other dotted strings are left alone. A literal, a
    concatenation and a string constant declared in the same directory are
    all resolved; a variable is not followed. The positions are read from the pinned
    `attribute` package, as the keys are from the pinned semconv package.
  - A key the SDK defines itself inside a semconv namespace
    (`cassandra.query.attempt`) is allowed when `docs/semconv.md` marks it:
    a row whose last cell begins with `SDK-owned`, in a table whose first
    column is headed `Key`, with the key in backticks (`prefix.*` covers a
    whole prefix). A table inside a fenced code block is not read. `app` is a
    namespace of the pinned package, so an `app.*` key in SDK code is checked
    too. Instrument tables are not read either, so an SDK-owned
    instrument name (`cassandra.query.attempts`) is not accepted where the
    attribute (`cassandra.query.attempt`) was meant. The catalog is the
    allow-list, so there is no second list in the script to keep in step.
    The `resty.error.kind` and `resty.retry.exhausted` rows were reworded to
    follow that convention.
  - A pinned key assembled from parts (`"service." + "namespace"`) is
    reported as well; no literal equals it, so the existing rule missed it.
  - A key the pinned package builds from a prefix and a caller-supplied name
    (`db.operation.parameter.<key>` through `DBOperationParameter`,
    `http.request.header.<key>`, and the other helpers of that shape) is
    accepted: the package has no constant per key, so there is nothing to
    name it through. The prefixes are read from the pinned package too.
  - Nothing in the tree is newly reported. `docs/semconv.md` records the
    check as Enforcement Rule 2; the former rules 2 and 3 are now 3 and 4.
- k8s: removed `k8s/infrastructure/base/cassandra.yaml` and
  `k8s/infrastructure/base/elasticsearch.yaml`. No kustomization referenced
  them; the deployed specs are `base/components/cassandra/` (identical) and
  `base/components/elasticsearch/` (which had diverged: `runAsGroup: 1000`
  against the stray copy's `0`). Apply the components with
  `kubectl apply -k k8s/infrastructure/base/components/<name>`. The
  `examples/elasticsearch` header comment pointed at the removed file and now
  names the component.

### Security

- Bump OpenTelemetry Go to v1.47.0 (contrib v0.72.0, otelslog v0.21.0,
  Prometheus exporter v0.69.0, OTLP log exporter v0.23.0) for GO-2026-6975
  (memory allocation amplification in W3C baggage parsing,
  `go.opentelemetry.io/otel` before v1.47.0) and GO-2026-6974 (the attribute
  value length limit could be bypassed with U+FFFD runes; `otel/sdk`,
  `otel/trace` and `otel/sdk/log` before v1.47.0). The logs API and SDK
  (`otel/log`, `otel/sdk/log`) are stable from this release and move from
  v0.22.0 to v1.47.0; nothing in the SDK's API changes.

  Held back so the metric output stays as it was: otelgin v0.72.0 also
  records `error.type` on its three server metrics. The request-duration
  allow-list already dropped it; new default views drop that key, and only
  that key, from `http.server.request.body.size` and
  `http.server.response.body.size`, where it would add one series per Go
  error type a service pushes (ADR 0010, 2026-12-09 note). With
  `WithDisableDefaultViews()` the label is exported. Upstream changes that
  reach the output:
  - `gin` (otelgin v0.72.0): when the client disconnects and the handler
    pushes no error, the server span's status is set to Error with the
    request context's error as its description, and `error.type` is set from
    that error (`*errors.errorString` for `context.Canceled`, for example).
    v0.71.0 set the status from the response code alone, so such a span with
    a 2xx response was Unset; it now counts in span-error queries.
  - Span and log attribute values that nest slices or maps are limited to a
    depth of 64 by default (`sdk/trace`, `sdk/log`), and the slog bridge
    replaces a value nested deeper than 100 levels with
    `<max-depth-exceeded>` on the OTLP copy.
  - `OTEL_GO_X_METRIC_EXPORT_BATCH_SIZE` is no longer read.
  - Transitive bumps the new versions require, including
    `go.mongodb.org/mongo-driver/v2` v2.8.1 → v2.9.1 (required by otelgin
    v0.72.0) and `prometheus/common` v0.70.1 → v0.72.0.
- Signature Version 4 presigned URLs are now redacted. The SDK replaced the
  values of the four query parameters semconv v1.39.0 names for `url.full`
  (`AWSAccessKeyId`, `Signature`, `sig`, `X-Goog-Signature`); its two AWS keys
  are the Signature Version 2 spellings, and `minio-go` and the current AWS
  SDKs presign with Version 4, whose parameters none of the four matches. The
  values of `X-Amz-Signature`, `X-Amz-Credential` (the access key ID and its
  scope) and `X-Amz-Security-Token` (the session token of a temporary
  credential) are now replaced by `[redacted]` as well, matched
  case-insensitively and after percent-decoding like the other four.
  - `resty`: a presigned URL fetched through `o11yresty.Wrap` / `NewClient`
    was recorded on the span's `url.full` attribute as sent, and in the status
    description and `exception.message` of a failed request, so anyone with
    trace access could replay it until it expired. All three now carry the
    key with `[redacted]` for its value; the request itself is unchanged.
  - Endpoint redaction (`WithOTLPEndpoint`, `WithProfilingEndpoint` and the
    other configured endpoints, in the SDK's own log records and in the errors
    `Shutdown` / `ForceFlush` return) applies the same list. As with the
    existing four keys, a log line holding one of these parameters that the
    SDK did not redact itself is replaced wholesale by `[endpoint redacted]`.
  - The other Version 4 parameters (`X-Amz-Algorithm`, `X-Amz-Date`,
    `X-Amz-Expires`, `X-Amz-SignedHeaders`) are left readable.
  - `o11yhttp.NewTransport` is unchanged: otelhttp strips userinfo from
    `url.full` and records the query string as sent, for these keys as for
    the four above (see the `url.full` row in `docs/semconv.md`).
- `elasticsearch`: `NewClient` and `NewTypedClient` no longer return an error
  that quotes a malformed address. go-elasticsearch accepts credentials in an
  address (`https://user:pass@host:9200`) and returns net/url's parse error for
  one it cannot parse, which quotes the address verbatim; the facade wrapped
  it unchanged. An address fails to parse when its password holds a character
  that needed percent-encoding (a space, `/`, `#`, `?`, or a `%` that does not
  start an escape, among others), so the error appeared
  on the deployments that keep the secret in the URL, and
  `slog.Any("error", err)` sent it to stdout and the OTLP log pipeline.
  - The error now names the address by position and keeps the reason:
    `elasticsearch new client: cannot parse address 2 of 3 in cfg.Addresses:
    invalid URL escape (the address is not shown because it may carry
    credentials)`. It reads `in ELASTICSEARCH_URL` when the addresses came
    from that variable.
  - The reason is not repeated verbatim either: net/url quotes a piece of the
    input in some of its errors, and for a URL with credentials that piece can
    come from the password (`invalid URL escape "%ZZ"`, `invalid port ":pa"
    after host`). The quoted piece is dropped and the rest kept; a reason the
    facade does not recognise is reported as `not a valid URL`.
  - The error does not unwrap to the upstream one, so `errors.Unwrap` does
    not bring the address back. The upstream constructors return plain text
    errors, so there was nothing in the chain for `errors.Is` / `errors.As`
    to match. Code that matched on the old message text (`cannot create
    client: cannot parse url: …`) needs updating.
  - Other constructor errors (both `Addresses` and `CloudID` set, a malformed
    `CloudID`, the nil-provider errors) are unchanged.

- go1.26.12 is now the recommended toolchain. It fixes five standard-library
  advisories: GO-2026-7037 (excessive allocations in media type parsing),
  GO-2026-7039 (small multipart field names pinning large
  `Content-Disposition` headers in memory), GO-2026-7049 (an HTTP/2
  connection through an HTTPS proxy pooled under the target's authority),
  GO-2026-7051 (excessive CPU in `net/http` IDNA processing) and
  GO-2026-7052 (excessive CPU in `httputil.ReverseProxy` forwarding many
  trailers). CI's govulncheck and the Makefile's tool builds move to it. Any
  Go 1.26.x still builds against this SDK.
- `golang.org/x/net` moves from v0.61.0 to v0.64.0, an indirect dependency,
  for the `x/net` copies of GO-2026-7051 and GO-2026-7052. Its requirements
  move `golang.org/x/crypto` to v0.60.0, `x/sys` to v0.50.0 and `x/text` to
  v0.44.0, and `x/text` v0.44.0 moves `x/sync` to v0.25.0.

### Fixed

- `gin`, `http`: `o11ygin.Middleware`, `o11yhttp.NewServerHandler` and
  `o11yhttp.NewTransport` passed a nil tracer provider, meter provider or
  propagator straight to otelgin / otelhttp, which read a nil as "not set" and
  fall back to `otel.GetTracerProvider()`, `otel.GetMeterProvider()` and
  `otel.GetTextMapPropagator()`. A nil argument — an unset struct field, a
  disabled-signal code path — therefore recorded on whatever was installed
  process-wide, while the godoc of all three said that never happens. Each nil
  is now replaced by an implementation that does nothing (a no-op provider, an
  empty propagator); none of the three has an error to return.
- One rule now covers a nil tracer provider or meter provider in every
  integration: a constructor that can return an error rejects it, and one that
  cannot substitutes a no-op. A nil no longer selects an OpenTelemetry global
  in any of them.
- The propagator is not under that rule, and is not uniform. Where it is used
  and the constructor has no error to return, a nil one becomes an empty
  propagator (`gin`, `http`, `resty`). `nats` uses it and rejects nil. Two
  constructors take a propagator they do not use and disagree: `minio.New`
  accepts nil, and `mongo.Instrument` / `Connect` still reject it (unchanged
  here; `mongo` keeps the parameter for outbox / envelope helpers it does not
  have yet). `redis`, `cassandra` and `elasticsearch` take no propagator.
- CI gate for ADR 0003 (`make adr-check`, `scripts/check_integrations.go`):
  the check that SDK code sets no OpenTelemetry global missed three of the six
  functions that do. It held one list of names and matched it against
  `go.opentelemetry.io/otel` alone, so its `SetLoggerProvider` entry could
  never fire (the logs global is `go.opentelemetry.io/otel/log/global`), and
  `otel.SetErrorHandler` and `otel.SetLogger` were not listed. It now matches
  on the package path and the function name together, and reports
  `otel.SetTracerProvider`, `otel.SetTextMapPropagator`,
  `otel.SetMeterProvider`, `otel.SetErrorHandler`, `otel.SetLogger` and
  `log/global.SetLoggerProvider` — through an import alias or a dot import,
  and as a bare reference as well as a call, including in an expression the
  gate's per-file type check skips (a map value under a key it cannot
  evaluate), where a local binding of the same name is honoured within its Go
  scope. No SDK code called any of them,
  so nothing changes at run time. The root `examples/` directory is no longer
  scanned: its programs are applications, which ADR 0003 leaves free to set
  globals, and the README's recommended wiring
  (`otel.SetErrorHandler(obs.ErrorHandler())`, `otel.SetLogger(obs.Logr())`)
  would otherwise fail the gate in an example. The script gains tests, run by the same
  target and workflow step; ADR 0003's Decision section lists the six, and a
  test keeps that list and the gate's identical.
- Docs: corrected statements that no longer matched the code.
  - `docs/guide.md` said single-message JetStream `Consumer.Next` is not
    wrapped; it is, and returns the receive-span context.
  - The Developer Guide and the log-provider godoc named the resource
    attribute `deployment.environment`; the SDK emits
    `deployment.environment.name`.
  - The README pointed `o11yhttp` users at a metric-attribute option that
    otelhttp has deprecated; it now shows the `otelhttp.Labeler` route.
  - The `nats.Conn` godoc listed `Request` among the methods inherited from
    the embedded connection, while `Request` and `RequestMsg` are ctx-first
    overrides, and it left out `Respond` and `JetStream`.
  - The `mongo.WithPoolName` godoc described a default pool name that the
    code does not produce; it now gives the actual `mongo-<host>-<n>` form.
  - Two dead links: the guide's `prometheus.yaml` path and AGENTS.md's
    `kubectl apply -k k8s/infrastructure/base`, which has no kustomization.
- Docs: local profiling instructions disagreed on where `localhost:4040` goes.
  On the kind cluster it is a host port mapped to the Pyroscope Service, so a
  `go run` process sends profiles straight to Pyroscope; only in-cluster
  workloads go through Alloy. The README, the Developer Guide, the examples
  README and the `examples/profiling` header comment now say so. The guide's
  and the example's instruction to port-forward Alloy is removed: it competes
  for host port 4040, which kind already maps to Pyroscope.
- Docs: `examples/README.md` said no example passes `WithOTLPEndpoint`, so the
  standard `OTEL_EXPORTER_OTLP_*` variables redirect them all.
  `examples/profiling` passes its own `OTLP_ENDPOINT` variable to
  `WithOTLPEndpoint` and `WithMetricsOTLPEndpoint`, so those variables do not
  change where it exports (`Init` still rejects a malformed one); the README
  now names the exception and the variable to set. The example also treats a
  blank `OTLP_ENDPOINT` as unset, where it used to fall through to the
  standard variables.
- Examples: a failing example's error log now reaches OTLP, not only the
  console.
  Ten examples called `os.Exit(1)` after a successful `Init`, which skips the
  deferred `Shutdown`, so the buffered error log was never exported. The six
  examples that already used `run()` logged the error in `main` with the
  default logger after `Shutdown` had run, so it reached stderr only. All 18
  (with `gin` and `profiling`, whose only exit was an `Init` failure) now log
  the failure through `obs.Logger` in a deferred function inside `run()`,
  registered after the `Shutdown` defer so it runs first, and `main` only sets
  the exit status. `gin` and `background` now also exit with status 1 when
  their HTTP server fails to listen; before, `gin` logged it and exited 0, and
  `background` logged it and kept waiting for a signal.
- `examples/nats-ws-browser`: the backend's reply span and the browser's
  publish span set `messaging.operation.type` to `publish`, which semconv
  v1.39.0 does not define. Both now use `send`. The backend also drops its own
  NATS header carrier for `o11ynats.Inject` / `o11ynats.Extract`.


---

## [0.15.0] - 2026-11-13

### Upgrade notes

The sections below have the details; the items that change what a service
sees on rollout are:

- **`cassandra` query metrics drop `server_address` / `server_port`.**
  `db.client.operation.duration` and `cassandra.query.attempts` no longer
  carry the coordinator, so the per-node series end and one series without
  the two labels begins. Dashboards and alerts that group or filter these two
  metrics by `server_address` need updating; totals across nodes are
  unchanged. Nothing on these metrics identifies the cluster any more, so a
  process with sessions to two clusters that share a keyspace name reports
  both in the same series. `cassandra.WithCoordinatorMetricLabel(true)` keeps
  per-coordinator labels.
- **go1.26.11 or later is recommended** (it carries the fixes for
  GO-2026-6809 and GO-2026-6859). Go 1.26.0 is still the minimum, and any
  1.26.x builds against this release.
- **`klauspost/compress` moves to v1.20.2** (GO-2026-6865), an indirect
  dependency through `nats.go`.
- **`nats` calls that used to panic now return an error or do nothing:**
  `MessagesContext.Next` returns a non-nil ctx on error, `Fetch` /
  `FetchNoWait` reject a negative batch, and `Inject` / `Extract` ignore a
  nil message or propagator.

### Added

- CI gate for `docs/semconv.md` Enforcement Rule 1: `make semconv-check`
  (`scripts/check_semconv_literals.go`, run by the ADR Check workflow and by
  `make lint`) fails when SDK code writes a semconv attribute key as a string
  literal instead of using the pinned `semconv/v1.39.0` constant. The key set
  is read from the pinned package itself. `_test.go` files, the root
  `examples/` directory and generated files are exempt. The five literals it
  found (`service.name` on the stdout logger and the four identity keys in the
  baggage reservation list) now use the constants; output is unchanged.

### Changed

- `make sast` and the CI `sast` job run every gosec rule at every severity,
  not only the hardcoded-credential rule (G101), and fail when gosec reports
  a package it could not analyse (no more `-quiet`, which hid those errors
  whenever no finding was left). The other rules reported 32 findings
  (26 distinct sites; gosec reports a site twice when a package is also built
  with its tests), and every one was triaged:
  - Fixed: the integer conversions gosec flagged (G115) are bounds-checked.
    These are the escape decoding in the redaction helper, whose output is
    unchanged, and the MongoDB pool-size gauges, where a configured size past
    `math.MaxInt64` is now clamped instead of wrapping negative.
  - Fixed: the metrics example listens on `localhost:8080` instead of every
    interface.
  - Annotated with a `#nosec` that names the rule and the reason: reading the
    certificate and key files the operator's `OTEL_EXPORTER_OTLP_*`
    variables name (the exporter reads the same paths), the generated semconv
    catalog being written world-readable, an ASCII-only byte conversion, the
    example's simulated latency, and cookie and redirect test fixtures.
  - Fixed: two unchecked `resp.Body.Close()` errors (G104, a low-severity
    rule), one in a test and one in the metrics example.
- **`cassandra`: the query metrics no longer carry `server_address` /
  `server_port`.** `db.client.operation.duration` and
  `cassandra.query.attempts` labelled `server.address` / `server.port` with
  the coordinator that served each attempt. Token-aware routing spreads
  queries over every node, so that label multiplied each operation × keyspace
  × table × error series — every histogram bucket of it — by the cluster's
  node count, and opened new series whenever a node changed address. Both
  metrics now omit the two labels by default; this includes batch samples,
  which carried the contact point. Dashboards and alerts that group or filter
  these two metrics by `server_address` will find the label gone; totals
  across nodes are unaffected. With the label off nothing on these metrics
  identifies the cluster, so a process with sessions to two clusters that
  share a keyspace name reports them in the same series. Spans still report
  the coordinator, and the connection metrics
  (`db.client.connection.create_time`, `cassandra.connection.attempts`) stay
  per-node. Pass the new `cassandra.WithCoordinatorMetricLabel(true)` to
  `cassandra.NewSession` to keep per-coordinator labels on query samples. See
  ADR 0019 §7, 2026-11-12 and 2026-11-13 amendments.

### Security

- GO-2026-6809 (`crypto/x509` distrusts compromised intermediate
  certificates) is fixed in go1.26.10. Any Go 1.26.x still builds against
  this SDK; go1.26.10 or later is now the recommended toolchain. CI's
  govulncheck and the Makefile's tool builds run on go1.26.10.
- GO-2026-6859 (an HTTP/1 server crash from a `MaxBytesReader` header race
  in `net/http`) is fixed in go1.26.11, which is now the recommended
  toolchain; CI's govulncheck and the Makefile's tool builds move to it. Any
  Go 1.26.x still builds against this SDK.
- GO-2026-6865 (a panic on two-block frames in `klauspost/compress`, an
  indirect dependency): `klauspost/compress` moves from v1.19.1 to v1.20.2.

### Fixed

- `nats`: `MessagesContext.Next` no longer returns a nil ctx on its error
  path. The upstream iterator returns one there, including for the
  `jetstream.ErrMsgIteratorClosed` that every `Stop` ends a loop with, so a
  caller that logged the error with that ctx could panic. It now falls back to
  the ctx `Messages` was called with, as `Consumer.Next` already did.
- `nats`: `Consumer.Fetch` and `FetchNoWait` return an error for a negative
  batch instead of panicking in the native call, which sizes a channel by it.
  A batch of zero is passed through as before.
- `nats`: `Inject` and `Extract` treat a nil message or propagator as a no-op
  (`Extract` returns ctx unchanged) instead of panicking, as `Respond` and
  `RequestMsg` already guard nil.

---

## [0.14.0] - 2026-10-20

### Upgrade notes

The Migration section below has the details; the items that change what a
service sees on rollout are:

- **Go 1.26.0 or later is required** to build against this release
  (go1.26.9 or later recommended: it carries the stdlib security fixes).
- **`OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` and
  `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT` now take effect** for traces and logs
  when the service does not pass `WithOTLPEndpoint` (metrics still push only
  where `WithMetricsOTLPEndpoint` says). An endpoint traces or logs are sent
  to that has no `http(s)` scheme and host now fails `Init`, and so does an
  endpoint taken from one of these variables while the signal's protocol
  variable asks for `grpc`.
- **RPC call-duration histograms** recorded in seconds take the
  `WithHistogramBuckets` boundaries: their `le` series change, and on the
  OTLP push path with exponential aggregation configured they become
  explicit-bucket histograms.
- **Redis pools without `WithPoolName`** get new names, once.
- **NATS request timeouts** must be compared with `errors.Is`.
- **gin**: with the canonical `Middleware` chain, exception-event volume
  halves (a duplicate is gone) and server spans with gin errors gain
  `error.type`. Do not add `ErrorRecorder()` after `Middleware(...)`.
- **OpenTelemetry v1.46** (see Security) changes some output: non-standard
  HTTP methods are recorded as `_OTHER`, `OTEL_LOGRECORD_ATTRIBUTE_COUNT_LIMIT=0`
  now drops every log attribute, some Prometheus label values are formatted
  differently, and the resource `schema_url` moves to 1.43.0.

### Added

- `WithInstrumentHistogramBuckets(name, buckets)` gives one latency histogram
  its own bucket boundaries, matched by exact OTel instrument name in every
  scope. It overrides `WithHistogramBuckets` and the instrument's own
  advisory boundaries, so it also reaches histograms the SDK has no view for.
  On an SDK-viewed instrument only the boundaries change; the view's
  attribute allow-list keeps applying. `Init` rejects a name outside the OTel
  instrument-name syntax (wildcards included) and invalid boundaries.
- `RPCMetricViews(buckets)` re-exports the RPC call-duration views below for
  services that build their own MeterProvider, as the datastore packages'
  `MetricViews` do.
- `SDK.ForceFlush(ctx)` exports the buffered spans and log records
  (concurrently), then the metrics collected so far on the OTLP push path,
  without shutting the SDK down — for serverless handlers and other
  processes that may be frozen or killed between units of work. It shares
  the deadline between those two stages, returns redacted, joined errors,
  and does nothing once `Shutdown` has started; `Shutdown` waits for a
  `ForceFlush` already running for up to one share of its deadline.

### Changed

- `WithHistogramBuckets` (and its default, `DefaultLatencyBuckets()`) now also
  sets the boundaries of `rpc.server.call.duration` and
  `rpc.client.call.duration` recorded in seconds, whatever records them
  (ADR 0002 amendment), so request/reply latency
  shares its buckets with HTTP latency and a 30s-timeout service widens both
  with one option. The views set boundaries only and filter no attributes, and
  `WithDisableDefaultViews` leaves them in place. A histogram of either name
  that advised its own boundaries, or advised none and so had OTel's
  millisecond-scale `[0 … 10000]`, now exports the SDK's set instead: its
  `le` series change, and queries or recording rules that name the old `le`
  values need updating.

### Security

- Raise the minimum Go version to 1.26 (`go 1.26.0` in `go.mod`) and bump
  `golang.org/x/net` to v0.61.0 (with `x/crypto` v0.58.0, `x/sync` v0.24.0,
  `x/sys` v0.49.0 and `x/text` v0.43.0). Go 1.25 left support when Go 1.27
  shipped on 2026-08-19 (its last release, go1.25.14, came out the same
  day), and no 1.25.x release fixes GO-2026-6599, 6600, 6603, 6605, 6607,
  6608, 6610, 6611, 6612, 6613 and 6617 (`net/http`, `net/textproto`,
  `crypto/tls`, `html/template`; fixed in go1.26.9); the `x/net` fixes for
  the ones it shares (v0.60.0 and later) themselves require Go 1.26. The
  stdlib fixes reach a binary only through the toolchain that builds it:
  `go 1.26.0` admits go1.26.0–1.26.8, which build fine but still carry
  them, so go1.26.9 or later is recommended. CI's govulncheck now runs on
  go1.26.9.

- Bump OpenTelemetry Go to v1.46.0 (log modules v0.22.0, contrib v0.71.0,
  Prometheus exporter v0.68.0) for GO-2026-6505 (`otel/sdk`, `otlptrace`,
  `otlptracehttp` before v1.45.0) and GO-2026-6615 (`otel/sdk/log` before
  v0.21.0). Since v1.45.0 the OTLP/HTTP trace and metric exporters send to `/`
  when the endpoint URL has no path; the SDK now sets `/v1/traces` and
  `/v1/metrics` for such an endpoint, so `WithOTLPEndpoint("http://host:4318")`
  and `WithMetricsOTLPEndpoint` keep reaching the collector; for traces and
  metrics an explicit path, `/` included, is used as given, as before (logs
  keep their rule: no path or `/` means `/v1/logs`).

  Other upstream changes are held back so the emitted telemetry stays as it
  was: the slog bridge (otelslog v0.20) would move an error-valued attribute
  such as `slog.Any("error", err)` into `exception.message` /
  `exception.type` on the OTLP copy, so the SDK now renders it as a string
  attribute under its own key first (`err.Error()`, as the earlier bridge
  did); and the trace exporter, which now
  reads `OTEL_EXPORTER_OTLP_(TRACES_)PROTOCOL`, is pinned to protobuf like the
  log and metric exporters. Upstream changes that do reach the output:
  - `gin` (otelgin v0.71.0): a server span with gin errors gains
    `error.type`, and the status stays Error with `c.Errors.String()` on a
    5xx; see the `gin` entry under Fixed.
  - `http`, `gin` (otelhttp / otelgin v0.71.0): a request with a non-standard
    method (e.g. `PROPFIND`) is recorded as `http.request.method="_OTHER"`
    with `http.request.method_original`, where v0.68.0 recorded `GET`; on the
    `http` client an empty `Request.Method` (which `net/http` sends as GET)
    is recorded as `_OTHER` too, with no original value.
  - `http` client (`NewTransport`, and `minio` with HTTP child spans, which
    sends through it): `network.protocol.version` comes from the response, a
    transport error adds `error.type` to `http.client.request.duration`, and
    the wrapped `RoundTripper`'s result is checked as `net/http.Client`
    checks it — `(nil, nil)` and a non-HEAD response with
    `ContentLength > 0` but a nil `Body` become errors, and any other nil
    `Body` becomes `http.NoBody`.
  - OTLP logs (otelslog v0.20 / log SDK v0.22): an attribute with an empty
    key is dropped before export, nested empty-key groups are flattened to
    the top level (only one level was before), and `dropped_attributes_count`
    is exported instead of always `0`. `OTEL_LOGRECORD_ATTRIBUTE_COUNT_LIMIT=0`
    now drops every log attribute, where v0.19 read `0` as no limit; unset
    it, or set a large value, to keep attributes. The log exporter also
    rejects a request over 64 MiB, as the trace and metric exporters
    already did; such a batch is dropped and counted in
    `o11y.export.failures`.
  - Prometheus pull (exporter v0.68.0): label values, `target_info`
    included, are formatted with `attribute.Value.String()`. Plain string,
    integer and bool values are unchanged; slices and non-finite floats are
    not (`[true false]` → `[true,false]`, `+Inf` → `Infinity`, string slices
    no longer HTML-escaped, float slices in shortest form such as `1e-06`).
  - Resource `schema_url` on every signal: the SDK's resource detectors now
    use semconv v1.43.0, so it changes from
    `https://opentelemetry.io/schemas/1.41.0` to `.../1.43.0`. The SDK's own
    attribute keys stay pinned to v1.39.0.
  - Histogram exemplars (`sdk/metric` v1.46): each bucket now keeps a
    randomly sampled measurement per collection interval instead of the most
    recent one, so the exemplar trace linked from a bucket is a random
    sampled request rather than the latest.
  - Transitive bumps the new versions require, including
    `go.mongodb.org/mongo-driver/v2` v2.7.0 → v2.8.1 and
    `prometheus/client_golang` v1.23.2 → v1.24.1.

### Fixed

- `OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` and
  `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT` are honoured when `WithOTLPEndpoint` is
  not given. The SDK always passed its `http://localhost:4318` default to the
  exporters, which override the variables, so a service deployed with the
  standard variables (the OTel Operator, a Helm chart) and no option sent
  traces and logs to localhost while `Init` still validated the variables.
  The precedence is now the specification's: `WithOTLPEndpoint`, then the
  signal variable, then the generic one (a base URL, with `/v1/traces` or
  `/v1/logs` appended), then `http://localhost:4318`. `Init` resolves the
  variables itself, so traces and logs read them alike: trimmed, the URL's
  scheme deciding TLS (`OTEL_EXPORTER_OTLP_INSECURE` has no effect, as it had
  none with the option), and a signal variable used as given minus a
  trailing slash, with `/v1/traces` or `/v1/logs` when it has no path or
  only `/` (where the specification sends to `/`). The `WithOTLPEndpoint`
  value is trimmed too, and a blank one now undoes the option, so the
  variables still apply. The README and the examples no longer pass
  `WithOTLPEndpoint("http://localhost:4318")`, which would override the
  variables in copied code (the profiling example keeps its own
  `OTLP_ENDPOINT` override). Metrics are unchanged: the push path still takes
  its endpoint from `WithMetricsOTLPEndpoint` only.
- An OTLP endpoint without an `http://` or `https://` scheme and a host now
  fails `Init`, naming the option or variable but not the value.
  `WithOTLPEndpoint("collector:4318")` parsed with `collector` as its scheme
  and no host and left an exporter whose every export failed with
  `http: no Host in request URL`; `"10.0.0.7:4318"` failed with only "not a
  valid URL". The same rule applies to `WithMetricsOTLPEndpoint` and to the
  endpoint variable traces or logs are sent to; a variable the option
  overrides keeps only the check it had before (with traces on, the trace
  exporter's endpoint variables must parse). `WithMetricsOTLPEndpoint`
  trims its value as `WithOTLPEndpoint` now does, so one value read from
  the environment can feed both. Such a variable also fails `Init` when
  `OTEL_EXPORTER_OTLP_PROTOCOL` (or the signal's protocol variable) asks for
  `grpc`: the SDK sends OTLP over HTTP only.

- `redis`: a pool Wrap names itself keeps its name across restarts. The
  default `db.client.connection.pool.name` was `redis-<hex>`, the wrapped
  client's pointer address, which changed on every restart and rollout and so
  started a new set of `db.client.connection.*` series each time; most
  services never set `WithPoolName`. It is now `redis-<host>:<port>-<n>` for a
  single-node client (`redis-<socket-path>-<n>` over a Unix socket),
  `redis-cluster-<seed>-<n>` / `redis-ring-<shard>-<n>` for a Cluster or Ring
  client (shards still append `/<addr>`), and `redis-sentinel-<n>` for a
  Sentinel failover client (see `WithPoolName` for the rest), where `<n>` is
  the lowest number whose name no other live pool holds: two clients on one
  address stay distinct, a service that wraps its clients against each server
  in the same order gets the same names every run, and a single client
  rebuilt after `Unwrap` continues its predecessor's series.
- `redis`: `db.client.connection.count{state="used"}` can no longer report
  about 4.29e9. It subtracted two `uint32` pool counters that go-redis reads
  under separate locks before widening them, so an idle count read
  momentarily ahead of the total wrapped around. Idle is now capped at the
  total and used floored at zero, so the two states sum to the pool total.
- `nats`: `Conn.Request` and `Conn.RequestMsg` now report a timeout the way
  native `nats.Conn.Request` does. They bound the wait with a context derived
  from `ctx`, and nats.go's context-based request returns that context's
  error, so a timeout came back as `context.DeadlineExceeded` and never as
  `nats.ErrTimeout`. A service migrated from `nc.Request(subj, data, 2*time.Second)`
  to `conn.Request(ctx, subj, data, 2*time.Second)` kept its
  `errors.Is(err, nats.ErrTimeout)` retry or fallback branch, and it silently
  stopped firing. The error now wraps both, so either check holds, whichever
  deadline ended the wait — the `timeout` argument's or `ctx`'s own, as in
  the usual migration shape of a `ctx` and a `timeout` of the same length.
  A call with no time left — `ctx` past its deadline, or a `timeout` of zero
  or less — sends nothing and returns `context.DeadlineExceeded` alone, so a
  retry-on-timeout loop stops, rather than spins, once its budget is spent
  (native `nc.Request` sends first even with a zero timeout);
  cancellation (`context.Canceled`) is left as is.
  `nats.ErrNoResponders` is unchanged. The same holds on the traced and the
  direct path and with `nats.UseOldRequestStyle`.

- `gin`: each gin error is now recorded as one `exception` event instead of
  two. otelgin v0.68.0 already calls `span.RecordError` for every
  `c.Errors` entry, and the `ErrorRecorder` the canonical `Middleware` chain
  included did it again, so every `c.Error` / `c.AbortWithError` left two
  `exception` events on the server span — one with `gin.error.type`, one
  without — and exception counts in Tempo, and any alert built on them, read
  twice the real number. The chain now records the typed exception itself,
  and otelgin v0.71.0 (see Security) records none of its own. The event that
  remains is the typed one v0.13.0 already emitted, so queries need no
  change, and the span status stays Error with `c.Errors.String()` as its
  description, 5xx included, as in v0.13.0. **Exception-event volume from
  gin errors halves on rollout**; that step down on a dashboard is the
  correction, not a drop in errors. A server span with gin errors also gains
  `error.type`, set by otelgin with semconv's `ErrorType` helper for a single
  error (`*errors.errorString` for an `errors.New` one; see that function
  for the full rule) and `_OTHER` for several; it is on the span only, not
  on `http.server.request.duration`. A span whose `c.Errors` holds only
  entries with a nil `Err` is marked Error (description
  `Error #01: %!s(<nil>)`) with `error.type` `_OTHER`, and gets no exception
  event; on a 5xx, v0.13.0's chain panicked on such an entry instead. A request excluded by `WithFilter`
  / `WithSkipPaths` is left alone by the whole chain: under an outer span (an
  engine served through `o11yhttp.NewServerHandler`) it no longer gets
  exception events there. The filters are now evaluated once per request,
  and that one answer drives both tracing and error classification; the
  result is the same for any filter whose answer does not change between
  calls. `ErrorRecorder` used on its own, without `Middleware`, is unchanged
  except that a `c.Errors` entry with a nil `Err` (`c.Error(&gin.Error{...})`)
  is skipped instead of panicking on a 5xx response, and the status
  description comes from the last entry that has an error. See ADR 0010's
  2026-09-26 amendment and 2026-10-20 note.

- `redis`: the four pool attributes it wrote as string literals now reference
  their semconv v1.39.0 constants (`DBClientConnectionPoolName`,
  `DBClientConnectionStateUsed` / `...Idle`), which `docs/semconv.md`
  Enforcement Rule #1 has required all along and every other integration
  already did. The keys on the wire do not change. What changes is that the
  emitter and the view can no longer drift apart: the views in
  `internal/views/redis.go` filter these streams with an allow-keys list built
  from the same constants, so on a semconv version bump the view would follow
  the rename and the literals would not, and the filter would drop the
  attribute the view exists to keep. `db.client.connection.state` had no test
  at all; it does now, and it fails when the emitter's spelling and the view's
  disagree — the two observations collapse onto one attribute set and the pool
  reports its connection count once instead of per state.

### Migration

- **Go 1.26 or later is required.** With the default `GOTOOLCHAIN=auto`,
  `go get` on this release raises the dependent module's `go` line to
  1.26.0 and switches to a Go 1.26 toolchain, downloading it if needed.
  With `GOTOOLCHAIN=local` — the default in the official `golang` Docker
  images — a Go 1.25 toolchain stops instead, with
  `github.com/flywindy/o11y@vX requires go >= 1.26.0 (running go 1.25.x;
  GOTOOLCHAIN=local)`. Move CI images and Dockerfiles to Go 1.26 before
  upgrading; any 1.26.x builds, and go1.26.9 or later is recommended because
  only it carries the stdlib fixes above.

- **o11y: the OTLP endpoint variables now take effect without
  `WithOTLPEndpoint`.** A service that sets `OTEL_EXPORTER_OTLP_ENDPOINT` (or
  the `TRACES_` / `LOGS_` variant) and does not pass `WithOTLPEndpoint` sends
  traces and logs there instead of to `http://localhost:4318`. Check the
  variables your manifests inject before upgrading; pass `WithOTLPEndpoint`
  to keep a fixed endpoint. An endpoint without an `http://` or `https://`
  scheme and a host, from the option or from such a variable, now fails
  `Init` instead of producing an exporter that never sends, and so does
  such a variable next to `OTEL_EXPORTER_OTLP_PROTOCOL=grpc`.

- **gin: do not add `o11ygin.ErrorRecorder()` after
  `o11ygin.Middleware(...)`** — that records every error twice.
- **nats: compare request errors with `errors.Is`, not `==`.** A timeout
  from `Conn.Request` / `Conn.RequestMsg` is now a wrapper around both
  `nats.ErrTimeout` and `context.DeadlineExceeded`, with the message
  `nats: timeout: context deadline exceeded`. `err == nats.ErrTimeout` (a
  common pattern in older nats.go code) and `err == context.DeadlineExceeded`
  (what the facade returned until now) are both false for it; log matchers on
  the old `context deadline exceeded` text must allow the new prefix. The
  `request {subject}` span still records the upstream error,
  `context deadline exceeded`: otel-nats records it before the facade can
  classify it.
- **redis: pools without `WithPoolName` get new names, once.**
  `db.client.connection.pool.name` changes from `redis-<hex>` to
  `redis-<host>:<port>-<n>` (single node), `redis-cluster-<seed>-<n>`,
  `redis-ring-<shard>-<n>`, `redis-sentinel-<n>`, `redis-<socket-path>-<n>`,
  or for clients with no usable address `redis-cluster-<n>`,
  `redis-ring-<n>` or `redis-<n>`, so their
  `db.client.connection.*` series are renamed on this upgrade. The old name
  already changed on every restart, so nothing could have keyed on it; set
  `WithPoolName` for a name chosen rather than derived.
- **RPC call-duration histograms: `le` series change.** A service that
  records `rpc.server.call.duration` or `rpc.client.call.duration` in seconds
  now exports the `WithHistogramBuckets` set (`DefaultLatencyBuckets()` unless
  overridden) instead of the boundaries it advised with
  `metric.WithExplicitBucketBoundaries` — or OTel's `[0 … 10000]` if it
  advised none. Nothing changes for a service that already advised
  `DefaultLatencyBuckets()`. To keep a different set, restate it with
  `WithInstrumentHistogramBuckets`; then update queries and recording rules
  that name the old `le` values. On the OTLP push path with
  `OTEL_EXPORTER_OTLP_METRICS_DEFAULT_HISTOGRAM_AGGREGATION=base2_exponential_bucket_histogram`,
  these two histograms are now explicit-bucket rather than exponential.

---

## [0.13.0] - 2026-09-22

### Added

- `o11y_export_failures_total{otel_component_type}` counts every export
  call the OTLP exporters returned an error for — a batch the collector
  rejected or could not be reached for, or a partial-success response —
  one series per exporter (semconv's
  `otel.component.type`: `otlp_http_span_exporter`, `otlp_http_log_exporter`,
  `otlp_http_metric_exporter`). The OTel batchers drop a rejected batch after
  handing the error to `otel.Handle`, so until now a collector outage left no
  number behind. The counter is an SDK-owned instrument among the SDK's own
  metrics — on `/metrics` on the Prometheus pull path, through the OTLP
  metrics pipeline with `WithMetricsOTLPEndpoint`, absent when the metrics
  pillar is off — reported for every exporter the SDK built (zero when
  healthy; no series for a disabled pillar's exporter or, on the Prometheus
  pull path, for the metric exporter), and needs no code change. See the guide's "Export failures & OTel diagnostics"
  section for the alert and `docs/semconv.md` for the catalog entry.
- `SDK.ErrorHandler()` and `SDK.Logr()` return replacements for OTel's
  default error handler and internal logger: the default handler prints
  every handled error as plain text to stderr on every occurrence, and the
  default logger prints only error-level messages, dropping OTel's warnings
  and informational messages. The replacements write structured records to
  the SDK's stdout log (handled errors at ERROR, so an error-only log level
  keeps them), one per distinct error or message per minute, with
  the suppression window under `repeat_suppressed_for`. Both redact the
  configured endpoints and the header names and values of `WithOTLPHeaders`,
  `WithProfilingAuthHeaders` and the `OTEL_EXPORTER_OTLP_*HEADERS`
  variables, which the pinned exporters (and, for a name, `net/http`) echo
  verbatim when one fails to parse. The exporters parse their
  `OTEL_EXPORTER_OTLP_*` variables while `Init` builds them, before
  `Logr()` can be installed, so `Init` now rejects a malformed `ENDPOINT`,
  `TIMEOUT` or `HEADERS` variable, the log exporter's `COMPRESSION`, the
  metric exporter's `TEMPORALITY_PREFERENCE` and
  `DEFAULT_HISTOGRAM_AGGREGATION`, or a `CERTIFICATE`,
  `CLIENT_CERTIFICATE` or `CLIENT_KEY` variable naming a file that cannot
  be read or parsed, that the enabled exporters would actually read (the
  log exporter reads one only where `Init` passes no explicit option, and
  verbatim, where the trace and metric exporters trim it), the SDK's own
  `OTEL_BSP_*`, span-limit, `OTEL_TRACES_SAMPLER` / `_ARG`, `OTEL_BLRP_*`,
  `OTEL_LOGRECORD_*`, `OTEL_GO_X_CARDINALITY_LIMIT` and
  `OTEL_METRIC_EXPORT_*` variables the enabled providers read the same
  way, and
  a malformed endpoint given to `WithOTLPEndpoint`
  or `WithMetricsOTLPEndpoint`, which the trace and metric exporters echo
  the same way, with an error that names the variable or option and the
  pair's position but neither the text nor the parser's message, and a
  header name given to `WithOTLPHeaders` or `WithProfilingAuthHeaders`
  that is not an HTTP token, which `net/http` would quote, escaped, in
  every export error (checked only when a client that would send the
  headers starts). `ErrorHandler()` and `Logr()` render a typed
  nil error and an `Error` method that panics as placeholders rather than
  crashing; `Logr()` maps OTel's
  verbosity convention (V(1) warn, V(4) info, V(8) debug) onto the SDK's
  log level, so at the default INFO level the warnings the default logger
  dropped ("dropped log records") now appear. The SDK does not install them
  (ADR 0003); the application does
  with `otel.SetErrorHandler` / `otel.SetLogger`. The scrape-error log line
  introduced by #93 renders its `repeat_suppressed_for` field the same way
  (`"5m0s"` rather than a nanosecond count).
- `WithCardinalityLimit(n)` sets the OTel SDK's per-stream cardinality
  limit explicitly, and `DefaultCardinalityLimit` (2,000) exposes the floor
  of the derived value. See the Changed entry below for the new derivation.
  An override below `metrics.MinCardinalityLimit` (4) is raised to it, so
  the SDK's own three-series `o11y_export_failures_total` stream and its
  overflow slot always fit.
- `WithResourceAttributes(attrs ...attribute.KeyValue)` adds caller-owned
  attributes to the Resource shared by traces, metrics and logs (for example
  `k8s.pod.name` when it is not supplied through `OTEL_RESOURCE_ATTRIBUTES`).
  Rejected with the usual startup warning: the four identity keys
  (`service.name`, `service.version`, `service.namespace`,
  `deployment.environment.name`) so the identity options stay authoritative;
  the keys the SDK detects itself (`telemetry.sdk.*`, `process.pid`,
  `process.executable.name`, `process.runtime.name` / `.version`,
  `host.name`) and the rest of the `telemetry.sdk.*` and `process.*`
  namespaces, so `process.command_args` cannot be added back from the
  outside; any alias that renders as the same Prometheus label as one of
  those (`service_name`, `process_pid`, `host-name` — otelprom would join the
  two values into one `target_info` label); and any key that would render as
  an invalid label name (`__meta__` would make otelprom disable `target_info`
  for the process); and an alias of a key given earlier to the option
  (`app.foo` then `app_foo`), for the same reason. A key set here overrides
  the same key from `OTEL_RESOURCE_ATTRIBUTES`.

### Changed

- `SDK.Shutdown` shares its deadline out evenly across the enabled
  components still to run, recomputing the share as each finishes, so a
  tracer or logger drain that waits on a collector that is down cannot
  consume the whole deadline and leave the meter provider's final
  collection (which is what ships the shutdown-time failures on the OTLP
  push path, except a failure of that last export itself, which nothing
  collects again; on the Prometheus pull path only a scrape landing before
  the scrape server stops sees them; the durable evidence is the
  ErrorHandler record for a trace drain, once installed, and `Shutdown`'s
  returned error plus its "SDK component shutdown failed" record for the
  log batcher and the metric reader, which return their final export's
  error instead of handing it to `otel.Handle`) with a context that is
  already done. Disabled pillars and the OTLP metrics path
  (whose exporter the MeterProvider's own shutdown covers) no longer
  contribute a no-op closer, so they neither run nor take a share. A
  context without a deadline is passed through unchanged. A trace drain
  that outlives its share is reported as timed out and continues on the
  batcher's own background context, which the SDK cannot cancel; a failure
  it records after the final collection is not reported. A log flush that
  outlives its share stops, and the records still queued are dropped
  without an export call. The profiler's closer now honours its
  context the same way: Pyroscope's `Stop` waits on the uploader's own 30s
  client timeout, so a stalled upload used to hold `Shutdown` for that long
  and hand every later component an expired context; it now returns
  `ctx.Err()` and lets `Stop` finish in the background, releasing the
  profiler slot when it does.
- dependencies: the root `o11y` package no longer links the Cassandra,
  MinIO, MongoDB or Redis drivers. It imported those four packages for one
  reason — to collect their `MetricViews` — and because Go links at package
  granularity, every service that imported the SDK linked all four drivers
  whether or not it spoke any of those protocols. The view definitions now
  live in a driver-free internal package; each integration keeps
  `MetricViews` as a re-export, so **no service changes a line of code**
  (ADR 0026 Option A). The root package's transitive dependencies drop from
  590 to 458 (`go list -deps github.com/flywindy/o11y`, not counting the
  package itself), and all four drivers to zero linked packages. What a service
  sees after upgrading and running `go mod tidy`: a smaller binary, the four
  drivers gone from its `go.mod` and `go.sum` unless it imports them
  directly, and `govulncheck` — which works from the call graph — no longer
  reporting advisories for drivers it never calls. Version selection is
  unchanged: the SDK's `go.mod` still requires the drivers, so a service
  pinning an older one is still raised to the SDK's version, exactly as
  before.
- metrics: the in-process cardinality limit is a real guard again. It was
  derived as `MaxUniqueRoutes × 16 × 64` — 1,024,000 attribute sets per
  stream at the shipped defaults, against OTel's default of 2,000 — so an
  application counter labelled by room id or user id could hold a million
  series per pod before the SDK folded anything into
  `otel_metric_overflow`, and ship them all on every scrape. The limit is
  now `max(2000, 4 × MaxUniqueRoutes, 4 × MaxUniqueCollections)`, 4,000 at
  the defaults: the SDK's own `http.server.request.duration` and
  `db.client.operation.duration` streams stay well inside it, and every
  other instrument is bounded at 4,000 series per stream — its first 3,999
  attribute sets plus one `otel_metric_overflow="true"` series that absorbs
  the rest. A service whose HTTP histogram genuinely needs more method ×
  route × status combinations sets `WithCardinalityLimit(n)`; raising
  `WithMaxUniqueRoutes` raises the derived limit with it.
- resource: the SDK no longer uses `resource.WithProcess()`. That detector
  also collects `process.command_args` and `process.owner`, and the Resource
  is exported unfiltered — as `target_info` labels on the Prometheus path and
  on every span and log record over OTLP — so any credential passed as a
  command-line flag landed in Prometheus, Tempo and Loki. The process is now
  identified by `process.pid`, `process.executable.name`,
  `process.runtime.name` and `process.runtime.version` only;
  `process.executable.path` and `process.runtime.description` are dropped
  with the other two. `resource.WithTelemetrySDK()` is added at the same
  time, so `telemetry.sdk.name` / `.language` / `.version` — required by the
  semantic conventions and assumed by Grafana's service graph — now appear
  on `target_info`. Dashboards or joins that read `process_command_args`,
  `process_owner`, `process_executable_path` or
  `process_runtime_description` from `target_info` will find those labels
  gone; no series name changes.
- resource: `OTEL_RESOURCE_ATTRIBUTES` now goes through the same guard as
  `WithResourceAttributes` when the Resource is built. An environment key
  that is only an alias of an SDK-owned key (`telemetry_sdk_name` next to the
  detected `telemetry.sdk.name`, `service-name` next to `service.name`), of
  a key given to `WithResourceAttributes`, that falls in `telemetry.sdk.*`
  or `process.*`, or that the Prometheus exporter cannot translate, is
  dropped with a startup warning instead of being joined
  into that label's `target_info` value (`"evil;opentelemetry"`). The OTel
  providers merge the raw environment back into their own Resource, so the
  SDK renders `target_info` itself on the Prometheus pull path and ships
  the guarded Resource from the OTLP metrics exporter; the trace and log
  providers receive the guarded Resource plus every dropped key with an
  empty value, which wins their merge, so a span or log record from a
  misconfigured environment carries `process.command_args=""` rather than
  the command line. Exact keys are unaffected:
  `OTEL_SERVICE_NAME` still seeds `service.name` and the identity options
  still override it.

### Security

- The indirect `google.golang.org/grpc` requirement moves from v1.82.1 to
  v1.83.2, clearing GO-2026-6348 (heap exhaustion via HTTP/2 DATA frame
  fragmentation), which govulncheck reported as reachable through the OTLP
  log exporter's proto types, and GO-2026-6443 / GHSA-2v4p-qf9q-27wj (xDS
  server crash on a missing `:authority`/`Host` header), which is not
  reachable here — this SDK uses OTLP/HTTP and starts no gRPC server — but
  which a scanner flags on the version either way. gRPC stays indirect; the
  explicit requirement exists only to hold the graph above the fixed
  version, so a consumer who pinned it themselves can drop that pin.
  `go mod tidy` also lifts the indirect `golang.org/x/crypto` to v0.55.0
  and `golang.org/x/text` to v0.41.0, which the newer gRPC requires.

### Fixed

- **Credentials no longer reach logs or spans through four paths that echoed a
  configured endpoint.** The SDK's rule is that it never writes a
  `scheme://user:pass@host` endpoint verbatim, because Go turns userinfo into a
  Basic `Authorization` header and operators do configure them; these four sites
  wrote one anyway.
  - `profiling`: pyroscope-go formats the ingest URL into its own log messages
    and redacts nothing — the password on every upload at DEBUG, and the
    username (net/http masks only the password) on an upload failure at ERROR.
    All three adapter methods now scrub the endpoint and the configured auth
    header values.
  - `nats`: `Connect`'s three error paths formatted the server list verbatim,
    so a `nats://user:pass@host` password reached any caller logging the error.
    nats.go's own error does not name the server; the facade added it. Each
    entry of the comma-separated list is now redacted on its own.
  - `resty`: the `url.full` span attribute recorded the outbound URL verbatim,
    userinfo and presigned-URL signature included. It now follows semconv
    v1.39.0 — userinfo replaced, and the values of `AWSAccessKeyId`,
    `Signature`, `sig` and `X-Goog-Signature` replaced — matching what
    otelhttp already did behind `o11yhttp.NewTransport`. Parameter order and
    escaping are preserved, so the attribute still matches the upstream's
    access log, and the request itself still authenticates.
  - `Shutdown`: an exporter error is a net/http one, which masks the password
    in the URL but keeps the username. Both the record `Shutdown` writes and
    the error it returns are now scrubbed against the configured endpoints and
    header values; the returned error still unwraps to the exporter's own, so
    `errors.Is` and `errors.As` are unaffected.
  - A **presigned** endpoint is covered too, not only a `user:pass@host` one.
    A signature travels in the query, so such a URL has no `@` for the
    userinfo rule to hold on to. `WithProfilingEndpoint` was the case that
    showed it: pyroscope's uploader appends `/ingest` and re-encodes the query
    before logging the URL, so the configured endpoint is no longer a
    substring to substitute, and `?Signature=…` reached a DEBUG line on every
    upload and an ERROR line on every failure. Endpoint redaction now replaces
    the values of `AWSAccessKeyId`, `Signature`, `sig` and `X-Goog-Signature`
    wherever the endpoint is recognised, and a log line holding a credential
    query parameter the SDK did not redact itself is replaced wholesale.
  - A configured header is now also matched in the form it is actually sent
    as, not only as it was written. net/http trims a value's surrounding
    whitespace and keys a name by its canonical MIME form, and the OTLP
    exporter unescapes an `OTEL_EXPORTER_OTLP_HEADERS` value before trimming
    it — so `" Bearer …"`, `x-api-key` and `%C2%A0Secret%C2%A0` reach the
    server as `Bearer …`, `X-Api-Key` and `Secret`. Both exporters put a
    non-2xx response body into the error they return, so a server echoing the
    header it received named a string the configured form did not match. The
    profiling header list now covers names as well as values, as the OTLP one
    already did. A configured header is also matched as a JSON document holds
    it — `encoding/json` escapes `<`, `>` and `&` — since both backends are Go
    programs that report an error in a JSON body, and in the forms HTTP/2 uses:
    names lowercased, and a `Cookie` value split and rejoined with `"; "`.
  - The `Authorization: Basic …` header that `http.Client` derives from an
    endpoint's userinfo is now redacted too, for the OTLP, metrics and
    profiling endpoints alike, and for the address
    `PYROSCOPE_ADHOC_SERVER_ADDRESS` overrides the profiling one with. It is
    the credential in a form no other entry held — the base64 contains neither
    the username nor the password as a substring — so a server echoing back
    the header it received defeated every other rendering.
  - The closed rules are no longer defeated by the encoding of their own
    anchors. A Go server writing a JSON error body escapes `&` as `\u0026`;
    one writing an HTML page writes `&amp;`, and can write `@` as `&commat;`.
    In each case the character the rule holds on to is not in the text. The
    rules are now asked about a decoded reading as well, and a line whose
    escaping hides an `@` is replaced wholesale — the substitution runs on the
    text as it stands and cannot reach what an escape covers. One decoder per
    encoding, rather than a pattern listing spellings.
  - `resty` spans no longer carry the `Authorization: Basic …` that
    `http.Client` derives from a request URL's userinfo. A transport never sees
    `user:pass@host` — the conversion happens before `RoundTrip` — so a
    `RoundTripper` that names the header it was given put a credential into the
    span's status description and `exception.message` that no URL redaction
    could recognise.
  - An opaque endpoint whose payload could be a `user:pass` pair is replaced
    wholesale. `url.Parse` attributes nothing in one, so `http:alice:secret`
    carried no userinfo and no `@` for the existing rule to catch. A
    scheme-less `host:port` is still echoed: its payload is a single token and
    cannot be a pair.
  - `resty` spans no longer carry a credential the **caller** configured,
    either. `SetAuthToken`, `SetBasicAuth`, a `Cookie`, or an `Authorization`
    header set directly are handed to a transport this SDK does not own, and a
    proxy wrapper, an auth middleware or a retry logger that names the header it
    was given reports one in an error — a value that is not a URL, so no URL
    redaction had anything to act on. The span's status description and
    `exception.message` are now scrubbed against the credentials configured on
    the request *and* on the client, including the header a client that sets its
    own `HeaderAuthorizationKey` puts its token in.
  - A secret is now recognised in the escapings **composed**, not only applied
    one at a time. A server that HTML-escapes the header value it echoes and
    then writes that string into a JSON error body produces `tok\u0026amp;en`
    for `tok&en`, which matches none of the three single renderings. Those
    compositions are listed, and a secret escaped more deeply than the list
    goes now costs the line rather than the value: what cannot be replaced in
    place — the replacement would have to be written into text that does not
    contain it — is replaced by `[message redacted]`.
  - The decoded readings a redaction decides on are now complete or refused.
    Entities nest one layer per pass, so a URL escaped past the decoder's
    budget still read as `&amp;Signature` when the budget ran out — an ordinary
    parameter named `amp;Signature` to every rule, which let the signature
    through in full. Text still decoding at the bound is now replaced
    wholesale, and the same applies to an opaque endpoint's payload: `%253A` is
    an escaped `%3A` is a `:`, so `http:alice%253Asecret%2540host` held neither
    delimiter after the single unescape it used to get. The escapes `%q` writes
    joined the decoders too, so the readings cover the three renderings this
    SDK says a secret can arrive in rather than two of them.
  - A percent-encoded credential is now read as one. `url.Parse` leaves an
    opaque URL's payload escaped, so a transport error repeating
    `alice%3Asecret%40host` carried a reversible `alice:secret@host` with no
    `:` or `@` for either closed rule to hold on to. Percent-decoding joined
    the readings a redaction is decided on, alongside the HTML, JSON and `%q`
    ones.
  - A credential a **redirect** introduced is refused rather than echoed.
    `net/http` derives `Authorization: Basic …` from userinfo for every hop, so
    a `Location` carrying `user:pass@host` puts a credential on the wire that
    the request never held — and by the time the error arrives, `net/http` has
    masked that password as `***`, so the header cannot be computed. A message
    naming one is given up whole unless the caller's own secret list holds a
    Basic for that username; `url.full`, `server.address` and `error.type`
    still identify the request. Where a URL in the chain does still carry its
    password — a custom transport's own error carries a URL this SDK never had
    — the derived header is computed and replaced instead, so the message
    survives.
  - A credential a redirect introduced is now refused even when it **reuses the
    username**. `net/http` strips the `Authorization` header on a redirect to
    another host and derives a fresh one from the `Location`, so
    `alice:oldpass` on the request and `alice:newsecret` on the `Location` are
    two credentials with one name, and asking only whether a Basic for that
    username was listed answered yes about a credential the SDK had never seen.
    The URL must now also be one the caller named — same scheme, same host,
    same user. (That was not the whole of it: a **same-host** redirect derives a
    second header too, which the entry below corrects and closes.)
  - A session cookie a redirect picked up no longer reaches a span. `net/http`
    builds its own request for a redirect and fills its `Cookie` header from
    the client's jar — including a cookie the redirect response itself set — so
    the cookie never appears on the request `resty` holds. The jar is now asked
    about the URLs the error names, which is where what was actually sent can
    be read.
  - A redacted query followed by a fragment keeps its line.
    `?Signature=%5Bredacted%5D#section` was read through the `#`, so this
    SDK's own placeholder looked like a signature it had never seen and the
    whole diagnostic was given up over it.
  - A cookie is matched in the form it is **sent**, not only the form it is
    held in. `Request.AddCookie` drops every byte a cookie value cannot carry
    and quotes what is left when it holds a space or a comma, so a jar value of
    `sec\nret` goes on the wire as `session=secret` — a string neither the
    stored value nor `name=value` matches. The sanitisation is reimplemented
    (driving `AddCookie` would write "invalid byte" lines to the standard
    logger from inside a redaction) and pinned against `net/http`'s own output.
  - A configured credential that is *itself* `[redacted]` no longer passes
    through as though it had been scrubbed. Replacing it was a no-op, and the
    value came back indistinguishable from the genuine redaction beside it in
    the same line. Such a message is now replaced wholesale — the third
    collision this rule has had with its own output, after the `redacted@`
    strip and the sentinel swap.
  - A credential **no list could have held** is now refused by a
    post-condition rather than chased with another list. After everything this
    package can replace has been replaced, text still carrying an HTTP
    credential the RFCs define — a `Basic` token that decodes to something
    holding a colon (RFC 7617), or a `Digest` credential with its `response`
    parameter (RFC 7616) — is one nothing accounted for, and the message is
    replaced wholesale. It catches two cases no secret list can reach: the
    Basic header `net/http` derives from a redirect's `Location` (for a
    **same-host** redirect too — the header derived for the first hop lives on
    a fork inside `send` and is not among the headers `makeHeadersCopier`
    carries over, so there is nothing to reuse and a second one is derived),
    and the `Authorization: Digest …` resty's digest transport signs on a copy
    of the request that no caller ever sees. Prose is not refused: "Basic
    authentication failed" holds no valid base64, and `Bearer` is deliberately
    not checked, having no structure that separates a token from a sentence.
  - `resty` lists a credential-carrying header's **name** as well as its value,
    which the profiling and diagnostic lists already did. `net/http` quotes an
    unusable name straight back — `invalid header field name "…"` — so a
    credential pasted into the name side of a header configuration reached the
    span.
  - `Shutdown` can no longer be held by an error from a dependency. The walk
    that finds the URLs in an error chain is now bounded by the number of
    errors it visits rather than by how deep it goes: once `Unwrap` returns a
    slice, an error holding itself twice branches in two at every step, so a
    depth cap alone bounded nothing.
- `mongo`: `db.client.connection.count{state=idle}` no longer drifts below the
  pool's real size. The v2 driver creates a connection before it handshakes and,
  when the handshake fails, removes it with a `ConnectionClosed` event and no
  `ConnectionReady` before it, so the tracker was taking one off a gauge nothing
  had ever added to. Only `ConnectionPoolClosed` reset that state, so an auth
  outage, a TLS flap or a pool clear with a reconnect storm moved the reported
  idle count further from the truth for the life of the process — and an
  operator sizing a pool from the gauge would have been reading a number that
  only ever fell. The tracker now counts the connections it has seen reach
  `ConnectionReady` and unwinds a close only for one of those, so a failed
  handshake costs nothing and cannot be double-counted. Readiness is counted per
  driver connection ID rather than keyed by it, because the ID is only unique
  within one pool — two clients built from the same instrumented
  `*options.ClientOptions` share a tracker, and at one address their pools both
  number their first connection 1. For the same reason the state counts its live
  pools and unwinds the gauges only when the last one closes, so one client
  disconnecting no longer drops another's open connections off the gauge. ADR
  0014's count model is amended to match.
- `metrics`: an attribute an SDK view dropped no longer comes back as an
  OpenMetrics exemplar label. The OTel SDK routes every attribute a stream's
  `AttributeFilter` rejects into the exemplar's `FilteredAttributes`, and
  otelprom encodes those as exemplar labels. The reservoir that suppresses
  them was attached only to the two default HTTP views and to the catch-all
  stream, so on every integration histogram — MongoDB, Redis, Cassandra,
  Elasticsearch, MinIO — the attributes the view filters out (`db.namespace`
  and `network.transport` on the MongoDB stream, for instance) were exported
  on the wire, and so was any key the reserved-key guard dropped, which is
  the one thing that guard exists to prevent. Past client_golang's 128-rune
  exemplar limit — trace and span IDs already cost 63 of it, so a long
  database name is enough — the exporter drops the exemplar entirely and
  hands the error to `otel.Handle`, costing the trace linkage on that stream
  plus one handled error per scrape for as long as the series lives. The
  guard is now composed onto every configured view, alongside the
  reserved-key filter it belongs with, and a view that chose its own
  exemplar reservoir keeps it. Prometheus path only, as the rest of the
  reserved-key guard already was: on the OTLP path filtered attributes are a
  legitimate part of an exemplar and are still exported.
- `metrics`: a single attribute with an empty key no longer takes its whole
  metric family off `/metrics` until the process restarts. `attribute.Set`
  keeps such an attribute — a caller deriving a key from a value that turned
  out to be empty is enough to produce one — and the Prometheus label namer
  rejects it outright ("label name is empty"), which fails the gather for the
  family; because aggregation is cumulative, it stays failed. An empty key is
  now reserved like the other shapes the translator refuses, so it is dropped
  and the rest of the datapoint is exported.
- `mongo`: `db.client.operation.duration` no longer grows a new series for
  every MongoDB connection a process opens. otelmongo derives
  `network.peer.address` and `network.peer.port` from the driver's connection
  identifier, which the v2 driver formats as `"<host>:<port>[-<n>]"` with `n`
  drawn from a process-global counter; its `net.SplitHostPort` call rejects the
  bracket and falls back to using the whole identifier as the address and a
  hardcoded `27017` as the port. Because pool growth, idle reaping and topology
  recovery all mint fresh identifiers, and the histogram is cumulative, a
  long-lived pod accumulated one permanent attribute set per connection until
  the stream hit its cardinality limit and collapsed into
  `otel_metric_overflow="true"` — a service with two pools could saturate a
  4,000-set limit within hours. The package now strips the counter before
  otelmongo reads the event, on the span path as well as the metric path, so
  the address is bounded by the deployment's server count and the port is the
  one the driver actually connected to (previously always `27017`, wrong for
  any deployment on another port). The labels are kept rather than filtered
  out, so replica-set members stay distinguishable. As a backstop against a
  future upstream format change, the export boundary now also caps the metric
  at 50 distinct `network.peer.address` values and collapses the rest to
  `other`; a real topology never approaches that, so an `other` series there
  means the identifier stopped being an address. Existing dashboards and alerts
  that grouped by `network_peer_address` will see the label change value from
  `host:port[-n]` to `host`, and series counts drop accordingly. See
  ADR 0021 §Connection-identifier normalization.
- `metrics`: a single mislabeled datapoint can no longer take the whole
  `/metrics` endpoint down. An attribute whose key normalizes to a label the
  Prometheus exporter already owns — the four resource constants
  (`service_name`, `service_namespace`, `service_version`,
  `deployment_environment_name`), the `otel_scope_*` labels (name, version,
  schema URL, and one per instrumentation-scope attribute), the
  exposition-format labels `le` / `quantile`, and the `__x__` reserved-name
  shape the translator keeps intact —
  made client_golang reject that family with "duplicate label names in
  constant and variable labels", and because aggregation is cumulative the
  rejection followed the process until restart; with promhttp's default error
  handling the scrape answered HTTP 500 from then on, so runtime, HTTP and
  database series disappeared along with the bad one. Two changes: on the
  Prometheus pull path every stream now drops attributes with a reserved key
  (composed into the SDK's own views, and via a catch-all view for
  instruments no view matches), so the collision cannot form — the OTLP push
  path carries resource and scope attributes separately and exports
  attributes untouched; and the
  Prometheus handler serves with `ContinueOnError`, so any remaining gather
  error costs the affected family only and is logged once per five minutes
  through the SDK's stdout logger rather than failing the scrape. The public
  `MeterProvider` additionally drops, on the Prometheus path only,
  instrumentation-scope attributes whose label would duplicate
  `otel_scope_name` / `_version` / `_schema_url` or another scope attribute
  (with a `WARN`), the one collision a stream filter cannot see.
  `WithExtraHTTPServerAttributeKeys` rejects the same reserved set at option
  time, with the usual startup warning, instead of accepting a key the view
  would then silently drop. The `SDK.MeterProvider()` signature is unchanged
  (it has returned the `metric.MeterProvider` interface since 0.1.0); only the
  value behind it changed, from the SDK provider itself to a thin wrapper
  around it on the Prometheus path, so a caller that type-asserts to
  `*sdkmetric.MeterProvider` will now see the assertion fail.
- `WithTraceSampler(nil)` is now a no-op. It previously cleared an earlier
  `WithSamplingRatio`, so a wrapper that appended `WithTraceSampler(nil)` for
  "no custom sampler" silently put the service back at 100 % head sampling.
  `nil` now leaves the ratio, or the OTel environment/default sampler path,
  exactly as it was.
- `WithEnvironment` matches case-insensitively and ignores surrounding
  whitespace. `"PROD"`, `"Production"` or a value with a trailing space from a
  manifest resolve to the canonical name instead of failing `Init` — and with
  it the service — at startup.
- **Docs**: `WithHistogramBuckets` is documented for what it actually shapes.
  Its godoc, the README and the guide described it as the HTTP latency
  boundaries, while `Init` passes the same slice into every datastore view, so
  it also pins `db.client.operation.duration` (redis, mongo, cassandra,
  elasticsearch), `db.client.connection.create_time` (redis, mongo, cassandra)
  and `minio.client.operation.duration`. An operator tuning HTTP buckets was
  silently reshaping the datastore histograms, which tend to live at the low
  end of an HTTP-shaped set where the boundaries are worth most. All four
  places now name every instrument, and
  say that `WithDisableDefaultViews` drops the HTTP views only — the datastore
  views keep these boundaries. No behaviour changed.
- **Docs**: `gin.error.type` and `pyroscope.profile.id` have catalog entries in
  `docs/semconv.md`, with a Deviations row each, as that file's own "new
  attribute? update this catalog" rule requires. Both were emitted and promised
  in the README and guide while absent from the catalog. The entries record
  what a reader cannot get from the key alone: `gin.error.type` is carried by
  the `exception` event rather than the span and never becomes a metric label,
  and `pyroscope.profile.id` is set by the upstream bridge on root spans only,
  carries the root span's id, marks a span that *can* have a profile rather
  than one that does, and must never be promoted to a metric label.

### Migration

- **`Init` now fails when an OTel environment variable an enabled pillar reads
  is malformed**, where the exporters and providers previously parsed it
  themselves, echoed the value in a log line and carried on with a default. A
  deployment carrying a typo that has been silently defaulting will stop
  starting on this upgrade. What is read, per enabled pillar: with traces, or
  metrics on the OTLP push path, every generic and signal-prefixed
  `OTEL_EXPORTER_OTLP_*` `ENDPOINT`, `TIMEOUT`, `HEADERS`, `CERTIFICATE` and
  `CLIENT_CERTIFICATE` / `CLIENT_KEY` pair, plus the metric exporter's
  `TEMPORALITY_PREFERENCE` and `DEFAULT_HISTOGRAM_AGGREGATION`; with logs, the
  same TLS and header variables plus `COMPRESSION` (its `ENDPOINT` and
  `INSECURE` are never read, because `Init` passes them, and its `HEADERS`
  only when `WithOTLPHeaders` set none); and the SDK's own `OTEL_BSP_*`, span
  and attribute limits, `OTEL_TRACES_SAMPLER` / `_ARG`, `OTEL_BLRP_*`,
  `OTEL_LOGRECORD_*`, `OTEL_GO_X_CARDINALITY_LIMIT` and
  `OTEL_METRIC_EXPORT_INTERVAL` / `_TIMEOUT`. A variable no enabled pillar
  reads is left alone. The error names the variable, and for a header list the
  offending pair's position, but never the value and never the parser's
  message — both echo the text. Run a canary through `Init` before rolling a
  fleet.
- **`target_info` loses four labels and gains three.** Dropping
  `resource.WithProcess()` removes `process_command_args`, `process_owner`,
  `process_executable_path` and `process_runtime_description`; adding
  `resource.WithTelemetrySDK()` adds `telemetry_sdk_name`,
  `telemetry_sdk_language` and `telemetry_sdk_version`. Dashboards, joins and
  recording rules reading any of the four dropped labels need updating. The
  same four attributes also leave OTLP spans and log records. No series name
  changes.
- **A key from `OTEL_RESOURCE_ATTRIBUTES` can now be dropped at startup.** One
  that only aliases an SDK-owned or detected key, that falls in
  `telemetry.sdk.*` or `process.*`, or that the Prometheus exporter cannot
  translate is dropped with a startup warning instead of being joined into
  that label's value. Read the warnings on the first rollout: a key that was
  quietly producing `"evil;opentelemetry"` is the case this closes, but a
  deployment that set one of those keys deliberately loses it.
- **The per-stream cardinality limit drops from 1,024,000 to 4,000.** Every
  instrument, the application's own included, now folds everything past 3,999
  attribute sets into one `otel_metric_overflow="true"` series. Alert on that
  series. Where a stream legitimately needs more, raise it with
  `WithCardinalityLimit(n)`, or raise `WithMaxUniqueRoutes`, which the derived
  limit follows. A service that was exporting six-figure series counts per pod
  will see them collapse on rollout — the guard working, but it changes what
  the graphs show.
- **`resty` spans: `url.full` is redacted.** Userinfo and the values of
  `AWSAccessKeyId`, `Signature`, `sig` and `X-Goog-Signature` are replaced. A
  saved search or an alert matching one of those URLs exactly needs updating;
  parameter order and escaping are preserved, so anything matching on the rest
  of the URL still matches, and the request itself still authenticates.
- **`mongo`: `network_peer_address` changes value and sheds series.** It moves
  from the driver's `host:port[-n]` connection identifier to `host`, and
  `network_peer_port` from a hardcoded `27017` to the port actually connected
  to. Anything grouped by either needs updating, and series counts fall
  sharply on rollout. See ADR 0021 §Connection-identifier normalization.
- **Prometheus pull path: a reserved-key attribute is dropped from every
  stream**, and an exemplar no longer carries the attributes its view filtered
  out. A dashboard reading an attribute whose label collided with
  `service_name`, `service_namespace`, `service_version`,
  `deployment_environment_name`, an `otel_scope_*` label, `le` / `quantile` or
  the `__x__` shape was getting a failed scrape rather than that label, so what
  returns is the rest of the family; a query reading an exemplar label other
  than `trace_id` / `span_id` on an integration histogram loses it. The OTLP
  push path is unchanged on both counts.
- **`Shutdown` divides its deadline across the enabled components** instead of
  letting the first one consume it, recomputing the share as each finishes. A
  service with a tight shutdown deadline and several pillars enabled may see a
  drain report a timeout that previously completed. Size the deadline for the
  number of enabled pillars, or pass a context without one — that is passed
  through unchanged.
- **`go.mod` shrinks after `go mod tidy`.** The root package no longer links
  gocql, minio-go, mongo-driver or go-redis, so a service that does not import
  those integrations directly loses them from its `go.mod` and `go.sum`, and
  `govulncheck` stops reporting advisories for drivers it never calls. No code
  changes: each integration still re-exports its own `MetricViews`.
- **`SDK.ErrorHandler()` and `SDK.Logr()` are opt-in.** The SDK does not
  install them, because it does not write OTel globals (ADR 0003). An
  application that wants OTel's own errors and warnings in its structured log
  passes them to `otel.SetErrorHandler` and `otel.SetLogger` in `main()`.
- **`WithTraceSampler(nil)` no longer clears a sampler set earlier in the
  option list.** A service passing nil to mean "no custom sampler" was
  silently back at 100 % head sampling and now keeps the configured ratio. If
  that 100 % was the intent, set it explicitly.

---

## [0.12.0] - 2026-09-04

### Added

- `elasticsearch`: SDK-owned `db.client.operation.duration` histogram
  ([ADR 0027](docs/adr/0027-elasticsearch-metrics.md)). The upstream
  `go-elasticsearch` instrumentation is trace-only, so the facade now records
  one sample per request (start to end, retries included) on the SDK
  `MeterProvider`, labeled with the current semconv v1.39.0 keys —
  `db.system.name`, `db.operation.name` (endpoint id), `db.collection.name`
  (index), `server.address` / `server.port` (the node the final attempt was
  routed to), and on failures `error.type` (the HTTP status code as a string
  when Elasticsearch answered, paired with `db.response.status_code`;
  otherwise `context.Canceled` / `context.DeadlineExceeded` / the Go error
  type, unwrapped past the typed client's `fmt` wrapper). "Failure" follows
  each client API's own contract: `esapi.Response.IsError` (status > 299) for
  the low-level client, and for the typed client the endpoint's accept list —
  a 404 from typed `Get`/`Delete`/`Exists` is a normal result and is not
  counted, on the metric or the span. The metric is recorded
  regardless of span sampling; separately, the SDK's default trace-based
  exemplar filter attaches an exemplar pointing at the ES span only when that
  span is sampled. Recorded under the instrumentation scope
  `github.com/flywindy/o11y/elasticsearch`.
- `elasticsearch.WithCollectionMetricLabel(bool)` (default `true`): controls the
  `db.collection.name` metric label. The label is emitted only when a request
  addresses exactly one index (no index or a comma-separated list omits it; a
  wildcard/alias is kept as written). Opt out for date-rolled index names.
- `elasticsearch.MetricViews(buckets)`: scoped view applying the SDK histogram
  buckets and an allow-keys filter; composed into `o11y.Init` automatically.
  The definition lives in the driver-free `internal/views` leaf package (ADR
  0026 Option A, applied to this integration), so the root `o11y` package does
  **not** link the go-elasticsearch client: `go list -deps .` stays at 591
  packages rather than the 1,432 a direct import would add, and the ADR 0008
  gate now fails if any `github.com/elastic/` package enters the root build
  graph.
  `o11y.WithMaxUniqueCollections` now also caps the Elasticsearch index label at
  the export boundary, under its own budget separate from Cassandra's, on both
  the Prometheus and OTLP paths.

### Changed

- **Breaking** — `elasticsearch.NewClient` and `elasticsearch.NewTypedClient`
  take a `metric.MeterProvider` after the `TracerProvider`:
  `NewClient(cfg, tp, mp, opts...)`. `mp` is required and rejected when nil, as
  `tp` already was; the facade never falls back to the global `MeterProvider`.
  ADR 0020 §3 had made the `(cfg, tp, opts)` shape a deliberate divergence
  because the integration emitted no metrics; with an SDK-owned metric the
  signature converges on the `cassandra.NewSession` / `mongo.Connect` shape.
  There is still no propagator parameter.

### Fixed

- `log`: `traceId` and `spanId` are now always written at the log record's top
  level, including on loggers derived with `Logger.WithGroup`. Previously the
  handler forwarded the group to the JSON handler beneath it, and because a
  handler's record attributes are qualified into whatever groups are open, the
  identifiers were emitted inside the group — `{"req":{"traceId":…}}` instead of
  a top-level `traceId`. Any Loki/Fluentd query, Grafana derived field, or
  log-to-trace correlation keyed on the top-level field silently matched nothing
  for those loggers. The group continues to nest that logger's own attributes;
  only the two trace identifiers are hoisted. Grouping behaviour is otherwise
  unchanged and is now pinned against `slog`'s own handler by an equivalence
  test covering ten `WithGroup`/`WithAttrs` shapes.
- `log`: `OtelSlogHandler` and `BaggageHandler` no longer add attributes to the
  `slog.Record` they were handed without cloning it first. The record belongs to
  the caller and may share its attribute array with a sibling handler, so
  writing through it violates the `slog.Handler` contract; a caller fanning
  `sdk.Logger.Handler()` out alongside another attribute-adding handler could
  see slog's `!BUG` marker appear in the sibling's output. The SDK's own handler
  chain was unaffected because `MultiHandler` already clones per delivery.
- `log`: `WithGroup("")` is now the no-op the `slog.Handler` contract requires
  on `OtelSlogHandler`, `BaggageHandler`, and `MultiHandler`. `BaggageHandler`
  additionally kept its preset-key set instead of discarding it for a group that
  was never opened.
- `redis`: the pool instruments this package emits itself are now covered by
  metric views. `db.client.connection.create_time` records seconds but matched
  no view, so it kept OTel's default millisecond-scale boundaries
  (`[0, 5, 10, … 10000]`) and every Redis dial fell into the first bucket,
  making the histogram useless for the pool sizing it exists to support. It now
  follows `WithHistogramBuckets` like the MongoDB and Cassandra wrappers, which
  already pinned the same instrument. `db.client.connection.count`,
  `.idle.max`, `.idle.min`, `.max`, and `.timeouts` gained the allow-keys
  backstop those wrappers also carry, so a stray attribute cannot widen them.
- `resty`: every attempt span is now ended, and its
  `http.client.request.duration` sample recorded, when a request retries on a
  condition registered with `req.AddRetryCondition`. The wrapper re-derived
  resty's retry decision from the client-level conditions alone, but resty
  evaluates the request's own conditions appended to the client's and
  `Request.AddRetryCondition` writes to an unexported field, so the wrapper
  judged such responses non-retryable and left every attempt but the last
  unended and unrecorded — understating client error rates and P99s exactly on
  the requests that were struggling. The retry hook, which resty fires on every
  retry decision, is now authoritative; `OnAfterResponse` and the
  `retryableResponse` helper are gone. See the 2026-08-15 amendment to
  [ADR 0011](docs/adr/0011-resty-integration.md).
- `resty`: `resty.retry.exhausted` is now set on the final attempt of a
  request-level retry too, for the same reason — the marker is taken from
  resty's decision rather than recomputed.
- `resty`: the retry path keeps `server.address` and `server.port` on spans and
  metric samples for relative URLs. resty's retry-hook signature carries no
  client, so the target was previously resolved without the base URL.
- `resty`: a panicking middleware or transport no longer leaves the attempt
  span open; resty unwinds through its panic hooks only, and `OnPanic` is now
  registered.
- `metrics`: a failure to register runtime metrics on the OTLP push path no
  longer leaks the MeterProvider. `sdkmetric.NewPeriodicReader` starts its
  export goroutine at construction and only the provider's `Shutdown` drains
  it, but the failure path released just the exporter — so the goroutine
  outlived the failed `Init` and exported against a closed exporter once per
  interval for the life of the process. The Prometheus path already handled
  this; both are now covered by tests.
- `profiling`: a Pyroscope `Stop` that returns an error no longer strands the
  process-wide pprof slot. The flag tracks whether this process holds the
  profiler, not whether shutdown was clean, and `SDK.Shutdown` runs each closer
  at most once — so a single `Stop` failure previously made every later
  `Init` with profiling enabled fail with `ErrAlreadyStarted`, with no way to
  recover short of a restart.
- `profiling`: the Pyroscope endpoint is redacted before it is logged. An
  endpoint of the form `scheme://user:password@host` is a working
  authentication mechanism — Go's `http.Client` turns userinfo into a Basic
  `Authorization` header — and the two warning paths that name the endpoint
  write to stdout *and* the OTLP log pipeline, carrying the credential out of
  the process. Such endpoints keep working; only the logged form changes.

### Migration

- `elasticsearch.NewClient(cfg, tp, opts...)` → `NewClient(cfg, tp, mp, opts...)`
  (same for `NewTypedClient`); pass `obs.MeterProvider()`. Services that build
  their own `MeterProvider` should register `elasticsearch.MetricViews(buckets)`
  via `sdkmetric.WithView` and a cardinality cap for `db.collection.name`, or
  pass `elasticsearch.WithCollectionMetricLabel(false)`. Dashboards keyed on
  `db_client_operation_duration_seconds` gain a `db_system_name="elasticsearch"`
  series set on rollout.
- `log`: no API change. Services that adopted the previous (incorrect) nesting —
  for example, a Loki query or a Grafana-derived field reading `req.traceId`
  rather than `traceId` — should move those back to the top-level field.
- `db_client_connection_create_time_bucket` changes shape for Redis: its `le`
  boundaries move from OTel's millisecond defaults to the SDK's second-scale
  set. Any PromQL written against the old boundaries needs updating — though in
  practice the old histogram carried no usable signal, since every sample sat
  in the first bucket.
- **Resty telemetry volume increases** for services that retry via
  `req.AddRetryCondition`: spans and `http_client_request_duration` samples that
  were previously dropped now appear, one per retried attempt. Dashboards and
  alerts reading client request rate or error rate will show a step change on
  rollout. This is the missing data arriving, not a traffic change — but it is
  worth announcing before the release so an on-call reading the graph does not
  chase a phantom incident.

---

## [0.11.0] - 2026-08-12

### Changed

- `nats`: upgraded `github.com/akira-core/instrumentation-go/otel-nats` from
  v0.8.0 to v0.9.1. The release is span-naming conformance work: no dependency
  changes (the upstream module's own `go.mod` is unchanged), no API removals, and
  one additive upstream method (`otelnats.Conn.InboxPrefixes`). Span names now
  follow the semconv v1.39.0 messaging shape
  `{messaging.operation.name} {destination}`, omitting `{destination}` when no
  low-cardinality value exists — see Breaking Changes below for the migration.
- `nats`: three destination attributes are now emitted by the upstream layer.
  `messaging.destination.template` carries the bounded destination a span name
  used when it differs from the concrete subject (a wildcard subscription
  subject, or a single-valued wildcard JetStream consumer filter);
  `messaging.destination.temporary` and `messaging.destination.anonymous` are
  `true` on every span whose destination is a request/reply inbox.
  `messaging.destination.name` continues to carry the concrete subject on every
  span, whatever the name uses.
- `nats`: `messaging.message.conversation_id` is now set on **every** span whose
  destination is a reply inbox, not only the reply-receive span. JetStream spans
  still omit it for ordinary subjects (a JetStream message's `Reply` is the
  `$JS.ACK.…` acknowledgement subject, not a conversation ID), but a JetStream
  message whose own subject is an inbox — a stream over `_INBOX.>`, how
  request/reply-over-JetStream makes replies durable — now records it. This
  narrows a blanket claim in `docs/semconv.md` that JetStream never emits the
  attribute.
- `docs`: `docs/semconv.md`'s NATS section gained the span-name table it never
  had. NATS span names are entirely upstream-owned (otel-nats exposes no
  span-name formatter, and ADR 0023's `{system.name}.{operation} {target}`
  convention is explicitly data-store-only), so the table plus the new
  `TestSpanNames_*` cases in `nats/conn_test.go` are the baseline each upstream
  bump is diffed against. ADR 0022 carries a dated amendment for the same
  reason. See `docs/upstream-otel-nats.md` for the v0.9.1 surface audit.
- `examples`: the NATS Core requester's comments describe the new span names,
  and the hand-instrumented reply span in the WebSocket-browser backend is
  renamed from `send {subject}` to `publish {subject}` so a manually traced
  reply reads the same way as a wrapper-traced one.

### Breaking Changes (Migration Guide)

- **NATS span names changed.** Update any dashboard, TraceQL/trace-search query,
  alert, or `spanmetrics` connector rule keyed on the old names. There is no
  compatibility shim.

  | Old name (v0.8.0 and earlier) | New name |
  |---|---|
  | `send {subject}` (publish, core and JetStream) | `publish {subject}` |
  | `{subject} request` | `request {subject}` |
  | `receive {inbox}` (reply-receive) | `receive` |
  | `publish {inbox}` (manual reply via `conn.Publish(ctx, msg.Reply, …)`) | `publish` |
  | `process {inbox}` (handler subscribed on an inbox) | `process` |
  | `receive`/`process {delivered subject}` for a JetStream consumer with a **single-valued wildcard** filter | `receive`/`process {filter subject}` |

  Any span whose destination resolves to a request/reply inbox drops the
  destination from its name: an inbox is auto-generated and single-use, so it is
  a temporary, anonymous destination, and semconv v1.39.0 directs omitting
  `{destination}` rather than substituting it. Span names are a dimension in
  trace backends (Jaeger's operation list, the `spanmetrics` connector), so the
  old names were unbounded series, not just verbose labels. The inbox stays
  queryable on `messaging.destination.name`,
  `messaging.message.conversation_id`, `messaging.destination.temporary` and
  `messaging.destination.anonymous` — **correlate replies by attribute, not by
  span name**.

  One exception: a subscription or consumer filter that is *only* an inbox
  prefix plus wildcards (`_INBOX.>`) keeps its destination, because it is a
  fixed low-cardinality string the subscriber declared.

  Two sources of unbounded span names remain, both structurally invisible to the
  instrumentation: subjects that embed identifiers (`orders.12345.created`) on
  paths with no subscription or filter to resolve against, and a peer using a
  custom inbox prefix this connection does not share. Bound them in the
  collector with the `span` processor's `name.to_attributes` rules, where the
  pattern is known; see "Known Cardinality Risks" in `docs/semconv.md`.

---

## [0.10.0] - 2026-08-11

### Added

- `o11y`: ADR 0025 application-defined baggage attributes. Use
  `WithBaggageAttributes(keys...)` to materialize up to eight application keys
  on spans and SDK logs, `ContextWithBaggageValue` to set a validated value,
  and `ContextWithoutBaggageValues` to remove selected members at internal
  trust boundaries. Static semconv/SDK/slog reservations, runtime Resource
  collision checks, and W3C member/header bounds prevent field impersonation
  and silent downstream loss.
- `cassandra`: **`db.collection.name` (the addressed table) is now a metric label**
  on `db.client.operation.duration` and `cassandra.query.attempts`, on by
  default. semconv v1.39.0 marks it *Conditionally Required* on the duration
  histogram — *"if readily available and if a database call is performed on a
  single collection"* — and both conditions hold for CQL, so its previous
  absence was a conformance gap. This makes per-table latency and error rate
  answerable from metrics rather than from sampled traces, gives
  `cassandra.query.attempts` a per-table view of client-side round trips
  (retries, speculative executions, paging), and lets the client-side series
  join the server-side `cassandra-exporter`, whose table-level metrics are
  labeled by `keyspace`/`table`. Note that `cassandra.query.attempts` counts
  round trips rather than retries — one attempt is recorded per observer
  callback alongside one duration sample, so their ratio is identically `1`.
  See ADR 0019's 2026-07-29 amendment.
- `cassandra`: `WithCollectionMetricLabel(bool)` opts a session out of the new
  metric label (spans keep `db.collection.name` either way).
- `o11y`: `WithMaxUniqueCollections(n)` / `DefaultMaxUniqueCollections` (200)
  cap distinct `db.collection.name` values on the Cassandra metrics at the
  export boundary, collapsing overflow to `"other"` — the same mechanism
  `WithMaxUniqueRoutes` applies to `http.route`. Because a Cassandra schema is
  DDL-fixed, an `"other"` bucket here signals that the SDK's CQL tokenizer
  mis-read a statement shape rather than that the schema grew.

### Changed

- `o11y.ContextWithUser` now shares ADR 0025's baggage safety bounds: usernames
  over 256 bytes, additions beyond 64 wire members, and additions that would
  exceed the 8192-byte encoded header are rejected with the original context
  preserved. Inbound `user.name` values over 256 bytes are no longer
  materialized onto spans or logs.
- `nats`: upgraded `github.com/akira-core/instrumentation-go/otel-nats` from
  v0.7.0 to v0.8.0. `WithTracingEnabled` is now a connection-local default in
  the upstream `relay > environment > option > default` ladder, rather than an
  override. Existing callers remain source-compatible, and an option-disabled
  connection still uses the zero-evaluation direct path when no relay or
  overriding upstream environment value is configured.
- `nats`: upstream NATS flags now accept only `1`/`true`/`yes`/`on` and
  `0`/`false`/`no`/`off` (case-insensitive); any other explicitly set value,
  including an empty string, fails connection construction. A configured relay
  is evaluated per operation in both its enabled and disabled states and may
  install a process-global named OpenFeature provider. This SDK does not
  configure the relay; applications
  that opt in must install/configure it before constructing NATS wrappers and
  account for its lifecycle and hot-path cost.
- **Series-count impact**: services using the `cassandra` integration will see
  `db.client.operation.duration` and `cassandra.query.attempts` gain a per-table
  dimension (roughly ×5 on a ten-table keyspace, since verbs and tables are
  strongly correlated rather than a full cross-product). Pass
  `cassandra.WithCollectionMetricLabel(false)` to `NewSession` to keep the
  previous label set.

### Fixed

- `nats`: traced Core and JetStream consumers now retain W3C baggage that
  `otel-nats` extracted but dropped while constructing the consumer-span
  context. Restoration covers `Subscribe`, `QueueSubscribe`, `Consume`,
  `Messages`, `Fetch`, `FetchBytes`, `FetchNoWait`, and `Next`, uses the
  connection's configured propagator, and remains disabled on the effective
  native path. Since otel-nats v0.8.0, `WithTracingEnabled(false)` is only the
  local default and a higher-precedence environment or relay value can enable
  both tracing and baggage propagation.
- `internal/metricscap`: a real label value equal to the overflow sentinel
  (`"other"`) no longer bypasses the cardinality budget. The cap's contract is
  *at most N distinct real values, plus the single shared overflow bucket*, but
  the sentinel short-circuited before the budget check: with a cap of 1, a real
  `other` followed by `/rooms` admitted **both**, exporting two real values while
  the budget was never exhausted. Reproducible on `db.collection.name` (a
  Cassandra table may be named `other`) and on `http.route`. It now consumes a
  slot like any other value.

  The overflow label's **spelling** is unchanged — `"other"` is returned whether
  a value was admitted or collapsed — so queries and alerts that group on that
  literal keep matching. **Which real series survive the cap can change**,
  though, and that is the point of the fix: in the example above the exported
  set goes from `other` + `/rooms` down to `other` alone, because `/rooms` now
  correctly overflows instead of slipping in on a slot the sentinel failed to
  take. Only a deployment that has a value literally named `other` *and* is at
  its cap is affected.

  A real `other` arriving *after* the budget is full still collapses into the
  overflow bucket and becomes indistinguishable from it — that half needs an
  out-of-band sentinel and is tracked in
  [#83](https://github.com/flywindy/o11y/issues/83).

### Notes

- ADR 0002 §7 gained a 2026-07-29 addendum defining when a *schema-level* label
  (table, collection, bucket, topic) is admissible as a metric label, so this is
  a cross-integration rule rather than a Cassandra one-off.
- MongoDB parity is **upstream-blocked** and deliberately not shipped: its
  `db.client.operation.duration` is emitted by contrib `otelmongo`, and views
  can filter attributes but never add them. Upstream also omits `db.namespace`
  on the failure path while emitting it on success, so widening the SDK
  allowlist alone would break error-rate grouping. See ADR 0014's 2026-07-29
  amendment.

---

## [0.9.1] - 2026-07-29

### Added

- `nats`: added `ConnectWithOptions`, `WithTracingEnabled`, and
  `WithNATSOptions` so callers can explicitly disable the upstream NATS
  tracing wrapper while keeping the o11y facade. `Connect` still defaults to
  `WithTracingEnabled(true)` for zero-env tracing setup, but services with a
  hard disabled-observability/native-cost requirement can now pass the SDK's
  resolved trace toggle (`nats.WithTracingEnabled(sdk.Toggles.Trace)`) to
  select otel-nats' direct path when tracing is off (no spans, no header
  propagation, JetStream direct wrappers).

---

## [0.9.0] - 2026-07-28

### Changed

- `nats`: upgraded the underlying instrumentation from
  `github.com/Marz32onE/instrumentation-go/otel-nats` v0.2.11 to
  `github.com/akira-core/instrumentation-go/otel-nats` **v0.7.0** (upstream
  renamed its module path to the `akira-core` org in v0.6.0). The v0.5.x line
  was skipped; see `docs/upstream-otel-nats.md` and ADR 0004's 2026-07-09 and
  2026-07-16 amendments for the re-audits. v0.7.0 cleared almost the entire
  upstream backlog — see the dedicated items below.
- `nats`: **NATS tracing is now on by default.** `o11ynats.Connect` passes
  `otelnats.WithTracingEnabled(true)` (new in upstream v0.7.0), so tracing
  follows the SDK's own tracer toggle instead of the two process-wide env vars
  (`OTEL_INSTRUMENTATION_GO_TRACING_ENABLED` + `OTEL_NATS_TRACING_ENABLED`) the
  upstream previously required, default off. With a real TracerProvider you get
  spans and W3C context propagation; with the noop provider (SDK tracing
  disabled) NATS spans are noop and, because there is no recording span, no
  active trace context is propagated while the pillar is off — correlation is
  inactive, not broken, and resumes when the trace pillar is enabled. No env
  vars are needed for the NATS examples or tests anymore.
- `nats`: **span kinds corrected** (upstream v0.7.0). The reply "receive" span
  and the JetStream pull-**receive** spans (`Next`/`Messages`/`Fetch`/
  `FetchBytes`/`FetchNoWait`) are now `CLIENT` (were `CONSUMER`); `publish`
  stays `PRODUCER`. The JetStream `Consume` callback span and the core Subscribe
  handler span keep `process` semantics and stay `CONSUMER` (they did **not**
  change). Pull-receive spans also carry `messaging.operation.type=receive`.
- `nats`: JetStream consumer spans now attach the consumer/durable name under
  the semconv v1.39.0 key `messaging.consumer.group.name` (was the non-semconv
  literal `messaging.consumer.name`), resolving the last deviation in
  `docs/semconv.md`.
- `nats`: the requester-side reply "receive" span is now recorded by upstream
  `recordReply` instead of the facade. Its topology changed accordingly — it
  is named for the reply **inbox** (`receive {inbox}`, not `receive
  {subject}`) and parents under the **responder's** trace with a link back to
  the request, rather than as a child of the caller's ctx. The two sides are
  now two linked traces, not one. It is also emitted (without a link) for
  replies that carry no trace context. See `docs/semconv.md` and
  `docs/guide.md`.

### Added

- `nats`: `Conn.RequestMsg(ctx, msg, timeout)` — a ctx-first shadow of the
  embedded upstream `RequestMsg(msg, timeout)`, whose ctx-less signature
  parents its producer span to `context.Background()` and orphans the trace.
  Use it for requests that must carry headers.
- `nats`: `Consumer.Next(ctx, opts...)` is now wrapped (upstream v0.6.0 fixed
  it to return the local receive-span context).
- `nats`: `ConsumeContext` now exposes `Drain()` and `Closed()` in addition to
  `Stop()` (upstream now mirrors the native `jetstream.ConsumeContext`).
- `nats`: `MessageBatch.Stop()` abandons an in-flight `Fetch`/`FetchBytes`
  batch, releasing the facade's forwarding goroutine and — by cancelling the
  fetch context — the upstream goroutine and its NATS pull subscription.

### Fixed

- `nats`: an abandoned, still-waiting `Fetch`/`FetchBytes` batch no longer
  leaves a forwarding goroutine and NATS pull subscription parked until the
  pull expires; `MessageBatch.Stop()` now cancels the fetch context to drain
  them promptly. `MessageBatch.Error()` no longer reports the
  `context.Canceled` that Stop itself triggers (a caller-ctx cancellation
  without Stop is still surfaced). Upstream v0.7.0 additionally fixes the
  forwarding goroutine to observe `Stop` while parked *receiving* from the
  native batch (not just while sending), so the facade's fetch-context
  workaround is belt-and-braces rather than load-bearing.
- `nats`: JetStream trace-context extraction now links messages whose trace
  headers were written under a canonicalized key (e.g. `Traceparent` rather
  than lowercase `traceparent`). Upstream v0.7.0's `HeaderCarrier` implements
  `propagation.ValuesGetter` and falls back to MIME-canonical and case-folded
  lookups, resolving the header-casing limitation previously documented in
  `nats/jetstream.go` (ADR 0022 2026-07-03 amendment).
- `nats`: `Consumer.Next` now honors live context cancellation (upstream wires
  `jetstream.FetchContext`), so cancelling a deadline-less ctx mid-wait aborts
  the pull promptly instead of blocking for the ~30s default max wait.
- `nats`: request/reply "send" (CLIENT) spans no longer overwrite
  `messaging.message.body.size` with the reply payload size after the round
  trip — it now always reports the request size. Core request/reply send spans
  additionally carry `messaging.message.conversation_id` (the reply inbox),
  joining the requester's send/receive spans and the responder's process span
  by attribute query, not just by span link.

### Breaking Changes (Migration Guide)

- `nats.Conn.Request`'s trailing variadic `attrs ...attribute.KeyValue`
  parameter (added in 0.8.0) was **removed**. The reply "receive" span is now
  created inside otel-nats v0.6.0, which offers no caller-attribute injection
  point. Call sites passing `attrs` no longer compile: drop the extra
  arguments and attach domain identifiers (request/correlation IDs, room/site
  IDs) to your own ambient span instead. Interfaces/variables typed against
  the 0.8.0 variadic signature revert to the non-variadic
  `func(context.Context, string, []byte, time.Duration) (*nats.Msg, error)`.
- `nats.ConsumeContext` gained `Drain()` and `Closed() <-chan struct{}`. Any
  test double/fake implementing this interface must add those two methods.
- `nats.MessageBatch` gained `Stop()`, and `nats.Consumer` gained
  `Next(ctx, opts...)`. Test doubles implementing either interface must add
  the new method(s).
- The import path for the NATS instrumentation dependency changed from
  `github.com/Marz32onE/...` to `github.com/akira-core/...`. Services import
  `github.com/flywindy/o11y/nats` (not the upstream directly), so this is
  transparent; only code that imported the upstream package directly (against
  policy) is affected.
- **Span kinds changed (v0.7.0).** The reply "receive" span and the JetStream
  pull-**receive** spans (`Next`/`Messages`/`Fetch`/`FetchBytes`/`FetchNoWait`)
  moved from `CONSUMER` to `CLIENT`. The JetStream `Consume` callback span and
  the core Subscribe handler span stay `CONSUMER` (they are `process` spans and
  did not change) — do not move their dashboard filters. Update any
  Tempo/dashboard queries or span-metrics rules that filter the pull-receive /
  reply spans by `SpanKind`.
- **`messaging.consumer.name` → `messaging.consumer.group.name` (v0.7.0).**
  The consumer/durable name now lives under the semconv v1.39.0 key. Update
  dashboards/queries keyed on the old attribute.
- **Batch / `Messages` receive-span durations shortened (v0.7.0).** These
  spans now end at handover (before the message reaches your loop body) instead
  of when the next message arrives. Any per-message enrichment via
  `trace.SpanFromContext(m.Ctx).SetAttributes(...)` was already a no-op and
  stays one — start your own child span with `tracer.Start(m.Ctx, ...)` for
  per-message work. Latency panels reading these span durations will show
  shorter values (receive-to-handover, not receive-to-processing).
- **`Consumer.Next` + `FetchMaxWait` (v0.7.0).** Calling `Next` with a
  cancelable ctx (`WithCancel`/`WithTimeout`/`WithDeadline`) *and* a
  caller-supplied `jetstream.FetchMaxWait` opt now returns
  `jetstream.ErrInvalidOption` (upstream rejects `FetchContext` + `FetchMaxWait`
  together). Migration: express the bound via the ctx deadline
  (`context.WithTimeout`) instead of a separate `FetchMaxWait`;
  `context.Background()` + `FetchMaxWait` keeps working unchanged.
- **Deliver spans removed (v0.7.0).** The upstream synthetic "deliver" span
  (an implicit `OTEL_EXPORTER_OTLP_ENDPOINT`-gated second exporter with no
  sampler) is gone, and the package no longer reads that env var for span
  emission. Deployments that had set the env var to opt into deliver spans (or
  had avoided setting it to suppress them) will no longer see the Grafana
  service-graph broker node those spans produced.

---

## [0.8.0] - 2026-07-03

### Added

- `nats`: JetStream `Consumer.Fetch` / `FetchBytes` / `FetchNoWait` are now
  wrapped (ADR 0022 amendment, 2026-07-01), closing the largest remaining
  chat-integration gap — batch pull consumers previously had to import the
  upstream `oteljetstream` package directly to get trace context, or got none
  at all. Each delivered message arrives as a `FetchedMessage{Ctx, Msg}` on
  the new `MessageBatch.Messages()` channel, mirroring the `(ctx, msg)` shape
  `Consume`/`Messages` already deliver. The forwarding channel is buffered to
  each request's own message-count bound where one exists (`batch` for
  `Fetch`/`FetchNoWait`), so abandoning `Messages()` before reading everything
  is safe for those two — the forwarding goroutine always drains the whole
  batch and exits on its own. `FetchBytes` has no message-count bound, so its
  buffer is a fixed best-effort size; see the new `examples/jetstream/fetch-worker`
  for the full drain pattern and `docs/guide.md` for the full caveat. `Fetch`
  and `FetchBytes` also plumb `ctx` into the native pull request via
  `jetstream.FetchContext`, so cancelling `ctx` after the call returns ends
  the fetch early instead of running to the default/`FetchMaxWait` timeout
  (falls back to the caller's own `FetchMaxWait`, unmodified, when one is set
  explicitly — the two are mutually exclusive upstream); `FetchNoWait` has no
  `FetchOpt` to plumb `ctx` into, so it stays a registration-time guard only,
  same as `Consume`/`Messages`. The fallback is scoped precisely to that one
  collision (not any `jetstream.ErrInvalidOption`): pairing a tight ctx
  deadline with an explicit `jetstream.FetchHeartbeat`, for example, triggers
  a different native rejection, and is surfaced as an error rather than
  silently falling back to an unbounded fetch that ignores the caller's
  deadline. Documented caveat (no code change, upstream behavior): buffering
  the forwarding channel means a batch message's receive span (`m.Ctx`) may
  already be ended by the time your loop body runs for messages after the
  first — `trace.SpanFromContext(m.Ctx).SetAttributes(...)` is unreliable
  there; use log correlation or a child span instead, as
  `examples/jetstream/fetch-worker` does.
- `nats`: `Conn.Request` now closes the requester-side half of the
  request/reply round trip. When the reply carries a trace context (the
  responder replied via `Conn.Respond`), `Request` starts a `receive
  {subject}` span, as a child of the caller's ctx, linking back to the
  responder's reply-send span — previously the handler → requester leg was
  invisible in Grafana Tempo. `Request` also takes an optional variadic
  `attrs ...attribute.KeyValue` attached to that span, for domain identifiers
  (a request ID, a room/site ID) the SDK cannot infer on its own; a supplied
  attr that reuses one of the span's own base keys is dropped in favor of the
  base value, matching the `redis.WithAttributes` / `cassandra.WithAttributes`
  "built-in wins" precedent elsewhere in the SDK. Known limitation (documented,
  not code-worked-around): the reply-link span only lands in the same trace
  as the call's own send span when `ctx` already carries an active span at
  the `Request` call site — a bare `ctx` (e.g. a background worker's own
  top-level request loop) gets two disconnected root traces tied together
  only by a Link. Open a span before calling `Request` if that round trip
  needs to appear as one trace; see `docs/guide.md`'s Request section.
- `examples/nats-ws-browser`: extracted the inline browser receive-span logic
  into a reusable `receiveWithSpan(msg, { name, attributes }, callback)`
  helper in `src/tracing.js`, documented as the pattern for any nats.ws
  consumer that needs to appear correlated with a Go backend's distributed
  trace. Same "built-in wins" collision protection as `Conn.Request` above.
- `redis`: command-noise filtering (ADR 0013 amendment). The wrapper now
  unconditionally skips connection-lifecycle commands the go-redis client
  issues itself (`AUTH`, `HELLO`, `SELECT`, `READONLY`, and the auto-issued
  `CLIENT SETINFO` / `CLIENT SETNAME`) in addition to the existing Pub/Sub
  filter — these are never application units of work, and skipping `AUTH` also
  keeps credentials out of `db.query.text`. Two new options let applications
  suppress preference-based noise: `redis.WithIgnoredCommands(names ...string)`
  drops named commands (e.g. health-check `PING`, `INFO`) by verb,
  case-insensitively; `redis.WithRequireParentSpan(true)` drops commands issued
  without an active parent span (background probes, keepalive, topology
  refreshes). Both suppress the span and the `db.client.operation.duration`
  sample. Deliberate `CLIENT` subcommands such as `LIST` remain instrumented.

### Fixed

- `nats`: `Inject`/`Extract` (and the new `Conn.Request` reply-link
  extraction) previously used `propagation.HeaderCarrier`, which
  canonicalizes header keys to MIME form (`"traceparent"` →
  `"Traceparent"`). `nats.Header.Get`/`Set` is case-sensitive with no
  canonicalization, so this silently failed to read back headers written by
  `otel-nats` itself (or by any other W3C-compliant writer using the literal
  lowercase key) — the bug was self-masked as long as both `Inject` and
  `Extract` were only ever used against each other. Both now use a
  case-sensitive carrier backed directly by `nats.Header`.
- `nats`: the new case-sensitive header carrier didn't implement
  `propagation.ValuesGetter` (`propagation.HeaderCarrier`, the type it
  replaced, does), so `propagation.Baggage.Extract` silently fell back to
  single-value extraction and dropped every baggage member after the first
  whenever a message carried baggage split across more than one repeated
  `baggage` header instance. Fixed by adding a `Values` method.
- `examples/jetstream/fetch-worker`: removed a dead `ctx.Err() != nil` check
  after a failed `Fetch` — `ctx` is only cancelled by `main`'s deferred
  `cancel()`, which runs after the loop has already returned via `<-quit`, so
  the branch could never fire; its misleading comment claimed otherwise.
  Shutdown was already handled correctly by the `<-quit` cases elsewhere in
  the loop, so this is a dead-code removal, not a behavior change.
- `nats`: `Conn.Request`'s reply-link span was missing
  `messaging.message.conversation_id` (the request/reply inbox), even though
  `docs/semconv.md` already documented it as part of this span's attribute
  set and `otel-nats`'s own send span emits it via `msg.Reply`. Without it,
  the reply-link span couldn't be correlated or filtered by inbox alongside
  the send/process spans for the same request/reply exchange. Fixed by
  passing the reply's own `Subject` (the inbox it was delivered to) through
  to `replyAttrs`.
- `nats`: documented (not fixed — outside this package's control) that
  `Consume`/`Messages`/`Fetch`/`FetchBytes`/`FetchNoWait` extract per-message
  trace context entirely inside the vendored `oteljetstream` package, whose
  own header carrier has no fallback for a canonicalized key ("Traceparent"),
  unlike this package's own `Extract`. A message written by a
  pre-`headerCarrier`-fix version of this SDK (or by any other canonicalizing
  producer) arrives unlinked from its producer's trace when consumed through
  those five methods. Self-resolves once such messages drain from any durable
  streams; see `nats/jetstream.go`'s package doc comment and the ADR 0022
  amendment for the full explanation of why this can't be fixed from this
  facade without reimplementing `oteljetstream`'s consumer-span creation.

### Breaking Changes (Migration Guide)

- `nats.Conn.Request` gained a trailing variadic `attrs ...attribute.KeyValue`
  parameter. Direct calls are unaffected (the parameter is optional), but a
  variadic method has a different method type than a non-variadic one in Go:
  code that assigns `conn.Request` to a `func(context.Context, string, []byte,
  time.Duration) (*nats.Msg, error)`-shaped variable, or asserts `*nats.Conn`
  against a hand-written interface with that exact method signature (a common
  pattern for mocking in tests), needs the interface/variable type updated to
  include the variadic parameter.
- `nats.Consumer` gained three new methods (`Fetch`, `FetchBytes`,
  `FetchNoWait`). Any test double/fake that implements `nats.Consumer` for
  JetStream worker tests needs those three methods added to keep satisfying
  the interface, even if the test doesn't exercise batch pull.

---

## [0.7.1] - 2026-06-23

### Changed

- Upgraded the core OpenTelemetry module set
  (`otel` / `metric` / `trace` / `sdk` / `sdk/metric`) from the
  `v1.43.1-0.20260521080857-e5bdc311108b` pre-release pseudo-version to the
  tagged `v1.44.0` release, and aligned the stable OTLP HTTP exporters
  (`otlpmetrichttp` / `otlptracehttp`) to `v1.44.0`. The pseudo-version set was
  only pulled in transitively because the official contrib `otelmongo`
  (mongo-driver/v2) commit required an unreleased core; the newer `otelmongo`
  commit now depends on tagged `v1.44.0`, so downstream consumers no longer
  inherit a pre-release core. The contrib `otelmongo` module itself remains a
  `v0.0.0-…` pseudo-version because upstream has not tagged that module path yet
  (bumped to `v0.0.0-20260622212340-49857026d46e`, which also moves
  `go.mongodb.org/mongo-driver/v2` to `v2.7.0`).

---

## [0.7.0] - 2026-06-23

### Added

- `nats.Conn.JetStream()` now returns an o11y-owned JetStream facade
  (`JetStream` / `Stream` / `Consumer` interfaces) so callers import only
  `github.com/flywindy/o11y/nats`, never the upstream instrumentation package,
  while keeping its trace propagation and consumer span-links. Covers stream and
  consumer management, `Publish` (with `jetstream.WithMsgID` dedup pass-through),
  and the pull consume modes `Consume` / `Messages`; handlers receive the native
  `jetstream.Msg` plus a trace-carrying `ctx` (the same `(ctx, msg)` shape as
  core `Subscribe`). `Consume` and `Messages` take a registration-time `ctx`
  (up-front guard, consistent with `Subscribe`; not a trace carrier and not a
  running-loop cancel). See ADR 0022 (Phase 2) and its amendment.
- ADR 0019: `cassandra` package — T3 SDK-owned observers over
  `github.com/gocql/gocql`. `cassandra.NewSession` builds an instrumented
  `*gocql.Session` from a caller-supplied `*gocql.ClusterConfig`, wiring the
  driver's query and connect observers to explicit SDK tracer/meter providers
  (no OpenTelemetry globals). Emits CLIENT spans (one per attempt and per page,
  semconv v1.39.0 attributes), the `db.client.operation.duration` histogram, a
  Cassandra-unique `cassandra.query.attempts` retry/speculative counter, and
  optional connect metrics (labeled with `db.client.connection.pool.name`,
  synthesized from the contact point or set via `cassandra.WithPoolName`). CQL
  statement text is opt-in via `cassandra.WithQueryText(true)`; the
  contacted-coordinator host topology (`network.peer.*` /
  `cassandra.coordinator.*`) is opt-in via `cassandra.WithHostAttributes(true)`.
  `cassandra.ExecuteBatch` (plus `cassandra.ExecuteBatchCAS` /
  `cassandra.MapExecuteBatchCAS` for conditional batches) is the SDK-owned batch
  seam (one span per logical batch with `db.operation.batch.size`).
  `cassandra.MetricViews` is composed into `o11y.Init`.
- ADR 0020: `elasticsearch` package — a T2 facade (`NewClient`,
  `NewTypedClient`, `WithSearchBody`) that wires the SDK `TracerProvider` into
  `github.com/elastic/go-elasticsearch/v8`'s first-party OpenTelemetry
  instrumentation without touching OTel globals. Trace-only in v1 (no
  `MeterProvider` / propagator parameters); search-body capture is opt-in and
  off by default. The pinned `elastic-transport-go/v8 v8.8.0` emits legacy
  semconv keys (`db.system`, `db.operation`, `db.statement`,
  `db.elasticsearch.*`), documented in `docs/semconv.md` and pinned by a
  compatibility test. The facade adds two thin response-side normalizations the
  bare upstream lacks: it guards search-body capture against a nil body, and it
  records `http.response.status_code` and marks span status = Error for ES HTTP
  error responses (status > 299, the client's own `IsError` boundary, which it
  otherwise returns as a non-error). The status is decided at `Close` from the
  final attempt, so a retried 5xx→2xx stays successful and a product-check
  failure on a 200 stays Error. Span names follow the cross-package
  `{system.name}.{operation} {target}` convention (ADR 0023), e.g.
  `elasticsearch.search my-index`, rewritten from the upstream's bare endpoint id.
- k8s infrastructure: monitor stack (`base/monitor/`) and per-datastore
  Kustomize Components (`base/components/{nats,mongodb,redis,minio}`) split
  so the monitor stack is always deployed together while datastores are
  applied on-demand only when running the relevant example.

### Changed

- **Breaking:** `nats.Conn.JetStream()` returns the o11y `nats.JetStream`
  interface instead of `oteljetstream.JetStream`, and JetStream config / consume
  callbacks now use `github.com/nats-io/nats.go/jetstream` types rather than
  `oteljetstream` aliases. Update JetStream call sites accordingly — the
  `examples/jetstream/*` programs show the new shape. Deferred (not wrapped yet):
  single-message `Consumer.Next`, `Fetch`/`FetchBytes`/`FetchNoWait`, push
  consumers, and ordered consumers.

---

## [0.6.0] - 2026-06-14

### Added

- ADR 0024: `obsctx` package (`Detach`, `DetachWithTimeout`, `Go`) for carrying
  observability/trace context into background work that outlives a request,
  without inheriting the request's cancelation or deadline. Prevents the
  `context canceled` / `connection reset by peer` failures caused by threading a
  request-scoped context (or `*gin.Context`) into post-response / fire-and-forget
  work.
- `o11ytest` package (`CanceledRequestContext`, `RequireNotCanceled`) — test
  helpers that turn the above into a deterministic, traffic-independent
  regression test.
- `tools/lint/o11y-context.yml` — a semgrep ruleset to self-audit for
  request-scoped contexts captured by goroutines.
- `gin.WithSkipPaths` — convenience option that excludes common Kubernetes probe
  and metrics-scrape endpoints (`/health`, `/healthz`, `/livez`, `/readyz`,
  `/metrics`, `/ping`, `/ready`, `/live`) from tracing without hand-writing a
  `WithFilter`. `WithSkipPathPrefixes` opts in to prefix-based skipping (e.g.
  `/health/` to cover `/health/probe`). `DefaultSkipPaths()` returns the
  built-in list for inspection or composition.

### Changed

### Deprecated

### Removed

### Fixed

### Security

### Breaking Changes (Migration Guide)

---

## [0.5.0] - 2026-06-11

### Added

- ADR 0023: cross-package span-naming convention
  `{system.name}.{operation} {target}` for data-store integrations.
- Added `nats.Conn.Respond(ctx, msg, data)`, a traced reply primitive for
  request/reply handlers. It validates the message (non-nil, non-empty reply
  subject) and routes the reply through the traced publish path so the response
  carries trace context in its headers — unlike raw `msg.Respond`, which skips
  header injection and breaks the distributed trace (ADR 0004 §5, ADR 0022).

### Changed

- **Span names** for the `mongo` and `minio` integrations now follow the
  unified convention `{system.name}.{operation} {target}` (ADR 0023):
  - `mongo`: `users.find` → `mongodb.find users` (commands with no
    collection, e.g. `ping`, are `mongodb.ping`).
  - `minio`: `PutObject media` → `s3.PutObject media`.
  - `redis` was already `redis.GET` / `redis.pipeline` and is unchanged.
  Span/metric **attributes** are unchanged; only the human-facing span name
  moved. For `minio`, which exposes a public `WithSpanNameFormatter`, a
  caller-supplied formatter is still used verbatim (the system prefix is part
  of the default name only); `mongo` wires its formatter into the otelmongo
  monitor and does not accept a user-provided one.

### Deprecated

### Removed

### Fixed

### Security

### Breaking Changes (Migration Guide)

- **Data-store span names changed (`mongo`, `minio`).** Any trace-search
  query (e.g. Tempo TraceQL `{ name = "users.find" }`), saved Jaeger
  operation filter, or `spanmetrics` connector keyed on the old span names
  must be updated:
  - `"<collection>.<command>"` → `"mongodb.<command> <collection>"`
  - `"<Operation> <bucket>"` → `"s3.<Operation> <bucket>"`
  `redis` span names are unchanged. Span/metric attributes are unchanged, so
  any dashboard aggregating on `db.operation.name`, `db.collection.name`,
  `object_store.operation.name`, etc. is unaffected.

---

## [0.4.0] - 2026-06-08

### Added

- Added `WithSamplingRatio` and `WithTraceSampler` so services can configure
  SDK-side head sampling explicitly while preserving OpenTelemetry
  `OTEL_TRACES_SAMPLER` / `OTEL_TRACES_SAMPLER_ARG` support when no typed
  sampler is set.
- Documented trace sampling guidance, including the head-vs-tail sampling split,
  high-throughput producer recommendations, and `OTEL_BSP_*` batch span
  processor environment variables.
- Added explicit user identity helpers: `SetUser(ctx, name)` records
  `user.name` on the current span, and `UserName(name)` returns a `slog.Attr`
  for adding the same semantic-convention key to log records. These Phase 1
  helpers are in-process only and do not propagate usernames across service
  boundaries.
- Added opt-in user identity baggage propagation: `ContextWithUser(ctx, name)`
  stores `user.name` in W3C Baggage, and `WithUserBaggage()` materializes the
  whitelisted value onto this service's spans and SDK log records. The feature
  is off by default because `user.name` is PII and can cross HTTP/NATS
  boundaries via baggage propagation.
- Added MongoDB connection-pool metrics for ADR 0014 Phase 2:
  `db.client.connection.count`, `db.client.connection.max`,
  `db.client.connection.idle.min`, `db.client.connection.pending_requests`,
  `db.client.connection.timeouts`, and `db.client.connection.create_time`.
  The pool gauges and timeout counter use the synchronous instrument kinds
  defined by OpenTelemetry semantic conventions v1.39.0.
- Added `mongo.WithPoolName` to set `db.client.connection.pool.name` on
  SDK-owned MongoDB pool metrics.

### Changed

- MongoDB instrumentation now uses the official contrib `otelmongo`
  `CommandMonitor` for both command spans and `db.client.operation.duration`
  metrics. Command spans are always-on and controlled by the SDK sampler; the
  old Marz `OTEL_INSTRUMENTATION_GO_TRACING_ENABLED` /
  `OTEL_MONGO_TRACING_ENABLED` gates are no longer read by the o11y MongoDB
  facade. Span shape changes from Marz logical operation spans to contrib wire
  command spans (for example, `insert orders` becomes `orders.insert`, address
  attributes move from `server.*` to `network.peer.*`, and cursor reads may add
  `getMore` spans).

### Deprecated

### Removed

- Removed the Marz MongoDB wrapper dependency and `_oteltrace` document
  propagation support from the o11y MongoDB package.

### Fixed

### Security

### Breaking Changes (Migration Guide)

- `mongo.Connect` now returns a plain
  `*go.mongodb.org/mongo-driver/v2/mongo.Client` instead of the o11y wrapper
  client. Standard driver `Database`, `Collection`, and result types flow
  through application code without wrapper types.
- `mongo.WithDocumentTracePropagation` was removed. The SDK no longer writes
  `_oteltrace` into persisted business documents; model async trace continuity
  on an outbox/event envelope and message headers instead.
- Services that build their own `*options.ClientOptions` should call
  `mongo.Instrument(opts, obs.TracerProvider(), obs.MeterProvider(),
  obs.Propagator)` before the driver's `mongo.Connect(opts)`. The returned
  cleanup function disables SDK-owned MongoDB pool event handling and should be
  deferred near the client's `Disconnect`, after the final metrics flush when a
  last zero-value pool snapshot is required.

---

## [0.3.0] - 2026-06-01

### Added

- New `redis/` package: an SDK-owned T3 wrapper over
  `github.com/redis/go-redis/v9` that emits OTel semconv v1.39.0 spans and pool
  metrics for single, Cluster, and Ring topologies. Public surface is
  `Wrap` / `Unwrap` / `MetricViews` / `WithCommandTextEnabled` /
  `WithAttributes` / `WithPoolName`. `Wrap` is idempotent and installs its hook
  before any caller hooks so the span encloses them; `WithAttributes` cannot
  override the SDK's built-in semconv keys. See ADR 0013.
- `internal/metrics.Config.ExtraViews` lets integration packages contribute
  metric views at `MeterProvider` construction time; `o11y.Init` now composes
  `o11yredis.MetricViews()` automatically so Redis pool-metric labels stay
  within the SDK cardinality contract.
- MongoDB operation-duration metrics via the official contrib `otelmongo`
  CommandMonitor in metrics-only mode. The `mongo` wrapper now emits
  `db.client.operation.duration` with bounded labels and keeps existing Marz
  tracing behavior unchanged. See ADR 0014.
- Added the official MongoDB contrib instrumentation dependency, which requires
  `go.mongodb.org/mongo-driver/v2 v2.6.0` and the corresponding OTel
  `v1.43.1-0.20260521080857-e5bdc311108b` pseudo-version set.

### Changed

- `db.client.operation.duration` from both the `mongo` and `redis` wrappers now
  honors the SDK's configured histogram boundaries (`WithHistogramBuckets`),
  matching the HTTP duration histograms. Previously the MongoDB metric inherited
  the contrib instrument's baked-in boundaries and the Redis metric inherited
  the SDK default boundaries. `mongo.MetricViews` and `redis.MetricViews` now
  take a `[]float64` buckets argument. Each view is also scoped to its own
  instrumentation so the two `db.client.operation.duration` views no longer
  match each other's instrument (which produced a conflicting stream with the
  wrong attribute filter when both wrappers were active in one process).

### Security

- Bumped indirect dependencies `golang.org/x/crypto` to `v0.52.0` and
  `golang.org/x/net` to `v0.55.0` to clear the GO-2026-50xx advisory set. Both
  are transitive (the SDK does not import them directly) and the affected
  `ssh`/`html`/`idna` paths are unused, but the pins are raised to the fixed
  versions to keep vulnerability scanners clean.

### Breaking Changes (Migration Guide)

- `mongo.Connect` now requires an explicit `metric.MeterProvider` argument:
  pass `obs.MeterProvider()` between `obs.TracerProvider()` and
  `obs.Propagator`. This preserves the SDK's no-global-provider policy while
  enabling MongoDB operation-duration metrics.

---

## [0.2.0] - 2026-05-22

### Added

- `WithExemplars(bool)` controls OpenMetrics content negotiation on the
  Prometheus pull `/metrics` handler. Defaults to `true` so per-bucket
  exemplars carrying `trace_id` / `span_id` flow through to Grafana / Tempo
  by default. Set `false` only as a temporary mitigation for services
  whose dashboards / recording rules / alert rules hardcode integer
  histogram bucket boundaries — see the Breaking Changes entry below.

### Changed

### Deprecated

### Removed

### Breaking Changes (Migration Guide)

- The default Prometheus pull handler now content-negotiates to the
  OpenMetrics exposition format when scrapers advertise it (which real
  Prometheus does on every scrape). OpenMetrics is the only format
  otelprom emits per-bucket exemplars in, so this is what makes
  trace-to-metric linkage actually work — previously the SDK built
  exemplars in memory and discarded them at serialization time, leaving
  Prometheus's exemplar store empty regardless of
  `--enable-feature=exemplar-storage`.

  The renegotiation also normalises integer histogram bucket boundaries
  on the rendered `le` label. The underlying `float64` values are
  unchanged, but the text differs:

  | Prometheus text format (pre-v0.2) | OpenMetrics (v0.2+, default) |
  |---|---|
  | `le="1"` | `le="1.0"` |
  | `le="5"` | `le="5.0"` |
  | `le="10"` | `le="10.0"` |

  Queries that hardcode the integer form silently stop matching:

  - `http_server_request_duration_seconds_bucket{le="1"}` → no series
  - `histogram_quantile(0.95, sum by (le) (rate(..._bucket[5m])))` →
    unaffected (aggregates across all buckets)

  **Migration**: audit dashboards, recording rules, and alert rules for
  literal integer `le` values that match the SDK's default bucket set
  (`1`, `5`, `10`). Update to the `.0` form. If you cannot stage the
  update before rolling the SDK, set `o11y.WithExemplars(false)` on the
  affected service to keep the handler on plain Prometheus format and
  preserve the integer `le` labels; trace-to-metric exemplars stay
  disabled until the option is removed.

### Fixed

- Enable OpenMetrics format on the Prometheus pull `/metrics` handler so
  exemplars actually reach scrapers. `promhttp.HandlerFor` used the
  default `HandlerOpts{}`, which leaves `EnableOpenMetrics` off; content
  negotiation then always returned the plain Prometheus exposition
  format, and that format has no syntax for per-bucket exemplars. As a
  result, even with Prometheus running
  `--enable-feature=exemplar-storage` and a sampled trace context
  attached to the measurement, exemplar storage stayed empty and
  Grafana's histogram-to-trace links were dead. The new
  `WithExemplars(bool)` option (default `true`) wires
  `EnableOpenMetrics` so SDK-managed HTTP histograms and caller-defined
  histograms both gain working exemplars; the bucket-boundary
  serialisation change is documented under Breaking Changes.

### Security

---

## [0.1.0] - 2026-05-22

First tagged release. Subsequent minor versions may still introduce breaking
changes per the pre-1.0 policy noted above.

### Added

- **`WithExtraHTTPServerAttributeKeys(keys ...string)`** to promote
  caller-controlled attributes (e.g. `app_name`, `bot_name`) onto the
  SDK-managed `http.server.request.duration` series. By default that view
  keeps only `http.request.method`, `http.route`, and
  `http.response.status_code` to bound cardinality; any other attributes
  attached via `o11ygin.WithMetricAttributesFn` / `otelhttp` were silently
  dropped from the exported series. The option appends user-supplied keys
  to the view's allow-list so they participate in PromQL aggregations.
  Keys are checked at startup against the full Prometheus label-name
  normalization the otelprom exporter applies (non-alphanumeric →
  `_`, runs collapsed, leading digits prefixed with `key_`). The SDK
  drops — with a structured `WARN` log — any key that, after
  normalization, collides with a built-in SDK label (e.g.
  `"http_route"`, `"http.route"`, `"http-route"`, `"http__route"` all
  shadow the existing `http_route`), collides with another
  caller-supplied key (e.g. `"app.name"` + `"app_name"`), or
  normalizes to an invalid label name. Accepting either kind of
  collision would silently merge two attribute values into one
  exported label and corrupt PromQL grouping for that dimension.
  Cardinality is the caller's responsibility — prefer enumerable
  values with bounded keyspaces. Has no effect when
  `WithDisableDefaultViews` is set.

- **Per-pillar feature toggles** for progressive SDK adoption:
  `WithTraceEnabled(bool)`, `WithMetricsEnabled(bool)`, `WithLogEnabled(bool)`,
  and `WithProfilingEnabled(bool)`. Trace, metrics, and log default to `true`
  (no change to existing behaviour); profiling defaults to `false` because it
  is an opt-in fourth signal. When a pillar is disabled the SDK returns a
  no-op provider for that signal while keeping everything else fully
  operational. All four toggles are also controllable without code changes
  via the `O11Y_TRACE_ENABLED`, `O11Y_METRICS_ENABLED`, `O11Y_LOG_ENABLED`,
  and `O11Y_PROFILING_ENABLED` environment variables (same defaults as the
  code options); explicit option calls take precedence. `sdk.Toggles`
  (`FeatureToggles{Trace, Metrics, Log, Profiling}`) reports the active state
  at runtime for health-check endpoints and startup logging. Notable
  per-pillar behaviour: Trace-disabled still parses and forwards W3C
  `traceparent` headers; Metrics-disabled does not start the Prometheus HTTP
  server; Log-disabled falls back to stdout-only JSON output. Profiling is
  doubly gated: it starts only when both `WithProfilingEnabled(true)` AND a
  non-empty `WithProfilingEndpoint` are set — either alone is insufficient,
  and the SDK emits a startup `WARN` when only one of the two is configured.
  `Toggles.Profiling` reflects whether the SDK actually started a profiler.
  The `otel-profiling-go` trace-to-profile wrapper is now installed only
  after `pyroscope.Start` returns successfully, so spans no longer carry
  `pyroscope.profile.id` when the profiler failed to start.

- Continuous profiling integration via Pyroscope:
  `WithProfilingEndpoint(url)` enables Pyroscope-compatible profile pushes,
  `WithProfilingAuthHeaders(map[string]string)` forwards auth / tenant headers,
  Grafana Alloy receives profiles on `:4040`, and the infrastructure stack now
  provisions Pyroscope plus Grafana trace-to-profile links. Includes
  `examples/profiling` for end-to-end local validation.
- `WithOTLPHeaders(map[string]string)` attaches arbitrary headers to every
  OTLP/HTTP request the SDK emits across traces, logs, and OTLP-push metrics.
  Use it to authenticate against managed observability backends like Grafana
  Cloud (`Authorization: Basic ...`), Honeycomb (`X-Honeycomb-Team`), New Relic
  (`Api-Key`), Datadog (`DD-API-KEY`), or to route through a multi-tenant
  Collector (`X-Scope-OrgID`).
- `SDK.Shutdown` is idempotent: a `sync.Once` gates the closer loop and the
  cached error is returned on subsequent calls. Safe to register both in a
  `defer` and inside a signal handler without double-flushing exporters.
- `http.NewServerHandler` and `http.NewTransport` wrap `otelhttp` while
  threading the SDK TracerProvider, MeterProvider, and Propagator explicitly.
- `gin.Middleware` wraps `otelgin` while threading the SDK TracerProvider,
  MeterProvider, and Propagator explicitly, and records typed `gin.error.type`
  span events for errors pushed through `c.Error` / `c.AbortWithError`.
- `WithDisableDefaultViews()` and `WithMaxUniqueRoutes(int)` configure the
  SDK-owned HTTP metric label governance added during the `otelhttp`
  migration.
- ADR 0008 CI gate (`make adr-check` and `.github/workflows/adr-check.yml`)
  validates approved instrumentation imports, package tier annotations, and
  absence of direct OTel global setter calls.
- `nats.Conn.Subscribe` and `QueueSubscribe` reject empty `subject` (and
  empty `queue` for the queue variant) up front. An empty NATS subject
  silently matches no messages and was almost always a programming error.
- `internal/testutil` package consolidates duplicated test fixtures
  (`FakeOTLPServer`, `NewCapturingOTLPServer`, `FreeAddr`, `ScrapeMetrics`,
  `TryScrapeMetrics`, `MustShutdown`).
- ADR `0007-otlp-authentication.md` documents the `WithOTLPHeaders` design
  and rejected alternatives.
- README **Logging Guidelines** section covering PII handling, log injection,
  and attribute payload size limits.
- GitHub Actions CI: race-detector tests with coverage, golangci-lint v2,
  govulncheck, and a build of every example program.
- `Makefile` mirroring CI targets for local parity (`test`, `lint`, `vuln`,
  `examples`, `bench`, `cover`, `fmt`, `tidy`).

### Changed

- `http/` is now a Tier-2 facade over `otelhttp`; inbound HTTP requests create
  server spans, extract `traceparent`, and emit standard OTel HTTP metrics.
- `o11y.Init` registers default HTTP metric views that keep
  `http.server.request.duration` labels to method, route, and status code.
- `SDK.TracerProvider()` now returns the `trace.TracerProvider` interface and
  `SDK.MeterProvider()` now returns the `metric.MeterProvider` interface, so
  profiling and future provider wrappers can stay internal to the SDK.

### Validated

- `Init` rejects empty / non-positive / NaN / `+Inf` / unsorted histogram
  bucket lists at start-up rather than allowing the OTel SDK to emit
  silently broken histograms.

### Breaking Changes (Migration Guide)

Pre-1.0 these are technically allowed without a major-version bump, but
adopters should be aware:

#### `DefaultLatencyBuckets` is now a function

```go
// Before: package-level []float64 variable
buckets := o11y.DefaultLatencyBuckets
n      := len(o11y.DefaultLatencyBuckets)
o11y.WithHistogramBuckets(o11y.DefaultLatencyBuckets)

// After: function returning a defensive copy on each call
buckets := o11y.DefaultLatencyBuckets()
n      := len(o11y.DefaultLatencyBuckets())
o11y.WithHistogramBuckets(o11y.DefaultLatencyBuckets())
```

The motivation: the old exported slice could be mutated by any caller:
`o11y.DefaultLatencyBuckets[0] = 0.999` would silently corrupt every later
SDK initialization in the process. The function returns a fresh copy each
time, so callers can safely modify the returned slice.

#### `DefaultMetricsAddr` is now a `const` (was `var`)

```go
// Before
addr := &o11y.DefaultMetricsAddr // legal: taking address of a var
o11y.DefaultMetricsAddr = ":9090" // legal: mutation

// After
addr := o11y.DefaultMetricsAddr   // copy the const value
// Taking the address or assigning to it now fails to compile.
```

If you need to override the listen address, use `o11y.WithMetricsAddr(":9090")`
which has been the supported path since the option was added.

#### `http.New` was replaced by `http.NewServerHandler`

```go
// Before
handler := o11yhttp.New(ctx, obs.Meter("svc"))(mux)

// After
handler := o11yhttp.NewServerHandler(
    mux,
    obs.TracerProvider(),
    obs.MeterProvider(),
    obs.Propagator,
)
```

Use Go 1.22+ `http.ServeMux` patterns or router-native route patterns to keep
`http.route` bounded. The old `WithPathNormalizer` callback was removed.

#### Provider accessors now return interfaces

```go
// Before
var tp *sdktrace.TracerProvider = obs.TracerProvider()
var mp *sdkmetric.MeterProvider = obs.MeterProvider()

// After
var tp trace.TracerProvider = obs.TracerProvider()
var mp metric.MeterProvider = obs.MeterProvider()
```

Instrumentation libraries already accept these interfaces. Lifecycle methods
such as `Shutdown` and concrete-only mutation hooks remain owned by
`SDK.Shutdown` and SDK initialization.

### Fixed

- Suppress `exemplar labels have N runes, exceeding the limit of 128` noise
  on the SDK-managed HTTP histograms. The OTel SDK routes attributes
  dropped by a view's `AttributeFilter` into the exemplar's
  `FilteredAttributes`; the Prometheus exporter then asks `client_golang`
  to build an exemplar from `trace_id` + `span_id` plus every filtered
  attribute, and `client_golang` rejects exemplars whose combined label
  runes exceed the OpenMetrics cap of 128. With typical otelhttp /
  otelgin default attributes (`server.address`, `url.scheme`,
  `network.protocol.*`, `user_agent.original`) the rejection fired on
  every scrape and surfaced via `otel.Handle` as a recurring error log.
  The SDK now wires a thin `ExemplarReservoirProviderSelector` wrapper on
  `http.server.request.duration` and `http.client.request.duration` that
  drops `FilteredAttributes` before the exemplar is offered: exemplars
  retain `trace_id` + `span_id` (so trace-to-metric linking in Tempo /
  Grafana still works) but no longer carry the verbose attribute payload
  that overflows the rune cap. Custom user views and AP-defined metrics
  are unaffected.
- Test sleep removed: `internal/metrics` `TestInitMeter_HappyPath` no longer
  uses `time.Sleep(100ms)` for runtime-metrics readiness; it polls via
  `assert.Eventually` instead.
- `WithOTLPEndpoint` godoc now warns about the `http://` default and points
  to `WithOTLPHeaders` for managed-backend authentication.

---

## [0.x] - historical

The project does not maintain release tags prior to this changelog. See
`git log` for earlier history.
