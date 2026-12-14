// Package main demonstrates a NATS Core request/reply requester instrumented
// with the o11y SDK. It sends a request every requestRate inside its own root
// span and logs the reply.
// Run together with examples/nats-core/responder to verify the full round
// trip: replies sent by conn.Respond carry trace headers, and conn.Request
// (via otel-nats v0.6.0) records a bare "receive" span for the reply —
// parented under the responder's reply-send context and linked to it. The
// reply inbox is not in the span name (otel-nats v0.9.0 omits temporary,
// anonymous destinations); look for it on messaging.destination.name.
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
	subject        = "o11y.rpc.greet"
	natsURL        = nats.DefaultURL
	requestRate    = 3 * time.Second
	requestTimeout = 2 * time.Second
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

	// 1. Initialise the o11y SDK.
	obs, err := o11y.Init(ctx,
		o11y.WithServiceName("nats-core-requester"),
		o11y.WithServiceVersion("0.1.0"),
		o11y.WithEnvironment("development"),
		o11y.WithServiceNamespace("platform"),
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
			obs.Logger.ErrorContext(ctx, "NATS Core requester example failed", slog.Any("error", err))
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

	tracer := obs.Tracer("nats-core-requester")

	ticker := time.NewTicker(requestRate)
	defer ticker.Stop()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	for {
		select {
		case <-quit:
			logger.InfoContext(ctx, "shutting down requester")
			return nil

		case <-ticker.C:
			// Each request lives inside its own root span. conn.Request injects
			// the active trace context into the request headers and is recorded
			// as "request {subject}"; the upstream otel-nats layer then records
			// a bare "receive" span for the reply — parented under the
			// responder's reply-send context and linked to it, closing the
			// round trip in Tempo.
			reqCtx, span := tracer.Start(ctx, "send-request")

			reply, err := conn.Request(reqCtx, subject, []byte("o11y"), requestTimeout)
			if err != nil {
				logger.ErrorContext(reqCtx, "request failed", slog.Any("error", err))
			} else {
				logger.InfoContext(reqCtx, "reply received",
					slog.String("subject", subject),
					slog.String("reply", string(reply.Data)),
				)
			}

			span.End()
		}
	}
}
