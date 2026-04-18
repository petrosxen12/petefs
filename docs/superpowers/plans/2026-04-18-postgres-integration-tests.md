# Postgres Integration Tests Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add testcontainers-go integration tests for `PostgresMetadataStore` that run in CI on every change to `src/internal/metadata/` or `src/internal/storage/`.

**Architecture:** A single `//go:build integration`-tagged file in `package metadata` uses `TestMain` to spin up a `postgres:16-alpine` container once per run, bootstraps the schema, and exposes `testStore`/`testDB` as package-level vars. Each test truncates tables via `t.Cleanup` to reset state, then calls `Init()` itself if it needs a bootstrapped database. Two separate GitHub Actions workflow files handle unit tests (all pushes) and integration tests (path-filtered to metadata/storage changes).

**Tech Stack:** `testcontainers-go`, `testcontainers-go/modules/postgres`, Go 1.25, GitHub Actions `ubuntu-latest` (Docker pre-installed on hosted runners).

---

## File Map

| Action | Path | Purpose |
|---|---|---|
| Create | `src/internal/metadata/postgres_integration_test.go` | TestMain, truncateTables, all 11 integration tests |
| Modify | `go.mod` | Add testcontainers-go dependencies |
| Modify | `go.sum` | Updated automatically by go get/tidy |
| Modify | `Taskfile.yml` | Add `test:integration` task |
| Create | `.github/workflows/test.yml` | Unit test CI job (every push/PR) |
| Create | `.github/workflows/integration.yml` | Integration test CI job (path-filtered) |

---

### Task 1: Add testcontainers-go dependency

**Files:**
- Modify: `go.mod`
- Modify: `go.sum`

- [ ] **Step 1: Fetch the testcontainers-go postgres module**

Run from the **repo root** (where `go.mod` lives):

```bash
go get github.com/testcontainers/testcontainers-go/modules/postgres@latest
```

This pulls in `github.com/testcontainers/testcontainers-go` core as a transitive dependency.

- [ ] **Step 2: Tidy**

```bash
go mod tidy
```

- [ ] **Step 3: Verify the main package still builds**

```bash
cd src && go build ./...
```

Expected: no errors.

- [ ] **Step 4: Commit**

```bash
git add go.mod go.sum
git commit -m "chore: add testcontainers-go postgres module dependency"
```

---

### Task 2: Add test:integration task to Taskfile

**Files:**
- Modify: `Taskfile.yml`

- [ ] **Step 1: Add the task after `test:coverage`**

In `Taskfile.yml`, insert after the `test:coverage` task block:

```yaml
  test:integration:
    desc: Run integration tests against a real Postgres container (requires Docker)
    dir: "{{.SRC_DIR}}"
    cmds:
      - go test -tags integration -timeout 120s -v ./internal/metadata/...
```

- [ ] **Step 2: Verify it appears in the task list**

```bash
task --list
```

Expected: `test:integration` appears with its description.

- [ ] **Step 3: Commit**

```bash
git add Taskfile.yml
git commit -m "chore: add test:integration Taskfile task"
```

---

### Task 3: Scaffold integration test file with TestMain and truncateTables

**Files:**
- Create: `src/internal/metadata/postgres_integration_test.go`

- [ ] **Step 1: Create the file**

Create `src/internal/metadata/postgres_integration_test.go` with this exact content:

```go
//go:build integration

package metadata

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	tc "github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

// testStore and testDB are initialised once in TestMain and shared across all tests.
var (
	testStore *PostgresMetadataStore
	testDB    *sql.DB
)

func TestMain(m *testing.M) {
	ctx := context.Background()

	pgContainer, err := tcpostgres.Run(ctx,
		"postgres:16-alpine",
		tcpostgres.WithDatabase("petefs_test"),
		tcpostgres.WithUsername("postgres"),
		tcpostgres.WithPassword("postgres"),
		tc.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2),
		),
	)
	if err != nil {
		log.Fatalf("start postgres container: %v", err)
	}
	defer func() {
		if err := pgContainer.Terminate(ctx); err != nil {
			log.Printf("terminate postgres container: %v", err)
		}
	}()

	dsn, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		log.Fatalf("get connection string: %v", err)
	}

	testStore, err = NewPostgresMetadataStore(dsn)
	if err != nil {
		log.Fatalf("new postgres metadata store: %v", err)
	}
	testDB = testStore.db

	// Bootstrap the schema once so tables exist for all tests.
	// Each test truncates data and calls Init() itself as needed.
	if err := testStore.Init(ctx); err != nil {
		log.Fatalf("bootstrap schema: %v", err)
	}

	os.Exit(m.Run())
}

// truncateTables empties all data and resets the inode sequence.
// Call it at the very start of each test (not in t.Cleanup — see each test).
func truncateTables(t *testing.T) {
	t.Helper()
	_, err := testDB.ExecContext(context.Background(), `
		DELETE FROM dir_entries;
		DELETE FROM inodes;
		DELETE FROM fs_meta;
		ALTER SEQUENCE IF EXISTS inode_id_seq RESTART WITH 1000;
	`)
	if err != nil {
		t.Fatalf("truncate tables: %v", err)
	}
}

// Ensure the imported packages are used (they are — this silences linters
// during the scaffold phase before individual test functions reference them).
var _ = errors.New
var _ = time.Now
```

