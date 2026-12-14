// Package main demonstrates gin instrumentation with the o11y SDK using OTLP
// metrics push.
//
// Run with:
//
//	kubectl port-forward -n infra svc/otel-collector 4318:4318
//	go run examples/gin/main.go
//	curl http://localhost:8080/ok
//	curl http://localhost:8080/fail
//	curl http://localhost:8080/panic
//
// In Grafana: Explore -> Prometheus -> query
// http_server_request_duration_seconds_bucket.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/flywindy/o11y"
	o11ygin "github.com/flywindy/o11y/gin"
	"github.com/gin-gonic/gin"
)

// main only sets the exit status. run has already logged any failure through
// the SDK logger before Shutdown flushed it; a log written here, after
// Shutdown, would reach stderr but never OTLP.
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx); err != nil {
		os.Exit(1)
	}
}

func run(ctx context.Context) (err error) {
	obs, err := o11y.Init(ctx,
		o11y.WithServiceName("gin-example"),
		o11y.WithServiceVersion("0.1.0"),
		o11y.WithEnvironment("development"),
		o11y.WithServiceNamespace("platform"),
		// Traces and logs go to OTEL_EXPORTER_OTLP_ENDPOINT when it is set, else to
		// http://localhost:4318; WithOTLPEndpoint would override both. Metrics
		// go only where WithMetricsOTLPEndpoint below says.
		// Push metrics via OTLP instead of exposing only the local Prometheus
		// scrape endpoint. The OTel Collector forwards them to Prometheus via
		// remote write, matching examples/metrics.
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
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := obs.Shutdown(shutdownCtx); err != nil {
			obs.Logger.ErrorContext(shutdownCtx, "SDK shutdown error", slog.Any("error", err))
		}
	}()
	// Registered after the Shutdown defer, so it runs first: the failure is
	// logged while the SDK can still export it.
	defer func() {
		if err != nil {
			obs.Logger.ErrorContext(ctx, "gin example failed", slog.Any("error", err))
		}
	}()

	router := gin.New()
	router.Use(o11ygin.Middleware(
		"gin-example",
		obs.TracerProvider(),
		obs.MeterProvider(),
		obs.Propagator,
	)...)
	router.Use(gin.Recovery())

	router.GET("/ok", func(c *gin.Context) {
		obs.Logger.InfoContext(c.Request.Context(), "gin request succeeded")
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	router.GET("/fail", func(c *gin.Context) {
		err := errors.New("simulated gin failure")
		obs.Logger.ErrorContext(c.Request.Context(), "gin request failed", slog.Any("error", err))
		c.AbortWithError(http.StatusInternalServerError, err).SetType(gin.ErrorTypePublic) //nolint:errcheck
	})
	router.GET("/panic", func(*gin.Context) {
		panic("simulated panic")
	})

	server := &http.Server{
		Addr:              ":8080",
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
	}

	serveErr := make(chan error, 1)
	go func() {
		obs.Logger.InfoContext(ctx, "gin example listening", slog.String("addr", "http://localhost:8080"))
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()

	select {
	case <-ctx.Done():
	case err := <-serveErr:
		return fmt.Errorf("gin server: %w", err)
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		obs.Logger.ErrorContext(shutdownCtx, "gin server shutdown error", slog.Any("error", err))
	}
	return nil
}
