// Package metrics encapsulates the OTel MeterProvider used by the top-level
// o11y SDK. It supports two exporter strategies selected at init time:
//
//   - Prometheus pull (default): a private registry + HTTP server on
//     cfg.MetricsAddr exposes /metrics for Prometheus scraping.
//   - OTLP push: when cfg.MetricsOTLPEndpoint is set, metrics are exported
//     via OTLP/HTTP and no HTTP server is started. Use this for serverless
//     environments where exposing a scrape port is not possible.
//
// Neither strategy touches global OTel or Prometheus state.
package metrics

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/flywindy/o11y/internal/exportstats"
	"github.com/flywindy/o11y/internal/metricscap"
	"github.com/flywindy/o11y/internal/views"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/contrib/instrumentation/runtime"
	"go.opentelemetry.io/otel/attribute"
	otlpmetrichttp "go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	otelprom "go.opentelemetry.io/otel/exporters/prometheus"
	otelmetric "go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.39.0"
)

// Config is the subset of SDK configuration that the metrics subsystem needs.
//
// When Resource is non-nil, InitMeter uses it directly and skips building its
// own. All service-identity attributes (service.name, service.version,
// deployment.environment.name, service.namespace) must already be present
// in the provided Resource; they are not validated separately.
//
// When MetricsOTLPEndpoint is non-empty, the Prometheus pull model is bypassed
// entirely: an OTLP/HTTP exporter is used instead and MetricsAddr is ignored.
type Config struct {
	// Resource is an optional pre-built OTel Resource shared with the
	// TracerProvider and LoggerProvider. When set, the standalone
	// ServiceName/ServiceVersion/Environment/Namespace fields are ignored for
	// Resource construction (but Namespace is still used for validation when nil).
	Resource *resource.Resource

	// MetricsOTLPEndpoint, when non-empty, switches the exporter to OTLP push.
	// No Prometheus HTTP server is started. Intended for serverless environments.
	// Example: "http://otel-collector:4318"
	MetricsOTLPEndpoint string

	// OTLPHeaders, when non-empty, are attached to every OTLP/HTTP request
	// emitted by the metrics exporter (used for authentication against
	// managed observability backends). Ignored on the Prometheus pull path.
	OTLPHeaders map[string]string

	ServiceName    string
	ServiceVersion string
	Environment    string
	// Namespace maps to service.namespace (OTel semconv). Required when
	// Resource is nil. It becomes a constant Prometheus label
	// (service_namespace="...") on every series for alert routing and
	// ownership governance.
	Namespace string

	MetricsAddr         string
	RuntimeMetrics      bool
	HistogramBuckets    []float64
	DisableDefaultViews bool
	ExtraViews          []sdkmetric.View
	MaxUniqueRoutes     int

	// HistogramBucketOverrides maps an instrument name to the explicit bucket
	// boundaries that histogram uses instead of HistogramBuckets or its own
	// advisory boundaries, in every scope that records it. See
	// applyHistogramBucketOverrides.
	HistogramBucketOverrides map[string][]float64

	// MaxUniqueCollections caps distinct db.collection.name values on the
	// Cassandra and Elasticsearch client metrics at the export boundary,
	// collapsing the overflow to "other", with an independent budget per
	// integration (see collectionCapScopes). For Cassandra, whose schema is
	// DDL-fixed and small, this guards against the SDK's CQL tokenizer
	// mis-reading a statement shape; for Elasticsearch it bounds date-rolled
	// index names.
	MaxUniqueCollections int

	// CardinalityLimit overrides the OTel SDK's per-stream cardinality limit,
	// the in-process guard that folds attribute sets beyond the limit into a
	// single overflow series (otel_metric_overflow="true" on Prometheus).
	// Only a positive value overrides, and never below MinCardinalityLimit;
	// zero derives the limit from the export caps, see
	// cardinalityLimitBudget.
	CardinalityLimit int

	// ExtraHTTPServerAttrKeys augments the SDK-managed attribute allow-list
	// for the http.server.request.duration view. Promoting caller-controlled
	// keys onto the exported series (rather than letting them fall through to
	// the exemplar) keeps PromQL aggregations meaningful and avoids the
	// OpenMetrics 128-rune exemplar-label cap. Cardinality is the caller's
	// responsibility.
	ExtraHTTPServerAttrKeys []string

	// Exemplars controls whether the Prometheus pull handler enables
	// OpenMetrics content negotiation, which is the only path through which
	// otelprom emits per-bucket exemplars. Set false to suppress the
	// `le="1"` → `le="1.0"` bucket-boundary format change that OpenMetrics
	// introduces, at the cost of disabling trace-to-metric linkage.
	Exemplars bool

	// Logger receives the Prometheus handler's gather errors (rate-limited).
	// Optional; nil discards them.
	Logger *slog.Logger

	// ExportFailures, when set, is registered on the provider as the
	// o11y.export.failures observable counter and counts every Export call
	// the OTLP metrics exporter returned an error for (a rejected or
	// undeliverable collection, or a partial-success response). The trace
	// and log exporters share the same Recorder, so one instrument reports
	// all three signals.
	ExportFailures *exportstats.Recorder
}

