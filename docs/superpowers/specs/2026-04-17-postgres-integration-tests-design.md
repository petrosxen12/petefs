# Design: Postgres Integration Tests with Testcontainers

**Date:** 2026-04-17
**Status:** Approved

## Problem

`PostgresMetadataStore` in `src/internal/metadata/` has no integration test coverage. The SQL schema bootstrap, inode allocation sequence, transactional writes, and the `LoadTree` round-trip have never run against a real Postgres instance. Unit tests cover only pure-Go helpers (`classifyMetadataErr`, `buildRawNodes`, etc.).

## Goal

Add integration tests that exercise every public method of `PostgresMetadataStore` against a real Postgres container, run automatically in CI when relevant files change.

## Design

### File Structure

One new file:

```
src/internal/metadata/postgres_integration_test.go
```

Build tag: `//go:build integration`, package `metadata` (same package — allows access to unexported types `inodeRow`, `edgeRow`).

Excluded from `go test ./...`; only included via `go test -tags integration ./...`.

### Container Lifecycle — TestMain (Option B)

`TestMain` manages a single container per test run:

1. Start a `postgres:16-alpine` container via testcontainers-go with database `petefs_test`
2. Call `NewPostgresMetadataStore(dsn)` + `store.Init(ctx)` to bootstrap schema once
3. Expose `*sql.DB` and `*PostgresMetadataStore` as package-level test variables
4. Defer container termination via `container.Terminate(ctx)`

Each test calls `t.Cleanup(func() { truncateTables(t, db) })` at the top to reset state between tests. Truncation order respects foreign keys:

```sql
DELETE FROM dir_entries;
DELETE FROM inodes;
DELETE FROM fs_meta;
ALTER SEQUENCE inode_id_seq RESTART WITH 1000;
```

Tests that need a bootstrapped schema call `store.Init(ctx)` themselves — this naturally exercises idempotency.

### Test Cases

| Test | What it asserts |
|---|---|
| `TestInit_FreshDatabase` | Creates schema + root inode + `fs_meta` row on blank DB |
| `TestInit_Idempotent` | Calling `Init` twice doesn't error or duplicate rows |
| `TestInit_FormatVersionMismatch` | Manually insert wrong version → `ErrMetadataFormatUnsupported` |
| `TestAllocateInodeID_Monotonic` | Three consecutive allocations return strictly increasing IDs ≥ 1000 |
| `TestCreateDir_Persists` | Dir appears in `inodes` + `dir_entries` with correct `kind='dir'` |
| `TestCreateDir_Duplicate` | Same parent+name twice → `ErrMetadataAlreadyExists` |
| `TestCreateFile_Persists` | File row has `content_backend` + `content_key` set correctly |
| `TestCreateFile_Duplicate` | Same inode ID twice → `ErrMetadataAlreadyExists` |
| `TestUpdateFileAfterWrite_UpdatesRow` | `size`, `mtime`, `version` all change in DB |
| `TestUpdateFileAfterWrite_MissingInode` | Non-existent inode ID → `ErrMetadataNotFound` |
| `TestLoadTree_RoundTrip` | Create root dir + subdir + file → `LoadTree` returns correct `[]RawNode` |

The round-trip test is highest value: it is the only test that exercises `fetchTreeData` + `buildRawNodes` against a real DB end-to-end.

### Dependency

Add `testcontainers-go` and `testcontainers-go/modules/postgres` to `go.mod`:

```
github.com/testcontainers/testcontainers-go
github.com/testcontainers/testcontainers-go/modules/postgres
```

### CI Design

Two jobs in `.github/workflows/ci.yml`:

**Job: `test`** — every push/PR, no Docker required
```yaml
- run: go test ./...
```

**Job: `integration`** — triggered only when core files change
```yaml
on:
  push:
    paths:
      - 'src/internal/metadata/**'
      - 'src/internal/storage/**'
      - 'go.mod'
      - 'go.sum'
  pull_request:
    paths:
      - 'src/internal/metadata/**'
      - 'src/internal/storage/**'
      - 'go.mod'
      - 'go.sum'
```

GitHub `ubuntu-latest` runners have Docker pre-installed — testcontainers-go works without a `services:` block.

```yaml
- run: go test -tags integration -timeout 120s ./src/internal/metadata/...
```

### Taskfile Addition

```yaml
test:integration:
  desc: Run integration tests (requires Docker)
  dir: src
  cmds:
    - go test -tags integration -timeout 120s -v ./internal/metadata/...
```

## Out of Scope

- Testing `MemoryMetadataStore` (it's a stub returning `ErrMetadataUnimplemented`)
- Testing rename/delete/truncate flows (those methods don't exist yet)
- Parallelising container startup across packages (only one package needs a container right now)
