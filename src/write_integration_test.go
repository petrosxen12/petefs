package main

import (
	"context"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"bazil.org/fuse"
	"github.com/petrosxen12/petefs/src/internal/observability"
	"github.com/petrosxen12/petefs/src/internal/storage"
	"go.opentelemetry.io/otel/trace/noop"
)

func TestCreateAndWritePersistsToDisk(t *testing.T) {
	// Use no-op tracers so handler methods can run without full OTel init.
	noopTracer := noop.NewTracerProvider().Tracer("test")
	observability.FsTracer = noopTracer
	observability.ReadTracer = noopTracer
	observability.WriteTracer = noopTracer

	st, err := storage.NewDiskStorage(t.TempDir())
	if err != nil {
		t.Fatalf("NewDiskStorage() error = %v", err)
	}

	now := time.Now()
	myFS := &FS{storage: st}
	root := &Node{
		ID:       1,
		fs:       myFS,
		Name:     "/",
		Mode:     os.ModeDir | 0o755,
		ModTime:  now,
		Children: map[string]*Node{},
	}
	myFS.root = root

	createReq := &fuse.CreateRequest{
		Name: "note.txt",
		Mode: 0o644,
	}
	createResp := &fuse.CreateResponse{}

	createdNode, createdHandle, err := root.Create(context.Background(), createReq, createResp)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	fileNode, ok := createdNode.(*Node)
	if !ok {
		t.Fatalf("Create() returned unexpected node type %T", createdNode)
	}
	fileHandle, ok := createdHandle.(*FileHandle)
	if !ok {
		t.Fatalf("Create() returned unexpected handle type %T", createdHandle)
	}

	// Create should initialize an empty persisted file.
	persistedPath := st.PathFor(fileNode.ID)
	data, err := os.ReadFile(persistedPath)
	if err != nil {
		t.Fatalf("reading persisted file after Create() failed: %v", err)
	}
	if len(data) != 0 {
		t.Fatalf("expected empty persisted file after Create(), got %q", string(data))
	}

	writeReq := &fuse.WriteRequest{
		Offset: 0,
		Data:   []byte("hello disk"),
	}
	writeResp := &fuse.WriteResponse{}

	if err := fileHandle.Write(context.Background(), writeReq, writeResp); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	if writeResp.Size != len(writeReq.Data) {
		t.Fatalf("Write() response size = %d, want %d", writeResp.Size, len(writeReq.Data))
	}

	// Assert in-memory content and persisted content both reflect the write.
	if got := string(fileNode.Content); got != "hello disk" {
		t.Fatalf("in-memory content = %q, want %q", got, "hello disk")
	}

	data, err = os.ReadFile(persistedPath)
	if err != nil {
		t.Fatalf("reading persisted file after Write() failed: %v", err)
	}
	if got := string(data); got != "hello disk" {
		t.Fatalf("persisted content = %q, want %q", got, "hello disk")
	}
}

func TestSetattrSizePersistsToDisk(t *testing.T) {
	observability.WriteTracer = noop.NewTracerProvider().Tracer("test")

	st, err := storage.NewDiskStorage(t.TempDir())
	if err != nil {
		t.Fatalf("NewDiskStorage() error = %v", err)
	}
	file := &Node{ID: 10, fs: &FS{storage: st}, Name: "note.txt", Mode: 0o644, Content: []byte("hello"), Size: 5}

	// Shrink, extend with zeros, then truncate to empty.
	for _, want := range []string{"he", "he\x00\x00", ""} {
		req := &fuse.SetattrRequest{Valid: fuse.SetattrSize, Size: uint64(len(want))}
		if err := file.Setattr(context.Background(), req, &fuse.SetattrResponse{}); err != nil {
			t.Fatalf("Setattr(size=%d) error = %v", len(want), err)
		}
		if got := string(file.Content); got != want || file.Size != uint64(len(want)) {
			t.Fatalf("in-memory content = %q (size %d), want %q", got, file.Size, want)
		}
		data, err := os.ReadFile(st.PathFor(file.ID))
		if err != nil {
			t.Fatalf("reading persisted file failed: %v", err)
		}
		if got := string(data); got != want {
			t.Fatalf("persisted content = %q, want %q", got, want)
		}
	}
}

// Captured at package init because other tests move the global counter.
var initialInodeCounter = inodeCounter

func TestNewFileDoesNotOverwriteSeededBlob(t *testing.T) {
	observability.WriteTracer = noop.NewTracerProvider().Tracer("test")
	t.Setenv("PETEFS_METADATA_BACKEND", "memory")
	t.Setenv("PETEFS_DATA_DIR", t.TempDir())
	atomic.StoreUint64(&inodeCounter, initialInodeCounter)

	myFS, err := NewFS(context.Background())
	if err != nil {
		t.Fatalf("NewFS() error = %v", err)
	}
	if _, _, err := myFS.root.Create(context.Background(), &fuse.CreateRequest{Name: "new.txt", Mode: 0o644}, &fuse.CreateResponse{}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	hello := myFS.root.Children["hello.txt"]
	data, err := myFS.storage.Read(hello.ID)
	if err != nil {
		t.Fatalf("reading hello.txt blob failed: %v", err)
	}
	if got := string(data); got != string(hello.Content) {
		t.Fatalf("hello.txt blob = %q, want %q", got, hello.Content)
	}
}

func TestPartialWritesKeepBlobEqualToMemory(t *testing.T) {
	observability.WriteTracer = noop.NewTracerProvider().Tracer("test")

	st, err := storage.NewDiskStorage(t.TempDir())
	if err != nil {
		t.Fatalf("NewDiskStorage() error = %v", err)
	}
	file := &Node{ID: 10, fs: &FS{storage: st}, Name: "note.txt", Mode: 0o644}
	fh := &FileHandle{node: file}

	// Append, overwrite the middle, leave a hole, shrink, then grow past the old end.
	want := []byte{}
	for _, step := range []struct {
		offset int64
		data   string
		shrink int
	}{{0, "hello", -1}, {5, " disk", -1}, {2, "LL", -1}, {14, "end", -1}, {0, "", 3}, {6, "x", -1}} {
		if step.shrink >= 0 {
			req := &fuse.SetattrRequest{Valid: fuse.SetattrSize, Size: uint64(step.shrink)}
			if err := file.Setattr(context.Background(), req, &fuse.SetattrResponse{}); err != nil {
				t.Fatalf("Setattr() error = %v", err)
			}
			want = want[:step.shrink:step.shrink]
		} else {
			req := &fuse.WriteRequest{Offset: step.offset, Data: []byte(step.data)}
			if err := fh.Write(context.Background(), req, &fuse.WriteResponse{}); err != nil {
				t.Fatalf("Write() error = %v", err)
			}
			for int64(len(want)) < step.offset+int64(len(step.data)) {
				want = append(want, 0)
			}
			copy(want[step.offset:], step.data)
		}
		data, err := st.Read(file.ID)
		if err != nil {
			t.Fatalf("reading blob failed: %v", err)
		}
		if string(data) != string(want) || string(file.Content) != string(want) {
			t.Fatalf("after %+v: blob = %q, memory = %q, want %q", step, data, file.Content, want)
		}
	}
}