// Closer is a function that shuts down a component. For the Prometheus path
// it shuts down the scrape server and is always safe to call. The OTLP path
// has no component of its own to close (the MeterProvider's Shutdown drains
// the PeriodicReader, which shuts the exporter down), so InitMeter returns a
// nil Closer there; callers skip a nil Closer rather than call it.
type Closer func(context.Context) error

// The SDK cardinality limit is an in-process memory guard applied to every
// stream of every instrument, application instruments included: a stream
// holds at most this many series — limit-1 attribute sets plus one overflow
// series (the otel.metric.overflow attribute, otel_metric_overflow="true" on
// Prometheus) that absorbs every further set. The export caps (MaxUniqueRoutes,
// MaxUniqueCollections) bound one key each and only on the SDK's own
// instruments; this limit is the only thing standing between an instrument
// labelled by room id or user id and an unbounded aggregator.
const (
	// DefaultCardinalityLimit is the floor of the derived limit and the OTel
	// SDK's own default. It is what an application instrument gets when the
	// export caps are left at their defaults or lowered.
	DefaultCardinalityLimit = 2000

	// MinCardinalityLimit is the lowest per-stream limit an override can
	// set. The SDK's own o11y.export.failures counter carries one series per
	// OTLP exporter, three at most, and the OTel SDK reserves one slot of
	// every stream for the overflow series, so a limit below four would fold
	// the SDK's fixed series into overflow and lose the per-exporter counts.
	MinCardinalityLimit = 4

	// sdkCardinalityCapMultiplier sizes the derived limit against the export
	// caps: a route or collection still needs a few attribute-set variants
	// (method × status, operation × error) before its cap is reached, and a
	// stream that exceeds four per capped value is far outside what the SDK's
	// own instruments produce in practice. It is deliberately not the
	// theoretical envelope (16 methods × 64 status codes): that made the
	// limit 1,024,000 at the shipped defaults, which is no guard at all.
	sdkCardinalityCapMultiplier = 4
)

// capInstrument pairs an instrument name with the Prometheus family name it is
// exposed as, so the OTLP and Prometheus cap rules key on the same instrument.
type capInstrument struct {
	instrument string
	family     string
}

// collectionCapScope is one SDK integration whose client metrics carry
// db.collection.name, with the instrumentation scope it records under and the
// budget its instruments share.
type collectionCapScope struct {
	scope       string
	budget      string
	instruments []capInstrument
}

