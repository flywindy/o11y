// Package main demonstrates a JetStream pull consumer instrumented with the o11y SDK.
// The subscriber uses a durable consumer with Consume (push-style pull), which keeps
// the goroutine alive and processes messages as they arrive.
// Run together with examples/jetstream/publisher to see end-to-end trace correlation.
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
	streamName   = "EVENTS"
	subject      = "events.created"
	consumerName = "events-processor"
	natsURL      = nats.DefaultURL
)

func metricsAddr(ctx context.Context) string {
	_ = ctx
	if v := os.Getenv("METRICS_ADDR"); v != "" {
		return v
	}
	return ":2115"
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
		o11y.WithServiceName("jetstream-subscriber"),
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
			obs.Logger.ErrorContext(ctx, "JetStream subscriber example failed", slog.Any("error", err))
		}
	}()

	logger := obs.Logger

	// 2. Connect to NATS with trace instrumentation wired from the SDK.
	conn, err := o11ynats.Connect(ctx, natsURL, obs.TracerProvider(), obs.Propagator)
	if err != nil {
		return fmt.Errorf("connect to NATS: %w", err)
	}
	defer conn.Drain() //nolint:errcheck

	// 3. Obtain a tracing-aware JetStream interface.
	js, err := conn.JetStream()
	if err != nil {
		return fmt.Errorf("create JetStream context: %w", err)
	}

	// 4. Look up the stream. The publisher is responsible for stream creation;
	//    the subscriber only needs a reference to it.
	stream, err := js.Stream(ctx, streamName)
	if err != nil {
		return fmt.Errorf("look up stream %q (start the publisher first): %w", streamName, err)
	}

	// 5. Create or update a durable consumer. Using CreateOrUpdateConsumer makes
	//    the subscriber idempotent: restarting the process resumes from where it
	//    left off rather than reprocessing already-acknowledged messages.
	consumer, err := stream.CreateOrUpdateConsumer(ctx, jetstream.ConsumerConfig{
		Durable:       consumerName,
		FilterSubject: subject,
		AckPolicy:     jetstream.AckExplicitPolicy,
	})
	if err != nil {
		return fmt.Errorf("create consumer %q: %w", consumerName, err)
	}

	tracer := obs.Tracer("jetstream-subscriber")

	// 6. Consume messages. The o11y wrapper extracts the publisher's trace
	//    context from each message's headers and delivers it as the handler's
	//    ctx (linked to a new consumer span); m is the native jetstream.Msg, so
	//    Subject / Data / Metadata / Ack are available directly.
	cc, err := consumer.Consume(ctx, func(msgCtx context.Context, m jetstream.Msg) {
		msgCtx, span := tracer.Start(msgCtx, "process-event")
		defer span.End()

		logAttrs := []any{
			slog.String("subject", m.Subject()),
			slog.String("payload", string(m.Data())),
		}
		if meta, err := m.Metadata(); err == nil {
			logAttrs = append(logAttrs,
				slog.String("stream", meta.Stream),
				slog.Uint64("sequence", meta.Sequence.Stream),
			)
		}
		logger.InfoContext(msgCtx, "JetStream event received", logAttrs...)

		// Acknowledge the message so JetStream does not redeliver it.
		if err := m.Ack(); err != nil {
			logger.ErrorContext(msgCtx, "ack failed", slog.Any("error", err))
		}
	})
	if err != nil {
		return fmt.Errorf("consume: %w", err)
	}
	defer cc.Stop()

	logger.InfoContext(ctx, "subscriber ready",
		slog.String("stream", streamName),
		slog.String("consumer", consumerName),
	)

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.InfoContext(ctx, "shutting down subscriber")
	return nil
}
