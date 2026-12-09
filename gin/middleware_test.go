package gin_test

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	ginframework "github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	semconv "go.opentelemetry.io/otel/semconv/v1.39.0"

	o11ygin "github.com/flywindy/o11y/gin"
)

const (
	testService     = "gin-test"
	testRoute       = "/items/:id"
	testPath        = "/items/123"
	customMetricKey = attribute.Key("custom.metric")
)

func TestMiddleware_MatrixRow01_HappyPath(t *testing.T) {
	result := runCanonicalRequest(t, defaultRecovery(), func(c *ginframework.Context) {
		c.String(http.StatusOK, "ok")
	})

	assert.Equal(t, http.StatusOK, result.statusCode)
	assertSpanShape(t, result.span, http.MethodGet, testRoute, http.StatusOK)
	assertSpanStatus(t, result.span, codes.Unset, "")
	assertSpanAttrMissing(t, result.span, semconv.ErrorTypeKey)
	assertTypedErrorEvents(t, result.span)
	assertMetricStatusCodes(t, result.metrics, "200")
}

func TestMiddleware_MatrixRow02_JSON400WithoutError(t *testing.T) {
	result := runCanonicalRequest(t, defaultRecovery(), func(c *ginframework.Context) {
		c.JSON(http.StatusBadRequest, ginframework.H{"error": "invalid"})
	})

	assert.Equal(t, http.StatusBadRequest, result.statusCode)
	assertSpanShape(t, result.span, http.MethodGet, testRoute, http.StatusBadRequest)
	assertSpanStatus(t, result.span, codes.Unset, "")
	assertSpanAttrMissing(t, result.span, semconv.ErrorTypeKey)
	assertTypedErrorEvents(t, result.span)
	assertMetricStatusCodes(t, result.metrics, "400")
}

func TestMiddleware_MatrixRow03_AbortWithError400(t *testing.T) {
	result := runCanonicalRequest(t, defaultRecovery(), func(c *ginframework.Context) {
		c.AbortWithError(http.StatusBadRequest, errors.New("invalid request")).SetType(ginframework.ErrorTypePublic) //nolint:errcheck
	})

	assert.Equal(t, http.StatusBadRequest, result.statusCode)
	assertSpanShape(t, result.span, http.MethodGet, testRoute, http.StatusBadRequest)
	assertSpanStatus(t, result.span, codes.Error, "Error #01: invalid request\n")
	assertSpanAttr(t, result.span, semconv.ErrorTypeKey, "*errors.errorString")
	assertTypedErrorEvents(t, result.span, typedError{message: "invalid request", errorType: "public"})
	assertMetricStatusCodes(t, result.metrics, "400")
}

func TestMiddleware_MatrixRow04_AbortWithError500(t *testing.T) {
	result := runCanonicalRequest(t, defaultRecovery(), func(c *ginframework.Context) {
		c.AbortWithError(http.StatusInternalServerError, errors.New("database down")) //nolint:errcheck
	})

	assert.Equal(t, http.StatusInternalServerError, result.statusCode)
	assertSpanShape(t, result.span, http.MethodGet, testRoute, http.StatusInternalServerError)
	assertSpanStatus(t, result.span, codes.Error, "Error #01: database down\n")
	assertSpanAttr(t, result.span, semconv.ErrorTypeKey, "*errors.errorString")
	assertTypedErrorEvents(t, result.span, typedError{message: "database down", errorType: "private"})
	assertMetricStatusCodes(t, result.metrics, "500")
	// otelgin v0.72.0 records error.type on its metrics too. This env's
	// allow-list view keeps it off http.server.request.duration; the raw
	// body-size histograms show what otelgin records, which the SDK's own
	// default views then drop (internal/metrics).
	assertMetricAttrMissing(t, result.metrics, semconv.ErrorTypeKey)
	assertBodySizeMetricsAttr(t, result.metrics, semconv.ErrorTypeKey, "*errors.errorString")
}

func TestMiddleware_MatrixRow05_MultipleErrorsThenAbort500(t *testing.T) {
	result := runCanonicalRequest(t, defaultRecovery(), func(c *ginframework.Context) {
		c.Error(errors.New("first failure")).SetType(ginframework.ErrorTypePublic)                                            //nolint:errcheck
		c.AbortWithError(http.StatusInternalServerError, errors.New("second failure")).SetType(ginframework.ErrorTypePrivate) //nolint:errcheck
	})

	assert.Equal(t, http.StatusInternalServerError, result.statusCode)
	assertSpanShape(t, result.span, http.MethodGet, testRoute, http.StatusInternalServerError)
	assertSpanStatus(t, result.span, codes.Error, "Error #01: first failure\nError #02: second failure\n")
	assertSpanAttr(t, result.span, semconv.ErrorTypeKey, semconv.ErrorTypeOther.Value.AsString())
	assertTypedErrorEvents(t, result.span,
		typedError{message: "first failure", errorType: "public"},
		typedError{message: "second failure", errorType: "private"},
	)
	assertMetricStatusCodes(t, result.metrics, "500")
}

