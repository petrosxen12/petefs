# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

PeteFS is a FUSE (Filesystem in Userspace) filesystem written in Go. It mounts as a regular directory and supports read/write operations with automatic extension-based file organization (e.g., `file.txt` is stored under `txt/file.txt`; files without extensions go to `other/`).

File content is kept in memory for active access and is also persisted to a disk-backed storage layer (`Storage` interface + `DiskStorage` backend).

## Build & Development Commands

This project uses [Task](https://taskfile.dev/) as its task runner. All commands run from the project root.

```bash
task build              # Build binary to build/petefs
task build:debug        # Build with debug symbols
task run                # Unmount stale mounts, build, and run (mount point: /tmp/petefs_mount)
task dev                # Same as run
task watch              # Watch for changes and rebuild (requires watchexec)
task clean              # Remove build artifacts
task clean:all          # Remove build artifacts and task cache

task test               # Run all tests
task test:coverage      # Generate coverage report
task fmt                # Format code
task vet                # Run go vet
task lint               # Run golangci-lint
task check              # Run fmt + vet + test together
task deps               # Download and verify dependencies
task tidy               # Tidy go.mod/go.sum
```

### Observability Stack

```bash
task jaeger:start       # Jaeger tracing UI on :16686
task monitoring:start   # Prometheus (:9090) + Grafana (:3000, admin/admin)
task observability:start # Both Jaeger and monitoring
task observability:stop  # Stop everything
```

Metrics endpoint: `http://localhost:2223/metrics`

### Environment Variables

| Variable | Default | Description |
|---|---|---|
| `PETEFS_LOG_LEVEL` | info | Logging level (debug, info, warn, error, silent) |
| `PETEFS_TRACING` | true | Enable OpenTelemetry tracing |
| `PETEFS_TRACE_STDOUT` | false | Export traces to stdout instead of Jaeger |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | http://localhost:4318 | Jaeger OTLP endpoint |
| `PETEFS_METRICS` | true | Enable Prometheus metrics |
| `PETEFS_METRICS_PORT` | 2223 | Prometheus metrics port |
| `PETEFS_DATA_DIR` | `./.petefs-data` | Directory for disk-backed persisted file blobs |

## Architecture

All source is in `src/` under a single `main` package:

- **main.go** — Entry point. Creates the filesystem, initializes logging/tracing/metrics, mounts via FUSE, handles graceful shutdown on signals.
- **fs.go** — Core data structures: `Node` (unified inode for files and directories with `sync.RWMutex`), `FileHandle`, `FS` (root container). Atomic inode counter via `atomic.AddUint64`.
- **storage.go** — Persistence abstraction (`Storage`) and disk-backed implementation (`DiskStorage`) storing one blob per inode on local disk.
- **read.go** — FUSE read interfaces: `Attr`, `Open`, `Lookup`, `ReadDirAll`, `Read`. Each operation is wrapped in an OTEL span and records metrics.
- **write.go** — FUSE write interfaces: `Create`, `Mkdir`, `Write`. File creation auto-organizes into extension subdirectories and persists file content through the storage interface.
- **logger.go** — Zerolog-based structured logging with component-scoped loggers (`fsLogger`, `readLogger`, `writeLogger`).
- **otel.go** — OpenTelemetry tracing setup (Jaeger/stdout exporters) and Prometheus metrics for filesystem operations plus storage backend counters/errors/bytes and latency histogram.

### Key Patterns

- **FUSE interfaces**: `Node` implements `fs.Node`, `fs.HandleReadDirAller`, `fs.NodeStringLookuper`, `fs.NodeCreater`, `fs.NodeMkdirer`, `fs.NodeOpener`, `fs.HandleReader`, `fs.HandleWriter` from `bazil.org/fuse/fs`.
- **Thread safety**: `sync.RWMutex` on every node — `RLock` for reads, `Lock` for writes.
- **Error handling**: FUSE errors via `fuse.Errno(syscall.ENOENT)` etc.
- **Observability**: Filesystem operations create OTEL spans and Prometheus metrics; storage backend operations also emit Prometheus counters/errors/bytes and latency histogram labeled by backend/operation.
- **Persistence behavior**: Reads currently serve from in-memory `Node.Content`; writes are mirrored to disk through `Storage`.

### Monitoring

`docker-compose.yml` runs Prometheus + Grafana. Pre-configured dashboard in `grafana/dashboards/` includes separate sections for filesystem/FUSE metrics and storage-layer metrics. See `MONITORING.md` for Prometheus query examples and troubleshooting.

## Current Limitations

- Disk persistence covers file content writes, but full filesystem metadata/tree restore on process startup is not implemented yet.
- Grafana `admin/admin` credentials in `docker-compose.yml` only apply on first startup; existing `grafana-data` volume may retain an older password.
