# Design: src/ Package Split for Navigability

**Date:** 2026-04-16  
**Status:** Approved  
**Goal:** Improve codebase navigability by extracting independent infrastructure units into `internal/` packages, leaving the FUSE core and CLI as the primary reading surface in `src/`.

---

## Motivation

All 15 source files currently share `package main`. A new reader has no structural signal about what belongs to what concern. The split makes the mental model explicit: `src/` is *what the filesystem does*, `internal/` is *what it depends on*.

---

## Package Structure

```
src/
  internal/
    storage/
      storage.go             # Storage interface + DiskStorage
    metadata/
      metadata.go            # MetadataBackend, MetadataConfig, MetadataStore interface,
                             # MemoryMetadataStore, NewMetadataStore, LoadMetadataConfigFromEnv
      metadata_postgres.go   # PostgresMetadataStore
    observability/
      logger.go              # zerolog setup, exported loggers
      otel.go                # tracing + Prometheus metrics init, exported metric vars
  main.go
  cmd.go
  config.go
  version.go
  fs.go                      # Node, FileHandle, FS (FUSE core types)
  read.go                    # FUSE read operations
  write.go                   # FUSE write operations
```

Module name stays `src`. Import paths: `src/internal/storage`, `src/internal/metadata`, `src/internal/observability`. No `go.mod` changes required.

---

## Import Cycle Resolution

`MetadataStore.LoadTree` currently takes `*FS` and returns `*Node`, both defined in `main`. Extracting metadata as its own package creates a circular import. Resolution: `LoadTree` returns raw record data; `main` builds the in-memory `Node` tree from it.

```go
// internal/metadata — no FUSE types
type RawNode struct {
    InodeID        uint64
    ParentID       uint64
    Name           string
    IsDir          bool
    Mode           os.FileMode
    Size           uint64
    StorageBackend string
    StorageKey     string
    CreatedAt      time.Time
    ModifiedAt     time.Time
}

// Updated interface method
LoadTree(ctx context.Context) ([]RawNode, error)
```

The `main` package walks `[]RawNode` and constructs the `Node` tree. This separation is correct regardless: metadata owns *what is persisted*, main owns *how it is represented in memory*.

`MemoryMetadataStore.LoadTree` returns `nil, nil` (unchanged behaviour).

---

## Observability API

Loggers and metric vars become exported package-level globals in `internal/observability`. Call sites change from bare identifiers to qualified names:

```go
// Before
readLogger.Info()...
fsReadCounter.Add(...)

// After
observability.ReadLogger.Info()...
observability.FsReadCounter.Add(...)
```

Exported vars:
- `FsLogger`, `ReadLogger`, `WriteLogger` — `zerolog.Logger`
- All metric counters/histograms currently defined in `otel.go`

Init functions `InitLogger()`, `InitTracing()`, `InitMetrics()` remain; called from `cmd.go` during startup.

Struct injection was considered and rejected: the global pattern is simpler and better for navigability at this project's scale.

---

## Tests

| File | Moves to | Package changes to |
|---|---|---|
| `metadata_test.go` | `internal/metadata/` | `package metadata` |
| `metadata_postgres_test.go` | `internal/metadata/` | `package metadata` |
| `write_integration_test.go` | stays in `src/` | `package main` (unchanged) |

`metadata_postgres_test.go` currently constructs `*Node` values directly. After the move, those tests must be restructured to work with `RawNode` — consistent with the `LoadTree` interface change. The tests verify tree-building logic, which now belongs to `main`; the metadata tests should focus on the persistence layer (DB queries, error classification, schema bootstrap).

---

## Out of Scope

- Renaming the module from `src` to a fully-qualified path (separate concern)
- Extracting `cmd/` entry point (low navigability gain for the disruption)
- Struct-injection for observability (not needed at this scale)
- Any changes to FUSE operation logic in `read.go` / `write.go`
