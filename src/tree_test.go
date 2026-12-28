package main

import (
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/petrosxen12/petefs/src/internal/metadata"
)

func TestWireNodeTree_ValidTree(t *testing.T) {
	now := time.Now()
	raws := []metadata.RawNode{
		{InodeID: 1, ParentID: 0, Name: "/", IsDir: true, Mode: os.ModeDir | 0o755, ModifiedAt: now},
		{InodeID: 2, ParentID: 1, Name: "txt", IsDir: true, Mode: os.ModeDir | 0o755, ModifiedAt: now},
		{InodeID: 3, ParentID: 2, Name: "hello.txt", IsDir: false, Mode: 0o644, ModifiedAt: now},
	}

	nodes := make(map[uint64]*Node, len(raws))
	for _, r := range raws {
		n := &Node{ID: r.InodeID, Mode: r.Mode, ModTime: r.ModifiedAt}
		if r.IsDir {
			n.Children = make(map[string]*Node)
		} else {
			n.Content = []byte{}
		}
		nodes[r.InodeID] = n
	}

	if err := wireNodeTree(nodes, raws); err != nil {
		t.Fatalf("wireNodeTree() error = %v", err)
	}

	root := nodes[1]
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

func TestWireNodeTree_MissingParent(t *testing.T) {
	raws := []metadata.RawNode{
		{InodeID: 1, ParentID: 0, Name: "/", IsDir: true, Mode: os.ModeDir | 0o755},
		{InodeID: 3, ParentID: 999, Name: "orphan.txt", IsDir: false, Mode: 0o644},
	}
	nodes := map[uint64]*Node{
		1: {ID: 1, Mode: os.ModeDir | 0o755, Children: make(map[string]*Node)},
		3: {ID: 3, Mode: 0o644, Content: []byte{}},
	}
	if err := wireNodeTree(nodes, raws); err == nil {
		t.Fatal("expected error for missing parent node")
	}
}

func TestWireNodeTree_ParentNotDirectory(t *testing.T) {
	raws := []metadata.RawNode{
		{InodeID: 1, ParentID: 0, Name: "/", IsDir: true, Mode: os.ModeDir | 0o755},
		{InodeID: 2, ParentID: 0, Name: "file.txt", IsDir: false, Mode: 0o644},
		{InodeID: 3, ParentID: 2, Name: "child.txt", IsDir: false, Mode: 0o644},
	}
	nodes := map[uint64]*Node{
		1: {ID: 1, Mode: os.ModeDir | 0o755, Children: make(map[string]*Node)},
		2: {ID: 2, Mode: 0o644, Content: []byte{}},
		3: {ID: 3, Mode: 0o644, Content: []byte{}},
	}
	if err := wireNodeTree(nodes, raws); err == nil {
		t.Fatal("expected error when parent is not a directory")
	}
}

func TestSyncInodeCounter_AdvancesPastMaxID(t *testing.T) {
	atomic.StoreUint64(&inodeCounter, 5)
	nodes := map[uint64]*Node{
		100: {ID: 100},
		200: {ID: 200},
	}
	syncInodeCounter(nodes, 1)
	got := atomic.LoadUint64(&inodeCounter)
	if got < 200 {
		t.Fatalf("inodeCounter = %d, want >= 200", got)
	}
}

func TestSyncInodeCounter_DoesNotRegress(t *testing.T) {
	atomic.StoreUint64(&inodeCounter, 9999)
	nodes := map[uint64]*Node{
		10: {ID: 10},
	}
	syncInodeCounter(nodes, 1)
	got := atomic.LoadUint64(&inodeCounter)
	if got < 9999 {
		t.Fatalf("inodeCounter should not regress, got %d", got)
	}
}