// cassandraScope is the instrumentation scope the cassandra package records
// under. The collection cap is restricted to it because instrument names are not
// unique across scopes: db.client.operation.duration is the standard semconv name
// and is also emitted by the Redis and MongoDB integrations and by any
// caller-defined database instrumentation. A name-only rule would rewrite those
// streams too and make unrelated collections share the Cassandra budget, even in
// processes that never use Cassandra (the cap is installed by default).
const cassandraScope = "github.com/flywindy/o11y/cassandra"

// cassandraCollectionBudget makes the two Cassandra instruments share one
// distinct-value budget. With separate budgets they can disagree about which
// tables overflowed — a batch records a duration sample but no attempts sample,
// so the buckets fill differently — and the same table could export as its own
// name on one instrument and as "other" on the other, which breaks any query
// that joins them per table.
const cassandraCollectionBudget = "cassandra/db.collection.name"

// cassandraCollectionInstruments are the Cassandra client metrics that carry
// db.collection.name, paired with the Prometheus family name each is exposed as.
var cassandraCollectionInstruments = []capInstrument{
	{instrument: "db.client.operation.duration", family: "db_client_operation_duration_seconds"},
	{instrument: "cassandra.query.attempts", family: "cassandra_query_attempts_total"},
}

// elasticsearchScope is the instrumentation scope the elasticsearch package
// records its SDK-owned metric under (ADR 0027 §5). It gets its own scoped rule
// and its own budget: an Elasticsearch index name and a Cassandra table are
// unrelated dimensions, so one integration's overflow must not evict the other's
// values from the exported label set.
const elasticsearchScope = views.ElasticsearchScope

// elasticsearchCollectionBudget is the distinct-value budget for the
// Elasticsearch index label. Only one instrument carries it today; the budget
// key keeps a future ES instrument (e.g. an attempts counter) consistent with the
// duration histogram about which indices overflowed.
const elasticsearchCollectionBudget = "elasticsearch/db.collection.name"

// elasticsearchCollectionInstruments are the Elasticsearch client metrics that
// carry db.collection.name.
var elasticsearchCollectionInstruments = []capInstrument{
	{instrument: "db.client.operation.duration", family: "db_client_operation_duration_seconds"},
}

// mongoContribScope is the instrumentation scope otelmongo records
// db.client.operation.duration under. The peer cap below is restricted to it
// for the same reason the collection caps are scoped: the instrument name is
// the standard semconv one and is emitted by several integrations.
const mongoContribScope = views.MongoContribScope

// mongoPeerBudget is the distinct-value budget for the MongoDB peer label.
// Only one instrument carries it today; the budget key keeps a future MongoDB
// instrument consistent with the duration histogram about which peers
// overflowed.
const mongoPeerBudget = "mongo/network.peer.address"

// mongoPeerInstruments are the MongoDB client metrics that carry
// network.peer.address, paired with the Prometheus family name each is exposed
// as.
var mongoPeerInstruments = []capInstrument{
	{instrument: "db.client.operation.duration", family: "db_client_operation_duration_seconds"},
}

// maxUniqueMongoPeers caps distinct network.peer.address values on the MongoDB
// operation metric. It is a safety net rather than a tuning knob, so it is a
// constant and not an Init option.
//
// The label is derived from the driver's connection identifier, which carries
// a per-connection counter the mongo package strips before otelmongo parses it
// (mongo.normalizeConnectionID). That normalization is what actually bounds
// the label; this cap is what keeps a future upstream format change from
// costing a permanent series per connection again before anyone notices. A
// real MongoDB deployment addresses a handful of replica-set members or mongos
// routers, so a legitimate topology never approaches this number, and reaching
// it means the identifier stopped being an address.
const maxUniqueMongoPeers = 50

// collectionCapScopes lists every integration the db.collection.name cap
// applies to. Each entry is scoped and budgeted independently.
var collectionCapScopes = []collectionCapScope{
	{scope: cassandraScope, budget: cassandraCollectionBudget, instruments: cassandraCollectionInstruments},
	{scope: elasticsearchScope, budget: elasticsearchCollectionBudget, instruments: elasticsearchCollectionInstruments},
}

