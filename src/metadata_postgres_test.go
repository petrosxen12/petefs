package main

import (
	"database/sql"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// ---------------------------------------------------------------------------
// classifyMetadataErr
// ---------------------------------------------------------------------------

func TestClassifyMetadataErr_Nil(t *testing.T) {
	if got := classifyMetadataErr(nil); got != nil {
		t.Fatalf("expected nil, got %v", got)
	}
}

func TestClassifyMetadataErr_NoRows(t *testing.T) {
	got := classifyMetadataErr(sql.ErrNoRows)
	if !errors.Is(got, ErrMetadataNotFound) {
		t.Fatalf("expected ErrMetadataNotFound, got %v", got)
	}
	if !errors.Is(got, sql.ErrNoRows) {
		t.Fatal("original sql.ErrNoRows should be preserved in chain")
	}
}

func TestClassifyMetadataErr_UniqueViolation(t *testing.T) {
	pgErr := &pgconn.PgError{Code: "23505"}
	got := classifyMetadataErr(pgErr)
	if !errors.Is(got, ErrMetadataAlreadyExists) {
		t.Fatalf("expected ErrMetadataAlreadyExists, got %v", got)
	}
}

func TestClassifyMetadataErr_OtherPgError(t *testing.T) {
	pgErr := &pgconn.PgError{Code: "42P01"} // undefined_table
	got := classifyMetadataErr(pgErr)
	if !errors.As(got, &pgErr) {
		t.Fatal("non-unique PG error should be returned as-is")
	}
}

func TestClassifyMetadataErr_GenericError(t *testing.T) {
	orig := errors.New("network timeout")
	got := classifyMetadataErr(orig)
	if got != orig {
		t.Fatalf("generic error should be returned as-is, got %v", got)
	}
}

// ---------------------------------------------------------------------------
// metadataErrorClass
// ---------------------------------------------------------------------------

func TestMetadataErrorClass(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"already_exists", ErrMetadataAlreadyExists, "already_exists"},
		{"not_found", ErrMetadataNotFound, "not_found"},
		{"format", ErrMetadataFormatUnsupported, "format"},
		{"generic", errors.New("something"), "db"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := metadataErrorClass(tt.err); got != tt.want {
				t.Fatalf("metadataErrorClass() = %q, want %q", got, tt.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// buildNodes
// ---------------------------------------------------------------------------

func TestBuildNodes_Directory(t *testing.T) {
	rows := []inodeRow{
		{ID: 1, Kind: "dir", Mode: int64(os.ModeDir | 0o755), Size: 0, Mtime: time.Now()},
	}
	nodes, err := buildNodes(rows, nil)
	if err != nil {
		t.Fatalf("buildNodes() error = %v", err)
	}
	node := nodes[1]
	if node == nil {
		t.Fatal("expected node for ID 1")
	}
	if !node.IsDir() {
		t.Fatal("expected directory node")
	}
	if node.Children == nil {
		t.Fatal("directory should have non-nil Children map")
	}
	if node.Content != nil {
		t.Fatal("directory should have nil Content")
	}
}

func TestBuildNodes_FileWithoutStorage(t *testing.T) {
	rows := []inodeRow{
		{ID: 42, Kind: "file", Mode: int64(0o644), Size: 100, Mtime: time.Now()},
	}
	nodes, err := buildNodes(rows, nil)
	if err != nil {
		t.Fatalf("buildNodes() error = %v", err)
	}
	node := nodes[42]
	if node == nil {
		t.Fatal("expected node for ID 42")
	}
	if node.IsDir() {
		t.Fatal("expected file node")
	}
	if node.Content == nil {
		t.Fatal("file should have non-nil Content")
	}
	if node.Children != nil {
		t.Fatal("file should have nil Children")
	}
}

func TestBuildNodes_NegativeSizeClampedToZero(t *testing.T) {
	rows := []inodeRow{
		{ID: 1, Kind: "dir", Mode: int64(os.ModeDir | 0o755), Size: -5, Mtime: time.Now()},
	}
	nodes, err := buildNodes(rows, nil)
	if err != nil {
		t.Fatalf("buildNodes() error = %v", err)
	}
	if nodes[1].Size != 0 {
		t.Fatalf("negative size should be clamped to 0, got %d", nodes[1].Size)
	}
}

// ---------------------------------------------------------------------------
// wireTree
// ---------------------------------------------------------------------------

func TestWireTree_ValidTree(t *testing.T) {
	now := time.Now()
	nodes := map[int64]*Node{
		1: {ID: 1, Mode: os.ModeDir | 0o755, Children: make(map[string]*Node), ModTime: now},
		2: {ID: 2, Mode: os.ModeDir | 0o755, Children: make(map[string]*Node), ModTime: now},
		3: {ID: 3, Mode: 0o644, Content: []byte{}, ModTime: now},
	}
	edges := []edgeRow{
		{Parent: 1, Name: "txt", Child: 2},
		{Parent: 2, Name: "hello.txt", Child: 3},
	}

	root, err := wireTree(nodes, edges, 1)
	if err != nil {
		t.Fatalf("wireTree() error = %v", err)
	}
	if root.Name != "/" {
		t.Fatalf("root.Name = %q, want /", root.Name)
	}
	if root.Children["txt"] == nil {
		t.Fatal("root should have child 'txt'")
	}
	if root.Children["txt"].Children["hello.txt"] == nil {
		t.Fatal("txt dir should have child 'hello.txt'")
	}
	if root.Children["txt"].Children["hello.txt"].Parent != root.Children["txt"] {
		t.Fatal("hello.txt parent should be txt dir")
	}
}

func TestWireTree_MissingChild(t *testing.T) {
	nodes := map[int64]*Node{
		1: {ID: 1, Mode: os.ModeDir | 0o755, Children: make(map[string]*Node)},
	}
	edges := []edgeRow{
		{Parent: 1, Name: "ghost", Child: 999},
	}
	if _, err := wireTree(nodes, edges, 1); err == nil {
		t.Fatal("expected error for missing child node")
	}
}

func TestWireTree_ParentNotDirectory(t *testing.T) {
	nodes := map[int64]*Node{
		1: {ID: 1, Mode: os.ModeDir | 0o755, Children: make(map[string]*Node)},
		2: {ID: 2, Mode: 0o644, Content: []byte{}}, // file, not dir
		3: {ID: 3, Mode: 0o644, Content: []byte{}},
	}
	edges := []edgeRow{
		{Parent: 2, Name: "orphan", Child: 3},
	}
	if _, err := wireTree(nodes, edges, 1); err == nil {
		t.Fatal("expected error when parent is not a directory")
	}
}

func TestWireTree_MissingRoot(t *testing.T) {
	nodes := map[int64]*Node{
		1: {ID: 1, Mode: os.ModeDir | 0o755, Children: make(map[string]*Node)},
	}
	if _, err := wireTree(nodes, nil, 999); err == nil {
		t.Fatal("expected error for missing root inode")
	}
}

// ---------------------------------------------------------------------------
// syncInodeCounter
// ---------------------------------------------------------------------------

func TestSyncInodeCounterFromInt64Map_AdvancesPastMaxID(t *testing.T) {
	atomic.StoreUint64(&inodeCounter, 5)
	nodes := map[int64]*Node{
		100: {ID: 100},
		200: {ID: 200},
	}
	syncInodeCounterFromInt64Map(nodes, 1)

	got := atomic.LoadUint64(&inodeCounter)
	if got < 200 {
		t.Fatalf("inodeCounter = %d, want >= 200", got)
	}
}

func TestSyncInodeCounterFromInt64Map_DoesNotRegress(t *testing.T) {
	atomic.StoreUint64(&inodeCounter, 9999)
	nodes := map[int64]*Node{
		10: {ID: 10},
	}
	syncInodeCounterFromInt64Map(nodes, 1)

	got := atomic.LoadUint64(&inodeCounter)
	if got < 9999 {
		t.Fatalf("inodeCounter should not regress, got %d", got)
	}
}