func TestMiddleware_MatrixRow06_PanicWithDefaultRecovery(t *testing.T) {
	result := runCanonicalRequest(t, defaultRecovery(), func(*ginframework.Context) {
		panic("boom")
	})

	assert.Equal(t, http.StatusInternalServerError, result.statusCode)
	assertSpanShape(t, result.span, http.MethodGet, testRoute, http.StatusInternalServerError)
	assertSpanStatus(t, result.span, codes.Error, "")
	assertSpanAttrMissing(t, result.span, semconv.ErrorTypeKey)
	assertTypedErrorEvents(t, result.span)
	assertMetricStatusCodes(t, result.metrics, "500")
}

func TestMiddleware_MatrixRow07_PanicWithCustomRecoveryPushingError(t *testing.T) {
	result := runCanonicalRequest(t, customRecovery(true, http.StatusInternalServerError), func(*ginframework.Context) {
		panic("boom")
	})

	assert.Equal(t, http.StatusInternalServerError, result.statusCode)
	assertSpanShape(t, result.span, http.MethodGet, testRoute, http.StatusInternalServerError)
	assertSpanStatus(t, result.span, codes.Error, "Error #01: panic: boom\n")
	assertSpanAttr(t, result.span, semconv.ErrorTypeKey, "*errors.errorString")
	assertTypedErrorEvents(t, result.span, typedError{message: "panic: boom", errorType: "private"})
	assertMetricStatusCodes(t, result.metrics, "500")
}

func TestMiddleware_MatrixRow08_PanicWithCustomRecoverySwallowingAs200(t *testing.T) {
	result := runCanonicalRequest(t, customRecovery(false, http.StatusOK), func(*ginframework.Context) {
		panic("boom")
	})

	assert.Equal(t, http.StatusOK, result.statusCode)
	assertSpanShape(t, result.span, http.MethodGet, testRoute, http.StatusOK)
	assertSpanStatus(t, result.span, codes.Unset, "")
	assertSpanAttrMissing(t, result.span, semconv.ErrorTypeKey)
	assertTypedErrorEvents(t, result.span)
	assertMetricStatusCodes(t, result.metrics, "200")
}

func TestMiddleware_MatrixRow09_AbortWithoutError204(t *testing.T) {
	result := runCanonicalRequest(t, defaultRecovery(), func(c *ginframework.Context) {
		c.Status(http.StatusNoContent)
		c.Abort()
	})

	assert.Equal(t, http.StatusNoContent, result.statusCode)
	assertSpanShape(t, result.span, http.MethodGet, testRoute, http.StatusNoContent)
	assertSpanStatus(t, result.span, codes.Unset, "")
	assertSpanAttrMissing(t, result.span, semconv.ErrorTypeKey)
	assertTypedErrorEvents(t, result.span)
	assertMetricStatusCodes(t, result.metrics, "204")
}

func TestMiddleware_MatrixRow10_InvertedRecoveryOrderProducesIncompleteSpan(t *testing.T) {
	env := newTestEnv(t)
	router := ginframework.New()
	router.Use(defaultRecovery())
	router.Use(o11ygin.Middleware(testService, env.tracerProvider, env.meterProvider, propagation.TraceContext{})...)
	router.GET(testRoute, func(*ginframework.Context) {
		panic("boom")
	})

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, testPath, nil))

	result := env.finish(t, rec)
	assert.Equal(t, http.StatusInternalServerError, result.statusCode)
	assertSpanAttr(t, result.span, semconv.HTTPRequestMethodKey, http.MethodGet)
	assertSpanAttr(t, result.span, semconv.HTTPRouteKey, testRoute)
	assertSpanAttrMissing(t, result.span, semconv.HTTPResponseStatusCodeKey)
	assertSpanAttrMissing(t, result.span, semconv.ErrorTypeKey)
	assertSpanStatus(t, result.span, codes.Unset, "")
	// The panic unwinds through otelgin before recovery runs, so the OTel SDK's
	// span.End records it as an exception event of its own. No c.Errors entry
	// exists, so the chain records nothing of its own.
	events := result.span.Events()
	require.Len(t, events, 1)
	assert.Equal(t, semconv.ExceptionEventName, events[0].Name)
	message, ok := eventAttribute(events[0], semconv.ExceptionMessageKey)
	require.True(t, ok)
	assert.Equal(t, "boom", message)
	assertMetricStatusCodes(t, result.metrics)
}