- [ ] **Step 2: Verify the file compiles**

```bash
cd src && go build -tags integration ./internal/metadata/...
```

Expected: no errors.

- [ ] **Step 3: Confirm TestMain runs and container starts**

```bash
cd src && go test -tags integration -timeout 60s -run ^$ -v ./internal/metadata/...
```

Expected: exits 0. You will see testcontainers log output showing the container starting and the schema being bootstrapped, followed by no tests running.

- [ ] **Step 4: Commit**

```bash
git add src/internal/metadata/postgres_integration_test.go
git commit -m "test: scaffold TestMain and truncateTables for postgres integration tests"
```

---

### Task 4: TestInit tests

**Files:**
- Modify: `src/internal/metadata/postgres_integration_test.go`

- [ ] **Step 1: Remove the placeholder var lines and add the three Init tests**

Delete these two lines from the bottom of the file (added in Task 3 to silence linters):

```go
var _ = errors.New
var _ = time.Now
```

Then append the following to the file:

```go
// ---------------------------------------------------------------------------
// Init
// ---------------------------------------------------------------------------

func TestInit_FreshDatabase(t *testing.T) {
	truncateTables(t)
	t.Cleanup(func() { truncateTables(t) })

	ctx := context.Background()
	if err := testStore.Init(ctx); err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	// Verify fs_meta row exists with the correct format version.
	var storedVersion int
	var rootID int64
	err := testDB.QueryRowContext(ctx,
		`SELECT storage_format_version, root_inode_id FROM fs_meta WHERE id = 1`,
	).Scan(&storedVersion, &rootID)
	if err != nil {
		t.Fatalf("read fs_meta: %v", err)
	}
	if storedVersion != metadataFormatVersion {
		t.Fatalf("storage_format_version = %d, want %d", storedVersion, metadataFormatVersion)
	}
	if rootID != 1 {
		t.Fatalf("root_inode_id = %d, want 1", rootID)
	}

	// Verify root inode exists as a directory.
	var kind string
	if err := testDB.QueryRowContext(ctx, `SELECT kind FROM inodes WHERE id = 1`).Scan(&kind); err != nil {
		t.Fatalf("read root inode: %v", err)
	}
	if kind != "dir" {
		t.Fatalf("root inode kind = %q, want dir", kind)
	}
}

func TestInit_Idempotent(t *testing.T) {
	truncateTables(t)
	t.Cleanup(func() { truncateTables(t) })

	ctx := context.Background()
	if err := testStore.Init(ctx); err != nil {
		t.Fatalf("first Init() error = %v", err)
	}
	if err := testStore.Init(ctx); err != nil {
		t.Fatalf("second Init() error = %v", err)
	}

	// Exactly one fs_meta row after two Init() calls.
	var count int
	if err := testDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM fs_meta`).Scan(&count); err != nil {
		t.Fatalf("count fs_meta: %v", err)
	}
	if count != 1 {
		t.Fatalf("fs_meta row count = %d after two Init() calls, want 1", count)
	}
}

