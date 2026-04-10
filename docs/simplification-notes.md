# PR Simplification Notes

- **Date:** 2026-04-10
- **Branch:** feature/postgres-metadata-mvp
- **Commit:** 1ace414

## Changes Made

### 1. Removed dead code

- **`MetadataInodeRecord` struct** (`metadata.go`): Defined but never referenced anywhere in the codebase. It was likely planned for future use but adds noise to the PR without serving a purpose.

- **`HealthCheck` method** (`metadata_postgres.go`): Existed only on the concrete `PostgresMetadataStore` type but was not part of the `MetadataStore` interface and was never called. Dead code that misleads readers into thinking health checking is wired up.

- **`maxInt64` helper** (`metadata_postgres.go`): Go 1.21+ provides the `max()` builtin. Since `go.mod` targets Go 1.25, this custom helper was unnecessary. Replaced the single call site with `max(r.Size, 0)`.

### 2. Changed `Backend()` return type from `string` to `MetadataBackend`

The interface method `Backend()` returned `string`, forcing every comparison to cast via `string(MetadataBackendPostgres)`. Since `MetadataBackend` is already a named string type, returning it directly eliminates casts at call sites and prevents typo-based bugs. The compiler now catches mismatched comparisons.

### 3. Fixed `classifyMetadataErr` to preserve original error context

Previously, when a `sql.ErrNoRows` or PG unique-violation was detected, the function returned a bare sentinel (`ErrMetadataNotFound` or `ErrMetadataAlreadyExists`), discarding the original error's query context, constraint name, etc. Now uses Go 1.20+ multi-error wrapping (`fmt.Errorf("%w: %w", ...)`) so both the sentinel and the original error are preserved. This makes debugging significantly easier without breaking `errors.Is()` checks.

### 4. Removed redundant nil check in `allocateInodeID`

`allocateInodeID` checked `f != nil` before calling `f.usesPostgresMetadata()`, but `usesPostgresMetadata` already handles a nil receiver. The outer check was redundant and added confusion about which layer owns the nil guard.

### 5. Replaced hardcoded `"disk"` with `storageBackendDisk` constant

`write.go` passed the literal string `"disk"` to `CreateFile`, but `storage.go` already defines `const storageBackendDisk = "disk"`. Using the constant prevents drift if the backend name ever changes and makes the relationship between storage and metadata layers explicit.

### 6. Deduplicated blob key naming pattern

`blobKeyForInode` on `*FS` and `DiskStorage.pathFor` both produced the `"%d.bin"` pattern independently. If the naming convention changed, it would need updating in two places — and since the key is persisted in PostgreSQL's `content_key` column, a mismatch would silently break blob loading on restart.

Fix: made `blobKeyForInode` a package-level function (it uses no `FS` state) and updated `DiskStorage.pathFor` to call it. Single source of truth.

## Flagged for Follow-up (Not Fixed Here)

These are architectural issues identified during review that are too large for a cleanup pass:

| Issue | Severity | Notes |
|---|---|---|
| Synchronous postgres UPDATE on every FUSE Write | High | Every write chunk does memory + disk + postgres round-trip. Could defer metadata updates to Flush/Release. |
| No `Close()` on MetadataStore | Medium | `sql.DB` connection pool is never drained on shutdown. |
| Two separate transactions for ext-dir + file creation | Medium | If process crashes between CreateDir and CreateFile, orphaned extension dir remains in postgres. |
| Sequential disk reads in LoadTree | Medium | Each file inode triggers a synchronous `storage.Read` at startup. Could parallelize. |
| Non-atomic blob + metadata on Write | Medium | If metadata UPDATE fails after blob write, disk and metadata are out of sync (acknowledged in log). |
| `MemoryMetadataStore` returns errors instead of no-ops | Medium | Interface methods return `ErrMetadataUnimplemented` — misleading contract if any code path accidentally calls them. |
| No connection pool tuning | Low | `sql.Open` with default pool settings; unlimited max open conns, only 2 idle conns. |
| `nextInode()` still callable in postgres mode | Low | The global atomic counter coexists with the DB sequence; accidental `nextInode()` calls could produce colliding IDs. |

### 7. Extracted shared `createInodeEntry` helper for CreateDir/CreateFile

`CreateDir` and `CreateFile` had identical transaction boilerplate: begin tx, insert inode, insert dir_entry, commit. The only differences were the inode INSERT SQL columns and mode bit handling. Extracted a shared `createInodeEntry(ctx, parentID, name, mode, inodeID, now, isDir, backend, key)` that owns the transaction lifecycle and SQL branching. The public methods now delegate to it, keeping their own `withMetrics` wrappers so per-operation metric labels (`create_dir` / `create_file`) are preserved. Also modernized `[]interface{}` to `[]any`.

### 8. Decomposed `LoadTree` into four named phases

`LoadTree` was a single ~120-line function doing four distinct things. Extracted each phase into a named helper with a doc comment:

- `fetchTreeData` — bulk-loads root ID, inodes, and dir_entries from postgres (method on `*PostgresMetadataStore`)
- `buildNodes` — creates disconnected `*Node` structs and loads file content from disk (pure function)
- `wireTree` — applies dir_entry edges to connect parent/child relationships (pure function)
- `syncInodeCounter` — advances the global atomic counter past restored IDs (pure function)

`LoadTree` itself is now a 15-line orchestrator. The `inodeRow` and `edgeRow` types were promoted from function-local to file-level so the helpers can share them. A doc comment on `LoadTree` documents the four phases and explicitly calls out the three known inefficiencies (no pagination, sequential disk reads, dual inode allocators).
