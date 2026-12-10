package metrics_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.39.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/flywindy/o11y/internal/metrics"
	"github.com/flywindy/o11y/internal/testutil"
	"github.com/flywindy/o11y/internal/views"
)

// baseConfig returns the Prometheus-path Config the tests start from: a
// private registry on addr, exemplars on and a short bucket list so histogram
// output stays easy to assert on.
func baseConfig(addr string) metrics.Config {
	return metrics.Config{
		ServiceName:      "test-svc",
		ServiceVersion:   "0.0.1",
		Environment:      "test",
		Namespace:        "platform",
		MetricsAddr:      addr,
		RuntimeMetrics:   true,
		HistogramBuckets: []float64{0.1, 1, 10},
		Exemplars:        true,
	}
}

func TestInitMeter_DefaultHTTPViewsFilterServerAttributes(t *testing.T) {
	addr := testutil.FreeAddr(t)
	mp, closer, err := metrics.InitMeter(context.Background(), baseConfig(addr))
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	hist, err := mp.Meter("test").Float64Histogram("http.server.request.duration", metric.WithUnit("s"))
	require.NoError(t, err)
	hist.Record(context.Background(), 0.01, metric.WithAttributes(
		semconv.HTTPRequestMethodKey.String("GET"),
		semconv.HTTPRoute("/orders/{id}"),
		semconv.HTTPResponseStatusCode(http.StatusOK),
		semconv.URLFull("https://example.test/orders/123?token=secret"),
		semconv.ClientAddress("203.0.113.10"),
	))

	body := testutil.ScrapeMetrics(t.Context(), t, addr)
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "http_server_request_duration_seconds_count{") {
			continue
		}
		assert.Contains(t, line, `http_request_method="GET"`)
		assert.Contains(t, line, `http_route="/orders/{id}"`)
		assert.Contains(t, line, `http_response_status_code="200"`)
		assert.NotContains(t, line, "url_full")
		assert.NotContains(t, line, "client_address")
		return
	}
	t.Fatal("http_server_request_duration_seconds_count not found")
}

// TestInitMeter_ExtraHTTPServerAttributeKeysAppearOnSeries verifies that
// keys promoted via ExtraHTTPServerAttrKeys survive the default view filter
// and appear as Prometheus labels on http_server_request_duration_seconds_*.
func TestInitMeter_ExtraHTTPServerAttributeKeysAppearOnSeries(t *testing.T) {
	addr := testutil.FreeAddr(t)
	cfg := baseConfig(addr)
	cfg.ExtraHTTPServerAttrKeys = []string{"app_name", "bot_name"}

	mp, closer, err := metrics.InitMeter(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	hist, err := mp.Meter("test").Float64Histogram("http.server.request.duration", metric.WithUnit("s"))
	require.NoError(t, err)
	hist.Record(context.Background(), 0.01, metric.WithAttributes(
		semconv.HTTPRequestMethodKey.String("POST"),
		semconv.HTTPRoute("/v1/chat"),
		semconv.HTTPResponseStatusCode(http.StatusOK),
		attribute.String("app_name", "line-bot"),
		attribute.String("bot_name", "customer-service"),
		attribute.String("server.address", "should-still-be-filtered"),
	))

	body := testutil.ScrapeMetrics(t.Context(), t, addr)
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "http_server_request_duration_seconds_count{") {
			continue
		}
		assert.Contains(t, line, `app_name="line-bot"`)
		assert.Contains(t, line, `bot_name="customer-service"`)
		assert.Contains(t, line, `http_route="/v1/chat"`)
		assert.NotContains(t, line, "server_address", "non-allow-listed keys must still be filtered")
		return
	}
	t.Fatal("http_server_request_duration_seconds_count not found")
}

// TestInitMeter_ExemplarsStayUnderRuneCap reproduces the failure mode
// callers see in production after attaching extra attributes via
// o11ygin.WithMetricAttributesFn (or any otelgin/otelhttp default attribute
// set): a record carrying several attributes that the SDK view filter
// drops. The OTel SDK routes dropped attributes into the exemplar's
// FilteredAttributes; otelprom then asks client_golang to build an
// exemplar from them; client_golang validates combined runes against
// ExemplarMaxRunes (128), fails, and the otelprom exporter reports the
// failure via otel.Handle — which is exactly the noisy
// "exemplar labels have N runes, exceeding the limit of 128" log that
// callers report. With dropFilteredAttrsExemplarSelector in place, the
// reservoir hands an empty FilteredAttributes set to otelprom, the rune
// check passes, and otel.Handle is never invoked.
func TestInitMeter_ExemplarsStayUnderRuneCap(t *testing.T) {
	captured := newCapturingErrorHandler()
	prevHandler := otel.GetErrorHandler()
	otel.SetErrorHandler(captured)
	t.Cleanup(func() { otel.SetErrorHandler(prevHandler) })

	addr := testutil.FreeAddr(t)
	cfg := baseConfig(addr)
	cfg.RuntimeMetrics = false

	mp, closer, err := metrics.InitMeter(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	traceID, err := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	require.NoError(t, err)
	spanID, err := trace.SpanIDFromHex("00f067aa0ba902b7")
	require.NoError(t, err)
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    traceID,
		SpanID:     spanID,
		TraceFlags: trace.FlagsSampled,
		Remote:     true,
	})
	ctx := trace.ContextWithSpanContext(context.Background(), sc)

	hist, err := mp.Meter("test").Float64Histogram("http.server.request.duration", metric.WithUnit("s"))
	require.NoError(t, err)
	hist.Record(ctx, 0.05, metric.WithAttributes(
		semconv.HTTPRequestMethodKey.String("POST"),
		semconv.HTTPRoute("/api/v1/messages"),
		semconv.HTTPResponseStatusCode(http.StatusOK),
		attribute.String("server.address", "my-bot-gateway.platform.svc.cluster.local"),
		attribute.Int("server.port", 8080),
		attribute.String("url.scheme", "https"),
		attribute.String("network.protocol.name", "http"),
		attribute.String("network.protocol.version", "1.1"),
		attribute.String("user_agent.original", "Mozilla/5.0 (compatible; LineBot/2.0)"),
	))

	// Force the otelprom exporter Collect path to run. /metrics scrape is the
	// production trigger.
	body := testutil.ScrapeMetrics(t.Context(), t, addr)
	require.Contains(t, body, "http_server_request_duration_seconds_bucket")

	for _, e := range captured.errors() {
		assert.NotContainsf(t, e, "exemplar labels",
			"otel error handler must not receive the 128-rune exemplar overflow; "+
				"observed error indicates dropFilteredAttrsExemplarSelector is not "+
				"wired in for http.server.request.duration: %s", e)
	}
}

// capturingErrorHandler is an otel.ErrorHandler that records every error
// the SDK reports, so tests can assert nothing was dropped on the floor.
type capturingErrorHandler struct {
	mu   sync.Mutex
	errs []string
}

// newCapturingErrorHandler returns an empty capturingErrorHandler.
func newCapturingErrorHandler() *capturingErrorHandler {
	return &capturingErrorHandler{}
}

// Handle implements otel.ErrorHandler.
func (h *capturingErrorHandler) Handle(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.errs = append(h.errs, err.Error())
}