func TestInit_FormatVersionMismatch(t *testing.T) {
	truncateTables(t)
	t.Cleanup(func() { truncateTables(t) })

	ctx := context.Background()

	// Insert a root inode and an fs_meta row with an incompatible format version.
	// Tables already exist (created by TestMain), so we just insert rows directly.
	_, err := testDB.ExecContext(ctx,
		`INSERT INTO inodes (id, kind, mode, size, mtime, ctime, atime) VALUES (1, 'dir', $1, 0, now(), now(), now())`,
		int64(os.ModeDir|0o755),
	)
	if err != nil {
		t.Fatalf("insert root inode: %v", err)
	}
	_, err = testDB.ExecContext(ctx,
		`INSERT INTO fs_meta (id, storage_format_version, root_inode_id, created_at, updated_at) VALUES (1, 9999, 1, now(), now())`,
	)
	if err != nil {
		t.Fatalf("insert bad fs_meta: %v", err)
	}

	err = testStore.Init(ctx)
	if !errors.Is(err, ErrMetadataFormatUnsupported) {
		t.Fatalf("Init() with wrong version = %v, want ErrMetadataFormatUnsupported", err)
	}
}
```

- [ ] **Step 2: Run the Init tests**

```bash
cd src && go test -tags integration -timeout 60s -run TestInit -v ./internal/metadata/...
```

Expected: `TestInit_FreshDatabase`, `TestInit_Idempotent`, `TestInit_FormatVersionMismatch` all PASS.

- [ ] **Step 3: Commit**

```bash
git add src/internal/metadata/postgres_integration_test.go
git commit -m "test: add TestInit integration tests for PostgresMetadataStore"
```

---

### Task 5: TestAllocateInodeID

**Files:**
- Modify: `src/internal/metadata/postgres_integration_test.go`

- [ ] **Step 1: Append the test**

```go
// ---------------------------------------------------------------------------
// AllocateInodeID
// ---------------------------------------------------------------------------

func TestAllocateInodeID_Monotonic(t *testing.T) {
	truncateTables(t)
	t.Cleanup(func() { truncateTables(t) })

	ctx := context.Background()
	if err := testStore.Init(ctx); err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	id1, err := testStore.AllocateInodeID(ctx)
	if err != nil {
		t.Fatalf("AllocateInodeID() #1 error = %v", err)
	}
	id2, err := testStore.AllocateInodeID(ctx)
	if err != nil {
		t.Fatalf("AllocateInodeID() #2 error = %v", err)
	}
	id3, err := testStore.AllocateInodeID(ctx)
	if err != nil {
		t.Fatalf("AllocateInodeID() #3 error = %v", err)
	}

	if id1 < 1000 {
		t.Fatalf("first allocated ID = %d, want >= 1000 (sequence starts at 1000)", id1)
	}
	if id2 <= id1 {
		t.Fatalf("id2 (%d) not strictly greater than id1 (%d)", id2, id1)
	}
	if id3 <= id2 {
		t.Fatalf("id3 (%d) not strictly greater than id2 (%d)", id3, id2)
	}
}
```

- [ ] **Step 2: Run the test**

```bash
cd src && go test -tags integration -timeout 60s -run TestAllocateInodeID -v ./internal/metadata/...
```

Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add src/internal/metadata/postgres_integration_test.go
git commit -m "test: add TestAllocateInodeID_Monotonic integration test"
```

---

### Task 6: TestCreateDir tests

**Files:**
- Modify: `src/internal/metadata/postgres_integration_test.go`

- [ ] **Step 1: Append the two tests**

```go
// ---------------------------------------------------------------------------
// CreateDir
// ---------------------------------------------------------------------------

func TestCreateDir_Persists(t *testing.T) {
	truncateTables(t)
	t.Cleanup(func() { truncateTables(t) })

	ctx := context.Background()
	if err := testStore.Init(ctx); err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	dirID, err := testStore.AllocateInodeID(ctx)
	if err != nil {
		t.Fatalf("AllocateInodeID() error = %v", err)
	}

	now := time.Now()
	if err := testStore.CreateDir(ctx, 1, "subdir", 0o755, dirID, now); err != nil {
		t.Fatalf("CreateDir() error = %v", err)
	}

	// Inode row must exist with kind='dir'.
	var kind string
	if err := testDB.QueryRowContext(ctx, `SELECT kind FROM inodes WHERE id = $1`, int64(dirID)).Scan(&kind); err != nil {
		t.Fatalf("read inode: %v", err)
	}
	if kind != "dir" {
		t.Fatalf("kind = %q, want dir", kind)
	}

	// dir_entries edge must link root → subdir under name "subdir".
	var childID int64
	err = testDB.QueryRowContext(ctx,
		`SELECT child_inode_id FROM dir_entries WHERE parent_inode_id = 1 AND name = 'subdir'`,
	).Scan(&childID)
	if err != nil {
		t.Fatalf("read dir_entry: %v", err)
	}
	if uint64(childID) != dirID {
		t.Fatalf("dir_entry child_inode_id = %d, want %d", childID, dirID)
	}
}

func TestCreateDir_Duplicate(t *testing.T) {
	truncateTables(t)
	t.Cleanup(func() { truncateTables(t) })

	ctx := context.Background()
	if err := testStore.Init(ctx); err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	dirID, err := testStore.AllocateInodeID(ctx)
	if err != nil {
		t.Fatalf("AllocateInodeID() error = %v", err)
	}

	now := time.Now()
	if err := testStore.CreateDir(ctx, 1, "dupe", 0o755, dirID, now); err != nil {
		t.Fatalf("first CreateDir() error = %v", err)
	}

	// Second call reusing the same inodeID — unique constraint on inodes.id fires.
	err = testStore.CreateDir(ctx, 1, "dupe2", 0o755, dirID, now)
	if !errors.Is(err, ErrMetadataAlreadyExists) {
		t.Fatalf("duplicate CreateDir() = %v, want ErrMetadataAlreadyExists", err)
	}
}
```

