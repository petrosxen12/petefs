# Multi-Tier Storage for PeteFS

## Overview

Replace the current in-memory-only `Content []byte` storage in `Node` with a two-tier storage architecture: in-memory for small files and blob storage (S3/GCS) for large files.

## Why Two Tiers (Not Three)

Originally considered a three-tier approach (memory → Redis → blob storage), but Redis introduces a durability concern — if Redis goes down, data is lost. A relational database is an option but is poorly suited for storing raw file content (BLOB overhead, SQL parsing, WAL). The simplest and most effective design is:

- **In-memory**: small files (e.g., < 64KB) — fast, no network hop
- **Blob storage**: large files (e.g., >= 64KB) — durable, built for large binary data

## Storage Interface

Both backends implement the same interface (e.g., `Read`, `Write`, `Delete` keyed by inode ID). This allows:

- The storage manager to route to the correct backend without the FUSE layer knowing about tiers
- Easy testing via mock backends
- Adding new tiers later without changing the FUSE read/write code

## FUSE Write Behavior

Writes in FUSE are incremental. The kernel splits writes into ~128KB chunks, each arriving as a separate `Write` call with an offset. A single `os.WriteFile` of 1MB becomes ~8 `Write` calls. This means:

- We don't know the final file size during writes
- Tier decisions should be made when a size threshold is crossed during `Write`, not deferred entirely to `Release`
- Deferring to `Release` risks holding large files in memory for the entire lifetime of the file handle (which persists until all fds are closed, including across `fork`/`dup`)

## Tier Migration Strategy

**Promotion (memory → blob):** During `Write`, if `node.Size` crosses the threshold:
1. Push current `Content` to blob storage via the storage interface
2. Clear `node.Content` to free memory
3. Update `node.StorageTier` to blob
4. Subsequent writes go directly to blob storage

**Demotion (blob → memory):** If a file in blob storage is truncated or overwritten to below the threshold:
1. Fetch content from blob storage
2. Store in `node.Content`
3. Delete from blob storage
4. Update `node.StorageTier` to memory

## Implementation Steps

1. **Define a storage interface** with `Read`, `Write`, and `Delete` methods that both backends implement.
2. **Implement in-memory backend** — wraps the existing `Content []byte` behavior behind the interface.
3. **Implement blob storage backend** — uses S3/GCS API calls, keyed by inode ID.
4. **Add `StorageTier` field to `Node`** — tracks where content currently lives (memory or blob).
5. **Add a storage manager** — holds references to both backends, handles tier decisions and migrations based on size thresholds.
6. **Modify `Write` in `write.go`** — after writing, check size against threshold and trigger promotion if needed.
7. **Modify `Read` in `read.go`** — check `StorageTier`, fetch from the correct backend via the storage interface.
8. **Handle tier demotion** — migrate back to memory when file size drops below threshold.
9. **Add connection setup in `main.go`** — initialize blob storage client, wire storage manager into `FS`.
10. **Add configuration via environment variables** — blob storage credentials/bucket, size threshold.
11. **Add metrics in `otel.go`** — counters for tier migrations, backend read/write latency, per-tier usage.

## Open Questions

- What size threshold to use for the tier boundary (64KB? 128KB? configurable?)
- How to handle reads at arbitrary offsets from blob storage (S3 supports range requests, GCS does too)
- Should there be a local disk cache for frequently accessed blob-tier files?
