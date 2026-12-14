// Package main demonstrates metrics with the o11y SDK using OTLP push.
//
// The example starts an HTTP server wrapped with the o11yhttp facade, then
// generates periodic synthetic traffic. Metrics flow:
//
//	App ──OTLP/HTTP──► OTel Collector ──prometheusremotewrite──► Prometheus ──► Grafana
//
// WithMetricsOTLPEndpoint reuses the same port-4318 path already used for
// traces and logs, so no extra port-forward is needed when running with kind.
//
// Prerequisites (kind cluster must be running):
//
//	# kind-config.yaml already maps localhost:4318 → OTel Collector via NodePort
//	go run examples/metrics/main.go
//
// In Grafana (http://localhost:3000): Explore → Prometheus →
// query http_server_request_duration_seconds_bucket.
// Click an exemplar dot to jump to the linked trace in Tempo.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/flywindy/o11y"
	o11yhttp "github.com/flywindy/o11y/http"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
)

// main only sets the exit status. run has already logged any failure through
// the SDK logger before Shutdown flushed it; a log written here, after
// Shutdown, would reach stderr but never OTLP.
func main() {
	if err := run(); err != nil {
		os.Exit(1)
	}
}

func run() (err error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	obs, err := o11y.Init(ctx,
		o11y.WithServiceName("metrics-example"),
		o11y.WithServiceVersion("0.1.0"),
		o11y.WithEnvironment("development"),
		o11y.WithServiceNamespace("platform"),
		// Traces and logs go to OTEL_EXPORTER_OTLP_ENDPOINT when it is set, else to
		// http://localhost:4318; WithOTLPEndpoint would override both. Metrics
		// go only where WithMetricsOTLPEndpoint below says.
		// Push metrics via OTLP instead of exposing a Prometheus scrape endpoint.
		// The OTel Collector forwards them to Prometheus via remote write.
		o11y.WithMetricsOTLPEndpoint("http://localhost:4318"),
		o11y.WithLogLevel(slog.LevelInfo),
	)
	if err != nil {
		// No SDK yet, so nothing needs flushing: the default logger is the
		// only place this can go.
		slog.ErrorContext(ctx, "failed to initialize o11y SDK", slog.Any("error", err))
		return err
	}
	defer func() {
		shutdownCtx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		if err := obs.Shutdown(shutdownCtx); err != nil {
			obs.Logger.ErrorContext(shutdownCtx, "SDK shutdown error", slog.Any("error", err))
		}
	}()
	// Registered after the Shutdown defer, so it runs first: the failure is
	// logged while the SDK can still export it.
	defer func() {
		if err != nil {
			obs.Logger.ErrorContext(ctx, "metrics example failed", slog.Any("error", err))
		}
	}()

	// Build an HTTP handler wrapped with the o11y otelhttp facade.
	// The facade emits http_server_request_duration_seconds histogram with
	// service_namespace, service_name, service_version, and
	// deployment_environment_name as constant labels on every series.
	mux := http.NewServeMux()
	mux.HandleFunc("/api/fast", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("/api/slow", func(w http.ResponseWriter, r *http.Request) {
		// Simulate variable latency so the histogram has interesting shape.
		time.Sleep(time.Duration(50+rand.IntN(200)) * time.Millisecond) // #nosec G404 -- simulated latency, not a secret
		_, _ = fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("/api/error", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = fmt.Fprintln(w, "error")
	})

	tracer := obs.Tracer("metrics-example")

	// Application instruments come from obs.Meter, not the OTel global. This
	// example pushes them over OTLP under the names written here; the name that
	// reaches Prometheus depends on the Collector's translation. On the SDK's
	// own Prometheus pull path they would be example_synthetic_requests_total
	// and example_synthetic_round_trip_duration_seconds; see "Custom metrics"
	// in docs/guide.md.
	meter := obs.Meter("metrics-example")
	sent, err := meter.Int64Counter("example.synthetic.requests",
		metric.WithDescription("Synthetic requests that got a response."),
		metric.WithUnit("{request}"),
	)
	if err != nil {
		return fmt.Errorf("create request counter: %w", err)
	}
	// A histogram the SDK has no view for gets the OTel default boundaries
	// (0 … 10000), which suit milliseconds: in seconds, every value below 5s
	// would land in one bucket. Advise seconds-shaped boundaries instead.
	roundTrip, err := meter.Float64Histogram("example.synthetic.round_trip.duration",
		metric.WithDescription("Round trip of a synthetic request, as the client sees it."),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(o11y.DefaultLatencyBuckets()...),
	)
	if err != nil {
		return fmt.Errorf("create round-trip histogram: %w", err)
	}

	handler := o11yhttp.NewServerHandler(
		mux,
		obs.TracerProvider(),
		obs.MeterProvider(),
		obs.Propagator,
		o11yhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string {
			return r.Method + " " + normalizeMetricsPath(r)
		}),
	)

	// Start the app server on localhost:8080; only this process and a local
	// curl call it.
	ln, err := net.Listen("tcp", "localhost:8080")
	if err != nil {
		return fmt.Errorf("listen on localhost:8080: %w", err)
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()

	obs.Logger.InfoContext(ctx, "servers started",
		slog.String("app", "http://localhost:8080"),
		slog.String("metrics_sink", "Grafana → Explore → Prometheus (via OTel Collector remote write)"),
	)

	// Generate synthetic traffic so metrics accumulate without manual curling.
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	paths := []string{"/api/fast", "/api/fast", "/api/slow", "/api/error"}

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	for {
		select {
		case <-quit:
			obs.Logger.InfoContext(ctx, "shutting down")
			shutdownCtx, c := context.WithTimeout(context.Background(), 5*time.Second)
			defer c()
			_ = srv.Shutdown(shutdownCtx)
			return nil

		case <-ticker.C:
			// Each synthetic request runs inside its own span so the histogram
			// bucket carries an exemplar with the matching traceId.
			reqCtx, span := tracer.Start(ctx, "synthetic-request")
			path := paths[rand.IntN(len(paths))] // #nosec G404 -- picks a synthetic request path, not a secret

			req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, "http://localhost:8080"+path, nil)
			if err != nil {
				obs.Logger.ErrorContext(reqCtx, "failed to create request", slog.Any("error", err))
				span.End()
				continue
			}

			obs.Propagator.Inject(reqCtx, propagation.HeaderCarrier(req.Header))
			start := time.Now()
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				obs.Logger.ErrorContext(reqCtx, "request failed", slog.Any("error", err))
			} else {
				// Only a completed round trip is a latency sample. Recording
				// with reqCtx, which holds the sampled span, attaches an
				// exemplar that links the bucket to this trace.
				roundTrip.Record(reqCtx, time.Since(start).Seconds())
				sent.Add(reqCtx, 1)
				_ = resp.Body.Close()
				obs.Logger.InfoContext(reqCtx, "request sent",
					slog.String("path", path),
					slog.Int("status", resp.StatusCode),
				)
			}
			span.End()
		}
	}
}

func normalizeMetricsPath(r *http.Request) string {
	path := strings.TrimRight(r.URL.Path, "/")
	if path == "" {
		return "/"
	}
	switch path {
	case "/api/fast", "/api/slow", "/api/error":
		return path
	default:
		return "/unknown"
	}
}
