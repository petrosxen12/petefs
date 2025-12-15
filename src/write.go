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

	writeLogger.Info().
		Str("operation", "create").
		Str("parent", n.Name).
		Str("file", req.Name).
		Stringer("mode", req.Mode).
		Msg("Creating file")

	// Only directories can contain files
	if !n.IsDir() {
		writeLogger.Warn().
			Str("name", n.Name).
			Msg("Create failed: not a directory")
		return nil, nil, fuse.Errno(syscall.ENOTDIR)
	}

	// Check if file already exists
	if _, exists := n.Children[req.Name]; exists {
		writeLogger.Warn().
			Str("parent", n.Name).
			Str("file", req.Name).
			Msg("Create failed: file already exists")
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

	writeLogger.Info().
		Str("parent", n.Name).
		Str("file", req.Name).
		Uint64("inode", file.ID).
		Msg("File created successfully")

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

	writeLogger.Info().
		Str("operation", "mkdir").
		Str("parent", n.Name).
		Str("directory", req.Name).
		Stringer("mode", req.Mode).
		Msg("Creating directory")

	// Only directories can contain subdirectories
	if !n.IsDir() {
		writeLogger.Warn().
			Str("name", n.Name).
			Msg("Mkdir failed: not a directory")
		return nil, fuse.Errno(syscall.ENOTDIR)
	}

	// Check if directory already exists
	if _, exists := n.Children[req.Name]; exists {
		writeLogger.Warn().
			Str("parent", n.Name).
			Str("directory", req.Name).
			Msg("Mkdir failed: directory already exists")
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

	writeLogger.Info().
		Str("parent", n.Name).
		Str("directory", req.Name).
		Uint64("inode", newDir.ID).
		Msg("Directory created successfully")

	return newDir, nil
}

// Write implements fs.HandleWriter - writes data to the file.
// This is called when data is written to an open file (e.g., echo >, cat >, etc.).
func (fh *FileHandle) Write(ctx context.Context, req *fuse.WriteRequest, resp *fuse.WriteResponse) error {
	fh.node.mu.Lock()
	defer fh.node.mu.Unlock()

	writeLogger.Info().
		Str("operation", "write").
		Str("file", fh.node.Name).
		Int64("offset", req.Offset).
		Int("bytes", len(req.Data)).
		Msg("Writing to file")

	// Ensure this is a file
	if fh.node.IsDir() {
		writeLogger.Warn().
			Str("name", fh.node.Name).
			Msg("Write failed: cannot write to directory")
		return fuse.Errno(syscall.EISDIR)
	}

	oldSize := len(fh.node.Content)

	// Calculate the end position after write
	end := req.Offset + int64(len(req.Data))

	// Expand file content if necessary
	if end > int64(len(fh.node.Content)) {
		writeLogger.Debug().
			Str("file", fh.node.Name).
			Int("old_size", oldSize).
			Int64("new_size", end).
			Msg("Expanding file")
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

	writeLogger.Info().
		Str("file", fh.node.Name).
		Int("bytes_written", resp.Size).
		Int64("offset", req.Offset).
		Uint64("new_size", fh.node.Size).
		Msg("Write complete")

	return nil
}
