package observability

import (
	"context"
	"net/http"

	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/spf13/viper"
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

var (
	FsTracer    trace.Tracer
	ReadTracer  trace.Tracer
	WriteTracer trace.Tracer
)

var (
	LookupCounter         metric.Int64Counter
	LookupErrorsCounter   metric.Int64Counter
	ReadCounter           metric.Int64Counter
	ReadBytesCounter      metric.Int64Counter
	WriteCounter          metric.Int64Counter
	WriteBytesCounter     metric.Int64Counter
	CreateCounter         metric.Int64Counter
	MkdirCounter          metric.Int64Counter
	StorageOpsCounter     metric.Int64Counter
	StorageBytesCounter   metric.Int64Counter
	StorageErrorsCounter  metric.Int64Counter
	StorageLatencyHist    metric.Float64Histogram
	MetadataOpsCounter    metric.Int64Counter
	MetadataErrorsCounter metric.Int64Counter
	MetadataLatencyHist   metric.Float64Histogram
)

// Backend calls take microseconds to milliseconds. The SDK's default buckets
// start at 5, which in seconds puts every sample in the first bucket.
var latencyBuckets = metric.WithExplicitBucketBoundaries(
	5e-6, 10e-6, 25e-6, 50e-6, 100e-6, 250e-6, 500e-6,
	1e-3, 2.5e-3, 5e-3, 10e-3, 25e-3, 50e-3, 100e-3, 250e-3, 500e-3, 1, 2.5)

func InitTracing(ctx context.Context, version string) (func(context.Context) error, error) {
	viper.AutomaticEnv()
	viper.SetDefault("PETEFS_TRACING", true)
	viper.SetDefault("PETEFS_TRACE_STDOUT", false)
	viper.SetDefault("OTEL_EXPORTER_OTLP_ENDPOINT", "http://localhost:4318")

	if !viper.GetBool("PETEFS_TRACING") {
		FsLogger.Info().Msg("OpenTelemetry tracing disabled")
		noopTracer := otel.Tracer("noop")
		FsTracer = noopTracer
		ReadTracer = noopTracer
		WriteTracer = noopTracer
		return func(ctx context.Context) error { return nil }, nil
	}

	var exporter sdktrace.SpanExporter
	var err error

	if viper.GetBool("PETEFS_TRACE_STDOUT") {
		FsLogger.Info().Msg("Using stdout trace exporter")
		exporter, err = stdouttrace.New(stdouttrace.WithPrettyPrint())
	} else {
		endpoint := viper.GetString("OTEL_EXPORTER_OTLP_ENDPOINT")
		FsLogger.Info().
			Str("endpoint", endpoint).
			Msg("Using OTLP trace exporter for Jaeger")
		exporter, err = otlptracehttp.New(ctx,
			otlptracehttp.WithEndpoint("localhost:4318"),
			otlptracehttp.WithInsecure(),
		)
	}
	if err != nil {
		return nil, err
	}

	res, err := resource.Merge(
		resource.Default(),
		resource.NewWithAttributes("",
			semconv.ServiceName("petefs"),
			semconv.ServiceVersion(version),
		),
	)
	if err != nil {
		return nil, err
	}

	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
	)
	otel.SetTracerProvider(tp)

	FsTracer = tp.Tracer("petefs/fs")
	ReadTracer = tp.Tracer("petefs/read")
	WriteTracer = tp.Tracer("petefs/write")

	FsLogger.Info().Msg("OpenTelemetry tracing initialized")
	return tp.Shutdown, nil
}

