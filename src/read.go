package main

import (
	"context"
	"syscall"

	"bazil.org/fuse"
	"bazil.org/fuse/fs"
	"github.com/petrosxen12/petefs/src/internal/observability"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
)

// ============================================================================
// Read Operations
// ============================================================================

// Attr implements fs.Node - returns the attributes of this node.
// This is called when the system needs to know file/directory metadata.
func (n *Node) Attr(ctx context.Context, attr *fuse.Attr) error {
	ctx, span := observability.ReadTracer.Start(ctx, "Attr")
	defer span.End()

	n.mu.RLock()
	defer n.mu.RUnlock()

	nodeType := "file"
	if n.IsDir() {
		nodeType = "dir"
	}

	// Add attributes to span
	span.SetAttributes(
		attribute.String("node.name", n.Name),
		attribute.String("node.type", nodeType),
		attribute.Int64("node.inode", int64(n.ID)),
		attribute.Int64("node.size", int64(n.Size)),
	)

	observability.ReadLogger.Debug().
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

	span.SetStatus(codes.Ok, "Attributes retrieved")
	return nil
}

// Open implements fs.NodeOpener - opens the node for reading/writing.
// This is called when a file or directory is opened.
func (n *Node) Open(ctx context.Context, req *fuse.OpenRequest, resp *fuse.OpenResponse) (fs.Handle, error) {
	nodeType := "file"
	if n.IsDir() {
		nodeType = "directory"
	}

	observability.ReadLogger.Debug().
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
	ctx, span := observability.ReadTracer.Start(ctx, "Lookup")
	defer span.End()

	span.SetAttributes(
		attribute.String("parent", n.Name),
		attribute.String("lookup.name", name),
	)

	n.mu.RLock()
	defer n.mu.RUnlock()

	observability.ReadLogger.Debug().
		Str("operation", "lookup").
		Str("parent", n.Name).
		Str("name", name).
		Msg("Looking up child")

	// Only directories can have children
	if !n.IsDir() {
		span.SetStatus(codes.Error, "not a directory")
		observability.ReadLogger.Debug().
			Str("name", n.Name).
			Msg("Lookup failed: not a directory")
		return nil, fuse.Errno(syscall.ENOTDIR)
	}

	if n.Children == nil {
		span.SetStatus(codes.Error, "children map is nil")
		observability.ReadLogger.Debug().
			Str("parent", n.Name).
			Msg("Lookup failed: children map is nil")
		return nil, fuse.Errno(syscall.ENOENT)
	}

	child, ok := n.Children[name]
	if !ok {
		span.SetStatus(codes.Error, "not found")
		observability.ReadLogger.Debug().
			Str("parent", n.Name).
			Str("name", name).
			Msg("Lookup failed: not found")

		// Record failed lookup metric
		if observability.LookupErrorsCounter != nil {
			observability.LookupErrorsCounter.Add(ctx, 1)
		}

		return nil, fuse.Errno(syscall.ENOENT)
	}

	// Record successful lookup metric
	if observability.LookupCounter != nil {
		observability.LookupCounter.Add(ctx, 1)
	}

	span.SetAttributes(attribute.Int64("child.inode", int64(child.ID)))
	span.SetStatus(codes.Ok, "Lookup successful")

	observability.ReadLogger.Debug().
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

	observability.ReadLogger.Info().
		Str("operation", "readdir").
		Str("directory", n.Name).
		Int("children", len(n.Children)).
		Msg("Listing directory")

	// Only directories can be listed
	if !n.IsDir() {
		observability.ReadLogger.Warn().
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
			observability.ReadLogger.Debug().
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
	ctx, span := observability.ReadTracer.Start(ctx, "Read")
	defer span.End()

	span.SetAttributes(
		attribute.String("file.name", fh.node.Name),
		attribute.Int64("read.offset", req.Offset),
		attribute.Int("read.size", req.Size),
	)

	fh.node.mu.RLock()
	defer fh.node.mu.RUnlock()

	observability.ReadLogger.Info().
		Str("operation", "read").
		Str("file", fh.node.Name).
		Int64("offset", req.Offset).
		Int("size", req.Size).
		Msg("Reading file")

	// Ensure this is a file
	if fh.node.IsDir() {
		span.SetStatus(codes.Error, "cannot read from directory")
		observability.ReadLogger.Warn().
			Str("name", fh.node.Name).
			Msg("Read failed: cannot read from directory")
		return fuse.Errno(syscall.EISDIR)
	}

	// Check if offset is beyond file size
	if req.Offset >= int64(len(fh.node.Content)) {
		span.SetAttributes(attribute.Int("bytes_read", 0))
		span.SetStatus(codes.Ok, "EOF reached")
		observability.ReadLogger.Debug().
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
	// Copy under the lock: the FUSE library sends resp.Data after we unlock.
	resp.Data = append(resp.Data[:0], fh.node.Content[req.Offset:end]...)

	span.SetAttributes(attribute.Int("bytes_read", len(resp.Data)))
	span.SetStatus(codes.Ok, "Read successful")

	// Record read metrics
	if observability.ReadCounter != nil {
		observability.ReadCounter.Add(ctx, 1)
	}
	if observability.ReadBytesCounter != nil {
		observability.ReadBytesCounter.Add(ctx, int64(len(resp.Data)))
	}

	observability.ReadLogger.Debug().
		Str("file", fh.node.Name).
		Int("bytes_read", len(resp.Data)).
		Int64("offset", req.Offset).
		Msg("Read complete")

	return nil
}
