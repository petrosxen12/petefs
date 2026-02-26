package main

import (
	"context"
	"net/http"
	"os"

	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/exporters/prometheus"
	"go.opentelemetry.io/otel/exporters/stdout/stdouttrace"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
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

// Metrics for filesystem operations
var (
	lookupCounter         metric.Int64Counter
	lookupErrorsCounter   metric.Int64Counter
	readCounter           metric.Int64Counter
	readBytesCounter      metric.Int64Counter
	writeCounter          metric.Int64Counter
	writeBytesCounter     metric.Int64Counter
	createCounter         metric.Int64Counter
	mkdirCounter          metric.Int64Counter
	storageOpsCounter     metric.Int64Counter
	storageBytesCounter   metric.Int64Counter
	storageErrorsCounter  metric.Int64Counter
	storageLatencyHist    metric.Float64Histogram
	metadataOpsCounter    metric.Int64Counter
	metadataErrorsCounter metric.Int64Counter
	metadataLatencyHist   metric.Float64Histogram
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

// initMetrics sets up Prometheus metrics exporter.
// Metrics will be exposed on http://localhost:2223/metrics
//
// Environment variables:
//
//	PETEFS_METRICS=false - Disable metrics completely
//	PETEFS_METRICS_PORT  - Override metrics port (default: 2223)
func initMetrics(ctx context.Context) (func(context.Context) error, error) {
	// Check if metrics are disabled
	if os.Getenv("PETEFS_METRICS") == "false" {
		fsLogger.Info().Msg("Prometheus metrics disabled")
		return func(ctx context.Context) error { return nil }, nil
	}

	// Create Prometheus exporter
	exporter, err := prometheus.New()
	if err != nil {
		return nil, err
	}

	// Create resource with service information
	res, err := resource.Merge(
		resource.Default(),
		resource.NewWithAttributes(
			"",
			semconv.ServiceName("petefs"),
			semconv.ServiceVersion("0.1.0"),
		),
	)
	if err != nil {
		return nil, err
	}

	// Create meter provider
	meterProvider := sdkmetric.NewMeterProvider(
		sdkmetric.WithResource(res),
		sdkmetric.WithReader(exporter),
	)

	// Set global meter provider
	otel.SetMeterProvider(meterProvider)

	// Create meter
	meter := meterProvider.Meter("petefs")

	// Create metrics
	lookupCounter, err = meter.Int64Counter(
		"petefs.lookup.total",
		metric.WithDescription("Total number of file/directory lookups"),
		metric.WithUnit("{lookup}"),
	)
	if err != nil {
		return nil, err
	}

	lookupErrorsCounter, err = meter.Int64Counter(
		"petefs.lookup.errors",
		metric.WithDescription("Total number of failed lookups"),
		metric.WithUnit("{error}"),
	)
	if err != nil {
		return nil, err
	}

	readCounter, err = meter.Int64Counter(
		"petefs.read.total",
		metric.WithDescription("Total number of file reads"),
		metric.WithUnit("{read}"),
	)
	if err != nil {
		return nil, err
	}

	readBytesCounter, err = meter.Int64Counter(
		"petefs.read.bytes",
		metric.WithDescription("Total bytes read from files"),
		metric.WithUnit("By"),
	)
	if err != nil {
		return nil, err
	}

	writeCounter, err = meter.Int64Counter(
		"petefs.write.total",
		metric.WithDescription("Total number of file writes"),
		metric.WithUnit("{write}"),
	)
	if err != nil {
		return nil, err
	}

	writeBytesCounter, err = meter.Int64Counter(
		"petefs.write.bytes",
		metric.WithDescription("Total bytes written to files"),
		metric.WithUnit("By"),
	)
	if err != nil {
		return nil, err
	}

	createCounter, err = meter.Int64Counter(
		"petefs.create.total",
		metric.WithDescription("Total number of files created"),
		metric.WithUnit("{file}"),
	)
	if err != nil {
		return nil, err
	}

	mkdirCounter, err = meter.Int64Counter(
		"petefs.mkdir.total",
		metric.WithDescription("Total number of directories created"),
		metric.WithUnit("{directory}"),
	)
	if err != nil {
		return nil, err
	}

	storageOpsCounter, err = meter.Int64Counter(
		"petefs.storage.operations",
		metric.WithDescription("Total storage backend operations"),
		metric.WithUnit("{operation}"),
	)
	if err != nil {
		return nil, err
	}

	storageBytesCounter, err = meter.Int64Counter(
		"petefs.storage.bytes",
		metric.WithDescription("Total bytes read/written by storage backend"),
		metric.WithUnit("By"),
	)
	if err != nil {
		return nil, err
	}

	storageErrorsCounter, err = meter.Int64Counter(
		"petefs.storage.errors",
		metric.WithDescription("Total storage backend errors"),
		metric.WithUnit("{error}"),
	)
	if err != nil {
		return nil, err
	}

	storageLatencyHist, err = meter.Float64Histogram(
		"petefs.storage.latency",
		metric.WithDescription("Storage backend operation latency"),
		metric.WithUnit("s"),
	)
	if err != nil {
		return nil, err
	}

	metadataOpsCounter, err = meter.Int64Counter(
		"petefs.metadata.operations",
		metric.WithDescription("Total metadata backend operations"),
		metric.WithUnit("{operation}"),
	)
	if err != nil {
		return nil, err
	}

	metadataErrorsCounter, err = meter.Int64Counter(
		"petefs.metadata.errors",
		metric.WithDescription("Total metadata backend errors"),
		metric.WithUnit("{error}"),
	)
	if err != nil {
		return nil, err
	}

	metadataLatencyHist, err = meter.Float64Histogram(
		"petefs.metadata.latency",
		metric.WithDescription("Metadata backend operation latency"),
		metric.WithUnit("s"),
	)
	if err != nil {
		return nil, err
	}

	// Start HTTP server for Prometheus metrics
	port := os.Getenv("PETEFS_METRICS_PORT")
	if port == "" {
		port = "2223"
	}

	go func() {
		http.Handle("/metrics", promhttp.Handler())
		addr := ":" + port
		fsLogger.Info().
			Str("address", addr).
			Msg("Starting Prometheus metrics server")
		if err := http.ListenAndServe(addr, nil); err != nil {
			fsLogger.Error().Err(err).Msg("Failed to start metrics server")
		}
	}()

	// Return shutdown function
	return meterProvider.Shutdown, nil
}
