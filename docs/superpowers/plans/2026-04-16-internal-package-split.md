# Internal Package Split Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Extract `storage`, `metadata`, and `observability` into `internal/` packages, leaving `src/` as the readable FUSE core and CLI entry point.

**Architecture:** Three new `internal/` packages are created in dependency order — `observability` first (no internal deps), then `storage` and `metadata` (both import `observability`). The `main` package gains a new `tree.go` file to house tree-building logic that previously lived in `metadata_postgres.go` and depended on `*Node`. The `MetadataStore.LoadTree` interface changes to return `(rootID uint64, nodes []RawNode, err error)` to eliminate the import cycle.

**Tech Stack:** Go 1.25, `bazil.org/fuse`, `github.com/jackc/pgx/v5`, `go.opentelemetry.io/otel`, `github.com/prometheus/client_golang`, `github.com/rs/zerolog`, `github.com/spf13/viper`

---

## File Map

**Create:**
- `src/internal/observability/logger.go` — exported loggers + `InitLogger()`
- `src/internal/observability/otel.go` — exported tracers, metric vars, `InitTracing()`, `InitMetrics()`
- `src/internal/storage/storage.go` — `Storage` interface, `DiskStorage`, `BlobKeyForInode`, exported `BackendDisk`
- `src/internal/metadata/metadata.go` — `RawNode`, `MetadataStore` interface (new `LoadTree` sig), `MemoryMetadataStore`, `NewMetadataStore`
- `src/internal/metadata/metadata_postgres.go` — `PostgresMetadataStore` with new `LoadTree`, `buildRawNodes`
- `src/internal/metadata/metadata_test.go` — migrated + updated config/memory tests
- `src/internal/metadata/metadata_postgres_test.go` — migrated + rewritten `buildRawNodes` tests, keeps error classification tests
- `src/tree.go` — `buildNodeTree()`, `wireNodeTree()`, `syncInodeCounter()`
- `src/tree_test.go` — tests for `wireNodeTree` and `syncInodeCounter`

**Modify:**
- `src/cmd.go` — use `observability.Init*()`, pass `version`
- `src/config.go` — replace `MetadataBackendMemory` const with string literal `"memory"`
- `src/fs.go` — field types → `storage.Storage`, `metadata.MetadataStore`; remove `blobKeyForInode`; update error sentinels and backend constant references
- `src/main.go` — use internal packages; call new `buildNodeTree` instead of `LoadTree(ctx, f)`
- `src/read.go` — all metric/tracer vars → `observability.*`
- `src/write.go` — all metric/tracer/logger vars → `observability.*`; storage const and key func → `storage.*`
- `src/write_integration_test.go` — update observability tracer assignments and `NewDiskStorage`/`PathFor` calls

**Delete:**
- `src/logger.go`
- `src/otel.go`
- `src/storage.go`
- `src/metadata.go`
- `src/metadata_postgres.go`
- `src/metadata_test.go`
- `src/metadata_postgres_test.go`

---

## Task 1: Create `internal/observability` package

**Files:**
- Create: `src/internal/observability/logger.go`
- Create: `src/internal/observability/otel.go`

- [ ] **Step 1: Create the directory**

```bash
mkdir -p src/internal/observability
```

- [ ] **Step 2: Write `src/internal/observability/logger.go`**

```go
package observability

import (
	"os"
	"strings"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/spf13/viper"
)

var (
	FsLogger    zerolog.Logger
	ReadLogger  zerolog.Logger
	WriteLogger zerolog.Logger
)

func InitLogger() {
	viper.AutomaticEnv()
	viper.SetDefault("PETEFS_LOG_LEVEL", "info")

	output := zerolog.ConsoleWriter{
		Out:        os.Stderr,
		TimeFormat: "15:04:05",
		NoColor:    false,
	}

	logLevel := strings.ToLower(viper.GetString("PETEFS_LOG_LEVEL"))
	var level zerolog.Level
	switch logLevel {
	case "debug":
		level = zerolog.DebugLevel
	case "info":
		level = zerolog.InfoLevel
	case "warn", "warning":
		level = zerolog.WarnLevel
	case "error":
		level = zerolog.ErrorLevel
	case "silent", "none":
		level = zerolog.Disabled
	default:
		level = zerolog.InfoLevel
	}

	baseLogger := zerolog.New(output).
		Level(level).
		With().
		Timestamp().
		Logger()

	FsLogger = baseLogger.With().Str("component", "fs").Logger()
	ReadLogger = baseLogger.With().Str("component", "read").Logger()
	WriteLogger = baseLogger.With().Str("component", "write").Logger()

	log.Logger = baseLogger

	FsLogger.Info().
		Str("level", level.String()).
		Msg("Logger initialized")
}
```

- [ ] **Step 3: Write `src/internal/observability/otel.go`**

```go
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
		metric.WithUnit("s")); err != nil {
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
		metric.WithUnit("s")); err != nil {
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
```

- [ ] **Step 4: Verify the new package compiles in isolation**

```bash
cd /path/to/pete_fs && go build src/internal/observability/...
```
Expected: no errors.

- [ ] **Step 5: Commit**

```bash
git add src/internal/observability/
git commit -m "feat: add internal/observability package with exported loggers, tracers, and metrics"
```

---

## Task 2: Update main package — observability references

**Files:**
- Modify: `src/cmd.go`
- Modify: `src/fs.go`
- Modify: `src/read.go`
- Modify: `src/write.go`
- Modify: `src/main.go`
- Delete: `src/logger.go`, `src/otel.go`

- [ ] **Step 1: Replace `src/cmd.go`**

```go
package main

import (
	"os"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"src/internal/observability"
)

var rootCmd = &cobra.Command{
	Use:   "petefs [mountpoint]",
	Short: "PeteFS - a FUSE filesystem with extension-based organization",
	Long: `PeteFS is a FUSE filesystem that automatically organizes files
by their extension. It supports in-memory and PostgreSQL metadata backends,
disk-backed blob storage, and full observability via OpenTelemetry.`,
	Args:    cobra.ExactArgs(1),
	Version: VersionString(),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()

		observability.InitLogger()

		tracingShutdown, err := observability.InitTracing(ctx, version)
		if err != nil {
			return err
		}
		defer tracingShutdown(ctx)
		observability.FsLogger.Info().Msg("Tracing initialized")

		metricsShutdown, err := observability.InitMetrics(ctx, version)
		if err != nil {
			return err
		}
		defer metricsShutdown(ctx)
		observability.FsLogger.Info().Msg("Metrics initialized")

		mountpoint := args[0]
		observability.FsLogger.Info().Str("mountpoint", mountpoint).Msg("Mounting PeteFS")

		if err := mountAndServeFS(ctx, mountpoint); err != nil {
			return err
		}

		observability.FsLogger.Info().Msg("PeteFS shutdown complete")
		return nil
	},
}

func init() {
	rootCmd.SetVersionTemplate("{{.Version}}\n")

	pflags := rootCmd.PersistentFlags()
	pflags.String("log-level", "", "log level (debug, info, warn, error)")
	pflags.String("data-dir", "", "directory for disk-backed file blobs")
	pflags.String("metadata-backend", "", "metadata backend (memory or postgres)")
	pflags.String("pg-dsn", "", "PostgreSQL DSN (used with --metadata-backend=postgres)")

	viper.BindPFlag("PETEFS_LOG_LEVEL", pflags.Lookup("log-level"))
	viper.BindPFlag("PETEFS_DATA_DIR", pflags.Lookup("data-dir"))
	viper.BindPFlag("PETEFS_METADATA_BACKEND", pflags.Lookup("metadata-backend"))
	viper.BindPFlag("PETEFS_PG_DSN", pflags.Lookup("pg-dsn"))
}

func Execute() {
	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}
```

