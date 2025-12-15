package main

import (
	"context"
	"os"
	"syscall"
	"time"

	"bazil.org/fuse"
	"bazil.org/fuse/fs"
)

// ============================================================================
// Write Operations
// ============================================================================

// Create implements fs.NodeCreater - creates a new file in this directory.
// This is called when a new file is created (e.g., touch, echo >, etc.).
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
// This is called when a new directory is created (e.g., mkdir command).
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

// Write implements fs.HandleWriter - writes data to the file.
// This is called when data is written to an open file (e.g., echo >, cat >, etc.).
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