// otlpCapRules builds the export-boundary attribute caps for the OTLP push path.
func otlpCapRules(cfg Config) []metricscap.Rule {
	var rules []metricscap.Rule
	if cfg.MaxUniqueRoutes > 0 {
		rules = append(rules,
			metricscap.Rule{
				InstrumentName: "http.server.request.duration",
				Key:            semconv.HTTPRouteKey,
				Max:            cfg.MaxUniqueRoutes,
			},
			metricscap.Rule{
				InstrumentName: "http.client.request.duration",
				Key:            semconv.HTTPRouteKey,
				Max:            cfg.MaxUniqueRoutes,
			},
		)
	}
	if cfg.MaxUniqueCollections > 0 {
		for _, sc := range collectionCapScopes {
			for _, inst := range sc.instruments {
				rules = append(rules, metricscap.Rule{
					InstrumentName: inst.instrument,
					ScopeName:      sc.scope,
					Key:            semconv.DBCollectionNameKey,
					Max:            cfg.MaxUniqueCollections,
					BudgetKey:      sc.budget,
				})
			}
		}
	}
	for _, inst := range mongoPeerInstruments {
		rules = append(rules, metricscap.Rule{
			InstrumentName: inst.instrument,
			ScopeName:      mongoContribScope,
			Key:            semconv.NetworkPeerAddressKey,
			Max:            maxUniqueMongoPeers,
			BudgetKey:      mongoPeerBudget,
		})
	}
	return rules
}

// prometheusCapRules mirrors otlpCapRules for the Prometheus pull path, which
// caps by rendered metric-family and label name rather than instrument name and
// attribute key.
func prometheusCapRules(cfg Config) []metricscap.PrometheusRule {
	var rules []metricscap.PrometheusRule
	if cfg.MaxUniqueRoutes > 0 {
		rules = append(rules,
			metricscap.PrometheusRule{
				MetricName: "http_server_request_duration_seconds",
				LabelName:  "http_route",
				Max:        cfg.MaxUniqueRoutes,
			},
			metricscap.PrometheusRule{
				MetricName: "http_client_request_duration_seconds",
				LabelName:  "http_route",
				Max:        cfg.MaxUniqueRoutes,
			},
		)
	}
	if cfg.MaxUniqueCollections > 0 {
		for _, sc := range collectionCapScopes {
			for _, inst := range sc.instruments {
				rules = append(rules, metricscap.PrometheusRule{
					MetricName: inst.family,
					ScopeName:  sc.scope,
					LabelName:  "db_collection_name",
					Max:        cfg.MaxUniqueCollections,
					BudgetKey:  sc.budget,
				})
			}
		}
	}
	for _, inst := range mongoPeerInstruments {
		rules = append(rules, metricscap.PrometheusRule{
			MetricName: inst.family,
			ScopeName:  mongoContribScope,
			LabelName:  "network_peer_address",
			Max:        maxUniqueMongoPeers,
			BudgetKey:  mongoPeerBudget,
		})
	}
	return rules
}

