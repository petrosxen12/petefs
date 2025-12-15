package main

import (
	"context"
	"syscall"

	"bazil.org/fuse"
	"bazil.org/fuse/fs"
)

// ============================================================================
// Read Operations
// ============================================================================

// Attr implements fs.Node - returns the attributes of this node.
// This is called when the system needs to know file/directory metadata.
func (n *Node) Attr(ctx context.Context, attr *fuse.Attr) error {
	n.mu.RLock()
	defer n.mu.RUnlock()

	nodeType := "file"
	if n.IsDir() {
		nodeType = "dir"
	}

	readLogger.Debug().
		Str("operation", "attr").
		Str("name", n.Name).
		Str("type", nodeType).
		Uint64("inode", n.ID).
		Uint64("size", n.Size).
		Msg("Getting node attributes")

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
// This is called when a file or directory is opened.
func (n *Node) Open(ctx context.Context, req *fuse.OpenRequest, resp *fuse.OpenResponse) (fs.Handle, error) {
	nodeType := "file"
	if n.IsDir() {
		nodeType = "directory"
	}

	readLogger.Debug().
		Str("operation", "open").
		Str("name", n.Name).
		Str("type", nodeType).
		Stringer("flags", req.Flags).
		Msg("Opening node")

	// Directories can be opened (for listing), but return the node itself
	// Files get a FileHandle for read/write operations
	if n.IsDir() {
		return n, nil
	}

	// Return a handle to this file
	handle := &FileHandle{node: n}
	return handle, nil
}

// Lookup implements fs.NodeStringLookuper - looks up a child by name.
// This is called when the system needs to resolve a path component.
func (n *Node) Lookup(ctx context.Context, name string) (fs.Node, error) {
	n.mu.RLock()
	defer n.mu.RUnlock()

	readLogger.Debug().
		Str("operation", "lookup").
		Str("parent", n.Name).
		Str("name", name).
		Msg("Looking up child")

	// Only directories can have children
	if !n.IsDir() {
		readLogger.Debug().
			Str("name", n.Name).
			Msg("Lookup failed: not a directory")
		return nil, fuse.Errno(syscall.ENOTDIR)
	}

	if n.Children == nil {
		readLogger.Debug().
			Str("parent", n.Name).
			Msg("Lookup failed: children map is nil")
		return nil, fuse.Errno(syscall.ENOENT)
	}

	child, ok := n.Children[name]
	if !ok {
		readLogger.Debug().
			Str("parent", n.Name).
			Str("name", name).
			Msg("Lookup failed: not found")
		return nil, fuse.Errno(syscall.ENOENT)
	}

	readLogger.Debug().
		Str("parent", n.Name).
		Str("name", name).
		Uint64("inode", child.ID).
		Msg("Lookup successful")
	return child, nil
}

// ReadDirAll implements fs.HandleReadDirAller - returns all directory entries.
// This is called when listing the contents of a directory (e.g., ls command).
func (n *Node) ReadDirAll(ctx context.Context) ([]fuse.Dirent, error) {
	n.mu.RLock()
	defer n.mu.RUnlock()

	readLogger.Info().
		Str("operation", "readdir").
		Str("directory", n.Name).
		Int("children", len(n.Children)).
		Msg("Listing directory")

	// Only directories can be listed
	if !n.IsDir() {
		readLogger.Warn().
			Str("name", n.Name).
			Msg("ReadDir failed: not a directory")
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
			readLogger.Debug().
				Str("entry", name).
				Str("type", nodeType).
				Uint64("inode", child.ID).
				Msg("Directory entry")
		}
	}

	return entries, nil
}

// Read implements fs.HandleReader - reads data from the file.
// This is called when data is read from an open file (e.g., cat command).
func (fh *FileHandle) Read(ctx context.Context, req *fuse.ReadRequest, resp *fuse.ReadResponse) error {
	fh.node.mu.RLock()
	defer fh.node.mu.RUnlock()

	readLogger.Info().
		Str("operation", "read").
		Str("file", fh.node.Name).
		Int64("offset", req.Offset).
		Int("size", req.Size).
		Msg("Reading file")

	// Ensure this is a file
	if fh.node.IsDir() {
		readLogger.Warn().
			Str("name", fh.node.Name).
			Msg("Read failed: cannot read from directory")
		return fuse.Errno(syscall.EISDIR)
	}

	// Check if offset is beyond file size
	if req.Offset >= int64(len(fh.node.Content)) {
		readLogger.Debug().
			Str("file", fh.node.Name).
			Int64("offset", req.Offset).
			Int("file_size", len(fh.node.Content)).
			Msg("Offset beyond file size, returning empty")
		resp.Data = []byte{}
		return nil
	}

	// Calculate end position
	end := min(req.Offset+int64(req.Size), int64(len(fh.node.Content)))

	// Copy data to response
	resp.Data = fh.node.Content[req.Offset:end]

	readLogger.Debug().
		Str("file", fh.node.Name).
		Int("bytes_read", len(resp.Data)).
		Int64("offset", req.Offset).
		Msg("Read complete")

	return nil
}
