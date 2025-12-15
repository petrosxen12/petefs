package main

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"bazil.org/fuse"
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
// Core Node Operations (Common to Files and Directories)
// ============================================================================

// Attr implements fs.Node - returns the attributes of this node.
func (n *Node) Attr(ctx context.Context, attr *fuse.Attr) error {
	n.mu.RLock()
	defer n.mu.RUnlock()

	nodeType := "file"
	if n.IsDir() {
		nodeType = "dir"
	}
	logger.Printf("Node.Attr called for: %s (%s, inode: %d, size: %d)", n.Name, nodeType, n.ID, n.Size)

	attr.Inode = n.ID
	attr.Mode = n.Mode
	attr.Size = n.Size
	attr.Mtime = n.ModTime
	attr.Atime = n.ModTime
	attr.Ctime = n.ModTime
	attr.Nlink = 1

	return nil
}

// Open implements fs.NodeOpener - opens the node for reading/writing.
func (n *Node) Open(ctx context.Context, req *fuse.OpenRequest, resp *fuse.OpenResponse) (fs.Handle, error) {
	logger.Printf("Node.Open called for: %s (flags: %v)", n.Name, req.Flags)

	// Directories can be opened (for listing), but return the node itself
	// Files get a FileHandle for read/write operations
	if n.IsDir() {
		logger.Printf("  -> Opening directory: %s", n.Name)
		return n, nil
	}

	// Return a handle to this file
	handle := &FileHandle{node: n}
	return handle, nil
}

// ============================================================================
// Directory Operations (only valid when IsDir() is true)
// ============================================================================

// Lookup implements fs.NodeStringLookuper - looks up a child by name.
func (n *Node) Lookup(ctx context.Context, name string) (fs.Node, error) {
	n.mu.RLock()
	defer n.mu.RUnlock()

	logger.Printf("Node.Lookup called for: %s in directory: %s", name, n.Name)

	// Only directories can have children
	if !n.IsDir() {
		logger.Printf("  -> Not a directory: %s", n.Name)
		return nil, fuse.Errno(syscall.ENOTDIR)
	}

	if n.Children == nil {
		logger.Printf("  -> Children map is nil for %s", n.Name)
		return nil, fuse.Errno(syscall.ENOENT)
	}

	child, ok := n.Children[name]
	if !ok {
		logger.Printf("  -> Not found: %s", name)
		return nil, fuse.Errno(syscall.ENOENT)
	}

	logger.Printf("  -> Found: %s", name)
	return child, nil
}

// ReadDirAll implements fs.HandleReadDirAller - returns all directory entries.
func (n *Node) ReadDirAll(ctx context.Context) ([]fuse.Dirent, error) {
	n.mu.RLock()
	defer n.mu.RUnlock()

	logger.Printf("Node.ReadDirAll called for: %s (has %d children)", n.Name, len(n.Children))

	// Only directories can be listed
	if !n.IsDir() {
		logger.Printf("  -> Not a directory: %s", n.Name)
		return nil, fuse.Errno(syscall.ENOTDIR)
	}

	var entries []fuse.Dirent

	if n.Children != nil {
		for name, child := range n.Children {
			entryType := fuse.DT_File
			nodeType := "file"
			if child.IsDir() {
				entryType = fuse.DT_Dir
				nodeType = "dir"
			}

			entry := fuse.Dirent{
				Name:  name,
				Inode: child.ID,
				Type:  entryType,
			}

			entries = append(entries, entry)
			logger.Printf("  -> Entry: %s (%s, inode: %d)", name, nodeType, child.ID)
		}
	}

	logger.Printf("  -> Returning %d entries", len(entries))
	return entries, nil
}

// Create implements fs.NodeCreater - creates a new file in this directory.
func (n *Node) Create(ctx context.Context, req *fuse.CreateRequest, resp *fuse.CreateResponse) (fs.Node, fs.Handle, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	logger.Printf("Node.Create called: creating file '%s' in directory '%s' with mode %o", req.Name, n.Name, req.Mode)

	// Only directories can contain files
	if !n.IsDir() {
		logger.Printf("  -> Not a directory: %s", n.Name)
		return nil, nil, fuse.Errno(syscall.ENOTDIR)
	}

	// Check if file already exists
	if _, exists := n.Children[req.Name]; exists {
		logger.Printf("  -> File already exists: %s", req.Name)
		return nil, nil, fuse.Errno(syscall.EEXIST)
	}

	// Create new file node
	now := time.Now()
	file := &Node{
		ID:       nextInode(),
		Name:     req.Name,
		Mode:     req.Mode & ^os.ModeDir, // Ensure it's NOT a directory
		Size:     0,
		ModTime:  now,
		Parent:   n,
		Children: nil,      // Files don't have children
		Content:  []byte{}, // Empty file content
	}

	// Add to directory's children
	n.Children[req.Name] = file
	logger.Printf("  -> Created file: %s (inode: %d)", req.Name, file.ID)

	// Create file handle for the opened file
	handle := &FileHandle{node: file}

	// Set response attributes
	resp.Attr.Inode = file.ID
	resp.Attr.Mode = file.Mode
	resp.Attr.Size = file.Size
	resp.Attr.Mtime = file.ModTime
	resp.Attr.Atime = file.ModTime
	resp.Attr.Ctime = file.ModTime

	return file, handle, nil
}

