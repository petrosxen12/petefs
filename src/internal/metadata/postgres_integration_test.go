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

	code := m.Run()
	if err := pgContainer.Terminate(ctx); err != nil {
		log.Printf("terminate postgres container: %v", err)
	}
	os.Exit(code)
}

// truncateTables empties all data tables and resets the inode sequence.
// Call it at the very start of each test (not in t.Cleanup — see each test).
func truncateTables(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	stmts := []string{
		`DELETE FROM dir_entries`,
		`DELETE FROM inodes`,
		`DELETE FROM fs_meta`,
		`ALTER SEQUENCE IF EXISTS inode_id_seq RESTART WITH 1000`,
	}
	for _, s := range stmts {
		if _, err := testDB.ExecContext(ctx, s); err != nil {
			t.Fatalf("truncate tables (%q): %v", s, err)
		}
	}
}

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
	if storedVersion != MetadataFormatVersion {
		t.Fatalf("storage_format_version = %d, want %d", storedVersion, MetadataFormatVersion)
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
		t.Fatalf("sub.Name = %q, want subdir", sub.Name)
	}
	if sub.ParentID != 1 {
		t.Fatalf("sub.ParentID = %d, want 1", sub.ParentID)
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