// InitMeter initializes an OTel MeterProvider and returns it together with a
// Closer for the resources the MeterProvider's own Shutdown does not cover.
// The Closer is nil when there are none; a caller must nil-check it before
// calling it, and must call MeterProvider.Shutdown on either path.
//
// Exporter strategy:
//   - cfg.MetricsOTLPEndpoint == "" → Prometheus pull: private registry +
//     HTTP server on cfg.MetricsAddr; the Closer shuts down the HTTP server.
//   - cfg.MetricsOTLPEndpoint != "" → OTLP push: otlpmetrichttp exporter;
//     the Closer is nil, since MeterProvider.Shutdown drains the
//     PeriodicReader and shuts the exporter down. MetricsAddr is ignored.
//
// Bind errors (Prometheus path) are surfaced synchronously.
func InitMeter(ctx context.Context, cfg Config) (*sdkmetric.MeterProvider, Closer, error) {
	res, err := resolveResource(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}

	views := defaultViews(cfg)
	views = append(views, cfg.ExtraViews...)
	views = applyHistogramBucketOverrides(views, cfg.HistogramBucketOverrides)

	var provider *sdkmetric.MeterProvider
	var closer Closer
	if cfg.MetricsOTLPEndpoint != "" {
		provider, closer, err = initOTLP(ctx, cfg, res, views)
	} else {
		provider, closer, err = initPrometheus(ctx, cfg, res, views)
	}
	if err != nil {
		return nil, nil, err
	}
	if cfg.ExportFailures != nil {
		if err := cfg.ExportFailures.Register(provider.Meter(exportstats.ScopeName, otelmetric.WithSchemaURL(semconv.SchemaURL))); err != nil {
			if closer != nil {
				_ = closer(ctx)
			}
			_ = provider.Shutdown(ctx)
			return nil, nil, fmt.Errorf("metrics: register export failure counter: %w", err)
		}
	}
	return provider, closer, nil
}

// defaultViews returns the views the SDK installs unless
// Config.DisableDefaultViews is set: the HTTP server and client attribute
// allow-lists, the error.type filter on the server body-size histograms, and
// the per-collection cardinality caps. Reserved-key filtering is layered on
// top by guardReservedKeys on the Prometheus path, not here.
func defaultViews(cfg Config) []sdkmetric.View {
	if cfg.DisableDefaultViews {
		return nil
	}
	histogram := sdkmetric.AggregationExplicitBucketHistogram{
		Boundaries: cfg.HistogramBuckets,
	}
	serverKeys := make([]attribute.Key, 0, 3+len(cfg.ExtraHTTPServerAttrKeys))
	serverKeys = append(serverKeys,
		semconv.HTTPRequestMethodKey,
		semconv.HTTPRouteKey,
		semconv.HTTPResponseStatusCodeKey,
	)
	for _, k := range cfg.ExtraHTTPServerAttrKeys {
		serverKeys = append(serverKeys, attribute.Key(k))
	}
	return []sdkmetric.View{
		sdkmetric.NewView(
			sdkmetric.Instrument{Name: "http.server.request.duration"},
			sdkmetric.Stream{
				Aggregation:                       histogram,
				AttributeFilter:                   attribute.NewAllowKeysFilter(serverKeys...),
				ExemplarReservoirProviderSelector: dropFilteredAttrsExemplarSelector,
			},
		),
		sdkmetric.NewView(
			sdkmetric.Instrument{Name: "http.client.request.duration"},
			sdkmetric.Stream{
				Aggregation: histogram,
				AttributeFilter: attribute.NewAllowKeysFilter(
					semconv.HTTPRequestMethodKey,
					semconv.HTTPRouteKey,
					semconv.HTTPResponseStatusCodeKey,
					semconv.ServerAddressKey,
					semconv.ServerPortKey,
					semconv.ErrorTypeKey,
				),
				ExemplarReservoirProviderSelector: dropFilteredAttrsExemplarSelector,
			},
		),
		bodySizeView("http.server.request.body.size"),
		bodySizeView("http.server.response.body.size"),
	}
}

// bodySizeView keeps error.type off one of the HTTP server body-size
// histograms and leaves the rest of its stream as the instrument defines it.
//
// otelgin v0.72.0 began recording error.type on these instruments, set from
// the type of the first c.Errors entry (or of the request context's error on
// a client disconnect). Its values are Go error type names, one series per
// type a service pushes, which is the cardinality ADR 0010 §2 keeps gin error
// classes off metric labels for. http.server.request.duration drops it
// through its allow-list; these two had no view, so without this one the
// label reached the exporters. Only that key is denied, so the labels the
// instruments exported before the upgrade are unchanged.
func bodySizeView(name string) sdkmetric.View {
	return sdkmetric.NewView(
		sdkmetric.Instrument{Name: name},
		sdkmetric.Stream{
			AttributeFilter:                   attribute.NewDenyKeysFilter(semconv.ErrorTypeKey),
			ExemplarReservoirProviderSelector: dropFilteredAttrsExemplarSelector,
		},
	)
}