func TestWithSkipPaths_DefaultExactPaths(t *testing.T) {
	for _, path := range o11ygin.DefaultSkipPaths() {
		t.Run(path, func(t *testing.T) {
			env := newTestEnv(t)
			router := ginframework.New()
			router.Use(o11ygin.Middleware(testService, env.tracerProvider, env.meterProvider, propagation.TraceContext{},
				o11ygin.WithSkipPaths(),
			)...)
			router.GET(path, func(c *ginframework.Context) { c.Status(http.StatusOK) })
			router.GET(testRoute, func(c *ginframework.Context) { c.Status(http.StatusOK) })

			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			require.Equal(t, http.StatusOK, rec.Code)
			require.Empty(t, env.spanRecorder.Ended(), "path %s should produce no span", path)

			rec2 := httptest.NewRecorder()
			router.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, testPath, nil))
			require.Len(t, env.spanRecorder.Ended(), 1, "non-skipped path should still produce a span")
		})
	}
}

func TestWithSkipPaths_PrefixOpt(t *testing.T) {
	env := newTestEnv(t)
	router := ginframework.New()
	router.Use(o11ygin.Middleware(testService, env.tracerProvider, env.meterProvider, propagation.TraceContext{},
		o11ygin.WithSkipPaths(o11ygin.WithSkipPathPrefixes("/health/", "/internal/")),
	)...)
	router.GET("/health/probe", func(c *ginframework.Context) { c.Status(http.StatusOK) })
	router.GET("/internal/debug", func(c *ginframework.Context) { c.Status(http.StatusOK) })
	router.GET(testRoute, func(c *ginframework.Context) { c.Status(http.StatusOK) })

	for _, skipped := range []string{"/health/probe", "/internal/debug"} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, skipped, nil))
		require.Equal(t, http.StatusOK, rec.Code)
		require.Empty(t, env.spanRecorder.Ended(), "prefix-matched path %s should produce no span", skipped)
	}

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, testPath, nil))
	require.Len(t, env.spanRecorder.Ended(), 1, "non-prefix path should still produce a span")
}

func TestWithSkipPaths_ExactOnlyDoesNotMatchSubpaths(t *testing.T) {
	env := newTestEnv(t)
	router := ginframework.New()
	// No prefix opt — /healthcheck and /health/probe should NOT be skipped.
	router.Use(o11ygin.Middleware(testService, env.tracerProvider, env.meterProvider, propagation.TraceContext{},
		o11ygin.WithSkipPaths(),
	)...)
	router.GET("/healthcheck", func(c *ginframework.Context) { c.Status(http.StatusOK) })
	router.GET("/health/probe", func(c *ginframework.Context) { c.Status(http.StatusOK) })

	for i, path := range []string{"/healthcheck", "/health/probe"} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusOK, rec.Code)
		require.Len(t, env.spanRecorder.Ended(), i+1, "%s is not in exact list and should be traced", path)
	}
}

func TestMiddleware_OptionPassThroughs(t *testing.T) {
	env := newTestEnv(t, customMetricKey)
	router := ginframework.New()
	router.Use(o11ygin.Middleware(
		testService,
		env.tracerProvider,
		env.meterProvider,
		propagation.TraceContext{},
		o11ygin.WithSpanNameFormatter(func(c *ginframework.Context) string {
			return "custom " + c.FullPath()
		}),
		o11ygin.WithFilter(func(r *http.Request) bool {
			return r.URL.Path != "/skip"
		}),
		o11ygin.WithMetricAttributesFn(func(*http.Request) []attribute.KeyValue {
			return []attribute.KeyValue{customMetricKey.String("kept")}
		}),
	)...)
	router.GET(testRoute, func(c *ginframework.Context) {
		c.Status(http.StatusAccepted)
	})
	router.GET("/skip", func(c *ginframework.Context) {
		c.Status(http.StatusNoContent)
	})

	skipped := httptest.NewRecorder()
	router.ServeHTTP(skipped, httptest.NewRequest(http.MethodGet, "/skip", nil))
	require.Equal(t, http.StatusNoContent, skipped.Code)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, testPath, nil))
	result := env.finish(t, rec)

	require.Equal(t, http.StatusAccepted, result.statusCode)
	assert.Equal(t, "custom "+testRoute, result.span.Name())
	assertMetricStatusCodes(t, result.metrics, "202")
	assertMetricAttr(t, result.metrics, customMetricKey, "kept")
}