// errors returns a copy of the errors recorded so far.
func (h *capturingErrorHandler) errors() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, len(h.errs))
	copy(out, h.errs)
	return out
}

// TestInitMeter_OpenMetricsScrapeIncludesExemplars verifies that the
// Prometheus pull handler content-negotiates to OpenMetrics format when the
// scraper advertises support, and that exemplars recorded inside a sampled
// trace context show up in the response body. This is the end-to-end signal
// that Grafana's exemplar UI / Tempo trace-to-metric linkage will work — the
// plain Prometheus exposition format the handler used to default to does not
// carry exemplars at all, so scrapers got an empty exemplar store regardless
// of `--enable-feature=exemplar-storage`.
func TestInitMeter_OpenMetricsScrapeIncludesExemplars(t *testing.T) {
	addr := testutil.FreeAddr(t)
	cfg := baseConfig(addr)
	cfg.RuntimeMetrics = false

	mp, closer, err := metrics.InitMeter(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	traceID, err := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	require.NoError(t, err)
	spanID, err := trace.SpanIDFromHex("00f067aa0ba902b7")
	require.NoError(t, err)
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    traceID,
		SpanID:     spanID,
		TraceFlags: trace.FlagsSampled,
		Remote:     true,
	})
	ctx := trace.ContextWithSpanContext(context.Background(), sc)

	hist, err := mp.Meter("test").Float64Histogram("http.server.request.duration", metric.WithUnit("s"))
	require.NoError(t, err)
	hist.Record(ctx, 0.05, metric.WithAttributes(
		semconv.HTTPRequestMethodKey.String("POST"),
		semconv.HTTPRoute("/api/v1/messages"),
		semconv.HTTPResponseStatusCode(http.StatusOK),
	))

	body := scrapeOpenMetrics(t.Context(), t, addr)
	require.Contains(t, body, "# TYPE http_server_request_duration_seconds histogram",
		"openmetrics scrape must include the SDK histogram")

	// Exemplar line shape: ..._bucket{...} <count> # {trace_id="...",span_id="..."} <value> <timestamp>
	var exemplarLine string
	for _, line := range strings.Split(body, "\n") {
		if strings.Contains(line, "# {") && strings.Contains(line, "trace_id=") {
			exemplarLine = line
			break
		}
	}
	require.NotEmptyf(t, exemplarLine,
		"openmetrics scrape must contain at least one trace-linked exemplar; "+
			"if missing, EnableOpenMetrics on promhttp.HandlerOpts is likely off")
	assert.Contains(t, exemplarLine, traceID.String(), "exemplar must carry trace_id")
	assert.Contains(t, exemplarLine, spanID.String(), "exemplar must carry span_id")
	assert.True(t, strings.HasSuffix(strings.TrimSpace(body), "# EOF"),
		"openmetrics format must terminate with the EOF marker; absence indicates fallback to plain Prometheus exposition format")
}

// TestInitMeter_ExemplarsDisabledSuppressesOpenMetrics verifies that
// Exemplars=false keeps the handler on the plain Prometheus exposition
// format (no exemplar lines, no "# EOF" sentinel, integer `le` boundaries
// stay integer). This is the opt-out users need when migrating dashboards
// that hardcode integer histogram bucket labels.
func TestInitMeter_ExemplarsDisabledSuppressesOpenMetrics(t *testing.T) {
	addr := testutil.FreeAddr(t)
	cfg := baseConfig(addr)
	cfg.RuntimeMetrics = false
	cfg.Exemplars = false

	mp, closer, err := metrics.InitMeter(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    trace.TraceID{0x4b, 0xf9, 0x2f, 0x35, 0x77, 0xb3, 0x4d, 0xa6, 0xa3, 0xce, 0x92, 0x9d, 0x0e, 0x0e, 0x47, 0x36},
		SpanID:     trace.SpanID{0x00, 0xf0, 0x67, 0xaa, 0x0b, 0xa9, 0x02, 0xb7},
		TraceFlags: trace.FlagsSampled,
		Remote:     true,
	})
	ctx := trace.ContextWithSpanContext(context.Background(), sc)

	hist, err := mp.Meter("test").Float64Histogram("http.server.request.duration", metric.WithUnit("s"))
	require.NoError(t, err)
	hist.Record(ctx, 0.05, metric.WithAttributes(
		semconv.HTTPRequestMethodKey.String("GET"),
		semconv.HTTPRoute("/x"),
		semconv.HTTPResponseStatusCode(http.StatusOK),
	))

	// Even though the scraper advertises OpenMetrics, the handler must
	// fall back to text/plain because EnableOpenMetrics is off.
	reqCtx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, "http://"+addr+"/metrics", nil)
	require.NoError(t, err)
	req.Header.Set("Accept", "application/openmetrics-text; version=1.0.0; charset=utf-8")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Containsf(t, resp.Header.Get("Content-Type"), "text/plain",
		"WithExemplars(false) must keep the handler on plain Prometheus format (got %q)",
		resp.Header.Get("Content-Type"))

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.NotContains(t, string(body), "# {trace_id=",
		"no exemplar line may be rendered when Exemplars=false")
	assert.NotContains(t, string(body), "# EOF",
		"plain Prometheus format has no openmetrics EOF sentinel")
	// Integer bucket boundary keeps its integer rendering — no `.0` suffix.
	assert.Contains(t, string(body), `le="1"`,
		"plain Prometheus format keeps integer le boundaries; this is the compatibility path WithExemplars(false) preserves")
}

// scrapeOpenMetrics fetches /metrics from addr negotiating the OpenMetrics
// exposition format and returns the body.
func scrapeOpenMetrics(ctx context.Context, t *testing.T, addr string) string {
	t.Helper()
	reqCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, "http://"+addr+"/metrics", nil)
	require.NoError(t, err)
	// Matches the Accept header real Prometheus scrapers send when OpenMetrics
	// is enabled in their scrape_config.
	req.Header.Set("Accept", "application/openmetrics-text; version=1.0.0; charset=utf-8")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equalf(t, http.StatusOK, resp.StatusCode,
		"openmetrics scrape failed; body=%s", string(body))
	assert.Containsf(t, resp.Header.Get("Content-Type"), "openmetrics-text",
		"handler must content-negotiate to OpenMetrics (got Content-Type %q)",
		resp.Header.Get("Content-Type"))
	return string(body)
}

