# PeteFS

PeteFS is a toy FUSE filesystem in Go with:

- file/directory read/write support
- automatic extension-based organization (for example `foo.txt` under `txt/`)
- local disk persistence for file content (inode-keyed blobs)
- OpenTelemetry tracing + Prometheus metrics + Grafana dashboard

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

PeteFS now persists file content to disk through a `Storage` interface (`src/storage.go`).

- Current backend: local disk (`DiskStorage`)
- Storage path: `PETEFS_DATA_DIR` (default `./.petefs-data`)
- Writes are persisted via temp-file + rename (`.tmp` -> final) for safer updates

Current limitation:

- File content is persisted, but full filesystem metadata/tree restore on startup is not implemented yet.

## Development

Useful commands:

```bash
task build
task test
task check
task observability:start
task observability:stop
```
