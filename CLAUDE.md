# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

PeteFS is a FUSE (Filesystem in Userspace) filesystem written in Go. It mounts as a regular directory and supports read/write operations with automatic extension-based file organization (e.g., `file.txt` is stored under `txt/file.txt`; files without extensions go to `other/`).

File content is kept in memory for active access and is also persisted to a disk-backed storage layer (`Storage` interface + `DiskStorage` backend). Metadata backend is configurable (`memory` or `postgres`), with postgres mode restoring the filesystem tree from the metadata DB on startup.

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
task test:integration   # Run postgres integration tests (requires Docker)
task fmt                # Format code
task vet                # Run go vet
task lint               # Run golangci-lint
task check              # Run fmt + vet + test together
task deps               # Download and verify dependencies
task tidy               # Tidy go.mod/go.sum
task release:build      # Cross-compile linux/amd64 and linux/arm64 binaries into dist/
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

Runtime configuration is loaded via Viper. CLI flags take precedence over environment variables.

| Variable | Default | Description |
|---|---|---|
| `PETEFS_LOG_LEVEL` | info | Logging level (debug, info, warn, error, silent) |
| `PETEFS_TRACING` | true | Enable OpenTelemetry tracing |
| `PETEFS_TRACE_STDOUT` | false | Export traces to stdout instead of Jaeger |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | http://localhost:4318 | Jaeger OTLP endpoint |
| `PETEFS_METRICS` | true | Enable Prometheus metrics |
| `PETEFS_METRICS_PORT` | 2223 | Prometheus metrics port |
| `PETEFS_DATA_DIR` | `./.petefs-data` | Directory for disk-backed persisted file blobs |
| `PETEFS_METADATA_BACKEND` | memory | Metadata backend (`memory` or `postgres`) |
| `PETEFS_PG_DSN` | — | PostgreSQL DSN used when `PETEFS_METADATA_BACKEND=postgres` |

## Releases & Versioning

### Conventional Commits

All commits must follow [Conventional Commits](https://www.conventionalcommits.org/). This drives automatic changelog generation and version bumping via release-please.

Common prefixes:
- `feat:` — new feature (bumps minor version)
- `fix:` — bug fix (bumps patch version)
- `chore:` / `docs:` / `refactor:` / `test:` — no version bump
- `feat!:` or any type with `BREAKING CHANGE:` footer — bumps major version

### Release Flow (release-please)

1. Merge conventional-commit PRs into `master` — release-please opens/updates a Release PR that bumps `CHANGELOG.md` and `.release-please-manifest.json`.
2. Merge the Release PR — release-please creates a GitHub Release and git tag (e.g. `v0.2.0`).
3. The `release-build` workflow fires on the published release and uploads `linux/amd64` and `linux/arm64` `.tar.gz` binaries plus a `checksums.txt` to the GitHub Release.

### Schema Versioning

The Postgres metadata schema version is tracked by:

- `metadata.MetadataFormatVersion` constant in `src/internal/metadata/metadata.go`
- `fs_meta.storage_format_version` column validated on every startup
- SQL migration files in `migrations/` (e.g. `migrations/0001_init.sql`)

When changing the schema:
1. Increment `MetadataFormatVersion`.
2. Add a new numbered SQL file: `migrations/NNNN_<short_name>.sql`.
3. Call out the schema version change and rollback safety in the release PR description.

The binary's `--version` output includes the supported schema version (`schema: vN`).

## Architecture

Source lives in `src/`. The FUSE core and CLI stay flat in `src/` as `package main`; infrastructure concerns are extracted into `src/internal/` packages.

### `src/` — FUSE core and CLI

- **main.go** — Entry point; calls `Execute()` from `cmd.go`. Builds the in-memory node tree via `buildNodeTree` on postgres startup.
- **cmd.go** — Cobra root command: parses CLI flags, initializes logging/tracing/metrics via `observability.Init*()`, and calls `mountAndServeFS()`.
- **config.go** — Viper configuration bootstrap (`ensureConfig`, `sync.Once`-guarded): binds env vars, sets defaults, and maps Cobra flags to Viper keys.
- **version.go** — Build-time version string (`version`, `commit`, `buildDate`) injected via ldflags; exposed via `VersionString()`.
- **fs.go** — Core data structures: `Node` (unified inode for files and directories with `sync.RWMutex`), `FileHandle`, `FS` (root container), and helper logic for metadata-mode behavior.
- **tree.go** — Tree assembly from persisted state: `buildNodeTree`, `wireNodeTree`, `syncInodeCounter`. Called at startup in postgres mode to reconstruct the in-memory node tree from `[]metadata.RawNode`.
- **read.go** — FUSE read interfaces: `Attr`, `Open`, `Lookup`, `ReadDirAll`, `Read`. Each operation is wrapped in an OTEL span and records metrics.
- **write.go** — FUSE write interfaces: `Create`, `Mkdir`, `Write`, `Setattr` (size only). In postgres metadata mode, these persist metadata changes via `MetadataStore`.

### `src/internal/` — infrastructure packages

- **observability/** — Exported loggers (`FsLogger`, `ReadLogger`, `WriteLogger`), tracers, and metric vars. `InitLogger()`, `InitTracing()`, `InitMetrics()` are called from `cmd.go` at startup.
- **storage/** — `Storage` interface and `DiskStorage` backend: stores one content blob per inode on local disk. Exports `BlobKeyForInode`, `BackendDisk`.
- **metadata/** — `MetadataStore` interface, `RawNode` persistence struct (no FUSE types), `MemoryMetadataStore` stub, `PostgresMetadataStore`: schema bootstrap, inode allocation, tree load. `LoadTree` returns `(rootID, []RawNode, error)`; tree assembly is the caller's responsibility.

### Key Patterns

- **FUSE interfaces**: `Node` implements `fs.Node`, `fs.HandleReadDirAller`, `fs.NodeStringLookuper`, `fs.NodeCreater`, `fs.NodeMkdirer`, `fs.NodeOpener`, `fs.HandleReader`, `fs.HandleWriter` from `bazil.org/fuse/fs`.
- **Thread safety**: `sync.RWMutex` on every node — `RLock` for reads, `Lock` for writes. Lock a parent before its child, and lock a node before touching its `Children`.
- **Error handling**: FUSE errors via `fuse.Errno(syscall.ENOENT)` etc.
- **Observability**: Filesystem operations create OTEL spans and Prometheus metrics; storage and metadata backends emit their own counters/errors/latency metrics.
- **Persistence behavior**: Reads serve from in-memory `Node.Content`; each write persists only the changed bytes with `Storage.WriteAt`, in place and without `fsync`; truncate rewrites the whole blob. In postgres mode, metadata is persisted in PostgreSQL and restored on startup.

### Monitoring

`docker-compose.yml` runs Prometheus + Grafana. Pre-configured dashboard in `grafana/dashboards/` includes separate sections for filesystem/FUSE metrics and storage-layer metrics; metadata metrics are available from the `/metrics` endpoint and can be added to Grafana as needed.

## Current Limitations

- Full metadata semantics are not complete yet (rename, delete, links and `fsync` are not implemented).
- Grafana `admin/admin` credentials in `docker-compose.yml` only apply on first startup; existing `grafana-data` volume may retain an older password.