- [ ] **Step 2: Update `src/fs.go` — replace `fsLogger` with `observability.FsLogger`**

In `src/fs.go`, add the import `"src/internal/observability"` and change:
- `fsLogger.Debug()` → `observability.FsLogger.Debug()`

The only occurrence is in `Root()`:
```go
// change this line:
fsLogger.Debug().Msg("Returning root directory")
// to:
observability.FsLogger.Debug().Msg("Returning root directory")
```

- [ ] **Step 3: Update `src/read.go`**

Replace the import block and all metric/tracer/logger references:

```go
package main

import (
	"context"
	"syscall"

	"bazil.org/fuse"
	"bazil.org/fuse/fs"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"src/internal/observability"
)
```

Replace all occurrences (use find-replace):
- `readTracer.` → `observability.ReadTracer.`
- `readLogger.` → `observability.ReadLogger.`
- `lookupErrorsCounter` → `observability.LookupErrorsCounter`
- `lookupCounter` → `observability.LookupCounter`
- `readCounter` → `observability.ReadCounter`
- `readBytesCounter` → `observability.ReadBytesCounter`

- [ ] **Step 4: Update `src/write.go`**

Replace the import block and all metric/tracer/logger references:

```go
package main

import (
	"context"
	"os"
	"syscall"
	"time"

	"bazil.org/fuse"
	"bazil.org/fuse/fs"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"src/internal/observability"
)
```

Replace all occurrences:
- `writeTracer.` → `observability.WriteTracer.`
- `writeLogger.` → `observability.WriteLogger.`
- `createCounter` → `observability.CreateCounter`
- `mkdirCounter` → `observability.MkdirCounter`
- `writeCounter` → `observability.WriteCounter`
- `writeBytesCounter` → `observability.WriteBytesCounter`

- [ ] **Step 5: Update `src/main.go` — replace `fsLogger` with `observability.FsLogger`**

Add import `"src/internal/observability"` and replace all `fsLogger.` → `observability.FsLogger.`

- [ ] **Step 6: Delete the old files**

```bash
rm src/logger.go src/otel.go
```

- [ ] **Step 7: Build and test**

```bash
task build
task test
```
Expected: clean build, all tests pass.

- [ ] **Step 8: Commit**

```bash
git add -u src/
git commit -m "refactor: replace main-package observability globals with internal/observability package"
```

---

## Task 3: Create `internal/storage` package

**Files:**
- Create: `src/internal/storage/storage.go`

- [ ] **Step 1: Create the directory**

```bash
mkdir -p src/internal/storage
```

- [ ] **Step 2: Write `src/internal/storage/storage.go`**

```go
package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"src/internal/observability"
)

// Storage defines a persistence backend for file content.
type Storage interface {
	Write(nodeID uint64, content []byte) error
	Read(nodeID uint64) ([]byte, error)
	Delete(nodeID uint64) error
}

// DiskStorage persists file data as one file per inode on local disk.
type DiskStorage struct {
	baseDir string
}

// BackendDisk is the identifier string for the disk storage backend.
const BackendDisk = "disk"

// BlobKeyForInode returns the filename used to store a given inode's content blob.
func BlobKeyForInode(id uint64) string {
	return fmt.Sprintf("%d.bin", id)
}

func NewDiskStorage(baseDir string) (*DiskStorage, error) {
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return nil, fmt.Errorf("create storage dir %q: %w", baseDir, err)
	}
	return &DiskStorage{baseDir: baseDir}, nil
}

// PathFor returns the full disk path for a given inode's content blob.
func (d *DiskStorage) PathFor(nodeID uint64) string {
	return filepath.Join(d.baseDir, BlobKeyForInode(nodeID))
}

func (d *DiskStorage) Write(nodeID uint64, content []byte) error {
	start := time.Now()
	attrs := metric.WithAttributes(
		attribute.String("backend", BackendDisk),
		attribute.String("operation", "write"),
	)
	if observability.StorageOpsCounter != nil {
		observability.StorageOpsCounter.Add(context.Background(), 1, attrs)
	}
	defer func() {
		if observability.StorageLatencyHist != nil {
			observability.StorageLatencyHist.Record(context.Background(), time.Since(start).Seconds(), attrs)
		}
	}()

	path := d.PathFor(nodeID)
	tmpPath := path + ".tmp"

	if err := os.WriteFile(tmpPath, content, 0o644); err != nil {
		if observability.StorageErrorsCounter != nil {
			observability.StorageErrorsCounter.Add(context.Background(), 1, attrs)
		}
		return fmt.Errorf("write temp file %q: %w", tmpPath, err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		if observability.StorageErrorsCounter != nil {
			observability.StorageErrorsCounter.Add(context.Background(), 1, attrs)
		}
		return fmt.Errorf("rename temp file %q to %q: %w", tmpPath, path, err)
	}
	if observability.StorageBytesCounter != nil {
		observability.StorageBytesCounter.Add(context.Background(), int64(len(content)), attrs)
	}
	return nil
}

func (d *DiskStorage) Read(nodeID uint64) ([]byte, error) {
	start := time.Now()
	attrs := metric.WithAttributes(
		attribute.String("backend", BackendDisk),
		attribute.String("operation", "read"),
	)
	if observability.StorageOpsCounter != nil {
		observability.StorageOpsCounter.Add(context.Background(), 1, attrs)
	}
	defer func() {
		if observability.StorageLatencyHist != nil {
			observability.StorageLatencyHist.Record(context.Background(), time.Since(start).Seconds(), attrs)
		}
	}()

	path := d.PathFor(nodeID)
	content, err := os.ReadFile(path)
	if err != nil {
		if observability.StorageErrorsCounter != nil {
			observability.StorageErrorsCounter.Add(context.Background(), 1, attrs)
		}
		return nil, err
	}
	if observability.StorageBytesCounter != nil {
		observability.StorageBytesCounter.Add(context.Background(), int64(len(content)), attrs)
	}
	return content, nil
}

func (d *DiskStorage) Delete(nodeID uint64) error {
	start := time.Now()
	attrs := metric.WithAttributes(
		attribute.String("backend", BackendDisk),
		attribute.String("operation", "delete"),
	)
	if observability.StorageOpsCounter != nil {
		observability.StorageOpsCounter.Add(context.Background(), 1, attrs)
	}
	defer func() {
		if observability.StorageLatencyHist != nil {
			observability.StorageLatencyHist.Record(context.Background(), time.Since(start).Seconds(), attrs)
		}
	}()

	path := d.PathFor(nodeID)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		if observability.StorageErrorsCounter != nil {
			observability.StorageErrorsCounter.Add(context.Background(), 1, attrs)
		}
		return fmt.Errorf("delete %q: %w", path, err)
	}
	return nil
}
```