// Mkdir implements fs.NodeMkdirer - creates a new subdirectory.
func (n *Node) Mkdir(ctx context.Context, req *fuse.MkdirRequest) (fs.Node, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	logger.Printf("Node.Mkdir called: creating directory '%s' in '%s' with mode %o", req.Name, n.Name, req.Mode)

	// Only directories can contain subdirectories
	if !n.IsDir() {
		logger.Printf("  -> Not a directory: %s", n.Name)
		return nil, fuse.Errno(syscall.ENOTDIR)
	}

	// Check if directory already exists
	if _, exists := n.Children[req.Name]; exists {
		logger.Printf("  -> Directory already exists: %s", req.Name)
		return nil, fuse.Errno(syscall.EEXIST)
	}

	// Create new directory node
	now := time.Now()
	newDir := &Node{
		ID:       nextInode(),
		Name:     req.Name,
		Mode:     req.Mode | os.ModeDir, // Ensure it's a directory
		Size:     0,
		ModTime:  now,
		Parent:   n,
		Children: make(map[string]*Node), // Directories have children
		Content:  nil,                    // Directories don't have content
	}

	// Add to parent directory's children
	n.Children[req.Name] = newDir
	logger.Printf("  -> Created directory: %s (inode: %d)", req.Name, newDir.ID)

	return newDir, nil
}

// ============================================================================
// File Handle Operations
// ============================================================================

// Read implements fs.HandleReader - reads data from the file.
func (fh *FileHandle) Read(ctx context.Context, req *fuse.ReadRequest, resp *fuse.ReadResponse) error {
	fh.node.mu.RLock()
	defer fh.node.mu.RUnlock()

	logger.Printf("FileHandle.Read called for: %s (offset: %d, size: %d)", fh.node.Name, req.Offset, req.Size)

	// Ensure this is a file
	if fh.node.IsDir() {
		logger.Printf("  -> Cannot read from directory: %s", fh.node.Name)
		return fuse.Errno(syscall.EISDIR)
	}

	// Check if offset is beyond file size
	if req.Offset >= int64(len(fh.node.Content)) {
		logger.Printf("  -> Offset beyond file size, returning empty data")
		resp.Data = []byte{}
		return nil
	}

	// Calculate end position
	end := min(req.Offset+int64(req.Size), int64(len(fh.node.Content)))

	// Copy data to response
	resp.Data = fh.node.Content[req.Offset:end]
	logger.Printf("  -> Read %d bytes from offset %d", len(resp.Data), req.Offset)

	return nil
}

// Write implements fs.HandleWriter - writes data to the file.
func (fh *FileHandle) Write(ctx context.Context, req *fuse.WriteRequest, resp *fuse.WriteResponse) error {
	fh.node.mu.Lock()
	defer fh.node.mu.Unlock()

	logger.Printf("FileHandle.Write called for: %s (offset: %d, size: %d)", fh.node.Name, req.Offset, len(req.Data))

	// Ensure this is a file
	if fh.node.IsDir() {
		logger.Printf("  -> Cannot write to directory: %s", fh.node.Name)
		return fuse.Errno(syscall.EISDIR)
	}

	// Calculate the end position after write
	end := req.Offset + int64(len(req.Data))

	// Expand file content if necessary
	if end > int64(len(fh.node.Content)) {
		logger.Printf("  -> Expanding file from %d to %d bytes", len(fh.node.Content), end)
		newContent := make([]byte, end)
		copy(newContent, fh.node.Content)
		fh.node.Content = newContent
	}

	// Write data at the specified offset
	copy(fh.node.Content[req.Offset:], req.Data)

	// Update file metadata
	fh.node.Size = uint64(len(fh.node.Content))
	fh.node.ModTime = time.Now()

	// Set response size to indicate how many bytes were written
	resp.Size = len(req.Data)
	logger.Printf("  -> Wrote %d bytes at offset %d (new file size: %d)", resp.Size, req.Offset, fh.node.Size)

	return nil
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
