package main

import (
	"context"
	"os"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/exporters/stdout/stdouttrace"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.27.0"
	"go.opentelemetry.io/otel/trace"
)

// Tracers for different components
var (
	fsTracer    trace.Tracer
	readTracer  trace.Tracer
	writeTracer trace.Tracer
)

// initTracing sets up OpenTelemetry tracing with OTLP exporter for Jaeger.
// Jaeger must be running and accepting OTLP on http://localhost:4318
//
// Environment variables:
//
//	PETEFS_TRACING=false        - Disable tracing completely
//	PETEFS_TRACE_STDOUT=true    - Use stdout exporter instead of Jaeger (for debugging)
//	OTEL_EXPORTER_OTLP_ENDPOINT - Override Jaeger endpoint (default: http://localhost:4318)
func initTracing(ctx context.Context) (func(context.Context) error, error) {
	// Check if tracing is disabled
	if os.Getenv("PETEFS_TRACING") == "false" {
		fsLogger.Info().Msg("OpenTelemetry tracing disabled")
		// Create no-op tracers
		noopTracer := otel.Tracer("noop")
		fsTracer = noopTracer
		readTracer = noopTracer
		writeTracer = noopTracer
		return func(ctx context.Context) error { return nil }, nil
	}

	// Choose exporter based on environment
	var exporter sdktrace.SpanExporter
	var err error

	if os.Getenv("PETEFS_TRACE_STDOUT") == "true" {
		// Stdout exporter for debugging
		fsLogger.Info().Msg("Using stdout trace exporter")
		exporter, err = stdouttrace.New(stdouttrace.WithPrettyPrint())
	} else {
		// OTLP exporter for Jaeger (default)
		// Jaeger natively supports OTLP on port 4318
		endpoint := os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
		if endpoint == "" {
			endpoint = "http://localhost:4318"
		}

		fsLogger.Info().
			Str("endpoint", endpoint).
			Msg("Using OTLP trace exporter for Jaeger")

		exporter, err = otlptracehttp.New(ctx,
			otlptracehttp.WithEndpoint("localhost:4318"),
			otlptracehttp.WithInsecure(), // Use HTTP, not HTTPS
		)
	}

	if err != nil {
		return nil, err
	}

	// Create resource with service information
	res, err := resource.Merge(
		resource.Default(),
		resource.NewWithAttributes(
			"", // Empty schema URL to avoid conflicts
			semconv.ServiceName("petefs"),
			semconv.ServiceVersion("0.1.0"),
		),
	)
	if err != nil {
		return nil, err
	}

	// Create tracer provider with batch span processor
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(res),
		// Sample all traces in development
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
	)

	// Set global tracer provider
	otel.SetTracerProvider(tp)

	// Create component-specific tracers
	fsTracer = tp.Tracer("petefs/fs")
	readTracer = tp.Tracer("petefs/read")
	writeTracer = tp.Tracer("petefs/write")

	fsLogger.Info().Msg("OpenTelemetry tracing initialized")

	// Return shutdown function
	return tp.Shutdown, nil
}