- [ ] **Step 3: Verify the new package compiles**

```bash
go build src/internal/storage/...
```
Expected: no errors.

- [ ] **Step 4: Commit**

```bash
git add src/internal/storage/
git commit -m "feat: add internal/storage package"
```

---

## Task 4: Update main package — storage references

**Files:**
- Modify: `src/fs.go`
- Modify: `src/write.go`
- Modify: `src/main.go`
- Delete: `src/storage.go`

- [ ] **Step 1: Update `src/fs.go`**

Add import `"src/internal/storage"`. Make the following changes:

1. Change the `FS` struct's `storage` field type:
```go
// Before:
type FS struct {
	mu       sync.RWMutex
	root     *Node
	storage  Storage
	metadata MetadataStore
}

// After:
type FS struct {
	mu       sync.RWMutex
	root     *Node
	storage  storage.Storage
	metadata MetadataStore
}
```

2. Remove the `blobKeyForInode` function (it moves to `storage.BlobKeyForInode`).

- [ ] **Step 2: Update `src/write.go`**

Add import `"src/internal/storage"`. Make the following changes:

1. Replace `storageBackendDisk` with `storage.BackendDisk`:
```go
// Before:
n.fs.metadata.CreateFile(ctx, extDir.ID, req.Name, req.Mode, file.ID, now, storageBackendDisk, blobKeyForInode(file.ID))

// After:
n.fs.metadata.CreateFile(ctx, extDir.ID, req.Name, req.Mode, file.ID, now, storage.BackendDisk, storage.BlobKeyForInode(file.ID))
```

- [ ] **Step 3: Update `src/main.go`**

Add import `"src/internal/storage"`. Replace `NewDiskStorage(...)` with `storage.NewDiskStorage(...)`:

```go
// Before:
storage, err := NewDiskStorage(storageDir)

// After:
st, err := storage.NewDiskStorage(storageDir)
```

Note: rename the local variable to `st` to avoid shadowing the package name, then use `st` everywhere in `NewFS` where `storage` was used as a local variable:
```go
fs := &FS{storage: st, metadata: metadataStore}
...
if err := fs.storage.Write(helloFile.ID, helloFile.Content); err != nil {
```

- [ ] **Step 4: Delete `src/storage.go`**

```bash
rm src/storage.go
```

- [ ] **Step 5: Build and test**

```bash
task build
task test
```
Expected: clean build, all tests pass.

- [ ] **Step 6: Commit**

```bash
git add -u src/
git commit -m "refactor: replace main-package storage with internal/storage package"
```

---

## Task 5: Create `internal/metadata` package

**Files:**
- Create: `src/internal/metadata/metadata.go`
- Create: `src/internal/metadata/metadata_postgres.go`

- [ ] **Step 1: Create the directory**

```bash
mkdir -p src/internal/metadata
```

- [ ] **Step 2: Write `src/internal/metadata/metadata.go`**

```go
package metadata

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/viper"
)

type MetadataBackend string

const (
	MetadataBackendMemory   MetadataBackend = "memory"
	MetadataBackendPostgres MetadataBackend = "postgres"
)

var (
	ErrMetadataUnsupportedBackend = errors.New("unsupported metadata backend")
	ErrMetadataUnimplemented      = errors.New("metadata backend not implemented")
	ErrMetadataNotFound           = errors.New("metadata record not found")
	ErrMetadataAlreadyExists      = errors.New("metadata record already exists")
	ErrMetadataFormatUnsupported  = errors.New("unsupported metadata format version")
)

// RawNode is the persistence representation of a single inode — no FUSE types.
// The main package uses this to reconstruct the in-memory Node tree on startup.
type RawNode struct {
	InodeID        uint64
	ParentID       uint64      // 0 for the root node
	Name           string
	IsDir          bool
	Mode           os.FileMode
	Size           uint64
	StorageBackend string
	StorageKey     string
	ModifiedAt     time.Time
}

type MetadataConfig struct {
	Backend     MetadataBackend
	PostgresDSN string
}

// MetadataStore is the interface for metadata persistence backends.
// LoadTree returns the root inode ID and a flat list of all nodes; the caller
// is responsible for assembling the in-memory tree from these records.
type MetadataStore interface {
	Init(ctx context.Context) error
	Backend() MetadataBackend
	LoadTree(ctx context.Context) (rootID uint64, nodes []RawNode, err error)
	AllocateInodeID(ctx context.Context) (uint64, error)
	CreateDir(ctx context.Context, parentID uint64, name string, mode os.FileMode, inodeID uint64, now time.Time) error
	CreateFile(ctx context.Context, parentID uint64, name string, mode os.FileMode, inodeID uint64, now time.Time, backend, key string) error
	UpdateFileAfterWrite(ctx context.Context, inodeID uint64, size uint64, mtime time.Time) error
}

type MemoryMetadataStore struct{}

func (m *MemoryMetadataStore) Init(ctx context.Context) error { return nil }
func (m *MemoryMetadataStore) Backend() MetadataBackend       { return MetadataBackendMemory }
func (m *MemoryMetadataStore) LoadTree(ctx context.Context) (uint64, []RawNode, error) {
	return 0, nil, ErrMetadataUnimplemented
}
func (m *MemoryMetadataStore) AllocateInodeID(ctx context.Context) (uint64, error) {
	return 0, ErrMetadataUnimplemented
}
func (m *MemoryMetadataStore) CreateDir(ctx context.Context, parentID uint64, name string, mode os.FileMode, inodeID uint64, now time.Time) error {
	return ErrMetadataUnimplemented
}
func (m *MemoryMetadataStore) CreateFile(ctx context.Context, parentID uint64, name string, mode os.FileMode, inodeID uint64, now time.Time, backend, key string) error {
	return ErrMetadataUnimplemented
}
func (m *MemoryMetadataStore) UpdateFileAfterWrite(ctx context.Context, inodeID uint64, size uint64, mtime time.Time) error {
	return ErrMetadataUnimplemented
}

func LoadMetadataConfigFromEnv() (MetadataConfig, error) {
	viper.AutomaticEnv()
	viper.SetDefault("PETEFS_METADATA_BACKEND", string(MetadataBackendMemory))
	viper.SetDefault("PETEFS_PG_DSN", "")

	raw := strings.TrimSpace(strings.ToLower(viper.GetString("PETEFS_METADATA_BACKEND")))
	if raw == "" {
		raw = string(MetadataBackendMemory)
	}

	cfg := MetadataConfig{
		Backend:     MetadataBackend(raw),
		PostgresDSN: strings.TrimSpace(viper.GetString("PETEFS_PG_DSN")),
	}

	switch cfg.Backend {
	case MetadataBackendMemory:
		return cfg, nil
	case MetadataBackendPostgres:
		if cfg.PostgresDSN == "" {
			return cfg, fmt.Errorf("PETEFS_PG_DSN is required when PETEFS_METADATA_BACKEND=postgres")
		}
		return cfg, nil
	default:
		return cfg, fmt.Errorf("%w: %q", ErrMetadataUnsupportedBackend, raw)
	}
}

func NewMetadataStore(cfg MetadataConfig) (MetadataStore, error) {
	switch cfg.Backend {
	case MetadataBackendMemory:
		return &MemoryMetadataStore{}, nil
	case MetadataBackendPostgres:
		return NewPostgresMetadataStore(cfg.PostgresDSN)
	default:
		return nil, fmt.Errorf("%w: %q", ErrMetadataUnsupportedBackend, cfg.Backend)
	}
}
```