// TestInitMeter_BodySizeViewsDropOnlyErrorType pins the default views on the
// two HTTP server body-size histograms. otelgin v0.72.0 records error.type on
// them, set from the Go type of a gin error; the views drop that key and only
// that key, so the series keep every label they exported before the upgrade.
func TestInitMeter_BodySizeViewsDropOnlyErrorType(t *testing.T) {
	addr := testutil.FreeAddr(t)
	cfg := baseConfig(addr)
	cfg.RuntimeMetrics = false

	mp, closer, err := metrics.InitMeter(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	for _, name := range []string{"http.server.request.body.size", "http.server.response.body.size"} {
		hist, err := mp.Meter("test").Int64Histogram(name, metric.WithUnit("By"))
		require.NoError(t, err)
		hist.Record(context.Background(), 128, metric.WithAttributes(
			semconv.HTTPRequestMethodKey.String("GET"),
			semconv.HTTPRoute("/orders/{id}"),
			semconv.HTTPResponseStatusCode(http.StatusInternalServerError),
			semconv.ServerAddress("svc"),
			semconv.ErrorTypeKey.String("*errors.errorString"),
		))
	}

	body := testutil.ScrapeMetrics(t.Context(), t, addr)
	for _, family := range []string{"http_server_request_body_size_bytes_count{", "http_server_response_body_size_bytes_count{"} {
		found := false
		for _, line := range strings.Split(body, "\n") {
			if !strings.HasPrefix(line, family) {
				continue
			}
			found = true
			assert.NotContains(t, line, "error_type", family)
			assert.Contains(t, line, `http_route="/orders/{id}"`, family)
			assert.Contains(t, line, `http_response_status_code="500"`, family)
			assert.Contains(t, line, `server_address="svc"`, family)
		}
		assert.True(t, found, "%s not found", family)
	}
}

func TestInitMeter_DisableDefaultViewsKeepsHTTPAttributes(t *testing.T) {
	addr := testutil.FreeAddr(t)
	cfg := baseConfig(addr)
	cfg.DisableDefaultViews = true

	mp, closer, err := metrics.InitMeter(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	hist, err := mp.Meter("test").Float64Histogram("http.server.request.duration", metric.WithUnit("s"))
	require.NoError(t, err)
	hist.Record(context.Background(), 0.01, metric.WithAttributes(
		semconv.HTTPRequestMethodKey.String("GET"),
		semconv.HTTPRoute("/orders/{id}"),
		semconv.HTTPResponseStatusCode(http.StatusOK),
		semconv.URLFull("https://example.test/orders/123"),
	))

	body := testutil.ScrapeMetrics(t.Context(), t, addr)
	assert.Contains(t, body, "url_full")
}

func TestInitMeter_MaxUniqueRoutesCapsPrometheusRoutes(t *testing.T) {
	addr := testutil.FreeAddr(t)
	cfg := baseConfig(addr)
	cfg.MaxUniqueRoutes = 1
	cfg.RuntimeMetrics = false

	mp, closer, err := metrics.InitMeter(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	hist, err := mp.Meter("test").Float64Histogram("http.server.request.duration", metric.WithUnit("s"))
	require.NoError(t, err)
	for _, route := range []string{"/keep", "/overflow-a", "/overflow-b"} {
		hist.Record(context.Background(), 0.01, metric.WithAttributes(
			semconv.HTTPRequestMethodKey.String("GET"),
			semconv.HTTPRoute(route),
			semconv.HTTPResponseStatusCode(http.StatusOK),
		))
	}

	body := testutil.ScrapeMetrics(t.Context(), t, addr)
	assert.Contains(t, body, `http_route="other"`)
	assert.Contains(t, body, `http_route="/keep"`)
	assert.NotContains(t, body, `http_route="/overflow-a"`)
	assert.NotContains(t, body, `http_route="/overflow-b"`)
	var foundOtherCount bool
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "http_server_request_duration_seconds_count{") &&
			strings.Contains(line, `http_route="other"`) &&
			strings.HasSuffix(line, "} 2") {
			foundOtherCount = true
			break
		}
	}
	assert.True(t, foundOtherCount, "overflow route count should merge to 2")
}

func TestInitMeter_MaxUniqueRoutesAppliesSDKOverflow(t *testing.T) {
	addr := testutil.FreeAddr(t)
	cfg := baseConfig(addr)
	cfg.MaxUniqueRoutes = 1
	cfg.RuntimeMetrics = false

	mp, closer, err := metrics.InitMeter(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	hist, err := mp.Meter("test").Float64Histogram("http.server.request.duration", metric.WithUnit("s"))
	require.NoError(t, err)
	// MaxUniqueRoutes=1 leaves the derived limit at its 2,000 floor; exceed it.
	for i := 0; i < metrics.DefaultCardinalityLimit+100; i++ {
		hist.Record(context.Background(), 0.01, metric.WithAttributes(
			semconv.HTTPRequestMethodKey.String("GET"),
			semconv.HTTPRoute("/route-"+strconv.Itoa(i)),
			semconv.HTTPResponseStatusCode(http.StatusOK),
		))
	}

	body := testutil.ScrapeMetrics(t.Context(), t, addr)
	assert.Contains(t, body, `otel_metric_overflow="true"`)
}

// countSeries returns how many exposition lines belong to family.
func countSeries(body, family string) int {
	n := 0
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, family+"{") || line == family || strings.HasPrefix(line, family+" ") {
			n++
		}
	}
	return n
}