// runtimeStart is a seam over runtime.Start so tests can exercise the
// init-failure branches, which otherwise only trigger on instrument-creation
// errors. It mirrors internal/profiling's pyroscopeStart.
var runtimeStart = runtime.Start

// initPrometheus sets up the Prometheus pull path: a private registry, the
// otelprom exporter with the resource constants promoted to labels, the
// reserved-key guard on every stream (see guardReservedKeys) and the
// ContinueOnError /metrics handler bound to cfg.MetricsAddr.
func initPrometheus(ctx context.Context, cfg Config, res *resource.Resource, views []sdkmetric.View) (*sdkmetric.MeterProvider, Closer, error) {
	reg := prometheus.NewRegistry()

	// Resource attributes in the allow filter become constant labels on every
	// series, so service_namespace="..." is guaranteed on every instrument including runtime.
	// The key "deployment.environment.name" matches the pinned semconv version.
	// target_info is rendered by the SDK from res, not by the exporter from
	// the provider's Resource: the provider merges the raw environment back
	// in, which would let an environment alias of an SDK-owned key be joined
	// into that key's label. See targetInfoCollector.
	exporter, err := otelprom.New(
		otelprom.WithRegisterer(reg),
		otelprom.WithResourceAsConstantLabels(attribute.NewAllowKeysFilter(resourceConstantLabelKeys...)),
		otelprom.WithoutTargetInfo(),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("metrics: create prometheus exporter: %w", err)
	}
	targetInfo, err := newTargetInfoCollector(res)
	if err != nil {
		return nil, nil, err
	}
	if err := reg.Register(targetInfo); err != nil {
		return nil, nil, fmt.Errorf("metrics: register target_info: %w", err)
	}

	var (
		initSucceeded bool
		listener      net.Listener
		provider      *sdkmetric.MeterProvider
	)
	defer func() {
		if initSucceeded {
			return
		}
		if provider != nil {
			_ = provider.Shutdown(ctx)
		}
		if listener != nil {
			_ = listener.Close()
		}
	}()

	// Every stream, on every instrument, drops attribute keys that would
	// collide with a label otelprom synthesizes or the exposition format
	// owns (see reserved.go). This is a property of the Prometheus rendering,
	// so the OTLP path below exports attributes untouched.
	provider = sdkmetric.NewMeterProvider(
		meterProviderOptions(exporter, res, guardReservedKeys(views), cfg)...,
	)

	if cfg.RuntimeMetrics {
		if err := runtimeStart(runtime.WithMeterProvider(provider)); err != nil {
			return nil, nil, fmt.Errorf("metrics: start runtime metrics: %w", err)
		}
	}

	listener, err = net.Listen("tcp", cfg.MetricsAddr)
	if err != nil {
		return nil, nil, fmt.Errorf("metrics: listen on %s: %w", cfg.MetricsAddr, err)
	}

	gatherer := prometheus.Gatherer(reg)
	if rules := prometheusCapRules(cfg); len(rules) > 0 {
		gatherer = metricscap.NewGatherer(reg, rules...)
	}

	mux := http.NewServeMux()
	// EnableOpenMetrics lets the handler content-negotiate to OpenMetrics
	// format (Accept: application/openmetrics-text). That is the only
	// exposition format otelprom renders per-bucket exemplars in, so without
	// it the trace-to-metric linkage in Grafana / Tempo stays empty for both
	// SDK-managed and caller-defined histograms. OpenMetrics also normalises
	// integer histogram bucket boundaries to a `.0` suffix on the rendered
	// `le` label (e.g. `le="1"` → `le="1.0"`); callers whose dashboards or
	// recording rules cannot tolerate that one-time series-identity change
	// can suppress the renegotiation via WithExemplars(false).
	mux.Handle("/metrics", newMetricsHandler(gatherer, cfg.Exemplars, cfg.Logger))
	server := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() { _ = server.Serve(listener) }()

	initSucceeded = true
	return provider, server.Shutdown, nil
}