- [ ] **Step 3: Write `src/internal/metadata/metadata_postgres.go`**

```go
package metadata

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"src/internal/observability"
)

const metadataFormatVersion = 1

type PostgresMetadataStore struct {
	db *sql.DB
}

func NewPostgresMetadataStore(dsn string) (*PostgresMetadataStore, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, fmt.Errorf("open postgres metadata db: %w", err)
	}
	return &PostgresMetadataStore{db: db}, nil
}

func (p *PostgresMetadataStore) Backend() MetadataBackend { return MetadataBackendPostgres }

func (p *PostgresMetadataStore) Init(ctx context.Context) error {
	return p.withMetrics(ctx, "init", func(ctx context.Context) error {
		if err := p.db.PingContext(ctx); err != nil {
			return fmt.Errorf("ping postgres metadata db: %w", err)
		}

		stmts := []string{
			`create sequence if not exists inode_id_seq start with 1000`,
			`create table if not exists inodes (
				id bigint primary key,
				kind text not null check (kind in ('file', 'dir')),
				mode bigint not null,
				size bigint not null default 0 check (size >= 0),
				mtime timestamptz not null default now(),
				ctime timestamptz not null default now(),
				atime timestamptz not null default now(),
				content_backend text,
				content_key text,
				version bigint not null default 1,
				created_at timestamptz not null default now(),
				updated_at timestamptz not null default now(),
				check (
					(kind = 'dir' and content_backend is null and content_key is null)
					or
					(kind = 'file' and content_backend is not null and content_key is not null)
				)
			)`,
			`create table if not exists dir_entries (
				parent_inode_id bigint not null references inodes(id) on delete cascade,
				name text not null,
				child_inode_id bigint not null references inodes(id) on delete cascade,
				created_at timestamptz not null default now(),
				primary key (parent_inode_id, name),
				unique (child_inode_id)
			)`,
			`create table if not exists fs_meta (
				id smallint primary key default 1,
				storage_format_version integer not null,
				root_inode_id bigint not null,
				created_at timestamptz not null default now(),
				updated_at timestamptz not null default now()
			)`,
		}
		for _, stmt := range stmts {
			if _, err := p.db.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("exec metadata schema statement: %w", err)
			}
		}

		tx, err := p.db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin metadata init tx: %w", err)
		}
		defer tx.Rollback()

		var version int
		var rootID int64
		err = tx.QueryRowContext(ctx, `select storage_format_version, root_inode_id from fs_meta where id = 1`).Scan(&version, &rootID)
		if err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("read fs_meta: %w", err)
			}
			now := time.Now().UTC()
			if _, err := tx.ExecContext(ctx, `insert into inodes (id, kind, mode, size, mtime, ctime, atime) values ($1, 'dir', $2, 0, $3, $3, $3) on conflict (id) do nothing`,
				int64(1), int64(os.ModeDir|0o755), now); err != nil {
				return fmt.Errorf("insert root inode: %w", err)
			}
			if _, err := tx.ExecContext(ctx, `insert into fs_meta (id, storage_format_version, root_inode_id, created_at, updated_at) values (1, $1, 1, $2, $2)`,
				metadataFormatVersion, now); err != nil {
				return fmt.Errorf("insert fs_meta: %w", err)
			}
		} else if version != metadataFormatVersion {
			return fmt.Errorf("%w: stored=%d supported=%d", ErrMetadataFormatUnsupported, version, metadataFormatVersion)
		} else if rootID <= 0 {
			return fmt.Errorf("invalid root inode id in fs_meta: %d", rootID)
		}

		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit metadata init tx: %w", err)
		}
		return nil
	})
}

func (p *PostgresMetadataStore) AllocateInodeID(ctx context.Context) (uint64, error) {
	var id int64
	err := p.withMetrics(ctx, "allocate_inode", func(ctx context.Context) error {
		return p.db.QueryRowContext(ctx, `select nextval('inode_id_seq')`).Scan(&id)
	})
	if err != nil {
		return 0, err
	}
	return uint64(id), nil
}

func (p *PostgresMetadataStore) createInodeEntry(ctx context.Context, parentID uint64, name string, mode os.FileMode, inodeID uint64, now time.Time, isDir bool, backend, key string) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	ts := now.UTC()
	var inodeInsert string
	var inodeArgs []any
	if isDir {
		inodeInsert = `insert into inodes (id, kind, mode, size, mtime, ctime, atime, version, created_at, updated_at)
			values ($1, 'dir', $2, 0, $3, $3, $3, 1, $3, $3)`
		inodeArgs = []any{int64(inodeID), int64(mode | os.ModeDir), ts}
	} else {
		inodeInsert = `insert into inodes (id, kind, mode, size, mtime, ctime, atime, content_backend, content_key, version, created_at, updated_at)
			values ($1, 'file', $2, 0, $3, $3, $3, $4, $5, 1, $3, $3)`
		inodeArgs = []any{int64(inodeID), int64(mode &^ os.ModeDir), ts, backend, key}
	}
	if _, err := tx.ExecContext(ctx, inodeInsert, inodeArgs...); err != nil {
		return classifyMetadataErr(err)
	}
	if _, err := tx.ExecContext(ctx, `insert into dir_entries (parent_inode_id, name, child_inode_id) values ($1, $2, $3)`,
		int64(parentID), name, int64(inodeID)); err != nil {
		return classifyMetadataErr(err)
	}
	return tx.Commit()
}

func (p *PostgresMetadataStore) CreateDir(ctx context.Context, parentID uint64, name string, mode os.FileMode, inodeID uint64, now time.Time) error {
	return p.withMetrics(ctx, "create_dir", func(ctx context.Context) error {
		return p.createInodeEntry(ctx, parentID, name, mode, inodeID, now, true, "", "")
	})
}

func (p *PostgresMetadataStore) CreateFile(ctx context.Context, parentID uint64, name string, mode os.FileMode, inodeID uint64, now time.Time, backend, key string) error {
	return p.withMetrics(ctx, "create_file", func(ctx context.Context) error {
		return p.createInodeEntry(ctx, parentID, name, mode, inodeID, now, false, backend, key)
	})
}

func (p *PostgresMetadataStore) UpdateFileAfterWrite(ctx context.Context, inodeID uint64, size uint64, mtime time.Time) error {
	return p.withMetrics(ctx, "write_metadata", func(ctx context.Context) error {
		res, err := p.db.ExecContext(ctx, `update inodes
			set size = $1, mtime = $2, atime = $2, version = version + 1, updated_at = $2
			where id = $3 and kind = 'file'`,
			int64(size), mtime.UTC(), int64(inodeID))
		if err != nil {
			return classifyMetadataErr(err)
		}
		rows, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if rows == 0 {
			return ErrMetadataNotFound
		}
		return nil
	})
}

// LoadTree bulk-loads all inode and directory-edge rows from postgres and
// returns a flat slice of RawNode records. The main package assembles the
// in-memory Node tree from these records.
func (p *PostgresMetadataStore) LoadTree(ctx context.Context) (uint64, []RawNode, error) {
	rootID, inodeRows, edgeRows, err := p.fetchTreeData(ctx)
	if err != nil {
		return 0, nil, err
	}
	return uint64(rootID), buildRawNodes(rootID, inodeRows, edgeRows), nil
}

type inodeRow struct {
	ID             int64
	Kind           string
	Mode           int64
	Size           int64
	Mtime          time.Time
	ContentBackend sql.NullString
	ContentKey     sql.NullString
}

type edgeRow struct {
	Parent int64
	Name   string
	Child  int64
}

func (p *PostgresMetadataStore) fetchTreeData(ctx context.Context) (rootID int64, inodeRows []inodeRow, edgeRows []edgeRow, err error) {
	err = p.withMetrics(ctx, "load_tree", func(ctx context.Context) error {
		if err := p.db.QueryRowContext(ctx, `select root_inode_id from fs_meta where id = 1`).Scan(&rootID); err != nil {
			return classifyMetadataErr(err)
		}

		rows, err := p.db.QueryContext(ctx, `select id, kind, mode, size, mtime, content_backend, content_key from inodes`)
		if err != nil {
			return classifyMetadataErr(err)
		}
		defer rows.Close()
		for rows.Next() {
			var r inodeRow
			if err := rows.Scan(&r.ID, &r.Kind, &r.Mode, &r.Size, &r.Mtime, &r.ContentBackend, &r.ContentKey); err != nil {
				return err
			}
			inodeRows = append(inodeRows, r)
		}
		if err := rows.Err(); err != nil {
			return err
		}

		edgeRowsDB, err := p.db.QueryContext(ctx, `select parent_inode_id, name, child_inode_id from dir_entries`)
		if err != nil {
			return classifyMetadataErr(err)
		}
		defer edgeRowsDB.Close()
		for edgeRowsDB.Next() {
			var e edgeRow
			if err := edgeRowsDB.Scan(&e.Parent, &e.Name, &e.Child); err != nil {
				return err
			}
			edgeRows = append(edgeRows, e)
		}
		return edgeRowsDB.Err()
	})
	return rootID, inodeRows, edgeRows, err
}

// buildRawNodes combines inode rows and directory edges into a flat []RawNode.
// Each node's ParentID and Name come from the dir_entries edge pointing to it.
// The root node has ParentID == 0.
func buildRawNodes(rootID int64, inodes []inodeRow, edges []edgeRow) []RawNode {
	type parentInfo struct {
		parentID int64
		name     string
	}
	parentOf := make(map[int64]parentInfo, len(edges))
	for _, e := range edges {
		parentOf[e.Child] = parentInfo{e.Parent, e.Name}
	}

	result := make([]RawNode, 0, len(inodes))
	for _, r := range inodes {
		info := parentOf[r.ID]
		name := info.name
		parentID := uint64(info.parentID)
		if r.ID == rootID {
			name = "/"
			parentID = 0
		}
		result = append(result, RawNode{
			InodeID:        uint64(r.ID),
			ParentID:       parentID,
			Name:           name,
			IsDir:          r.Kind == "dir",
			Mode:           os.FileMode(r.Mode),
			Size:           uint64(max(r.Size, 0)),
			StorageBackend: r.ContentBackend.String,
			StorageKey:     r.ContentKey.String,
			ModifiedAt:     r.Mtime,
		})
	}
	return result
}

func (p *PostgresMetadataStore) withMetrics(ctx context.Context, operation string, fn func(context.Context) error) error {
	start := time.Now()
	attrs := metric.WithAttributes(attribute.String("operation", operation), attribute.String("backend", string(MetadataBackendPostgres)))
	if observability.MetadataOpsCounter != nil {
		observability.MetadataOpsCounter.Add(ctx, 1, attrs)
	}
	err := fn(ctx)
	if observability.MetadataLatencyHist != nil {
		observability.MetadataLatencyHist.Record(ctx, time.Since(start).Seconds(), attrs)
	}
	if err != nil {
		if observability.MetadataErrorsCounter != nil {
			errAttrs := metric.WithAttributes(
				attribute.String("operation", operation),
				attribute.String("backend", string(MetadataBackendPostgres)),
				attribute.String("error_class", metadataErrorClass(err)),
			)
			observability.MetadataErrorsCounter.Add(ctx, 1, errAttrs)
		}
	}
	return err
}

func classifyMetadataErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: %w", ErrMetadataNotFound, err)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		if pgErr.Code == "23505" {
			return fmt.Errorf("%w: %w", ErrMetadataAlreadyExists, err)
		}
	}
	return err
}

func metadataErrorClass(err error) string {
	switch {
	case errors.Is(err, ErrMetadataAlreadyExists):
		return "already_exists"
	case errors.Is(err, ErrMetadataNotFound):
		return "not_found"
	case errors.Is(err, ErrMetadataFormatUnsupported):
		return "format"
	default:
		return "db"
	}
}
```

