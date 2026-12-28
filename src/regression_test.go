package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"syscall"
	"testing"

	"bazil.org/fuse"
	"github.com/petrosxen12/petefs/src/internal/observability"
	"github.com/petrosxen12/petefs/src/internal/storage"
	"go.opentelemetry.io/otel/trace/noop"
)

func newTestRoot(t *testing.T) *Node {
	t.Helper()
	tracer := noop.NewTracerProvider().Tracer("test")
	observability.ReadTracer = tracer
	observability.WriteTracer = tracer

	st, err := storage.NewDiskStorage(t.TempDir())
	if err != nil {
		t.Fatalf("NewDiskStorage() error = %v", err)
	}
	return &Node{ID: 1, fs: &FS{storage: st}, Name: "/", Mode: os.ModeDir | 0o755, Children: map[string]*Node{}}
}

func createFile(t *testing.T, root *Node, name string) *FileHandle {
	t.Helper()
	_, handle, err := root.Create(context.Background(), &fuse.CreateRequest{Name: name, Mode: 0o644}, &fuse.CreateResponse{})
	if err != nil {
		t.Fatalf("Create(%q) error = %v", name, err)
	}
	return handle.(*FileHandle)
}

// Listing a directory while files were created in it used to crash the process.
func TestListDirectoryWhileCreatingFiles(t *testing.T) {
	root := newTestRoot(t)
	createFile(t, root, "first.txt")
	dir := root.Children["txt"]

	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-done:
				return
			default:
				if _, err := dir.ReadDirAll(context.Background()); err != nil {
					t.Errorf("ReadDirAll() error = %v", err)
					return
				}
			}
		}
	}()
	for i := range 500 {
		createFile(t, root, fmt.Sprintf("f%d.txt", i))
	}
	close(done)
	wg.Wait()

	if got := len(dir.Children); got != 501 {
		t.Fatalf("files in txt/ = %d, want 501", got)
	}
}

// A trailing dot used to create a directory with an empty name, which broke ls.
func TestTrailingDotGoesToOther(t *testing.T) {
	if got := getExtension("notes."); got != "other" {
		t.Fatalf("getExtension(\"notes.\") = %q, want \"other\"", got)
	}
}

func TestHugeFilesAreRejected(t *testing.T) {
	handle := createFile(t, newTestRoot(t), "big.txt")

	truncate := &fuse.SetattrRequest{Valid: fuse.SetattrSize, Size: 1 << 40}
	if err := handle.node.Setattr(context.Background(), truncate, &fuse.SetattrResponse{}); !errors.Is(err, fuse.Errno(syscall.EFBIG)) {
		t.Fatalf("Setattr() error = %v, want EFBIG", err)
	}
	write := &fuse.WriteRequest{Offset: 1 << 40, Data: []byte("x")}
	if err := handle.Write(context.Background(), write, &fuse.WriteResponse{}); !errors.Is(err, fuse.Errno(syscall.EFBIG)) {
		t.Fatalf("Write() error = %v, want EFBIG", err)
	}
}

// Read used to return the file's live memory, which a later write could change.
func TestReadReturnsACopy(t *testing.T) {
	handle := createFile(t, newTestRoot(t), "note.txt")
	write := func(data string) {
		t.Helper()
		if err := handle.Write(context.Background(), &fuse.WriteRequest{Data: []byte(data)}, &fuse.WriteResponse{}); err != nil {
			t.Fatalf("Write() error = %v", err)
		}
	}

	write("before")
	resp := &fuse.ReadResponse{}
	if err := handle.Read(context.Background(), &fuse.ReadRequest{Size: 6}, resp); err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	write("after!")
	if got := string(resp.Data); got != "before" {
		t.Fatalf("data read before the write = %q, want %q", got, "before")
	}
}