// initOTLP sets up the OTLP push path.
func initOTLP(ctx context.Context, cfg Config, res *resource.Resource, views []sdkmetric.View) (*sdkmetric.MeterProvider, Closer, error) {
	expOpts := []otlpmetrichttp.Option{
		otlpmetrichttp.WithEndpointURL(cfg.MetricsOTLPEndpoint),
	}
	// Since v1.45 the exporter sends to "/" when the endpoint URL has no
	// path; keep a bare endpoint ("http://collector:4318") on the OTLP
	// default path, as it was before.
	if u, err := url.Parse(cfg.MetricsOTLPEndpoint); err == nil && u.Path == "" {
		expOpts = append(expOpts, otlpmetrichttp.WithURLPath("/v1/metrics"))
	}
	if len(cfg.OTLPHeaders) > 0 {
		expOpts = append(expOpts, otlpmetrichttp.WithHeaders(cfg.OTLPHeaders))
	}
	exporter, err := otlpmetrichttp.New(ctx, expOpts...)
	if err != nil {
		return nil, nil, fmt.Errorf("metrics: create OTLP exporter: %w", err)
	}
	cappedExporter := sdkmetric.Exporter(exporter)
	if cfg.ExportFailures != nil {
		// Innermost wrapper: it counts the upload itself failing, before any
		// rewriting layer sits between the reader and the wire.
		cappedExporter = exportstats.MetricExporter(exporter, cfg.ExportFailures)
	}
	if rules := otlpCapRules(cfg); len(rules) > 0 {
		cappedExporter = metricscap.NewExporter(cappedExporter, rules...)
	}
	// Ship res, not the provider's Resource: the provider merges the raw
	// environment back in, which would resurrect an alias
	// EnvResourceAttributes dropped. See guardedResourceExporter.
	cappedExporter = withGuardedResource(cappedExporter, res)

	var initSucceeded bool
	var provider *sdkmetric.MeterProvider
	defer func() {
		if initSucceeded {
			return
		}
		// Shut the provider down, not just the exporter: NewPeriodicReader
		// starts its export goroutine at construction, and only the provider's
		// Shutdown drains it (it in turn shuts the exporter down). Releasing
		// the exporter alone would leave that goroutine exporting against a
		// closed exporter once per interval for the life of the process.
		if provider != nil {
			_ = provider.Shutdown(ctx)
			return
		}
		_ = exporter.Shutdown(ctx)
	}()

	provider = sdkmetric.NewMeterProvider(
		meterProviderOptions(sdkmetric.NewPeriodicReader(cappedExporter), res, views, cfg)...,
	)

	if cfg.RuntimeMetrics {
		if err := runtimeStart(runtime.WithMeterProvider(provider)); err != nil {
			return nil, nil, fmt.Errorf("metrics: start runtime metrics: %w", err)
		}
	}

	initSucceeded = true
	// provider.Shutdown drains the PeriodicReader which in turn calls
	// exporter.Shutdown. Returning exporter.Shutdown here would cause a
	// second shutdown when o11y.go also calls mp.Shutdown, and a no-op
	// would count as a component when SDK.Shutdown shares its deadline
	// out, so there is no Closer at all: the MeterProvider shutdown path
	// handles everything.
	return provider, nil, nil
}