- [ ] **Step 4: Verify the new package compiles**

```bash
go build src/internal/metadata/...
```
Expected: no errors.

- [ ] **Step 5: Commit**

```bash
git add src/internal/metadata/
git commit -m "feat: add internal/metadata package with RawNode-based LoadTree"
```

---

## Task 6: Extract tree-building into `src/tree.go`

The functions `buildNodes`, `wireTree`, and `syncInodeCounter` currently live in `metadata_postgres.go` and depend on `*Node` and `*FS`. This task moves them to `src/tree.go` in the `main` package, rewritten to operate on `[]metadata.RawNode` instead.

**Files:**
- Create: `src/tree.go`
- Create: `src/tree_test.go`

- [ ] **Step 1: Write failing tests in `src/tree_test.go`**

```go
package main

import (
	"os"
	"sync/atomic"
	"testing"
	"time"

	"src/internal/metadata"
)

func TestWireNodeTree_ValidTree(t *testing.T) {
	now := time.Now()
	raws := []metadata.RawNode{
		{InodeID: 1, ParentID: 0, Name: "/", IsDir: true, Mode: os.ModeDir | 0o755, ModifiedAt: now},
		{InodeID: 2, ParentID: 1, Name: "txt", IsDir: true, Mode: os.ModeDir | 0o755, ModifiedAt: now},
		{InodeID: 3, ParentID: 2, Name: "hello.txt", IsDir: false, Mode: 0o644, ModifiedAt: now},
	}

	nodes := make(map[uint64]*Node, len(raws))
	for _, r := range raws {
		n := &Node{ID: r.InodeID, Mode: r.Mode, ModTime: r.ModifiedAt}
		if r.IsDir {
			n.Children = make(map[string]*Node)
		} else {
			n.Content = []byte{}
		}
		nodes[r.InodeID] = n
	}

	if err := wireNodeTree(nodes, raws); err != nil {
		t.Fatalf("wireNodeTree() error = %v", err)
	}

	root := nodes[1]
	if root.Children["txt"] == nil {
		t.Fatal("root should have child 'txt'")
	}
	if root.Children["txt"].Children["hello.txt"] == nil {
		t.Fatal("txt dir should have child 'hello.txt'")
	}
	if root.Children["txt"].Children["hello.txt"].Parent != root.Children["txt"] {
		t.Fatal("hello.txt parent should be txt dir")
	}
}

func TestWireNodeTree_MissingParent(t *testing.T) {
	raws := []metadata.RawNode{
		{InodeID: 1, ParentID: 0, Name: "/", IsDir: true, Mode: os.ModeDir | 0o755},
		{InodeID: 3, ParentID: 999, Name: "orphan.txt", IsDir: false, Mode: 0o644},
	}
	nodes := map[uint64]*Node{
		1: {ID: 1, Mode: os.ModeDir | 0o755, Children: make(map[string]*Node)},
		3: {ID: 3, Mode: 0o644, Content: []byte{}},
	}
	if err := wireNodeTree(nodes, raws); err == nil {
		t.Fatal("expected error for missing parent node")
	}
}

func TestWireNodeTree_ParentNotDirectory(t *testing.T) {
	raws := []metadata.RawNode{
		{InodeID: 1, ParentID: 0, Name: "/", IsDir: true, Mode: os.ModeDir | 0o755},
		{InodeID: 2, ParentID: 0, Name: "file.txt", IsDir: false, Mode: 0o644},
		{InodeID: 3, ParentID: 2, Name: "child.txt", IsDir: false, Mode: 0o644},
	}
	nodes := map[uint64]*Node{
		1: {ID: 1, Mode: os.ModeDir | 0o755, Children: make(map[string]*Node)},
		2: {ID: 2, Mode: 0o644, Content: []byte{}},
		3: {ID: 3, Mode: 0o644, Content: []byte{}},
	}
	if err := wireNodeTree(nodes, raws); err == nil {
		t.Fatal("expected error when parent is not a directory")
	}
}

func TestSyncInodeCounter_AdvancesPastMaxID(t *testing.T) {
	atomic.StoreUint64(&inodeCounter, 5)
	nodes := map[uint64]*Node{
		100: {ID: 100},
		200: {ID: 200},
	}
	syncInodeCounter(nodes, 1)
	got := atomic.LoadUint64(&inodeCounter)
	if got < 200 {
		t.Fatalf("inodeCounter = %d, want >= 200", got)
	}
}

func TestSyncInodeCounter_DoesNotRegress(t *testing.T) {
	atomic.StoreUint64(&inodeCounter, 9999)
	nodes := map[uint64]*Node{
		10: {ID: 10},
	}
	syncInodeCounter(nodes, 1)
	got := atomic.LoadUint64(&inodeCounter)
	if got < 9999 {
		t.Fatalf("inodeCounter should not regress, got %d", got)
	}
}
```