- [ ] **Step 2: Run the tests**

```bash
cd src && go test -tags integration -timeout 60s -run TestCreateDir -v ./internal/metadata/...
```

Expected: both PASS.

- [ ] **Step 3: Commit**

```bash
git add src/internal/metadata/postgres_integration_test.go
git commit -m "test: add TestCreateDir integration tests"
```

---

### Task 7: TestCreateFile tests

**Files:**
- Modify: `src/internal/metadata/postgres_integration_test.go`

- [ ] **Step 1: Append the two tests**

```go
// ---------------------------------------------------------------------------
// CreateFile
// ---------------------------------------------------------------------------

func TestCreateFile_Persists(t *testing.T) {
	truncateTables(t)
	t.Cleanup(func() { truncateTables(t) })

	ctx := context.Background()
	if err := testStore.Init(ctx); err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	fileID, err := testStore.AllocateInodeID(ctx)
	if err != nil {
		t.Fatalf("AllocateInodeID() error = %v", err)
	}

	now := time.Now()
	if err := testStore.CreateFile(ctx, 1, "hello.txt", 0o644, fileID, now, "disk", "blob-key-1"); err != nil {
		t.Fatalf("CreateFile() error = %v", err)
	}

	var kind, backend, key string
	err = testDB.QueryRowContext(ctx,
		`SELECT kind, content_backend, content_key FROM inodes WHERE id = $1`, int64(fileID),
	).Scan(&kind, &backend, &key)
	if err != nil {
		t.Fatalf("read inode: %v", err)
	}
	if kind != "file" {
		t.Fatalf("kind = %q, want file", kind)
	}
	if backend != "disk" {
		t.Fatalf("content_backend = %q, want disk", backend)
	}
	if key != "blob-key-1" {
		t.Fatalf("content_key = %q, want blob-key-1", key)
	}
}

func TestCreateFile_Duplicate(t *testing.T) {
	truncateTables(t)
	t.Cleanup(func() { truncateTables(t) })

	ctx := context.Background()
	if err := testStore.Init(ctx); err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	fileID, err := testStore.AllocateInodeID(ctx)
	if err != nil {
		t.Fatalf("AllocateInodeID() error = %v", err)
	}

	now := time.Now()
	if err := testStore.CreateFile(ctx, 1, "a.txt", 0o644, fileID, now, "disk", "key-a"); err != nil {
		t.Fatalf("first CreateFile() error = %v", err)
	}

	// Same inodeID again — unique constraint on inodes.id fires.
	err = testStore.CreateFile(ctx, 1, "b.txt", 0o644, fileID, now, "disk", "key-b")
	if !errors.Is(err, ErrMetadataAlreadyExists) {
		t.Fatalf("duplicate CreateFile() = %v, want ErrMetadataAlreadyExists", err)
	}
}
```

- [ ] **Step 2: Run the tests**

```bash
cd src && go test -tags integration -timeout 60s -run TestCreateFile -v ./internal/metadata/...
```

Expected: both PASS.

- [ ] **Step 3: Commit**

```bash
git add src/internal/metadata/postgres_integration_test.go
git commit -m "test: add TestCreateFile integration tests"
```

---

### Task 8: TestUpdateFileAfterWrite tests

