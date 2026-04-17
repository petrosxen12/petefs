package metadata

import (
	"database/sql"
	"errors"
	"os"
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
	if !errors.As(got, &pgErr) {
		t.Fatal("original *pgconn.PgError should be preserved in chain")
	}
}

func TestClassifyMetadataErr_OtherPgError(t *testing.T) {
	pgErr := &pgconn.PgError{Code: "42P01"}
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
		{"unimplemented", ErrMetadataUnimplemented, "unimplemented"},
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
// buildRawNodes
// ---------------------------------------------------------------------------

func TestBuildRawNodes_Directory(t *testing.T) {
	now := time.Now()
	inodes := []inodeRow{
		{ID: 1, Kind: "dir", Mode: int64(os.ModeDir | 0o755), Size: 0, Mtime: now},
	}
	raws := buildRawNodes(1, inodes, nil)

	if len(raws) != 1 {
		t.Fatalf("expected 1 RawNode, got %d", len(raws))
	}
	r := raws[0]
	if r.InodeID != 1 {
		t.Fatalf("InodeID = %d, want 1", r.InodeID)
	}
	if !r.IsDir {
		t.Fatal("expected IsDir = true")
	}
	if r.Name != "/" {
		t.Fatalf("root name = %q, want /", r.Name)
	}
	if r.ParentID != 0 {
		t.Fatalf("root ParentID = %d, want 0", r.ParentID)
	}
}

func TestBuildRawNodes_FileWithEdge(t *testing.T) {
	now := time.Now()
	inodes := []inodeRow{
		{ID: 1, Kind: "dir", Mode: int64(os.ModeDir | 0o755), Size: 0, Mtime: now},
		{ID: 2, Kind: "file", Mode: int64(0o644), Size: 10, Mtime: now,
			ContentBackend: sql.NullString{String: "disk", Valid: true},
			ContentKey:     sql.NullString{String: "2.bin", Valid: true}},
	}
	edges := []edgeRow{
		{Parent: 1, Name: "hello.txt", Child: 2},
	}
	raws := buildRawNodes(1, inodes, edges)

	if len(raws) != 2 {
		t.Fatalf("expected 2 RawNodes, got %d", len(raws))
	}

	var fileRaw *RawNode
	for i := range raws {
		if raws[i].InodeID == 2 {
			fileRaw = &raws[i]
		}
	}
	if fileRaw == nil {
		t.Fatal("expected RawNode for inode 2")
	}
	if fileRaw.IsDir {
		t.Fatal("expected IsDir = false for file")
	}
	if fileRaw.Name != "hello.txt" {
		t.Fatalf("Name = %q, want hello.txt", fileRaw.Name)
	}
	if fileRaw.ParentID != 1 {
		t.Fatalf("ParentID = %d, want 1", fileRaw.ParentID)
	}
	if fileRaw.StorageBackend != "disk" {
		t.Fatalf("StorageBackend = %q, want disk", fileRaw.StorageBackend)
	}
}

func TestBuildRawNodes_NegativeSizeClampedToZero(t *testing.T) {
	inodes := []inodeRow{
		{ID: 1, Kind: "dir", Mode: int64(os.ModeDir | 0o755), Size: -5, Mtime: time.Now()},
	}
	raws := buildRawNodes(1, inodes, nil)
	if raws[0].Size != 0 {
		t.Fatalf("negative size should be clamped to 0, got %d", raws[0].Size)
	}
}