- [ ] **Step 2: Run the tests — verify they fail to compile (functions not yet defined)**

```bash
go test src/... 2>&1 | head -20
```
Expected: compile error referencing `wireNodeTree` and `syncInodeCounter` undefined.

- [ ] **Step 3: Write `src/tree.go`**

```go
package main

import (
	"fmt"
	"os"
	"sync/atomic"

	"src/internal/metadata"
)

// buildNodeTree constructs the in-memory filesystem tree from the flat []RawNode
// slice returned by MetadataStore.LoadTree. It loads file content from storage,
// wires parent→child relationships, and advances the global inode counter.
func buildNodeTree(raws []metadata.RawNode, rootID uint64, f *FS) (*Node, error) {
	nodes := make(map[uint64]*Node, len(raws))

	for _, r := range raws {
		node := &Node{
			ID:      r.InodeID,
			fs:      f,
			Name:    r.Name,
			Mode:    r.Mode,
			Size:    r.Size,
			ModTime: r.ModifiedAt,
		}
		if r.IsDir {
			node.Children = make(map[string]*Node)
		} else {
			node.Content = []byte{}
			if f != nil && f.storage != nil {
				content, err := f.storage.Read(node.ID)
				if err == nil {
					node.Content = content
					node.Size = uint64(len(content))
				} else if !os.IsNotExist(err) {
					return nil, fmt.Errorf("load blob for inode %d: %w", node.ID, err)
				}
			}
		}
		nodes[r.InodeID] = node
	}

	if err := wireNodeTree(nodes, raws); err != nil {
		return nil, err
	}

	root := nodes[rootID]
	if root == nil {
		return nil, fmt.Errorf("root inode %d not found", rootID)
	}
	root.Name = "/"
	root.Parent = nil

	syncInodeCounter(nodes, rootID)
	return root, nil
}

// wireNodeTree connects parent→child relationships using the ParentID field
// in each RawNode. Nodes with ParentID == 0 are treated as the root (no parent).
func wireNodeTree(nodes map[uint64]*Node, raws []metadata.RawNode) error {
	for _, r := range raws {
		if r.ParentID == 0 {
			continue
		}
		parent := nodes[r.ParentID]
		child := nodes[r.InodeID]
		if parent == nil || child == nil {
			return fmt.Errorf("invalid metadata graph edge parent=%d child=%d", r.ParentID, r.InodeID)
		}
		if parent.Children == nil {
			return fmt.Errorf("parent inode %d is not a directory", r.ParentID)
		}
		child.Parent = parent
		parent.Children[r.Name] = child
	}
	return nil
}

// syncInodeCounter advances the global atomic inode counter past the highest
// restored ID so that memory-mode paths calling nextInode() don't collide.
func syncInodeCounter(nodes map[uint64]*Node, rootID uint64) {
	maxID := rootID
	for id := range nodes {
		if id > maxID {
			maxID = id
		}
	}
	for {
		current := atomic.LoadUint64(&inodeCounter)
		if current >= maxID {
			break
		}
		if atomic.CompareAndSwapUint64(&inodeCounter, current, maxID) {
			break
		}
	}
}

```

- [ ] **Step 4: Run the tests — verify they pass**

```bash
go test src/... -run "TestWireNodeTree|TestSyncInodeCounter" -v
```
Expected: all 5 new tests pass.

- [ ] **Step 5: Commit**

```bash
git add src/tree.go src/tree_test.go
git commit -m "feat: add tree.go with buildNodeTree, wireNodeTree, syncInodeCounter"
```

---

## Task 7: Update main package — metadata references

**Files:**
- Modify: `src/fs.go`
- Modify: `src/main.go`
- Modify: `src/write.go`
- Modify: `src/config.go`
- Delete: `src/metadata.go`, `src/metadata_postgres.go`

- [ ] **Step 1: Update `src/fs.go`**

Add import `"src/internal/metadata"`. Make the following changes:

1. Change `FS.metadata` field type:
```go
type FS struct {
	mu       sync.RWMutex
	root     *Node
	storage  storage.Storage
	metadata metadata.MetadataStore
}
```

2. Update `usesPostgresMetadata`:
```go
func (f *FS) usesPostgresMetadata() bool {
	return f != nil && f.metadata != nil && f.metadata.Backend() == metadata.MetadataBackendPostgres
}
```