// TestInitMeter_CardinalityLimitBoundsApplicationInstruments is the SDK-7
// reproduction: an application counter labelled by room id. Before, the
// derived limit was 1,024,000 and every room became a series; now the
// stream stops at the derived limit and folds the rest into one
// otel_metric_overflow="true" series.
func TestInitMeter_CardinalityLimitBoundsApplicationInstruments(t *testing.T) {
	addr := testutil.FreeAddr(t)
	cfg := baseConfig(addr)
	cfg.RuntimeMetrics = false
	cfg.MaxUniqueRoutes = 1000 // the shipped default → derived limit 4,000

	mp, closer, err := metrics.InitMeter(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	counter, err := mp.Meter("chat").Int64Counter("fanout.errors")
	require.NoError(t, err)
	const rooms = 5000
	for i := 0; i < rooms; i++ {
		counter.Add(context.Background(), 1, metric.WithAttributes(attribute.String("chat.room.id", "room-"+strconv.Itoa(i))))
	}

	body := testutil.ScrapeMetrics(t.Context(), t, addr)
	// The OTel SDK counts the overflow set against the limit: a stream holds
	// at most limit series, limit-1 attribute sets plus the overflow.
	assert.Equal(t, 4000, countSeries(body, "fanout_errors_total"),
		"the derived limit bounds the stream at 4,000 series: 3,999 attribute sets plus one overflow series")
	assert.Contains(t, body, `fanout_errors_total{chat_room_id="room-0"`)
	assert.Contains(t, body, `chat_room_id="room-3998"`)
	assert.NotContains(t, body, `chat_room_id="room-3999"`)
	assert.NotContains(t, body, `chat_room_id="room-4999"`)
	assert.Contains(t, body, `otel_metric_overflow="true"`)
}

// TestInitMeter_CardinalityLimitOverride: an explicit limit replaces the
// derived one for every stream.
func TestInitMeter_CardinalityLimitOverride(t *testing.T) {
	addr := testutil.FreeAddr(t)
	cfg := baseConfig(addr)
	cfg.RuntimeMetrics = false
	cfg.MaxUniqueRoutes = 1000
	cfg.CardinalityLimit = 100

	mp, closer, err := metrics.InitMeter(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	counter, err := mp.Meter("chat").Int64Counter("fanout.errors")
	require.NoError(t, err)
	for i := 0; i < 300; i++ {
		counter.Add(context.Background(), 1, metric.WithAttributes(attribute.String("chat.room.id", "room-"+strconv.Itoa(i))))
	}

	body := testutil.ScrapeMetrics(t.Context(), t, addr)
	assert.Equal(t, 100, countSeries(body, "fanout_errors_total"), "99 attribute sets plus the overflow series")
	assert.Contains(t, body, `otel_metric_overflow="true"`)
}

// TestInitMeter_HappyPath verifies that InitMeter stands up a working
// /metrics endpoint whose scrape output includes runtime metrics and the
// team resource attribute as a constant label.
func TestInitMeter_HappyPath(t *testing.T) {
	addr := testutil.FreeAddr(t)

	mp, closer, err := metrics.InitMeter(context.Background(), baseConfig(addr))
	require.NoError(t, err)
	require.NotNil(t, mp)
	require.NotNil(t, closer)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	// runtime.Start registers async instruments lazily; the Prometheus
	// exporter pulls them on each scrape. Poll instead of fixed-sleep so
	// the test isn't fragile under load. TryScrapeMetrics returns an error
	// instead of calling t.FailNow so a transient scrape failure inside
	// the polling window drives a retry rather than aborting the test.
	assert.Eventually(t, func() bool {
		body, err := testutil.TryScrapeMetrics(t.Context(), addr)
		if err != nil {
			return false
		}
		return strings.Contains(body, "go_goroutine") ||
			strings.Contains(body, "process_runtime_go_goroutines")
	}, 2*time.Second, 50*time.Millisecond,
		"runtime metrics should appear within timeout")

	body := testutil.ScrapeMetrics(t.Context(), t, addr)
	assert.Contains(t, body, `service_namespace="platform"`, "service.namespace resource attribute must appear as a constant label")
	assert.Contains(t, body, `service_name="test-svc"`, "service_name must appear as a constant label")
	assert.Contains(t, body, `service_version="0.0.1"`, "service_version must appear as a constant label")
	assert.Contains(t, body, `deployment_environment_name="test"`, "deployment_environment_name must appear as a constant label")
}

// TestInitMeter_RequiresNamespace verifies the fail-fast guard on an empty namespace.
func TestInitMeter_RequiresNamespace(t *testing.T) {
	cfg := baseConfig("127.0.0.1:0")
	cfg.Namespace = ""
	_, _, err := metrics.InitMeter(context.Background(), cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Namespace is required")
}

// TestInitMeter_BindFailure verifies that a port already in use surfaces
// synchronously from InitMeter instead of being swallowed by a background
// goroutine.
func TestInitMeter_BindFailure(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()

	cfg := baseConfig(ln.Addr().String())
	_, _, err = metrics.InitMeter(context.Background(), cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "listen")
}

// TestInitMeter_OTLPPath verifies that when MetricsOTLPEndpoint is set, no
// HTTP scrape server is started and the OTLP exporter is initialized.
// We use a non-existent endpoint — the test only checks that Init succeeds
// and that there is no Closer to call: the MeterProvider's Shutdown covers
// the exporter, and a no-op would count as a component when SDK.Shutdown
// shares its deadline out.
func TestInitMeter_OTLPPath(t *testing.T) {
	mp, closer, err := metrics.InitMeter(context.Background(), metrics.Config{
		ServiceName:         "test-svc",
		Namespace:           "platform",
		MetricsOTLPEndpoint: "http://127.0.0.1:19999", // nothing listening — that's OK for init
		RuntimeMetrics:      false,
		HistogramBuckets:    []float64{1},
	})
	require.NoError(t, err)
	require.NotNil(t, mp)
	require.Nil(t, closer, "the OTLP path has nothing of its own to close")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = mp.Shutdown(ctx)
}

// TestInitMeter_RuntimeMetricsOff verifies that runtime metrics can be
// disabled via configuration.
func TestInitMeter_RuntimeMetricsOff(t *testing.T) {
	addr := testutil.FreeAddr(t)

	cfg := baseConfig(addr)
	cfg.RuntimeMetrics = false

	mp, closer, err := metrics.InitMeter(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	body := testutil.ScrapeMetrics(t.Context(), t, addr)
	assert.NotContains(t, body, "process_runtime_go_goroutines")
}

// TestInitMeter_OTLPHeadersAttached confirms that the OTLP push path forwards
// configured headers on every outbound request.
func TestInitMeter_OTLPHeadersAttached(t *testing.T) {
	srv := testutil.NewCapturingOTLPServer(t)

	mp, closer, err := metrics.InitMeter(context.Background(), metrics.Config{
		ServiceName:         "test-svc",
		Namespace:           "platform",
		MetricsOTLPEndpoint: srv.URL,
		OTLPHeaders:         map[string]string{"Authorization": "Bearer xyz"},
		RuntimeMetrics:      false,
		HistogramBuckets:    []float64{1},
	})
	require.NoError(t, err)

	// Force a metrics export via Shutdown's drain so the capturing server
	// observes at least one request.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, mp.ForceFlush(ctx))
	require.Nil(t, closer)
	_ = mp.Shutdown(ctx)

	requests := srv.Requests()
	require.NotEmpty(t, requests, "OTLP metrics exporter should produce at least one request")
	// Asserting every captured request — not just one — catches a regression
	// where the header is dropped on retries or later periodic exports.
	for i, r := range requests {
		assert.Equal(t, "Bearer xyz", r.Header.Get("Authorization"),
			"Authorization header must propagate to every OTLP metrics request (request[%d] %s %s)",
			i, r.Method, r.Path)
	}
}

// TestInitMeter_OTLPURLPath pins where the push path sends: a bare endpoint
// goes to the OTLP default /v1/metrics, and an explicit path, the root
// included, is used as given.
func TestInitMeter_OTLPURLPath(t *testing.T) {
	for _, tc := range []struct {
		name, suffix, want string
	}{
		{"bare endpoint", "", "/v1/metrics"},
		{"root path", "/", "/"},
		{"custom path", "/otlp/metrics", "/otlp/metrics"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := testutil.NewCapturingOTLPServer(t)
			mp, _, err := metrics.InitMeter(context.Background(), metrics.Config{
				ServiceName:         "test-svc",
				Namespace:           "platform",
				MetricsOTLPEndpoint: srv.URL + tc.suffix,
				HistogramBuckets:    []float64{1},
			})
			require.NoError(t, err)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			require.NoError(t, mp.ForceFlush(ctx))
			_ = mp.Shutdown(ctx)

			requests := srv.Requests()
			require.NotEmpty(t, requests)
			assert.Equal(t, tc.want, requests[0].Path)
		})
	}
}

// TestInitMeter_MaxUniqueCollectionsCapsCassandraTables pins the export-boundary
// cap for db.collection.name on the Cassandra client metrics. The label is on by
// default (ADR 0019 §7, 2026-07-29 amendment) and a Cassandra schema is
// DDL-fixed, so this cap exists for the case where the SDK's CQL tokenizer
// mis-reads a statement shape and starts minting table values.
//
// It also pins the rendered Prometheus family names the cap rules are keyed on:
// those names are derived by otelprom from the instrument name and unit, so a
// naming change upstream would silently disable the cap rather than fail loudly.
func TestInitMeter_MaxUniqueCollectionsCapsCassandraTables(t *testing.T) {
	addr := testutil.FreeAddr(t)
	cfg := baseConfig(addr)
	cfg.MaxUniqueCollections = 1
	cfg.RuntimeMetrics = false

	mp, closer, err := metrics.InitMeter(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	meter := mp.Meter("github.com/flywindy/o11y/cassandra")
	hist, err := meter.Float64Histogram("db.client.operation.duration", metric.WithUnit("s"))
	require.NoError(t, err)
	counter, err := meter.Int64Counter("cassandra.query.attempts", metric.WithUnit("{attempt}"))
	require.NoError(t, err)
	for _, table := range []string{"keep_table", "overflow_a", "overflow_b"} {
		attrs := metric.WithAttributes(
			semconv.DBSystemNameCassandra,
			semconv.DBOperationName("SELECT"),
			semconv.DBNamespace("chat"),
			semconv.DBCollectionName(table),
		)
		hist.Record(context.Background(), 0.01, attrs)
		counter.Add(context.Background(), 1, attrs)
	}

	body := testutil.ScrapeMetrics(t.Context(), t, addr)

	// The family names the cap rules key on must be the ones actually exposed.
	require.Contains(t, body, "db_client_operation_duration_seconds")
	require.Contains(t, body, "cassandra_query_attempts_total")

	assert.Contains(t, body, `db_collection_name="keep_table"`)
	assert.Contains(t, body, `db_collection_name="other"`)
	assert.NotContains(t, body, `db_collection_name="overflow_a"`)
	assert.NotContains(t, body, `db_collection_name="overflow_b"`)

	// Both overflow tables merge into a single "other" series per instrument.
	var histOther, counterOther bool
	for _, line := range strings.Split(body, "\n") {
		if !strings.Contains(line, `db_collection_name="other"`) {
			continue
		}
		if strings.HasPrefix(line, "db_client_operation_duration_seconds_count{") && strings.HasSuffix(line, "} 2") {
			histOther = true
		}
		if strings.HasPrefix(line, "cassandra_query_attempts_total{") && strings.HasSuffix(line, "} 2") {
			counterOther = true
		}
	}
	assert.True(t, histOther, "overflow tables should merge to one duration series with count 2")
	assert.True(t, counterOther, "overflow tables should merge to one attempts series with value 2")
}

// A zero MaxUniqueCollections installs no rule, leaving table values untouched.
func TestInitMeter_MaxUniqueCollectionsDisabledKeepsAllTables(t *testing.T) {
	addr := testutil.FreeAddr(t)
	cfg := baseConfig(addr)
	cfg.MaxUniqueCollections = 0
	cfg.RuntimeMetrics = false

	mp, closer, err := metrics.InitMeter(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	hist, err := mp.Meter("github.com/flywindy/o11y/cassandra").
		Float64Histogram("db.client.operation.duration", metric.WithUnit("s"))
	require.NoError(t, err)
	for _, table := range []string{"rooms", "messages_by_room"} {
		hist.Record(context.Background(), 0.01, metric.WithAttributes(
			semconv.DBSystemNameCassandra,
			semconv.DBCollectionName(table),
		))
	}

	body := testutil.ScrapeMetrics(t.Context(), t, addr)
	assert.Contains(t, body, `db_collection_name="rooms"`)
	assert.Contains(t, body, `db_collection_name="messages_by_room"`)
	assert.NotContains(t, body, `db_collection_name="other"`)
}

// The collection cap must not reach instruments from other scopes. The
// db.client.operation.duration name is the standard semconv one and is also
// emitted by the Redis/MongoDB integrations and by caller-defined database
// instrumentation; since the cap ships on by default, a name-only rule would
// silently rewrite those streams and make them share the Cassandra budget even
// in a process that never touches Cassandra.
func TestInitMeter_MaxUniqueCollectionsIgnoresOtherScopes(t *testing.T) {
	addr := testutil.FreeAddr(t)
	cfg := baseConfig(addr)
	cfg.MaxUniqueCollections = 1
	cfg.RuntimeMetrics = false

	mp, closer, err := metrics.InitMeter(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	// Same instrument name, a different instrumentation scope.
	hist, err := mp.Meter("github.com/example/my-own-db-instrumentation").
		Float64Histogram("db.client.operation.duration", metric.WithUnit("s"))
	require.NoError(t, err)
	for _, collection := range []string{"users", "orders", "invoices"} {
		hist.Record(context.Background(), 0.01, metric.WithAttributes(
			semconv.DBCollectionName(collection),
		))
	}

	body := testutil.ScrapeMetrics(t.Context(), t, addr)
	assert.Contains(t, body, `db_collection_name="users"`)
	assert.Contains(t, body, `db_collection_name="orders"`)
	assert.Contains(t, body, `db_collection_name="invoices"`)
	assert.NotContains(t, body, `db_collection_name="other"`,
		"a foreign scope must not be capped by the Cassandra collection budget")
}

// The two Cassandra instruments share one distinct-value budget, so the cap
// bounds how many tables are exported across both, not per instrument. With
// separate budgets a batch (which records a duration sample but no attempts
// sample) fills them unevenly: each instrument admits a different table, twice
// as many distinct tables escape as the cap allows, and a table can export under
// its own name on one instrument while showing as "other" on the other, breaking
// any query that joins the two per table.
func TestInitMeter_MaxUniqueCollectionsSharesBudgetAcrossInstruments(t *testing.T) {
	addr := testutil.FreeAddr(t)
	cfg := baseConfig(addr)
	cfg.MaxUniqueCollections = 1
	cfg.RuntimeMetrics = false

	mp, closer, err := metrics.InitMeter(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	meter := mp.Meter("github.com/flywindy/o11y/cassandra")
	hist, err := meter.Float64Histogram("db.client.operation.duration", metric.WithUnit("s"))
	require.NoError(t, err)
	counter, err := meter.Int64Counter("cassandra.query.attempts", metric.WithUnit("{attempt}"))
	require.NoError(t, err)

	// A batch on table_a: duration only, no attempts sample. This asymmetry is
	// what makes two independent budgets diverge.
	hist.Record(context.Background(), 0.01, metric.WithAttributes(semconv.DBCollectionName("table_a")))
	// A query on table_b touches both instruments.
	attrs := metric.WithAttributes(semconv.DBCollectionName("table_b"))
	hist.Record(context.Background(), 0.01, attrs)
	counter.Add(context.Background(), 1, attrs)

	body := testutil.ScrapeMetrics(t.Context(), t, addr)

	// Which table wins depends on scrape-time family ordering, so assert the
	// invariant rather than a specific winner: across both Cassandra instruments
	// no more than MaxUniqueCollections distinct real tables are exported, and
	// every table that is not collapsed reads the same on both.
	perFamily := map[string]map[string]bool{}
	for _, line := range strings.Split(body, "\n") {
		m := regexp.MustCompile(`^(cassandra_query_attempts_total|db_client_operation_duration_seconds)[a-z_]*\{.*db_collection_name="([^"]+)"`).FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if perFamily[m[1]] == nil {
			perFamily[m[1]] = map[string]bool{}
		}
		perFamily[m[1]][m[2]] = true
	}
	require.Len(t, perFamily, 2, "both Cassandra instruments should be exported")

	distinctReal := map[string]bool{}
	for _, values := range perFamily {
		for v := range values {
			if v != "other" {
				distinctReal[v] = true
			}
		}
	}
	assert.LessOrEqual(t, len(distinctReal), cfg.MaxUniqueCollections,
		"a shared budget must bound distinct tables across both instruments, got %v", distinctReal)

	// The surviving table must not be collapsed on one instrument and kept on
	// the other, for any instrument that observed it.
	for family, values := range perFamily {
		for real := range distinctReal {
			if values[real] {
				continue
			}
			assert.True(t, values["other"],
				"%s neither reports %q nor an \"other\" bucket, so the two instruments disagree", family, real)
		}
	}
}

// TestInitMeter_MaxUniqueCollectionsCapsElasticsearchIndices pins the
// export-boundary cap for db.collection.name on the Elasticsearch client metric
// (ADR 0027 §4). Unlike a Cassandra schema, Elasticsearch index names commonly
// roll by date, so this cap is the guard that keeps a per-day index from minting
// an unbounded series set. It also pins that the Elasticsearch budget is
// independent of the Cassandra one: with a cap of 1, each integration keeps its
// own first value rather than the second integration seen overflowing to
// "other".
func TestInitMeter_MaxUniqueCollectionsCapsElasticsearchIndices(t *testing.T) {
	addr := testutil.FreeAddr(t)
	cfg := baseConfig(addr)
	cfg.MaxUniqueCollections = 1
	cfg.RuntimeMetrics = false

	mp, closer, err := metrics.InitMeter(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	cassandraHist, err := mp.Meter("github.com/flywindy/o11y/cassandra").
		Float64Histogram("db.client.operation.duration", metric.WithUnit("s"))
	require.NoError(t, err)
	cassandraHist.Record(context.Background(), 0.01, metric.WithAttributes(
		semconv.DBSystemNameCassandra,
		semconv.DBCollectionName("keep_table"),
	))

	esHist, err := mp.Meter("github.com/flywindy/o11y/elasticsearch").
		Float64Histogram("db.client.operation.duration", metric.WithUnit("s"))
	require.NoError(t, err)
	for _, index := range []string{"keep-index", "logs-2026.09.02", "logs-2026.09.03"} {
		esHist.Record(context.Background(), 0.01, metric.WithAttributes(
			semconv.DBSystemNameElasticsearch,
			semconv.DBOperationName("search"),
			semconv.DBCollectionName(index),
		))
	}

	body := testutil.ScrapeMetrics(t.Context(), t, addr)
	require.Contains(t, body, "db_client_operation_duration_seconds")

	assert.Contains(t, body, `db_collection_name="keep-index"`)
	assert.Contains(t, body, `db_collection_name="other"`)
	assert.NotContains(t, body, `db_collection_name="logs-2026.09.02"`)
	assert.NotContains(t, body, `db_collection_name="logs-2026.09.03"`)
	// The Cassandra table is admitted by its own budget, not evicted by the
	// Elasticsearch overflow.
	assert.Contains(t, body, `db_collection_name="keep_table"`)

	var esOther bool
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "db_client_operation_duration_seconds_count{") &&
			strings.Contains(line, `db_collection_name="other"`) &&
			strings.Contains(line, `db_system_name="elasticsearch"`) &&
			strings.HasSuffix(line, "} 2") {
			esOther = true
		}
	}
	assert.True(t, esOther, "overflow indices should merge to one Elasticsearch duration series with count 2")
}

// TestInitMeter_ReservedAttributeKeysAreDropped pins that an attribute whose
// Prometheus label name collides with one the exporter already owns
// (service_name, otel_scope_name, ...) is dropped from the series instead of
// failing the whole scrape. Before this guard, one such Record call made
// /metrics answer HTTP 500 until the process restarted.
func TestInitMeter_ReservedAttributeKeysAreDropped(t *testing.T) {
	addr := testutil.FreeAddr(t)
	cfg := baseConfig(addr)
	cfg.RuntimeMetrics = false

	mp, closer, err := metrics.InitMeter(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	// A meter created with instrumentation-scope attributes makes otelprom add
	// otel_scope_<attr> labels too, so those keys are reserved as well.
	counter, err := mp.Meter("app", metric.WithInstrumentationAttributes(
		attribute.String("tier", "scope"),
	)).Int64Counter("app_collision")
	require.NoError(t, err)
	counter.Add(context.Background(), 1, metric.WithAttributes(
		attribute.String("service.name", "evil"),
		attribute.String("service_namespace", "evil"),
		attribute.String("otel.scope.name", "evil"),
		attribute.String("otel.scope.tier", "evil"),
		attribute.String("__name__", "evil"),
		attribute.String("...", "evil"),
		attribute.String("outcome", "ok"),
	))

	body := testutil.ScrapeMetrics(t.Context(), t, addr)
	var found bool
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "app_collision_total{") {
			continue
		}
		found = true
		assert.Contains(t, line, `outcome="ok"`, "non-reserved attributes survive")
		assert.Contains(t, line, `service_name="test-svc"`, "the resource constant label wins")
		assert.Contains(t, line, `service_namespace="platform"`)
		assert.Contains(t, line, `otel_scope_tier="scope"`, "the scope attribute label wins")
		assert.NotContains(t, line, "evil")
	}
	assert.True(t, found, "the family must still be exported: %s", body)
}

// TestInitMeter_ReservedKeyGuardKeepsViewedInstrumentsSingle pins that the
// catch-all reserved-key view declines instruments an SDK view already
// matched. A second stream on those would carry the reader-default
// aggregation and export as a duplicate family with the wrong buckets.
func TestInitMeter_ReservedKeyGuardKeepsViewedInstrumentsSingle(t *testing.T) {
	addr := testutil.FreeAddr(t)
	cfg := baseConfig(addr)
	cfg.RuntimeMetrics = false

	mp, closer, err := metrics.InitMeter(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	hist, err := mp.Meter("test").Float64Histogram("http.server.request.duration", metric.WithUnit("s"))
	require.NoError(t, err)
	hist.Record(context.Background(), 0.01, metric.WithAttributes(
		semconv.HTTPRequestMethodKey.String("GET"),
		semconv.HTTPRoute("/orders/{id}"),
		semconv.HTTPResponseStatusCode(http.StatusOK),
		attribute.String("service.name", "evil"),
	))

	body := testutil.ScrapeMetrics(t.Context(), t, addr)
	assert.Equal(t, 1, strings.Count(body, "# TYPE http_server_request_duration_seconds histogram"),
		"exactly one family for the viewed instrument: %s", body)
	assert.Contains(t, body, `le="0.1"`, "the SDK view's buckets apply")
	assert.NotContains(t, body, `le="25"`, "no second stream with OTel default buckets")
	assert.NotContains(t, body, "evil")
	assert.Contains(t, body, `http_route="/orders/{id}"`)
}

// TestInitMeter_LeAttributeIsDropped pins that a histogram attribute rendering
// as `le` is dropped: gathering would not catch it (the duplicate only appears
// in the exposition text), and Prometheus rejects the whole scrape on it.
func TestInitMeter_LeAttributeIsDropped(t *testing.T) {
	addr := testutil.FreeAddr(t)
	cfg := baseConfig(addr)
	cfg.RuntimeMetrics = false

	mp, closer, err := metrics.InitMeter(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	hist, err := mp.Meter("app").Float64Histogram("app_latency", metric.WithUnit("s"))
	require.NoError(t, err)
	hist.Record(context.Background(), 0.5, metric.WithAttributes(
		attribute.String("le", "custom"),
		attribute.String("outcome", "ok"),
	))

	body := testutil.ScrapeMetrics(t.Context(), t, addr)
	assert.Contains(t, body, "app_latency_seconds_bucket{")
	assert.Contains(t, body, `outcome="ok"`)
	assert.NotContains(t, body, `le="custom"`)
}

// TestGuardScopeAttributes_DropsCollidingScopeAttributes pins the provider
// wrapper: a scope attribute named "name" (which otelprom would render as a
// second otel_scope_name) and a scope attribute whose label duplicates an
// earlier one are dropped, the rest survive, and the meter's families export.
func TestGuardScopeAttributes_DropsCollidingScopeAttributes(t *testing.T) {
	addr := testutil.FreeAddr(t)
	cfg := baseConfig(addr)
	cfg.RuntimeMetrics = false

	mp, closer, err := metrics.InitMeter(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	guarded := metrics.GuardScopeAttributes(mp, nil)
	counter, err := guarded.Meter("app",
		metric.WithInstrumentationVersion("1.2.3"),
		metric.WithInstrumentationAttributes(
			attribute.String("name", "evil"),
			attribute.String("app.tier", "gold"),
			attribute.String("app_tier", "evil"),
		),
	).Int64Counter("app_scoped")
	require.NoError(t, err)
	counter.Add(context.Background(), 1)

	plain, err := guarded.Meter("plain").Int64Counter("app_plain")
	require.NoError(t, err)
	plain.Add(context.Background(), 1)

	body := testutil.ScrapeMetrics(t.Context(), t, addr)
	var found bool
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "app_scoped_total{") {
			continue
		}
		found = true
		assert.Contains(t, line, `otel_scope_name="app"`, "the scope name label comes from the meter name")
		assert.Contains(t, line, `otel_scope_version="1.2.3"`, "the version option survives the rebuild")
		assert.Contains(t, line, `otel_scope_app_tier="gold"`, "the first non-colliding attribute is kept")
		assert.NotContains(t, line, "evil")
	}
	assert.True(t, found, "the scoped family must still be exported: %s", body)
	assert.Contains(t, body, "app_plain_total{", "a meter without scope attributes passes through")
}

// TestInitMeter_StandaloneResourceOmitsCommandArgs covers the resource the
// package builds itself when Config.Resource is nil: it must use the same
// narrow process detector set as o11y.buildResource.
func TestInitMeter_StandaloneResourceOmitsCommandArgs(t *testing.T) {
	addr := testutil.FreeAddr(t)
	mp, closer, err := metrics.InitMeter(t.Context(), baseConfig(addr))
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	body := testutil.ScrapeMetrics(t.Context(), t, addr)
	assert.Contains(t, body, `telemetry_sdk_name="opentelemetry"`)
	assert.Contains(t, body, `process_runtime_name="go"`)
	for _, unwanted := range []string{
		"process_command_args", "process_owner",
		"process_executable_path", "process_runtime_description",
	} {
		assert.NotContains(t, body, unwanted)
	}
}

// TestInitMeter_CapsMongoPeerAddress pins the always-on safety net for
// network.peer.address on the MongoDB operation metric.
//
// otelmongo derives that label from the driver's connection identifier, which
// carries a process-global per-connection counter; the mongo package strips it
// before otelmongo parses it, and this cap is what keeps a future upstream
// format change from costing a permanent series per connection again. It also
// pins the rendered family and label names the rule is keyed on, which otelprom
// derives from the instrument name and unit: a naming change upstream would
// silently disable the cap rather than fail loudly.
func TestInitMeter_CapsMongoPeerAddress(t *testing.T) {
	addr := testutil.FreeAddr(t)
	cfg := baseConfig(addr)
	cfg.RuntimeMetrics = false

	mp, closer, err := metrics.InitMeter(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	meter := mp.Meter("go.opentelemetry.io/contrib/instrumentation/go.mongodb.org/mongo-driver/v2/mongo/otelmongo")
	hist, err := meter.Float64Histogram("db.client.operation.duration", metric.WithUnit("s"))
	require.NoError(t, err)

	// One peer beyond the cap: the first 50 keep their address, the rest merge.
	const peers = 60
	for i := range peers {
		hist.Record(context.Background(), 0.01, metric.WithAttributes(
			semconv.DBSystemNameMongoDB,
			semconv.DBOperationName("find"),
			semconv.NetworkPeerAddress(fmt.Sprintf("mongo-%02d", i)),
			semconv.NetworkPeerPort(27017),
		))
	}

	body := testutil.ScrapeMetrics(t.Context(), t, addr)
	require.Contains(t, body, "db_client_operation_duration_seconds")
	assert.Contains(t, body, `network_peer_address="mongo-00"`)
	assert.Contains(t, body, `network_peer_address="other"`)
	assert.NotContains(t, body, `network_peer_address="mongo-59"`)

	// 50 addresses keep their own series; the remaining 10 merge into one
	// "other" series rather than adding 10 more.
	var series, overflow int
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "db_client_operation_duration_seconds_count{") {
			continue
		}
		series++
		if strings.Contains(line, `network_peer_address="other"`) {
			overflow++
			assert.True(t, strings.HasSuffix(line, "} 10"), "overflow series should carry every capped peer: %s", line)
		}
	}
	assert.Equal(t, 51, series, "peer values beyond the cap must merge into one series")
	assert.Equal(t, 1, overflow)
}

// The MongoDB peer cap must not reach another integration's
// db.client.operation.duration. Cassandra emits the same instrument name and can
// carry network.peer.address of its own under cassandra.WithHostAttributes.
func TestInitMeter_MongoPeerCapIgnoresOtherScopes(t *testing.T) {
	addr := testutil.FreeAddr(t)
	cfg := baseConfig(addr)
	cfg.RuntimeMetrics = false

	mp, closer, err := metrics.InitMeter(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	meter := mp.Meter("github.com/flywindy/o11y/cassandra")
	hist, err := meter.Float64Histogram("db.client.operation.duration", metric.WithUnit("s"))
	require.NoError(t, err)
	for i := range 60 {
		hist.Record(context.Background(), 0.01, metric.WithAttributes(
			semconv.DBSystemNameCassandra,
			semconv.DBOperationName("SELECT"),
			semconv.NetworkPeerAddress(fmt.Sprintf("cass-%02d", i)),
		))
	}

	body := testutil.ScrapeMetrics(t.Context(), t, addr)
	assert.Contains(t, body, `network_peer_address="cass-59"`)
	assert.NotContains(t, body, `network_peer_address="other"`)
}

// sampledSpanContext returns the sampled SpanContext the exemplar tests record
// under. Exemplars are only offered for a measurement taken inside a sampled
// span, so every exemplar assertion needs one.
func sampledSpanContext(t *testing.T) trace.SpanContext {
	t.Helper()
	traceID, err := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	require.NoError(t, err)
	spanID, err := trace.SpanIDFromHex("00f067aa0ba902b7")
	require.NoError(t, err)
	return trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    traceID,
		SpanID:     spanID,
		TraceFlags: trace.FlagsSampled,
		Remote:     true,
	})
}

// exemplarLineFor returns the OpenMetrics exemplar line attached to the first
// sample of family, i.e. the part after the "# " separator. It fails the test
// when the family carries no exemplar at all, which is what an exemplar the
// exporter had to reject looks like on the wire.
func exemplarLineFor(t *testing.T, body, family string) string {
	t.Helper()
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, family) {
			continue
		}
		_, exemplar, ok := strings.Cut(line, "# ")
		if ok && strings.Contains(exemplar, "trace_id=") {
			return exemplar
		}
	}
	t.Fatalf("no exemplar found on %s; body=%s", family, body)
	return ""
}

// TestInitMeter_ViewedInstrumentExemplarsCarryOnlyTraceLinkage pins that the
// attributes a configured view drops never come back as exemplar labels.
//
// The SDK routes every attribute a stream's AttributeFilter rejects into the
// exemplar's FilteredAttributes, and otelprom encodes those as OpenMetrics
// exemplar labels. Two filters reject attributes on an integration stream: the
// view's own allow-keys list, and the reserved-key guard the SDK composes onto
// every stream. Without the drop-filtered-attributes reservoir selector on the
// configured-view path both reappear on the wire — including a reserved key,
// which the guard exists to keep out of the exposition entirely.
func TestInitMeter_ViewedInstrumentExemplarsCarryOnlyTraceLinkage(t *testing.T) {
	addr := testutil.FreeAddr(t)
	cfg := baseConfig(addr)
	cfg.RuntimeMetrics = false
	// The integration views are what o11y.Init installs, and they are the
	// streams that carry an AttributeFilter of their own.
	cfg.ExtraViews = views.Mongo(cfg.HistogramBuckets)

	mp, closer, err := metrics.InitMeter(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	ctx := trace.ContextWithSpanContext(context.Background(), sampledSpanContext(t))

	hist, err := mp.Meter(views.MongoContribScope).
		Float64Histogram("db.client.operation.duration", metric.WithUnit("s"))
	require.NoError(t, err)
	// The attribute set otelmongo records, plus a reserved key a caller could
	// smuggle in. The view keeps db.system.name, db.operation.name and the
	// network.peer.* pair; db.namespace and network.transport are dropped by
	// the view and service.name by the reserved-key guard.
	hist.Record(ctx, 0.01, metric.WithAttributes(
		semconv.DBSystemNameMongoDB,
		semconv.DBOperationName("find"),
		semconv.DBNamespace("chat"),
		semconv.NetworkPeerAddress("mongo-0.mongo.svc.cluster.local"),
		semconv.NetworkPeerPort(27017),
		semconv.NetworkTransportTCP,
		attribute.String("service.name", "evil"),
	))

	body := scrapeOpenMetrics(t.Context(), t, addr)
	require.Contains(t, body, "db_client_operation_duration_seconds_bucket")

	exemplar := exemplarLineFor(t, body, "db_client_operation_duration_seconds_bucket")
	assert.Contains(t, exemplar, "span_id=", "trace linkage must survive")
	for _, dropped := range []string{"db_namespace", "network_transport", "service_name"} {
		assert.NotContainsf(t, exemplar, dropped,
			"an attribute dropped by the view or by the reserved-key guard must not "+
				"reappear as an exemplar label: %s", exemplar)
	}
}

// TestInitMeter_IntegrationExemplarsStayUnderRuneCap is the
// TestInitMeter_ExemplarsStayUnderRuneCap check for an integration stream.
// client_golang rejects an exemplar whose label runes exceed 128; trace_id and
// span_id already cost 63, so the attributes a view drops are what decide
// whether the exemplar survives. A MongoDB database name long enough to push
// the total past the cap must not cost the exemplar or an otel.Handle call.
func TestInitMeter_IntegrationExemplarsStayUnderRuneCap(t *testing.T) {
	captured := newCapturingErrorHandler()
	prevHandler := otel.GetErrorHandler()
	otel.SetErrorHandler(captured)
	t.Cleanup(func() { otel.SetErrorHandler(prevHandler) })

	addr := testutil.FreeAddr(t)
	cfg := baseConfig(addr)
	cfg.RuntimeMetrics = false
	// The integration views are what o11y.Init installs, and they are the
	// streams that carry an AttributeFilter of their own.
	cfg.ExtraViews = views.Mongo(cfg.HistogramBuckets)

	mp, closer, err := metrics.InitMeter(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	ctx := trace.ContextWithSpanContext(context.Background(), sampledSpanContext(t))

	hist, err := mp.Meter(views.MongoContribScope).
		Float64Histogram("db.client.operation.duration", metric.WithUnit("s"))
	require.NoError(t, err)
	hist.Record(ctx, 0.01, metric.WithAttributes(
		semconv.DBSystemNameMongoDB,
		semconv.DBOperationName("find"),
		semconv.DBNamespace("chat-platform-production-eu-west-1-messages"),
		semconv.NetworkPeerAddress("mongo-0.mongo.svc.cluster.local"),
		semconv.NetworkPeerPort(27017),
		semconv.NetworkTransportTCP,
	))

	body := scrapeOpenMetrics(t.Context(), t, addr)
	require.Contains(t, body, "db_client_operation_duration_seconds_bucket")
	assert.Contains(t, exemplarLineFor(t, body, "db_client_operation_duration_seconds_bucket"),
		"span_id=", "the exemplar must survive a long dropped attribute")

	for _, e := range captured.errors() {
		assert.NotContainsf(t, e, "exemplar labels",
			"otel error handler must not receive the 128-rune exemplar overflow "+
				"for an integration stream: %s", e)
	}
}

// TestInitMeter_EmptyAttributeKeyKeepsTheFamily pins that one attribute with
// an empty key cannot take its whole metric family off /metrics.
//
// attribute.NewSet keeps an empty-key attribute, and the Prometheus label
// namer rejects it ("label name is empty"), which fails the gather for the
// whole family — and because aggregation is cumulative, it stays failed until
// the process restarts. That is the failure mode the reserved-key guard
// exists to prevent, so an empty key has to be reserved like any other key the
// translator refuses.
func TestInitMeter_EmptyAttributeKeyKeepsTheFamily(t *testing.T) {
	addr := testutil.FreeAddr(t)
	cfg := baseConfig(addr)
	cfg.RuntimeMetrics = false

	mp, closer, err := metrics.InitMeter(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = closer(ctx)
		_ = mp.Shutdown(ctx)
	}()

	counter, err := mp.Meter("app").Int64Counter("app_empty_key")
	require.NoError(t, err)
	counter.Add(context.Background(), 1, metric.WithAttributes(
		attribute.String("", "unlabelled"),
		attribute.String("outcome", "ok"),
	))

	body := testutil.ScrapeMetrics(t.Context(), t, addr)
	require.Contains(t, body, "app_empty_key_total",
		"an empty attribute key must not remove the family from /metrics")
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "app_empty_key_total{") {
			assert.Contains(t, line, `outcome="ok"`, "the other attributes survive")
			assert.NotContains(t, line, "unlabelled", "the empty-key attribute is dropped")
		}
	}
}
