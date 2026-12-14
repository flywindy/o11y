// Package main demonstrates a JetStream publisher instrumented with the o11y SDK.
// The publisher creates the stream if it does not exist, then publishes one
// message every 3 seconds with full OTel trace context injected into headers.
// Run together with examples/jetstream/subscriber to see end-to-end trace correlation.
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
	"github.com/nats-io/nats.go/jetstream"
)

const (
	streamName  = "EVENTS"
	subject     = "events.created"
	natsURL     = nats.DefaultURL
	publishRate = 3 * time.Second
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
		o11y.WithServiceName("jetstream-publisher"),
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
			obs.Logger.ErrorContext(ctx, "JetStream publisher example failed", slog.Any("error", err))
		}
	}()

	logger := obs.Logger

	// 2. Connect to NATS with trace instrumentation wired from the SDK.
	conn, err := o11ynats.Connect(ctx, natsURL, obs.TracerProvider(), obs.Propagator)
	if err != nil {
		return fmt.Errorf("connect to NATS: %w", err)
	}
	defer conn.Drain() //nolint:errcheck

	// 3. Obtain a tracing-aware JetStream interface. The JetStream layer
	//    inherits the TracerProvider and Propagator from conn.
	js, err := conn.JetStream()
	if err != nil {
		return fmt.Errorf("create JetStream context: %w", err)
	}

	// 4. Create or update the stream. CreateOrUpdateStream is idempotent, so
	//    it is safe to call on every startup without checking whether the
	//    stream already exists.
	_, err = js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:     streamName,
		Subjects: []string{subject},
	})
	if err != nil {
		return fmt.Errorf("create stream %q: %w", streamName, err)
	}

	logger.InfoContext(ctx, "stream ready",
		slog.String("stream", streamName),
		slog.String("subject", subject),
	)

	tracer := obs.Tracer("jetstream-publisher")

	ticker := time.NewTicker(publishRate)
	defer ticker.Stop()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	for {
		select {
		case <-quit:
			logger.InfoContext(ctx, "shutting down publisher")
			return nil

		case t := <-ticker.C:
			// Wrap each publish in its own root span so Grafana Tempo shows a
			// clean producer → broker → consumer trace across services.
			pubCtx, span := tracer.Start(ctx, "publish-event")

			payload := []byte("event at " + t.Format(time.RFC3339))

			// js.Publish injects the active span's trace context into the
			// JetStream message headers automatically.
			ack, err := js.Publish(pubCtx, subject, payload)
			if err != nil {
				logger.ErrorContext(pubCtx, "JetStream publish failed", slog.Any("error", err))
			} else {
				logger.InfoContext(pubCtx, "event published to JetStream",
					slog.String("subject", subject),
					slog.String("stream", ack.Stream),
					slog.Uint64("sequence", ack.Sequence),
					slog.String("payload", string(payload)),
				)
			}

			span.End()
		}
	}
}
