// Package main is the backend subscriber for the nats-ws-browser example.
// It receives NATS Core messages published by the browser frontend,
// processes them within a child span linked to the browser's trace,
// and publishes a reply so the browser can see the full round-trip in Tempo.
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
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.39.0"
	"go.opentelemetry.io/otel/trace"
)

const (
	pubSubject = "demo.frontend.events"
	repSubject = "demo.frontend.replies"
	natsURL    = nats.DefaultURL
)

// metricsAddr returns the Prometheus scrape address, overridable via METRICS_ADDR.
func metricsAddr(ctx context.Context) string {
	_ = ctx
	if v := os.Getenv("METRICS_ADDR"); v != "" {
		return v
	}
	return ":2114"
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

	obs, err := o11y.Init(ctx,
		o11y.WithServiceName("nats-ws-browser-backend"),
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
			slog.ErrorContext(shutdownCtx, "SDK shutdown error", slog.Any("error", err))
		}
	}()
	// Registered after the Shutdown defer, so it runs first: the failure is
	// logged while the SDK can still export it.
	defer func() {
		if err != nil {
			obs.Logger.ErrorContext(ctx, "nats-ws-browser backend example failed", slog.Any("error", err))
		}
	}()

	logger := obs.Logger
	tracer := obs.Tracer("nats-ws-browser-backend")

	conn, err := o11ynats.Connect(ctx, natsURL, obs.TracerProvider(), obs.Propagator)
	if err != nil {
		return fmt.Errorf("connect to NATS: %w", err)
	}
	defer conn.Drain() //nolint:errcheck

	logger.InfoContext(ctx, "connected to NATS", slog.String("url", natsURL))

	_, err = conn.NatsConn().Subscribe(pubSubject, func(msg *nats.Msg) {
		// The SDK's NATS wrapper follows OTel messaging semantics and correlates
		// consumer spans with links. This browser round-trip demo wants a single
		// Tempo trace tree, so it extracts the browser traceparent directly and
		// starts the backend work as a child span.
		msgCtx := o11ynats.Extract(context.Background(), obs.Propagator, msg)
		msgCtx, span := tracer.Start(msgCtx, "process-frontend-event")
		defer span.End()

		payload := string(msg.Data)
		logger.InfoContext(msgCtx, "received from browser",
			slog.String("subject", msg.Subject),
			slog.String("payload", payload),
		)

		// Reply with explicit header injection so this demo does not depend on
		// otel-nats env flags such as OTEL_NATS_TRACING_ENABLED.
		reply := "backend processed: " + payload
		// Named "publish {destination}" to match the shape the SDK's own NATS
		// spans use (semconv v1.39.0 "{messaging.operation.name} {destination}",
		// which otel-nats v0.9.0 adopted), so a hand-instrumented reply and a
		// wrapper-instrumented one read the same way in Tempo.
		replyCtx, replySpan := tracer.Start(msgCtx, "publish "+repSubject,
			trace.WithSpanKind(trace.SpanKindProducer),
			trace.WithAttributes(
				semconv.MessagingSystemKey.String("nats"),
				semconv.MessagingDestinationNameKey.String(repSubject),
				semconv.MessagingOperationTypeSend,
				semconv.MessagingOperationNameKey.String("publish"),
			),
		)
		defer replySpan.End()

		replyMsg := &nats.Msg{
			Subject: repSubject,
			Data:    []byte(reply),
			Header:  nats.Header{},
		}
		o11ynats.Inject(replyCtx, obs.Propagator, replyMsg)

		if err := conn.NatsConn().PublishMsg(replyMsg); err != nil {
			replySpan.RecordError(err)
			replySpan.SetStatus(codes.Error, err.Error())
			logger.ErrorContext(msgCtx, "reply failed", slog.Any("error", err))
		}
	})
	if err != nil {
		return fmt.Errorf("subscribe: %w", err)
	}

	logger.InfoContext(ctx, "backend subscriber ready",
		slog.String("listening", pubSubject),
		slog.String("replying", repSubject),
	)

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.InfoContext(ctx, "shutting down backend subscriber")
	return nil
}