type testEnv struct {
	reader         *sdkmetric.ManualReader
	spanRecorder   *tracetest.SpanRecorder
	tracerProvider *sdktrace.TracerProvider
	meterProvider  *sdkmetric.MeterProvider
}

type requestResult struct {
	statusCode int
	span       sdktrace.ReadOnlySpan
	metrics    metricdata.ResourceMetrics
}

type typedError struct {
	message   string
	errorType string
}

func runCanonicalRequest(t *testing.T, recovery ginframework.HandlerFunc, handler ginframework.HandlerFunc) requestResult {
	t.Helper()
	env := newTestEnv(t)
	router := ginframework.New()
	router.Use(o11ygin.Middleware(testService, env.tracerProvider, env.meterProvider, propagation.TraceContext{})...)
	if recovery != nil {
		router.Use(recovery)
	}
	router.GET(testRoute, handler)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, testPath, nil))
	return env.finish(t, rec)
}

func newTestEnv(t *testing.T, extraMetricKeys ...attribute.Key) *testEnv {
	t.Helper()
	ginframework.SetMode(ginframework.TestMode)
	reader := sdkmetric.NewManualReader()
	metricKeys := append([]attribute.Key{
		semconv.HTTPRequestMethodKey,
		semconv.HTTPRouteKey,
		semconv.HTTPResponseStatusCodeKey,
	}, extraMetricKeys...)
	meterProvider := sdkmetric.NewMeterProvider(
		sdkmetric.WithReader(reader),
		sdkmetric.WithView(sdkmetric.NewView(
			sdkmetric.Instrument{Name: "http.server.request.duration"},
			sdkmetric.Stream{
				AttributeFilter: attribute.NewAllowKeysFilter(metricKeys...),
			},
		)),
	)
	spanRecorder := tracetest.NewSpanRecorder()
	tracerProvider := sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.AlwaysSample())), sdktrace.WithSpanProcessor(spanRecorder))
	return &testEnv{
		reader:         reader,
		spanRecorder:   spanRecorder,
		tracerProvider: tracerProvider,
		meterProvider:  meterProvider,
	}
}

func (env *testEnv) finish(t *testing.T, rec *httptest.ResponseRecorder) requestResult {
	t.Helper()
	spans := env.spanRecorder.Ended()
	require.Len(t, spans, 1)
	var metrics metricdata.ResourceMetrics
	require.NoError(t, env.reader.Collect(t.Context(), &metrics))
	return requestResult{
		statusCode: rec.Code,
		span:       spans[0],
		metrics:    metrics,
	}
}

func defaultRecovery() ginframework.HandlerFunc {
	return ginframework.RecoveryWithWriter(io.Discard)
}

func customRecovery(pushError bool, status int) ginframework.HandlerFunc {
	return func(c *ginframework.Context) {
		defer func() {
			recovered := recover()
			if recovered == nil {
				return
			}
			if pushError {
				c.Error(fmt.Errorf("panic: %v", recovered)) //nolint:errcheck
			}
			if status == http.StatusOK {
				c.JSON(http.StatusOK, ginframework.H{"fallback": true})
				return
			}
			c.AbortWithStatus(status)
		}()
		c.Next()
	}
}

func assertSpanShape(t *testing.T, span sdktrace.ReadOnlySpan, method, route string, statusCode int) {
	t.Helper()
	assertSpanAttr(t, span, semconv.HTTPRequestMethodKey, method)
	assertSpanAttr(t, span, semconv.HTTPRouteKey, route)
	assertSpanAttr(t, span, semconv.HTTPResponseStatusCodeKey, fmt.Sprintf("%d", statusCode))
}

func assertSpanStatus(t *testing.T, span sdktrace.ReadOnlySpan, code codes.Code, description string) {
	t.Helper()
	assert.Equal(t, code, span.Status().Code)
	assert.Equal(t, description, span.Status().Description)
}

func assertSpanAttr(t *testing.T, span sdktrace.ReadOnlySpan, key attribute.Key, want string) {
	t.Helper()
	for _, attr := range span.Attributes() {
		if attr.Key == key {
			assert.Equal(t, want, attr.Value.String())
			return
		}
	}
	t.Fatalf("missing span attribute %s", key)
}

func assertSpanAttrMissing(t *testing.T, span sdktrace.ReadOnlySpan, key attribute.Key) {
	t.Helper()
	for _, attr := range span.Attributes() {
		if attr.Key == key {
			t.Fatalf("unexpected span attribute %s=%s", key, attr.Value.String())
		}
	}
}

