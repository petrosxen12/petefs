# PeteFS

PeteFS is a toy FUSE filesystem in Go with:

- file/directory read/write support
- automatic extension-based organization (for example `foo.txt` under `txt/`)
- local disk persistence for file content (inode-keyed blobs)
- metadata backend abstraction with `memory` and `postgres` modes
- OpenTelemetry tracing + Prometheus metrics + Grafana dashboard

## Interactive Course

An interactive, browser-based course walking through how PeteFS works — from FUSE architecture to thread safety, persistence, and observability:

```bash
open petefs-systems-course/index.html
```

Five modules: FUSE architecture · the Node data structure · RWMutex concurrency · dual-layer persistence with Postgres schema and animated tree restoration · the observability stack.

The course is built from Zara Zhang's [codebase-to-course](https://github.com/zarazhangrui/codebase-to-course) template. The template's files are not covered by this repo's MIT license.

## Quick Start

Requirements:

- Go
- FUSE support (`fusermount`)
- [Task](https://taskfile.dev/) (optional, but recommended)

Run PeteFS:

```bash
task run
```

Default mount point:

- `/tmp/petefs_mount`

## Observability

Start Prometheus + Grafana:

```bash
task monitoring:start
```

Endpoints:

- Grafana: `http://localhost:3000`
- Prometheus: `http://localhost:9090`
- PeteFS metrics: `http://localhost:2223/metrics`

Grafana default credentials (first startup only):

- username: `admin`
- password: `admin`

Note: if the Grafana volume already exists, the stored password may differ.

## Storage Layer

PeteFS persists file content to disk through a `Storage` interface (`src/internal/storage/storage.go`).

- Current backend: local disk (`DiskStorage`)
- Storage path: `PETEFS_DATA_DIR` (default `./.petefs-data`)
- Writes are persisted via temp-file + rename (`.tmp` -> final) for safer updates

## Metadata Layer

Metadata backend is selected with `PETEFS_METADATA_BACKEND`:

- `memory` (default): in-memory metadata tree (dev mode)
- `postgres`: metadata stored in PostgreSQL and restored on startup

Postgres mode requires:

- `PETEFS_PG_DSN` (connection string)

In postgres mode, PeteFS bootstraps metadata schema/tables and root inode if needed.

Current limitations:

- Rename/delete metadata paths are not implemented yet.
- Read path still serves from in-memory node content; content bytes are reloaded from disk during postgres startup restore.

## Development

Useful commands:

```bash
task build
task test
task test:integration   # postgres integration tests (requires Docker)
task check
task observability:start
task observability:stop
```

## Configuration

Runtime configuration is loaded with Viper. Values can be set via environment variables or CLI flags (flags take precedence):

```bash
# Environment variables
export PETEFS_LOG_LEVEL=debug
export PETEFS_METADATA_BACKEND=postgres
task run

# CLI flags (override env vars)
petefs --log-level=debug --metadata-backend=postgres /tmp/petefs_mount
```

Available flags: `--log-level`, `--data-dir`, `--metadata-backend`, `--pg-dsn`. Run `petefs --help` for details.

Check the running version:

```bash
petefs --version
```
