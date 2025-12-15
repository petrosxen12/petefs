package main

import (
	"os"
	"sync"
	"sync/atomic"
	"time"

	"bazil.org/fuse/fs"
)

// Global counter for generating unique inode numbers
var inodeCounter uint64 = 1

// nextInode returns the next unique inode number
func nextInode() uint64 {
	return atomic.AddUint64(&inodeCounter, 1)
}

// Ensure Node implements all required FUSE interfaces at compile time
var _ fs.Node = (*Node)(nil)
var _ fs.HandleReadDirAller = (*Node)(nil)
var _ fs.NodeStringLookuper = (*Node)(nil)
var _ fs.NodeCreater = (*Node)(nil)
var _ fs.NodeMkdirer = (*Node)(nil)
var _ fs.NodeOpener = (*Node)(nil)

var _ fs.HandleReader = (*FileHandle)(nil)
var _ fs.HandleWriter = (*FileHandle)(nil)

// Node represents a unified inode structure for both files and directories.
// Like the Linux kernel's inode, this single structure handles both types.
type Node struct {
	mu sync.RWMutex

	// Metadata (common to files and directories)
	ID      uint64      // inode number
	Name    string      // name of the file or directory
	Mode    os.FileMode // permission bits and type (directory/file)
	Size    uint64      // size in bytes
	ModTime time.Time   // last modification time
	Parent  *Node       // parent directory (nil for root)

	// Directory-specific fields (used only when Mode.IsDir() is true)
	Children map[string]*Node // child nodes (files and subdirectories)

	// File-specific fields (used only when Mode.IsRegular() is true)
	Content []byte // file data stored in memory
}

// FileHandle represents an open file handle for reading/writing.
type FileHandle struct {
	node *Node
}

// FS is the filesystem implementation.
type FS struct {
	mu   sync.RWMutex
	root *Node
}

// ============================================================================
// Helper Methods
// ============================================================================

// IsDir returns true if this node is a directory.
func (n *Node) IsDir() bool {
	return n.Mode.IsDir()
}

// IsFile returns true if this node is a regular file.
func (n *Node) IsFile() bool {
	return n.Mode.IsRegular()
}

// ============================================================================
// Filesystem Root
// ============================================================================

// Root implements fs.FS - returns the root directory node.
func (f *FS) Root() (fs.Node, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()

	logger.Println("FS.Root() called - returning root directory")
	return f.root, nil
}