func InitMetrics(ctx context.Context, version string) (func(context.Context) error, error) {
	viper.AutomaticEnv()
	viper.SetDefault("PETEFS_METRICS", true)
	viper.SetDefault("PETEFS_METRICS_PORT", "2223")

	if !viper.GetBool("PETEFS_METRICS") {
		FsLogger.Info().Msg("Prometheus metrics disabled")
		return func(ctx context.Context) error { return nil }, nil
	}

	exporter, err := prometheus.New()
	if err != nil {
		return nil, err
	}

	res, err := resource.Merge(
		resource.Default(),
		resource.NewWithAttributes("",
			semconv.ServiceName("petefs"),
			semconv.ServiceVersion(version),
		),
	)
	if err != nil {
		return nil, err
	}

	meterProvider := sdkmetric.NewMeterProvider(
		sdkmetric.WithResource(res),
		sdkmetric.WithReader(exporter),
	)
	otel.SetMeterProvider(meterProvider)
	meter := meterProvider.Meter("petefs")

	if LookupCounter, err = meter.Int64Counter("petefs.lookup.total",
		metric.WithDescription("Total number of file/directory lookups"),
		metric.WithUnit("{lookup}")); err != nil {
		return nil, err
	}
	if LookupErrorsCounter, err = meter.Int64Counter("petefs.lookup.errors",
		metric.WithDescription("Total number of failed lookups"),
		metric.WithUnit("{error}")); err != nil {
		return nil, err
	}
	if ReadCounter, err = meter.Int64Counter("petefs.read.total",
		metric.WithDescription("Total number of file reads"),
		metric.WithUnit("{read}")); err != nil {
		return nil, err
	}
	if ReadBytesCounter, err = meter.Int64Counter("petefs.read.bytes",
		metric.WithDescription("Total bytes read from files"),
		metric.WithUnit("By")); err != nil {
		return nil, err
	}
	if WriteCounter, err = meter.Int64Counter("petefs.write.total",
		metric.WithDescription("Total number of file writes"),
		metric.WithUnit("{write}")); err != nil {
		return nil, err
	}
	if WriteBytesCounter, err = meter.Int64Counter("petefs.write.bytes",
		metric.WithDescription("Total bytes written to files"),
		metric.WithUnit("By")); err != nil {
		return nil, err
	}
	if CreateCounter, err = meter.Int64Counter("petefs.create.total",
		metric.WithDescription("Total number of files created"),
		metric.WithUnit("{file}")); err != nil {
		return nil, err
	}
	if MkdirCounter, err = meter.Int64Counter("petefs.mkdir.total",
		metric.WithDescription("Total number of directories created"),
		metric.WithUnit("{directory}")); err != nil {
		return nil, err
	}
	if StorageOpsCounter, err = meter.Int64Counter("petefs.storage.operations",
		metric.WithDescription("Total storage backend operations"),
		metric.WithUnit("{operation}")); err != nil {
		return nil, err
	}
	if StorageBytesCounter, err = meter.Int64Counter("petefs.storage.bytes",
		metric.WithDescription("Total bytes read/written by storage backend"),
		metric.WithUnit("By")); err != nil {
		return nil, err
	}
	if StorageErrorsCounter, err = meter.Int64Counter("petefs.storage.errors",
		metric.WithDescription("Total storage backend errors"),
		metric.WithUnit("{error}")); err != nil {
		return nil, err
	}
	if StorageLatencyHist, err = meter.Float64Histogram("petefs.storage.latency",
		metric.WithDescription("Storage backend operation latency"),
		metric.WithUnit("s"), latencyBuckets); err != nil {
		return nil, err
	}
	if MetadataOpsCounter, err = meter.Int64Counter("petefs.metadata.operations",
		metric.WithDescription("Total metadata backend operations"),
		metric.WithUnit("{operation}")); err != nil {
		return nil, err
	}
	if MetadataErrorsCounter, err = meter.Int64Counter("petefs.metadata.errors",
		metric.WithDescription("Total metadata backend errors"),
		metric.WithUnit("{error}")); err != nil {
		return nil, err
	}
	if MetadataLatencyHist, err = meter.Float64Histogram("petefs.metadata.latency",
		metric.WithDescription("Metadata backend operation latency"),
		metric.WithUnit("s"), latencyBuckets); err != nil {
		return nil, err
	}

	port := viper.GetString("PETEFS_METRICS_PORT")
	go func() {
		http.Handle("/metrics", promhttp.Handler())
		addr := ":" + port
		FsLogger.Info().Str("address", addr).Msg("Starting Prometheus metrics server")
		if err := http.ListenAndServe(addr, nil); err != nil {
			FsLogger.Error().Err(err).Msg("Failed to start metrics server")
		}
	}()

	return meterProvider.Shutdown, nil
}
