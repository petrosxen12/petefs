# PeteFS: A FUSE Filesystem in Go

## How the Current Implementation Works

---

## 1. What is PeteFS?

PeteFS is a **FUSE (Filesystem in Userspace)** filesystem written in Go that:

- Mounts as a regular directory (e.g., `/tmp/petefs_mount`)
- Supports standard read/write file operations
- **Automatically organizes files by extension** (e.g., `file.txt` goes into `txt/file.txt`)
- Keeps file content **in memory** for fast access
- **Persists content to disk** via a pluggable storage backend
- Provides full **observability** through OpenTelemetry tracing and Prometheus metrics

---

## 2. Architecture Overview

All source lives in `src/` under a single `main` package:

```
src/
├── main.go       # Entry point, FUSE mounting, signal handling
├── fs.go         # Core data structures: Node, FileHandle, FS
├── storage.go    # Persistence: Storage interface + DiskStorage
├── read.go       # FUSE read operations: Attr, Open, Lookup, ReadDirAll, Read
├── write.go      # FUSE write operations: Create, Mkdir, Write
├── logger.go     # Structured logging (zerolog)
└── otel.go       # Tracing (OpenTelemetry/Jaeger) + Metrics (Prometheus)
```

**Key dependency:** [`bazil.org/fuse`](https://github.com/bazil/fuse) — the Go library that bridges the kernel FUSE interface.

---

## 3. Core Data Structures

> **Reference:** [`src/fs.go`](../src/fs.go)

### 3.1 Node — The Unified Inode

A single `Node` struct represents **both files and directories**, similar to how Unix inodes work:

```go
// fs.go:33-52
type Node struct {
    mu      sync.RWMutex   // Per-node lock for thread safety
    fs      *FS            // Back-reference to the filesystem

    ID      uint64         // Unique inode number
    Name    string         // File or directory name
    Mode    os.FileMode    // Permissions + type (dir/file)
    Size    uint64         // Size in bytes
    ModTime time.Time      // Last modification time
    Parent  *Node          // Parent directory (nil for root)

    Children map[string]*Node  // Directory entries (dirs only)
    Content  []byte            // File data (files only)
}
```

Whether a node is a file or directory is determined by `Mode.IsDir()`.

### 3.2 FileHandle — Open File Reference

```go
// fs.go:54-57
type FileHandle struct {
    node *Node
}
```

A lightweight wrapper returned when a file is opened. Implements `fs.HandleReader` and `fs.HandleWriter`.

### 3.3 FS — The Filesystem Root

```go
// fs.go:59-64
type FS struct {
    mu      sync.RWMutex
    root    *Node       // Root directory
    storage Storage     // Pluggable persistence backend
}
```

### 3.4 Inode Allocation

```go
// fs.go:14-19
var inodeCounter uint64 = 1

func nextInode() uint64 {
    return atomic.AddUint64(&inodeCounter, 1)
}
```

Inodes are allocated atomically — no lock needed, safe across goroutines.

---

## 4. FUSE Interface Contracts

> **Reference:** [`src/fs.go:22-31`](../src/fs.go)

The code uses compile-time interface checks to guarantee `Node` and `FileHandle` satisfy the required FUSE interfaces:

```go
var _ fs.Node                = (*Node)(nil)       // Attr()
var _ fs.HandleReadDirAller  = (*Node)(nil)       // ReadDirAll()
var _ fs.NodeStringLookuper  = (*Node)(nil)       // Lookup()
var _ fs.NodeCreater         = (*Node)(nil)       // Create()
var _ fs.NodeMkdirer         = (*Node)(nil)       // Mkdir()
var _ fs.NodeOpener          = (*Node)(nil)       // Open()

var _ fs.HandleReader        = (*FileHandle)(nil) // Read()
var _ fs.HandleWriter        = (*FileHandle)(nil) // Write()
```

---

## 5. Startup & Mounting

> **Reference:** [`src/main.go`](../src/main.go)

### 5.1 Filesystem Initialization (`NewFS`)

```go
// main.go:17-85
func NewFS(dataDir string) (*FS, error)
```

1. Creates a `DiskStorage` backend pointing at `dataDir` (default: `.petefs-data`)
2. Creates the **root node** (inode 1, mode `0755 | ModeDir`)
3. Seeds the filesystem with an initial `txt/` directory and `hello.txt` file
4. Persists the seed content to disk

### 5.2 Mount & Serve (`main`)

```go
// main.go:87-172
func main()
```

Startup sequence:
1. **`initLogger()`** — Configures zerolog with `PETEFS_LOG_LEVEL`
2. **`initTracing(ctx)`** — Sets up OpenTelemetry (Jaeger or stdout)
3. **`initMetrics(ctx)`** — Starts Prometheus HTTP endpoint
4. **`fuse.Unmount(mountpoint)`** — Cleans any stale mount
5. **`fuse.Mount(mountpoint, ...)`** — Connects to the kernel FUSE driver
6. **`fs.Serve(c, myfs)`** — Starts the request loop, dispatching FUSE ops to `Node` methods
7. **Signal handler** — Catches SIGINT/SIGTERM for graceful unmount

---

## 6. Read Path

> **Reference:** [`src/read.go`](../src/read.go)

All read operations acquire `RLock` (shared lock) allowing concurrent readers.

### 6.1 `Attr()` — Return File Metadata

```
// read.go:17-57
```

Called by the kernel for `stat`, `ls -l`, etc. Fills a `fuse.Attr` struct with inode, mode, size, and timestamps.

### 6.2 `Open()` — Open a File or Directory

```
// read.go:59-83
```

- **Directories:** Returns the `Node` itself (used for `ReadDirAll`)
- **Files:** Returns a new `FileHandle` wrapping the node

### 6.3 `Lookup()` — Resolve a Path Component

```
// read.go:85-152
```

When the kernel resolves a path like `/mount/txt/hello.txt`, it calls `Lookup("txt")` on root, then `Lookup("hello.txt")` on the `txt` node.

- Searches `Children` map for the requested name
- Returns `ENOENT` if not found, `ENOTDIR` if called on a file
- Records `lookupCounter` / `lookupErrorsCounter` metrics

### 6.4 `ReadDirAll()` — List Directory Contents

```
// read.go:154-201
```

Iterates `Children` and returns `[]fuse.Dirent` entries with name, inode, and type (`DT_File` or `DT_Dir`).

### 6.5 `Read()` — Read File Data

```
// read.go:203-271
```

Reads directly from the in-memory `node.Content` byte slice:

1. Validates offset is within bounds
2. Calculates `end = min(offset + requestSize, fileSize)`
3. Copies `node.Content[offset:end]` into the response
4. Records `readCounter` and `readBytesCounter`

**Note:** Reads are served entirely from memory — no disk I/O.

---

## 7. Write Path

> **Reference:** [`src/write.go`](../src/write.go)

All write operations acquire `Lock` (exclusive lock).

### 7.1 `Create()` — Create a New File

```
// write.go:19-151
```

This is the most complex operation due to **extension-based auto-organization**:

```
User creates "report.pdf" in /mount
  ↓
getExtension("report.pdf") → "pdf"      (fs.go:80-90)
  ↓
Does /mount/pdf/ exist?
  NO  → Create "pdf" directory node
  YES → Use existing directory
  ↓
Create "report.pdf" node inside pdf/
  ↓
Persist empty content: storage.Write(nodeID, [])
  ↓
Return FileHandle to caller
```

**Rollback on failure:** If `storage.Write()` fails, the file node is removed from the directory's children map before returning `EIO` (`write.go:117-123`).

Files without an extension are placed in an `other/` directory.

### 7.2 `Mkdir()` — Create a Directory

```
// write.go:153-212
```

Creates a directory node directly in the parent — **no extension-based organization** for directories. Checks for duplicates (`EEXIST`) and validates the parent is a directory.

### 7.3 `Write()` — Write Data to a File

```
// write.go:214-306
```

Handles both appending and overwriting:

1. If `offset + len(data) > currentSize`, **expands** the content buffer
2. Copies data at the specified offset: `copy(content[offset:], req.Data)`
3. Updates `Size` and `ModTime`
4. **Persists full content** to disk: `storage.Write(nodeID, content)`

Every write mirrors to both memory and disk.

---

## 8. Storage Layer

> **Reference:** [`src/storage.go`](../src/storage.go)

### 8.1 The Interface

```go
// storage.go:14-19
type Storage interface {
    Write(nodeID uint64, content []byte) error
    Read(nodeID uint64) ([]byte, error)
    Delete(nodeID uint64) error
}
```

Clean separation — the filesystem code never touches disk directly.

### 8.2 DiskStorage Implementation

Files are stored as **one blob per inode**:

```
.petefs-data/
├── 3.bin    # inode 3 content
├── 6.bin    # inode 6 content
└── 9.bin    # inode 9 content
```

Path calculation:
```go
// storage.go:35-37
func (d *DiskStorage) pathFor(nodeID uint64) string {
    return filepath.Join(d.baseDir, fmt.Sprintf("%d.bin", nodeID))
}
```

**Atomic writes** (`storage.go:39-73`):
1. Write to `{path}.tmp`
2. `os.Rename()` temp file to final path
3. Rename is atomic on most filesystems — prevents half-written files on crash

All three methods (`Write`, `Read`, `Delete`) record Prometheus metrics for ops count, bytes, errors, and latency.

---

## 9. Thread Safety Model

> **Reference:** [`src/fs.go:36`](../src/fs.go), all operations in [`read.go`](../src/read.go) and [`write.go`](../src/write.go)

### Per-Node Locking

Every `Node` has its own `sync.RWMutex`:

| Operation     | Lock Type | Allows Concurrency? |
|---------------|-----------|----------------------|
| `Attr()`      | `RLock`   | Yes — multiple readers |
| `Open()`      | `RLock`   | Yes |
| `Lookup()`    | `RLock`   | Yes |
| `ReadDirAll()`| `RLock`   | Yes |
| `Read()`      | `RLock`   | Yes |
| `Create()`    | `Lock`    | No — exclusive |
| `Mkdir()`     | `Lock`    | No — exclusive |
| `Write()`     | `Lock`    | No — exclusive |

This means reads on different nodes can happen in parallel, and reads on the same node can happen in parallel. Writes are exclusive per node.

### Global FS Mutex

`FS.mu` protects the root pointer, used only in `Root()` (`fs.go:96-103`).

### Atomic Inode Counter

`nextInode()` uses `atomic.AddUint64` — lock-free, safe across goroutines (`fs.go:15-19`).

---

## 10. Observability Stack

> **Reference:** [`src/otel.go`](../src/otel.go)

### 10.1 Tracing (OpenTelemetry → Jaeger)

Three component-specific tracers:
- `petefs/fs` — filesystem-level operations
- `petefs/read` — all read operations
- `petefs/write` — all write operations

Each operation creates a span with attributes:
```go
span.SetAttributes(
    attribute.String("node.name", n.Name),
    attribute.Int64("node.inode", int64(n.ID)),
    attribute.Int64("node.size", int64(n.Size)),
)
```

**Configuration** (`otel.go:52-127`):
- `PETEFS_TRACING=false` → no-op tracer (zero overhead)
- `PETEFS_TRACE_STDOUT=true` → stdout exporter (for debugging)
- Default → OTLP/HTTP exporter to Jaeger at `localhost:4318`

### 10.2 Metrics (Prometheus)

**Filesystem metrics** (`otel.go:28-35`):

| Metric | Type | Description |
|--------|------|-------------|
| `lookupCounter` | Counter | Total path lookups |
| `lookupErrorsCounter` | Counter | Failed lookups |
| `readCounter` | Counter | File reads |
| `readBytesCounter` | Int64Counter | Bytes read |
| `writeCounter` | Counter | File writes |
| `writeBytesCounter` | Counter | Bytes written |
| `createCounter` | Counter | Files created |
| `mkdirCounter` | Counter | Directories created |

**Storage metrics** (`otel.go:37-42`):

| Metric | Type | Description |
|--------|------|-------------|
| `storageOpsCounter` | Counter | Storage operations (by backend/operation) |
| `storageBytesCounter` | Counter | Bytes transferred |
| `storageErrorsCounter` | Counter | Storage errors |
| `storageLatencyHist` | Histogram | Operation latency (seconds) |

Prometheus scrapes `http://localhost:2223/metrics`. Grafana dashboards are pre-configured in `grafana/dashboards/`.

### 10.3 Logging (zerolog)

> **Reference:** [`src/logger.go`](../src/logger.go)

Three component loggers with structured output:
- `fsLogger` — filesystem core
- `readLogger` — read operations
- `writeLogger` — write operations

Controlled via `PETEFS_LOG_LEVEL` (debug, info, warn, error, silent).

---

## 11. End-to-End Example

**What happens when a user runs:**
```bash
echo "Hello World" > /tmp/petefs_mount/test.txt
```

### Step 1: Create

1. Kernel calls `Create("test.txt")` on the root `Node` → [`write.go:19`](../src/write.go)
2. `getExtension("test.txt")` → `"txt"` → [`fs.go:80`](../src/fs.go)
3. `txt/` directory already exists (seeded at startup) — reuse it
4. New file node created: `{ID: nextInode(), Name: "test.txt", Content: []}`
5. `storage.Write(nodeID, [])` → `.petefs-data/{id}.bin` created (empty) → [`storage.go:39`](../src/storage.go)
6. Returns `FileHandle` to kernel

### Step 2: Write

1. Kernel calls `Write(offset=0, data="Hello World\n")` on the `FileHandle` → [`write.go:214`](../src/write.go)
2. Content buffer expanded to 12 bytes
3. Data copied at offset 0
4. `Size = 12`, `ModTime = now`
5. `storage.Write(nodeID, "Hello World\n")` → persisted to `.petefs-data/{id}.bin`
6. Prometheus: `writeCounter++`, `writeBytesCounter += 12`
7. Tracing: span recorded with file name, offset, bytes written

### Step 3: Read back

```bash
cat /tmp/petefs_mount/test.txt
```

1. `Lookup("txt")` on root → returns `txt/` node → [`read.go:85`](../src/read.go)
2. `Lookup("test.txt")` on `txt/` → returns file node
3. `Open()` → returns `FileHandle` → [`read.go:59`](../src/read.go)
4. `Read(offset=0, size=4096)` → returns `"Hello World\n"` from memory → [`read.go:203`](../src/read.go)

---

## 12. Current Limitations

1. **No tree persistence** — The directory structure and file metadata are only in memory. On restart, only the seed files are recreated. File blobs exist on disk but aren't reloaded into the tree.

2. **Full content persistence on every write** — Each `Write()` call persists the entire file, not just the changed bytes. This is simple but inefficient for large files with small edits.

3. **No rename/delete support** — The FUSE interfaces for `Rename` and `Remove` are not yet implemented.

4. **Single-level extension organization** — Files are always organized one level deep by extension. There's no configurable organization strategy.

---

## 13. Summary

PeteFS demonstrates a complete FUSE filesystem with:

- **Clean separation of concerns** — read ops, write ops, storage, logging, and observability each in their own file
- **Unified inode model** — one `Node` struct for files and directories
- **Per-node locking** — fine-grained concurrency with `sync.RWMutex`
- **Atomic disk persistence** — temp-file + rename pattern prevents corruption
- **Full observability** — every operation traced, metered, and logged
- **Automatic file organization** — transparent extension-based directory structure