**Files:**
- Modify: `src/internal/metadata/postgres_integration_test.go`

- [ ] **Step 1: Append the two tests**

```go
// ---------------------------------------------------------------------------
// UpdateFileAfterWrite
// ---------------------------------------------------------------------------

func TestUpdateFileAfterWrite_UpdatesRow(t *testing.T) {
	truncateTables(t)
	t.Cleanup(func() { truncateTables(t) })

	ctx := context.Background()
	if err := testStore.Init(ctx); err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	fileID, err := testStore.AllocateInodeID(ctx)
	if err != nil {
		t.Fatalf("AllocateInodeID() error = %v", err)
	}

	now := time.Now()
	if err := testStore.CreateFile(ctx, 1, "data.bin", 0o644, fileID, now, "disk", "blob-key"); err != nil {
		t.Fatalf("CreateFile() error = %v", err)
	}

	newMtime := now.Add(5 * time.Second)
	if err := testStore.UpdateFileAfterWrite(ctx, fileID, 512, newMtime); err != nil {
		t.Fatalf("UpdateFileAfterWrite() error = %v", err)
	}

	var size, version int64
	var mtime time.Time
	err = testDB.QueryRowContext(ctx,
		`SELECT size, version, mtime FROM inodes WHERE id = $1`, int64(fileID),
	).Scan(&size, &version, &mtime)
	if err != nil {
		t.Fatalf("read inode after update: %v", err)
	}
	if size != 512 {
		t.Fatalf("size = %d, want 512", size)
	}
	if version != 2 {
		t.Fatalf("version = %d, want 2 (incremented from 1)", version)
	}
	// Postgres stores timestamptz at microsecond precision; truncate both sides before comparing.
	wantMtime := newMtime.UTC().Truncate(time.Microsecond)
	gotMtime := mtime.UTC().Truncate(time.Microsecond)
	if !gotMtime.Equal(wantMtime) {
		t.Fatalf("mtime = %v, want %v", gotMtime, wantMtime)
	}
}

func TestUpdateFileAfterWrite_MissingInode(t *testing.T) {
	truncateTables(t)
	t.Cleanup(func() { truncateTables(t) })

	ctx := context.Background()
	if err := testStore.Init(ctx); err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	err := testStore.UpdateFileAfterWrite(ctx, 99999, 100, time.Now())
	if !errors.Is(err, ErrMetadataNotFound) {
		t.Fatalf("UpdateFileAfterWrite() on missing inode = %v, want ErrMetadataNotFound", err)
	}
}
```

- [ ] **Step 2: Run the tests**

```bash
cd src && go test -tags integration -timeout 60s -run TestUpdateFileAfterWrite -v ./internal/metadata/...
```

Expected: both PASS.

- [ ] **Step 3: Commit**

```bash
git add src/internal/metadata/postgres_integration_test.go
git commit -m "test: add TestUpdateFileAfterWrite integration tests"
```

---

### Task 9: TestLoadTree_RoundTrip

**Files:**
- Modify: `src/internal/metadata/postgres_integration_test.go`

- [ ] **Step 1: Append the round-trip test**