3. Update `fuseErrFromMetadataErr`:
```go
func fuseErrFromMetadataErr(err error) error {
	switch {
	case errors.Is(err, metadata.ErrMetadataAlreadyExists):
		return fuse.Errno(syscall.EEXIST)
	case errors.Is(err, metadata.ErrMetadataNotFound):
		return fuse.Errno(syscall.ENOENT)
	default:
		return fuse.Errno(syscall.EIO)
	}
}
```

- [ ] **Step 2: Update `src/main.go`**

Add imports `"src/internal/metadata"` and `"src/internal/storage"`. Make the following changes:

1. Replace `LoadMetadataConfigFromEnv()` → `metadata.LoadMetadataConfigFromEnv()`
2. Replace `NewMetadataStore(metadataCfg)` → `metadata.NewMetadataStore(metadataCfg)`
3. Replace the `LoadTree(ctx, fs)` call block with `buildNodeTree`:

```go
// Before:
if fs.usesPostgresMetadata() {
	root, err := fs.metadata.LoadTree(ctx, fs)
	if err != nil {
		return nil, err
	}
	fs.root = root
	...
}

// After:
if fs.usesPostgresMetadata() {
	rootID, raws, err := fs.metadata.LoadTree(ctx)
	if err != nil {
		return nil, err
	}
	root, err := buildNodeTree(raws, rootID, fs)
	if err != nil {
		return nil, err
	}
	fs.root = root
	...
}
```

4. Ensure the local variable renamed in Task 4 (`st`) is correctly typed as `storage.Storage`.

- [ ] **Step 3: Update `src/write.go`**

No new changes needed: `fuseErrFromMetadataErr` (updated in Step 1) handles the error sentinel translation. The `metadata` package is not directly imported by `write.go` — it goes through `fs.go`'s method calls.

Verify that `write.go` compiles without a direct `metadata` import — all `metadata.Err*` usage is routed through `fuseErrFromMetadataErr` in `fs.go`.

- [ ] **Step 4: Update `src/config.go`**

Replace the `MetadataBackendMemory` reference with a string literal to avoid importing the metadata package:

```go
// Before:
viper.SetDefault("PETEFS_METADATA_BACKEND", string(MetadataBackendMemory))

// After:
viper.SetDefault("PETEFS_METADATA_BACKEND", "memory")
```

- [ ] **Step 5: Delete the old metadata files**

```bash
rm src/metadata.go src/metadata_postgres.go
```

- [ ] **Step 6: Verify `src/tree.go` has no stale imports**

`tree.go` accesses `f.storage.Read()` through the `FS` struct — this is an interface method call and does not require importing `"src/internal/storage"` in `tree.go`. Confirm the file only imports `"src/internal/metadata"` plus standard library packages.

- [ ] **Step 7: Build and test**

```bash
task build
task test
```
Expected: clean build, all tests pass.

- [ ] **Step 8: Commit**

```bash
git add -u src/
git commit -m "refactor: replace main-package metadata with internal/metadata package"
```

---

## Task 8: Migrate and rewrite tests

**Files:**
- Create: `src/internal/metadata/metadata_test.go`
- Create: `src/internal/metadata/metadata_postgres_test.go`
- Modify: `src/write_integration_test.go`
- Delete: `src/metadata_test.go`, `src/metadata_postgres_test.go`

- [ ] **Step 1: Write `src/internal/metadata/metadata_test.go`**

```go
package metadata

import (
	"context"
	"testing"
)

func TestLoadMetadataConfigFromEnv_DefaultsToMemory(t *testing.T) {
	t.Setenv("PETEFS_METADATA_BACKEND", "")
	t.Setenv("PETEFS_PG_DSN", "")

	cfg, err := LoadMetadataConfigFromEnv()
	if err != nil {
		t.Fatalf("LoadMetadataConfigFromEnv() error = %v", err)
	}
	if cfg.Backend != MetadataBackendMemory {
		t.Fatalf("backend = %q, want %q", cfg.Backend, MetadataBackendMemory)
	}
}

func TestLoadMetadataConfigFromEnv_PostgresRequiresDSN(t *testing.T) {
	t.Setenv("PETEFS_METADATA_BACKEND", "postgres")
	t.Setenv("PETEFS_PG_DSN", "")

	if _, err := LoadMetadataConfigFromEnv(); err == nil {
		t.Fatalf("expected error for postgres backend without DSN")
	}
}

func TestLoadMetadataConfigFromEnv_InvalidBackend(t *testing.T) {
	t.Setenv("PETEFS_METADATA_BACKEND", "wat")
	t.Setenv("PETEFS_PG_DSN", "")

	if _, err := LoadMetadataConfigFromEnv(); err == nil {
		t.Fatalf("expected error for invalid metadata backend")
	}
}

func TestMemoryMetadataStoreInit(t *testing.T) {
	store := &MemoryMetadataStore{}
	if err := store.Init(context.Background()); err != nil {
		t.Fatalf("Init() error = %v", err)
	}
	if got := store.Backend(); got != MetadataBackendMemory {
		t.Fatalf("Backend() = %q, want %q", got, MetadataBackendMemory)
	}
}
```

- [ ] **Step 2: Write `src/internal/metadata/metadata_postgres_test.go`**

