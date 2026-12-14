// Package main demonstrates a NATS Core subscriber instrumented with the o11y SDK.
// Run together with examples/nats-core/publisher to see distributed trace correlation.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/flywindy/o11y"
	o11ynats "github.com/flywindy/o11y/nats"
	"github.com/nats-io/nats.go"
)

const (
	subject = "o11y.events"
	natsURL = nats.DefaultURL
)

func metricsAddr(ctx context.Context) string {
	_ = ctx
	if v := os.Getenv("METRICS_ADDR"); v != "" {
		return v
	}
	return ":2113"
}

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

	// 1. Initialise the o11y SDK.
	obs, err := o11y.Init(ctx,
		o11y.WithServiceName("nats-core-subscriber"),
		o11y.WithServiceVersion("0.1.0"),
		o11y.WithEnvironment("development"),
		o11y.WithServiceNamespace("platform"),
		o11y.WithMetricsAddr(metricsAddr(ctx)),
	)
	if err != nil {
		// No SDK yet, so nothing needs flushing: the default logger is the
		// only place this can go.
		slog.ErrorContext(ctx, "failed to initialise o11y SDK", slog.Any("error", err))
		return err
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := obs.Shutdown(shutdownCtx); err != nil {
			slog.Error("SDK shutdown error", slog.Any("error", err))
		}
	}()
	// Registered after the Shutdown defer, so it runs first: the failure is
	// logged while the SDK can still export it.
	defer func() {
		if err != nil {
			obs.Logger.ErrorContext(ctx, "NATS Core subscriber example failed", slog.Any("error", err))
		}
	}()

	logger := obs.Logger

	// 2. Connect to NATS with trace instrumentation wired from the SDK.
	conn, err := o11ynats.Connect(ctx, natsURL, obs.TracerProvider(), obs.Propagator)
	if err != nil {
		return fmt.Errorf("connect to NATS: %w", err)
	}
	defer conn.Drain() //nolint:errcheck

	logger.InfoContext(ctx, "connected to NATS", slog.String("url", natsURL))

	tracer := obs.Tracer("nats-core-subscriber")

	// 3. Subscribe. The MsgHandler receives a ctx carrying a consumer span
	//    created by the otelnats layer. That consumer span holds a span link to
	//    the publisher's trace, enabling cross-service correlation in Tempo.
	//    Any span started from ctx is a child of the consumer span, and any
	//    slog call with ctx will include the correct traceId and spanId.
	_, err = conn.Subscribe(ctx, subject, func(msgCtx context.Context, msg *nats.Msg) {
		msgCtx, span := tracer.Start(msgCtx, "process-event")
		defer span.End()

		logger.InfoContext(msgCtx, "event received",
			slog.String("subject", msg.Subject),
			slog.String("payload", string(msg.Data)),
		)

		// This is a fire-and-forget subscriber, so it does not reply. To reply
		// while preserving trace context, use conn.Respond(ctx, msg, data) (see
		// examples/nats-core/responder) instead of msg.Respond, which routes
		// through the raw NATS connection and drops trace headers.
	})
	if err != nil {
		return fmt.Errorf("subscribe: %w", err)
	}

	logger.InfoContext(ctx, "subscriber ready", slog.String("subject", subject))

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.InfoContext(ctx, "shutting down subscriber")
	return nil
}