```go
// ---------------------------------------------------------------------------
// LoadTree
// ---------------------------------------------------------------------------

func TestLoadTree_RoundTrip(t *testing.T) {
	truncateTables(t)
	t.Cleanup(func() { truncateTables(t) })

	ctx := context.Background()
	if err := testStore.Init(ctx); err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	// Build tree: root (id=1) → subdir → hello.txt
	subdirID, err := testStore.AllocateInodeID(ctx)
	if err != nil {
		t.Fatalf("AllocateInodeID for subdir: %v", err)
	}
	fileID, err := testStore.AllocateInodeID(ctx)
	if err != nil {
		t.Fatalf("AllocateInodeID for file: %v", err)
	}

	now := time.Now()
	if err := testStore.CreateDir(ctx, 1, "subdir", 0o755, subdirID, now); err != nil {
		t.Fatalf("CreateDir() error = %v", err)
	}
	if err := testStore.CreateFile(ctx, subdirID, "hello.txt", 0o644, fileID, now, "disk", "blob-hello"); err != nil {
		t.Fatalf("CreateFile() error = %v", err)
	}

	rootID, nodes, err := testStore.LoadTree(ctx)
	if err != nil {
		t.Fatalf("LoadTree() error = %v", err)
	}
	if rootID != 1 {
		t.Fatalf("rootID = %d, want 1", rootID)
	}

	// Index returned nodes by InodeID for easy lookup.
	byID := make(map[uint64]RawNode, len(nodes))
	for _, n := range nodes {
		byID[n.InodeID] = n
	}

	// Root node.
	root, ok := byID[1]
	if !ok {
		t.Fatal("root node (id=1) missing from LoadTree result")
	}
	if !root.IsDir {
		t.Fatal("root should be IsDir=true")
	}
	if root.Name != "/" {
		t.Fatalf("root.Name = %q, want /", root.Name)
	}
	if root.ParentID != 0 {
		t.Fatalf("root.ParentID = %d, want 0", root.ParentID)
	}

	// Subdir node.
	sub, ok := byID[subdirID]
	if !ok {
		t.Fatalf("subdir node (id=%d) missing from LoadTree result", subdirID)
	}
	if !sub.IsDir {
		t.Fatal("subdir should be IsDir=true")
	}
	if sub.Name != "subdir" {
		t.Fatalf("subdir.Name = %q, want subdir", sub.Name)
	}
	if sub.ParentID != 1 {
		t.Fatalf("subdir.ParentID = %d, want 1", sub.ParentID)
	}

	// File node.
	file, ok := byID[fileID]
	if !ok {
		t.Fatalf("file node (id=%d) missing from LoadTree result", fileID)
	}
	if file.IsDir {
		t.Fatal("file should be IsDir=false")
	}
	if file.Name != "hello.txt" {
		t.Fatalf("file.Name = %q, want hello.txt", file.Name)
	}
	if file.ParentID != subdirID {
		t.Fatalf("file.ParentID = %d, want %d", file.ParentID, subdirID)
	}
	if file.StorageBackend != "disk" {
		t.Fatalf("file.StorageBackend = %q, want disk", file.StorageBackend)
	}
	if file.StorageKey != "blob-hello" {
		t.Fatalf("file.StorageKey = %q, want blob-hello", file.StorageKey)
	}
}
```

- [ ] **Step 2: Run the test**

```bash
cd src && go test -tags integration -timeout 60s -run TestLoadTree -v ./internal/metadata/...
```

Expected: PASS.

- [ ] **Step 3: Run the full integration suite**

```bash
task test:integration
```

Expected: all 11 tests pass, container spins up and down cleanly.

- [ ] **Step 4: Commit**

```bash
git add src/internal/metadata/postgres_integration_test.go
git commit -m "test: add TestLoadTree_RoundTrip — full postgres metadata round-trip"
```

---

### Task 10: GitHub Actions CI workflows

**Files:**
- Create: `.github/workflows/test.yml`
- Create: `.github/workflows/integration.yml`

- [ ] **Step 1: Create the unit test workflow**

Create `.github/workflows/test.yml`:

```yaml
name: Test

on:
  push:
    branches: [master]
  pull_request:
    branches: [master]

jobs:
  test:
    name: Unit Tests
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4

      - uses: actions/setup-go@v5
        with:
          go-version-file: 'go.mod'
          cache: true

      - name: Download dependencies
        run: go mod download

      - name: Run unit tests
        working-directory: src
        run: go test -v ./...
```

- [ ] **Step 2: Create the integration test workflow**

Create `.github/workflows/integration.yml`:

```yaml
name: Integration Tests

on:
  push:
    branches: [master]
    paths:
      - 'src/internal/metadata/**'
      - 'src/internal/storage/**'
      - 'go.mod'
      - 'go.sum'
  pull_request:
    branches: [master]
    paths:
      - 'src/internal/metadata/**'
      - 'src/internal/storage/**'
      - 'go.mod'
      - 'go.sum'

jobs:
  integration:
    name: Postgres Integration Tests
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4

      - uses: actions/setup-go@v5
        with:
          go-version-file: 'go.mod'
          cache: true

      - name: Download dependencies
        run: go mod download

      - name: Run integration tests
        working-directory: src
        run: go test -tags integration -timeout 120s -v ./internal/metadata/...
```

- [ ] **Step 3: Verify YAML syntax**

```bash
cat .github/workflows/test.yml
cat .github/workflows/integration.yml
```

Expected: both print cleanly.

- [ ] **Step 4: Commit**

```bash
git add .github/workflows/test.yml .github/workflows/integration.yml
git commit -m "ci: add unit test and postgres integration test GitHub Actions workflows"
```