```go
package metadata

import (
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// ---------------------------------------------------------------------------
// classifyMetadataErr
// ---------------------------------------------------------------------------

func TestClassifyMetadataErr_Nil(t *testing.T) {
	if got := classifyMetadataErr(nil); got != nil {
		t.Fatalf("expected nil, got %v", got)
	}
}

func TestClassifyMetadataErr_NoRows(t *testing.T) {
	got := classifyMetadataErr(sql.ErrNoRows)
	if !errors.Is(got, ErrMetadataNotFound) {
		t.Fatalf("expected ErrMetadataNotFound, got %v", got)
	}
	if !errors.Is(got, sql.ErrNoRows) {
		t.Fatal("original sql.ErrNoRows should be preserved in chain")
	}
}

func TestClassifyMetadataErr_UniqueViolation(t *testing.T) {
	pgErr := &pgconn.PgError{Code: "23505"}
	got := classifyMetadataErr(pgErr)
	if !errors.Is(got, ErrMetadataAlreadyExists) {
		t.Fatalf("expected ErrMetadataAlreadyExists, got %v", got)
	}
}

func TestClassifyMetadataErr_OtherPgError(t *testing.T) {
	pgErr := &pgconn.PgError{Code: "42P01"}
	got := classifyMetadataErr(pgErr)
	if !errors.As(got, &pgErr) {
		t.Fatal("non-unique PG error should be returned as-is")
	}
}

func TestClassifyMetadataErr_GenericError(t *testing.T) {
	orig := errors.New("network timeout")
	got := classifyMetadataErr(orig)
	if got != orig {
		t.Fatalf("generic error should be returned as-is, got %v", got)
	}
}

// ---------------------------------------------------------------------------
// metadataErrorClass
// ---------------------------------------------------------------------------

func TestMetadataErrorClass(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"already_exists", ErrMetadataAlreadyExists, "already_exists"},
		{"not_found", ErrMetadataNotFound, "not_found"},
		{"format", ErrMetadataFormatUnsupported, "format"},
		{"generic", errors.New("something"), "db"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := metadataErrorClass(tt.err); got != tt.want {
				t.Fatalf("metadataErrorClass() = %q, want %q", got, tt.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// buildRawNodes
// ---------------------------------------------------------------------------

func TestBuildRawNodes_Directory(t *testing.T) {
	now := time.Now()
	inodes := []inodeRow{
		{ID: 1, Kind: "dir", Mode: int64(os.ModeDir | 0o755), Size: 0, Mtime: now},
	}
	raws := buildRawNodes(1, inodes, nil)

	if len(raws) != 1 {
		t.Fatalf("expected 1 RawNode, got %d", len(raws))
	}
	r := raws[0]
	if r.InodeID != 1 {
		t.Fatalf("InodeID = %d, want 1", r.InodeID)
	}
	if !r.IsDir {
		t.Fatal("expected IsDir = true")
	}
	if r.Name != "/" {
		t.Fatalf("root name = %q, want /", r.Name)
	}
	if r.ParentID != 0 {
		t.Fatalf("root ParentID = %d, want 0", r.ParentID)
	}
}

func TestBuildRawNodes_FileWithEdge(t *testing.T) {
	now := time.Now()
	inodes := []inodeRow{
		{ID: 1, Kind: "dir", Mode: int64(os.ModeDir | 0o755), Size: 0, Mtime: now},
		{ID: 2, Kind: "file", Mode: int64(0o644), Size: 10, Mtime: now,
			ContentBackend: sql.NullString{String: "disk", Valid: true},
			ContentKey:     sql.NullString{String: "2.bin", Valid: true}},
	}
	edges := []edgeRow{
		{Parent: 1, Name: "hello.txt", Child: 2},
	}
	raws := buildRawNodes(1, inodes, edges)

	if len(raws) != 2 {
		t.Fatalf("expected 2 RawNodes, got %d", len(raws))
	}

	var fileRaw *RawNode
	for i := range raws {
		if raws[i].InodeID == 2 {
			fileRaw = &raws[i]
		}
	}
	if fileRaw == nil {
		t.Fatal("expected RawNode for inode 2")
	}
	if fileRaw.IsDir {
		t.Fatal("expected IsDir = false for file")
	}
	if fileRaw.Name != "hello.txt" {
		t.Fatalf("Name = %q, want hello.txt", fileRaw.Name)
	}
	if fileRaw.ParentID != 1 {
		t.Fatalf("ParentID = %d, want 1", fileRaw.ParentID)
	}
	if fileRaw.StorageBackend != "disk" {
		t.Fatalf("StorageBackend = %q, want disk", fileRaw.StorageBackend)
	}
}

func TestBuildRawNodes_NegativeSizeClampedToZero(t *testing.T) {
	inodes := []inodeRow{
		{ID: 1, Kind: "dir", Mode: int64(os.ModeDir | 0o755), Size: -5, Mtime: time.Now()},
	}
	raws := buildRawNodes(1, inodes, nil)
	if raws[0].Size != 0 {
		t.Fatalf("negative size should be clamped to 0, got %d", raws[0].Size)
	}
}
```

- [ ] **Step 3: Update `src/write_integration_test.go`**

Replace the package imports and var assignments:

```go
package main

import (
	"context"
	"os"
	"testing"
	"time"

	"bazil.org/fuse"
	"go.opentelemetry.io/otel/trace/noop"
	"src/internal/observability"
	"src/internal/storage"
)

func TestCreateAndWritePersistsToDisk(t *testing.T) {
	noopTracer := noop.NewTracerProvider().Tracer("test")
	observability.FsTracer = noopTracer
	observability.ReadTracer = noopTracer
	observability.WriteTracer = noopTracer

	st, err := storage.NewDiskStorage(t.TempDir())
	if err != nil {
		t.Fatalf("NewDiskStorage() error = %v", err)
	}

	now := time.Now()
	myFS := &FS{storage: st}
	root := &Node{
		ID:       1,
		fs:       myFS,
		Name:     "/",
		Mode:     os.ModeDir | 0o755,
		ModTime:  now,
		Children: map[string]*Node{},
	}
	myFS.root = root

	createReq := &fuse.CreateRequest{
		Name: "note.txt",
		Mode: 0o644,
	}
	createResp := &fuse.CreateResponse{}

	createdNode, createdHandle, err := root.Create(context.Background(), createReq, createResp)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	fileNode, ok := createdNode.(*Node)
	if !ok {
		t.Fatalf("Create() returned unexpected node type %T", createdNode)
	}
	fileHandle, ok := createdHandle.(*FileHandle)
	if !ok {
		t.Fatalf("Create() returned unexpected handle type %T", createdHandle)
	}

	persistedPath := st.PathFor(fileNode.ID)
	data, err := os.ReadFile(persistedPath)
	if err != nil {
		t.Fatalf("reading persisted file after Create() failed: %v", err)
	}
	if len(data) != 0 {
		t.Fatalf("expected empty persisted file after Create(), got %q", string(data))
	}

	writeReq := &fuse.WriteRequest{
		Offset: 0,
		Data:   []byte("hello disk"),
	}
	writeResp := &fuse.WriteResponse{}

	if err := fileHandle.Write(context.Background(), writeReq, writeResp); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	if writeResp.Size != len(writeReq.Data) {
		t.Fatalf("Write() response size = %d, want %d", writeResp.Size, len(writeReq.Data))
	}

	if got := string(fileNode.Content); got != "hello disk" {
		t.Fatalf("in-memory content = %q, want %q", got, "hello disk")
	}

	data, err = os.ReadFile(persistedPath)
	if err != nil {
		t.Fatalf("reading persisted file after Write() failed: %v", err)
	}
	if got := string(data); got != "hello disk" {
		t.Fatalf("persisted content = %q, want %q", got, "hello disk")
	}
}
```

- [ ] **Step 4: Delete the old test files**

```bash
rm src/metadata_test.go src/metadata_postgres_test.go
```

- [ ] **Step 5: Run all tests**

```bash
task test
```
Expected: all tests pass, including the new `internal/metadata` package tests.

- [ ] **Step 6: Commit**

```bash
git add src/internal/metadata/ src/write_integration_test.go
git add -u src/
git commit -m "refactor: migrate and rewrite tests for internal package split"
```

---

## Task 9: Final verification and cleanup

- [ ] **Step 1: Run full build and test suite**

```bash
task check
```
Expected: fmt clean, vet clean, all tests pass.

- [ ] **Step 2: Verify the src/ root only contains the expected files**

```bash
ls src/*.go
```
Expected output:
```
src/cmd.go
src/config.go
src/fs.go
src/main.go
src/read.go
src/tree.go
src/tree_test.go
src/version.go
src/write.go
src/write_integration_test.go
```

- [ ] **Step 3: Verify the internal package structure**

```bash
find src/internal -name "*.go" | sort
```
Expected output:
```
src/internal/metadata/metadata.go
src/internal/metadata/metadata_postgres.go
src/internal/metadata/metadata_postgres_test.go
src/internal/metadata/metadata_test.go
src/internal/observability/logger.go
src/internal/observability/otel.go
src/internal/storage/storage.go
```

- [ ] **Step 4: Final commit**

```bash
git add -u
git commit -m "chore: verify internal package split complete"
```
