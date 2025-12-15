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
// This is called when a file or directory is opened.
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

// Lookup implements fs.NodeStringLookuper - looks up a child by name.
// This is called when the system needs to resolve a path component.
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
// This is called when listing the contents of a directory (e.g., ls command).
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

// Read implements fs.HandleReader - reads data from the file.
// This is called when data is read from an open file (e.g., cat command).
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
