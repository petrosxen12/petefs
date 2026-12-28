package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"bazil.org/fuse"
	"bazil.org/fuse/fs"
	"github.com/petrosxen12/petefs/src/internal/metadata"
	"github.com/petrosxen12/petefs/src/internal/observability"
	"github.com/petrosxen12/petefs/src/internal/storage"
)

// Global counter for generating unique inode numbers.
// Starts at 3 because NewFS seeds inodes 1-3 in memory mode.
var inodeCounter uint64 = 3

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
var _ fs.NodeSetattrer = (*Node)(nil)

var _ fs.HandleReader = (*FileHandle)(nil)
var _ fs.HandleWriter = (*FileHandle)(nil)

// Node represents a unified inode structure for both files and directories.
// Like the Linux kernel's inode, this single structure handles both types.
type Node struct {
	mu sync.RWMutex
	fs *FS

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
	mu       sync.RWMutex
	root     *Node
	storage  storage.Storage
	metadata metadata.MetadataStore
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

// getExtension returns the directory name for a given filename based on its extension.
// e.g., "hello.txt" -> "txt", "main.go" -> "go"
// Files without extensions go to "other"
func getExtension(filename string) string {
	ext := filepath.Ext(filename)
	if ext == "" || ext == "." {
		return "other"
	}
	// Remove the leading dot from extension
	return strings.TrimPrefix(ext, ".")
}

// ============================================================================
// Filesystem Root
// ============================================================================

// Root implements fs.FS - returns the root directory node.
func (f *FS) Root() (fs.Node, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()

	observability.FsLogger.Debug().Msg("Returning root directory")
	return f.root, nil
}

func (f *FS) usesPostgresMetadata() bool {
	return f != nil && f.metadata != nil && f.metadata.Backend() == metadata.MetadataBackendPostgres
}

func (f *FS) allocateInodeID(ctx context.Context) (uint64, error) {
	if f.usesPostgresMetadata() {
		return f.metadata.AllocateInodeID(ctx)
	}
	return nextInode(), nil
}

func fuseErrFromMetadataErr(err error) error {
	switch {
	case errors.Is(err, metadata.ErrMetadataAlreadyExists):
		return fuse.Errno(syscall.EEXIST)
	case errors.Is(err, metadata.ErrMetadataNotFound):
		return fuse.Errno(syscall.ENOENT)
	default:
		return fuse.Errno(syscall.EIO)
	}
}
