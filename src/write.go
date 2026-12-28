package main

import (
	"context"
	"os"
	"syscall"
	"time"

	"bazil.org/fuse"
	"bazil.org/fuse/fs"
	"github.com/petrosxen12/petefs/src/internal/observability"
	"github.com/petrosxen12/petefs/src/internal/storage"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
)

// ============================================================================
// Write Operations
// ============================================================================

// maxFileSize caps files because content lives in memory.
const maxFileSize = 1 << 30

// Create implements fs.NodeCreater - creates a new file in this directory.
// This is called when a new file is created (e.g., touch, echo >, etc.).
func (n *Node) Create(ctx context.Context, req *fuse.CreateRequest, resp *fuse.CreateResponse) (fs.Node, fs.Handle, error) {
	ctx, span := observability.WriteTracer.Start(ctx, "Create")
	defer span.End()

	span.SetAttributes(
		attribute.String("parent", n.Name),
		attribute.String("file.name", req.Name),
		attribute.String("file.mode", req.Mode.String()),
	)

	n.mu.Lock()
	defer n.mu.Unlock()

	observability.WriteLogger.Info().
		Str("operation", "create").
		Str("parent", n.Name).
		Str("file", req.Name).
		Stringer("mode", req.Mode).
		Msg("Creating file")

	// Only directories can contain files
	if !n.IsDir() {
		span.SetStatus(codes.Error, "not a directory")
		observability.WriteLogger.Warn().
			Str("name", n.Name).
			Msg("Create failed: not a directory")
		return nil, nil, fuse.Errno(syscall.ENOTDIR)
	}

	// Get or create the extension directory
	extension := getExtension(req.Name)
	extDir, exists := n.Children[extension]

	if !exists {
		// Create extension directory
		now := time.Now()
		extDirID, err := n.fs.allocateInodeID(ctx)
		if err != nil {
			span.SetStatus(codes.Error, "failed to allocate inode")
			observability.WriteLogger.Error().Err(err).Msg("Create failed: inode allocation error")
			return nil, nil, fuse.Errno(syscall.EIO)
		}
		if n.fs.usesPostgresMetadata() {
			if err := n.fs.metadata.CreateDir(ctx, n.ID, extension, 0o755, extDirID, now); err != nil {
				span.SetStatus(codes.Error, "failed to persist extension directory")
				observability.WriteLogger.Error().
					Err(err).
					Str("parent", n.Name).
					Str("directory", extension).
					Msg("Create failed: extension metadata create error")
				return nil, nil, fuseErrFromMetadataErr(err)
			}
		}
		extDir = &Node{
			ID:       extDirID,
			fs:       n.fs,
			Name:     extension,
			Mode:     os.ModeDir | 0755,
			Size:     0,
			ModTime:  now,
			Parent:   n,
			Children: make(map[string]*Node),
			Content:  nil,
		}
		n.Children[extension] = extDir

		observability.WriteLogger.Info().
			Str("parent", n.Name).
			Str("directory", extension).
			Uint64("inode", extDir.ID).
			Msg("Extension directory created successfully")
	} else if !extDir.IsDir() {
		// Handle collision: extension exists but is a file, not directory
		span.SetStatus(codes.Error, "extension name collision")
		observability.WriteLogger.Warn().
			Str("parent", n.Name).
			Str("name", extension).
			Msg("Create failed: extension name exists but is not a directory")
		return nil, nil, fuse.Errno(syscall.ENOTDIR)
	}

	// extDir is a different node, so it needs its own lock (parent before child).
	extDir.mu.Lock()
	defer extDir.mu.Unlock()

	// Check if file already exists in extension directory
	if _, exists := extDir.Children[req.Name]; exists {
		span.SetStatus(codes.Error, "file already exists")
		observability.WriteLogger.Warn().
			Str("parent", extDir.Name).
			Str("file", req.Name).
			Msg("Create failed: file already exists")
		return nil, nil, fuse.Errno(syscall.EEXIST)
	}

	// Create new file node in extension directory
	now := time.Now()
	fileID, err := n.fs.allocateInodeID(ctx)
	if err != nil {
		span.SetStatus(codes.Error, "failed to allocate inode")
		observability.WriteLogger.Error().Err(err).Msg("Create failed: inode allocation error")
		return nil, nil, fuse.Errno(syscall.EIO)
	}
	file := &Node{
		ID:       fileID,
		fs:       n.fs,
		Name:     req.Name,
		Mode:     req.Mode & ^os.ModeDir, // Ensure it's NOT a directory
		Size:     0,
		ModTime:  now,
		Parent:   extDir, // Parent is the extension directory
		Children: nil,
		Content:  []byte{},
	}

	// Add file to extension directory's children
	if n.fs != nil && n.fs.storage != nil {
		if err := n.fs.storage.Write(file.ID, file.Content); err != nil {
			span.SetStatus(codes.Error, "failed to persist file")
			observability.WriteLogger.Error().
				Err(err).
				Str("file", req.Name).
				Uint64("inode", file.ID).
				Msg("Create failed: persistence error")
			return nil, nil, fuse.Errno(syscall.EIO)
		}
	}
	if n.fs.usesPostgresMetadata() {
		if err := n.fs.metadata.CreateFile(ctx, extDir.ID, req.Name, req.Mode, file.ID, now, storage.BackendDisk, storage.BlobKeyForInode(file.ID)); err != nil {
			if n.fs.storage != nil {
				_ = n.fs.storage.Delete(file.ID)
			}
			span.SetStatus(codes.Error, "failed to persist metadata")
			observability.WriteLogger.Error().
				Err(err).
				Str("file", req.Name).
				Uint64("inode", file.ID).
				Msg("Create failed: metadata persistence error")
			return nil, nil, fuseErrFromMetadataErr(err)
		}
	}

	extDir.Children[req.Name] = file

	span.SetAttributes(attribute.Int64("file.inode", int64(file.ID)))
	span.SetStatus(codes.Ok, "File created")

	// Record file creation metric
	if observability.CreateCounter != nil {
		observability.CreateCounter.Add(ctx, 1)
	}

	observability.WriteLogger.Info().
		Str("extension_dir", extDir.Name).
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

	observability.WriteLogger.Info().
		Str("operation", "mkdir").
		Str("parent", n.Name).
		Str("directory", req.Name).
		Stringer("mode", req.Mode).
		Msg("Creating directory")

	// Only directories can contain subdirectories
	if !n.IsDir() {
		observability.WriteLogger.Warn().
			Str("name", n.Name).
			Msg("Mkdir failed: not a directory")
		return nil, fuse.Errno(syscall.ENOTDIR)
	}

	// Check if directory already exists
	if _, exists := n.Children[req.Name]; exists {
		observability.WriteLogger.Warn().
			Str("parent", n.Name).
			Str("directory", req.Name).
			Msg("Mkdir failed: directory already exists")
		return nil, fuse.Errno(syscall.EEXIST)
	}

	// Create new directory node
	now := time.Now()
	newDirID, err := n.fs.allocateInodeID(ctx)
	if err != nil {
		observability.WriteLogger.Error().Err(err).Msg("Mkdir failed: inode allocation error")
		return nil, fuse.Errno(syscall.EIO)
	}
	if n.fs.usesPostgresMetadata() {
		if err := n.fs.metadata.CreateDir(ctx, n.ID, req.Name, req.Mode, newDirID, now); err != nil {
			observability.WriteLogger.Error().
				Err(err).
				Str("parent", n.Name).
				Str("directory", req.Name).
				Msg("Mkdir failed: metadata persistence error")
			return nil, fuseErrFromMetadataErr(err)
		}
	}
	newDir := &Node{
		ID:       newDirID,
		fs:       n.fs,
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

	// Record directory creation metric
	if observability.MkdirCounter != nil {
		observability.MkdirCounter.Add(ctx, 1)
	}

	observability.WriteLogger.Info().
		Str("parent", n.Name).
		Str("directory", req.Name).
		Uint64("inode", newDir.ID).
		Msg("Directory created successfully")

	return newDir, nil
}

// Write implements fs.HandleWriter - writes data to the file.
// This is called when data is written to an open file (e.g., echo >, cat >, etc.).
func (fh *FileHandle) Write(ctx context.Context, req *fuse.WriteRequest, resp *fuse.WriteResponse) error {
	ctx, span := observability.WriteTracer.Start(ctx, "Write")
	defer span.End()

	span.SetAttributes(
		attribute.String("file.name", fh.node.Name),
		attribute.Int64("write.offset", req.Offset),
		attribute.Int("write.bytes", len(req.Data)),
	)

	fh.node.mu.Lock()
	defer fh.node.mu.Unlock()

	observability.WriteLogger.Info().
		Str("operation", "write").
		Str("file", fh.node.Name).
		Int64("offset", req.Offset).
		Int("bytes", len(req.Data)).
		Msg("Writing to file")

	// Ensure this is a file
	if fh.node.IsDir() {
		span.SetStatus(codes.Error, "cannot write to directory")
		observability.WriteLogger.Warn().
			Str("name", fh.node.Name).
			Msg("Write failed: cannot write to directory")
		return fuse.Errno(syscall.EISDIR)
	}

	oldSize := len(fh.node.Content)

	// Calculate the end position after write
	end := req.Offset + int64(len(req.Data))

	if end > maxFileSize {
		return fuse.Errno(syscall.EFBIG)
	}

	// Expand file content if necessary
	if end > int64(len(fh.node.Content)) {
		observability.WriteLogger.Debug().
			Str("file", fh.node.Name).
			Int("old_size", oldSize).
			Int64("new_size", end).
			Msg("Expanding file")
		// append over-allocates, so sequential writes do not copy the file each time.
		fh.node.Content = append(fh.node.Content, make([]byte, end-int64(oldSize))...)
	}

	// Write data at the specified offset
	copy(fh.node.Content[req.Offset:], req.Data)

	// Update file metadata
	fh.node.Size = uint64(len(fh.node.Content))
	fh.node.ModTime = time.Now()

	// Set response size to indicate how many bytes were written
	resp.Size = len(req.Data)

	if fh.node.fs != nil && fh.node.fs.storage != nil {
		if err := fh.node.fs.storage.WriteAt(fh.node.ID, req.Data, req.Offset); err != nil {
			span.SetStatus(codes.Error, "failed to persist write")
			observability.WriteLogger.Error().
				Err(err).
				Str("file", fh.node.Name).
				Uint64("inode", fh.node.ID).
				Msg("Write failed: persistence error")
			return fuse.Errno(syscall.EIO)
		}
	}
	if fh.node.fs != nil && fh.node.fs.usesPostgresMetadata() {
		if err := fh.node.fs.metadata.UpdateFileAfterWrite(ctx, fh.node.ID, fh.node.Size, fh.node.ModTime); err != nil {
			span.SetStatus(codes.Error, "failed to persist write metadata")
			observability.WriteLogger.Error().
				Err(err).
				Str("file", fh.node.Name).
				Uint64("inode", fh.node.ID).
				Msg("Write failed: metadata persistence error (blob may be newer than metadata)")
			return fuseErrFromMetadataErr(err)
		}
	}

	span.SetAttributes(
		attribute.Int("bytes_written", resp.Size),
		attribute.Int64("file.new_size", int64(fh.node.Size)),
	)
	span.SetStatus(codes.Ok, "Write successful")

	// Record write metrics
	if observability.WriteCounter != nil {
		observability.WriteCounter.Add(ctx, 1)
	}
	if observability.WriteBytesCounter != nil {
		observability.WriteBytesCounter.Add(ctx, int64(resp.Size))
	}

	observability.WriteLogger.Info().
		Str("file", fh.node.Name).
		Int("bytes_written", resp.Size).
		Int64("offset", req.Offset).
		Uint64("new_size", fh.node.Size).
		Msg("Write complete")

	return nil
}

// Setattr implements fs.NodeSetattrer - truncates or zero-extends the file.
// Only size changes are supported; other attributes are ignored.
func (n *Node) Setattr(ctx context.Context, req *fuse.SetattrRequest, resp *fuse.SetattrResponse) error {
	if !req.Valid.Size() {
		return nil
	}

	ctx, span := observability.WriteTracer.Start(ctx, "Setattr")
	defer span.End()

	n.mu.Lock()
	defer n.mu.Unlock()

	if req.Size > maxFileSize {
		return fuse.Errno(syscall.EFBIG)
	}
	newContent := make([]byte, req.Size)
	copy(newContent, n.Content)
	n.Content = newContent
	n.Size = req.Size
	n.ModTime = time.Now()

	if n.fs != nil && n.fs.storage != nil {
		if err := n.fs.storage.Write(n.ID, n.Content); err != nil {
			span.SetStatus(codes.Error, "failed to persist truncate")
			observability.WriteLogger.Error().
				Err(err).
				Str("file", n.Name).
				Uint64("inode", n.ID).
				Msg("Truncate failed: persistence error")
			return fuse.Errno(syscall.EIO)
		}
	}
	if n.fs != nil && n.fs.usesPostgresMetadata() {
		if err := n.fs.metadata.UpdateFileAfterWrite(ctx, n.ID, n.Size, n.ModTime); err != nil {
			span.SetStatus(codes.Error, "failed to persist truncate metadata")
			observability.WriteLogger.Error().
				Err(err).
				Str("file", n.Name).
				Uint64("inode", n.ID).
				Msg("Truncate failed: metadata persistence error (blob may be newer than metadata)")
			return fuseErrFromMetadataErr(err)
		}
	}

	span.SetStatus(codes.Ok, "Truncate successful")
	return nil
}