// assertTypedErrorEvents checks the events the canonical Middleware chain
// leaves on the server span for want, in c.Errors order: exactly one exception
// event per error, each carrying its message and gin.error.type, and no other
// event. Counting every event, not only the typed ones, is what catches a
// second exception for the same error — the one otelgin v0.68.0 recorded, and
// would again if an upgrade brought its RecordError back.
func assertTypedErrorEvents(t *testing.T, span sdktrace.ReadOnlySpan, want ...typedError) {
	t.Helper()
	var got []typedError
	for _, event := range span.Events() {
		require.Equal(t, semconv.ExceptionEventName, event.Name, "unexpected span event")
		errorType, ok := eventAttribute(event, "gin.error.type")
		require.True(t, ok, "exception event missing gin.error.type: recorded by otelgin, not the chain")
		message, ok := eventAttribute(event, semconv.ExceptionMessageKey)
		require.True(t, ok, "exception event missing exception.message")
		got = append(got, typedError{message: message, errorType: errorType})
	}
	assert.Equal(t, want, got)
}

func eventAttribute(event sdktrace.Event, key attribute.Key) (string, bool) {
	for _, attr := range event.Attributes {
		if attr.Key == key {
			return attr.Value.String(), true
		}
	}
	return "", false
}

func assertMetricStatusCodes(t *testing.T, rm metricdata.ResourceMetrics, want ...string) {
	t.Helper()
	var got []string
	for _, scope := range rm.ScopeMetrics {
		for _, metric := range scope.Metrics {
			if metric.Name != "http.server.request.duration" {
				continue
			}
			histogram, ok := metric.Data.(metricdata.Histogram[float64])
			require.True(t, ok)
			for _, point := range histogram.DataPoints {
				value, ok := point.Attributes.Value(semconv.HTTPResponseStatusCodeKey)
				if ok {
					got = append(got, value.String())
				}
			}
		}
	}
	assert.ElementsMatch(t, want, got)
}

// assertMetricAttrMissing checks no http.server.request.duration data point
// carries key, and that there is at least one data point to check.
func assertMetricAttrMissing(t *testing.T, rm metricdata.ResourceMetrics, key attribute.Key) {
	t.Helper()
	points := 0
	for _, scope := range rm.ScopeMetrics {
		for _, metric := range scope.Metrics {
			if metric.Name != "http.server.request.duration" {
				continue
			}
			histogram, ok := metric.Data.(metricdata.Histogram[float64])
			require.True(t, ok)
			for _, point := range histogram.DataPoints {
				points++
				_, found := point.Attributes.Value(key)
				assert.False(t, found, "unexpected metric attribute %s", key)
			}
		}
	}
	require.NotZero(t, points, "no http.server.request.duration data point")
}

func assertMetricAttr(t *testing.T, rm metricdata.ResourceMetrics, key attribute.Key, want string) {
	t.Helper()
	for _, scope := range rm.ScopeMetrics {
		for _, metric := range scope.Metrics {
			if metric.Name != "http.server.request.duration" {
				continue
			}
			histogram, ok := metric.Data.(metricdata.Histogram[float64])
			require.True(t, ok)
			for _, point := range histogram.DataPoints {
				value, ok := point.Attributes.Value(key)
				if ok {
					assert.Equal(t, want, value.String())
					return
				}
			}
		}
	}
	t.Fatalf("missing metric attribute %s", key)
}

// assertBodySizeMetricsAttr checks that both of otelgin's body-size histograms
// carry key with the value want on every data point. The test env installs no
// view on them, so this is otelgin's own output, before the SDK's default
// views (TestInitMeter_BodySizeViewsDropOnlyErrorType) apply.
func assertBodySizeMetricsAttr(t *testing.T, rm metricdata.ResourceMetrics, key attribute.Key, want string) {
	t.Helper()
	seen := map[string]int{}
	for _, scope := range rm.ScopeMetrics {
		for _, metric := range scope.Metrics {
			if metric.Name != "http.server.request.body.size" && metric.Name != "http.server.response.body.size" {
				continue
			}
			histogram, ok := metric.Data.(metricdata.Histogram[int64])
			require.True(t, ok, "%s is not an int64 histogram", metric.Name)
			for _, point := range histogram.DataPoints {
				seen[metric.Name]++
				value, ok := point.Attributes.Value(key)
				if assert.True(t, ok, "%s has no %s", metric.Name, key) {
					assert.Equal(t, want, value.String(), metric.Name)
				}
			}
		}
	}
	assert.NotZero(t, seen["http.server.request.body.size"], "no http.server.request.body.size data point")
	assert.NotZero(t, seen["http.server.response.body.size"], "no http.server.response.body.size data point")
}