// meterProviderOptions assembles the sdkmetric options shared by both export
// paths: the reader, the resource, the views and the SDK-level cardinality
// limit (cfg.CardinalityLimit, or the value derived from the export caps).
func meterProviderOptions(reader sdkmetric.Reader, res *resource.Resource, views []sdkmetric.View, cfg Config) []sdkmetric.Option {
	return []sdkmetric.Option{
		sdkmetric.WithReader(reader),
		sdkmetric.WithResource(res),
		sdkmetric.WithView(views...),
		sdkmetric.WithCardinalityLimit(cardinalityLimitBudget(cfg.MaxUniqueRoutes, cfg.MaxUniqueCollections, cfg.CardinalityLimit)),
	}
}

// cardinalityLimitBudget returns the per-stream cardinality limit the
// MeterProvider is built with. An explicit override wins, floored at
// MinCardinalityLimit so the SDK's own fixed-cardinality streams stay out
// of overflow; otherwise the limit
// is the largest of DefaultCardinalityLimit and sdkCardinalityCapMultiplier
// times each export cap, so lowering a cap never pushes the SDK's own streams
// into overflow while their exported key is still within its cap, and
// raising a cap raises the guard with it. At the shipped defaults (1000
// routes, 200 collections) the limit is 4,000. It is one global per-stream
// value in the OTel SDK, so every instrument gets the same limit.
func cardinalityLimitBudget(maxUniqueRoutes, maxUniqueCollections, override int) int {
	if override > 0 {
		return max(override, MinCardinalityLimit)
	}
	routes := scaleBudget(maxUniqueRoutes, sdkCardinalityCapMultiplier)
	collections := scaleBudget(maxUniqueCollections, sdkCardinalityCapMultiplier)
	return max(DefaultCardinalityLimit, routes, collections)
}

// scaleBudget returns n*per, saturating rather than overflowing.
func scaleBudget(n, per int) int {
	const maxInt = int(^uint(0) >> 1)
	if n <= 0 {
		return 0
	}
	if n > maxInt/per {
		return maxInt
	}
	return n * per
}

// resolveResource returns the Resource to attach to the MeterProvider.
// When cfg.Resource is set it is returned directly (shared with the trace and
// log providers). Otherwise a standalone Resource is built from the Config
// fields, which requires Namespace to be non-empty.
func resolveResource(ctx context.Context, cfg Config) (*resource.Resource, error) {
	if cfg.Resource != nil {
		return cfg.Resource, nil
	}

	if cfg.Namespace == "" {
		return nil, errors.New("metrics: Namespace is required")
	}

	// Same detector set and environment guard as o11y.buildResource: the
	// narrow process detectors, never resource.WithProcess(), so
	// process.command_args and process.owner do not reach target_info; and
	// the environment filtered so an alias of an SDK-owned key cannot be
	// joined into its target_info label.
	envAttrs, _, envWarnings := EnvResourceAttributes(ctx, nil)
	if cfg.Logger != nil {
		for _, w := range envWarnings {
			cfg.Logger.WarnContext(ctx, w)
		}
	}
	resOpts := []resource.Option{
		resource.WithAttributes(envAttrs...),
		resource.WithTelemetrySDK(),
		resource.WithProcessPID(),
		resource.WithProcessExecutableName(),
		resource.WithProcessRuntimeName(),
		resource.WithProcessRuntimeVersion(),
		resource.WithHost(),
		resource.WithAttributes(
			semconv.ServiceNameKey.String(cfg.ServiceName),
			semconv.ServiceNamespaceKey.String(cfg.Namespace),
		),
	}
	if cfg.ServiceVersion != "" {
		resOpts = append(resOpts, resource.WithAttributes(
			semconv.ServiceVersionKey.String(cfg.ServiceVersion),
		))
	}
	if cfg.Environment != "" {
		resOpts = append(resOpts, resource.WithAttributes(
			semconv.DeploymentEnvironmentNameKey.String(cfg.Environment),
		))
	}
	res, err := resource.New(ctx, resOpts...)
	if err != nil && !errors.Is(err, resource.ErrPartialResource) {
		return nil, fmt.Errorf("metrics: create resource: %w", err)
	}
	return res, nil
}
