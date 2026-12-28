package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/petrosxen12/petefs/src/internal/observability"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// Storage defines a persistence backend for file content.
type Storage interface {
	Write(nodeID uint64, content []byte) error
	WriteAt(nodeID uint64, data []byte, offset int64) error
	Read(nodeID uint64) ([]byte, error)
	Delete(nodeID uint64) error
}

// DiskStorage persists file data as one file per inode on local disk.
type DiskStorage struct {
	baseDir string
}

// BackendDisk is the identifier string for the disk storage backend.
const BackendDisk = "disk"

// BlobKeyForInode returns the filename used to store a given inode's content blob.
func BlobKeyForInode(id uint64) string {
	return fmt.Sprintf("%d.bin", id)
}

func NewDiskStorage(baseDir string) (*DiskStorage, error) {
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return nil, fmt.Errorf("create storage dir %q: %w", baseDir, err)
	}
	return &DiskStorage{baseDir: baseDir}, nil
}

// PathFor returns the full disk path for a given inode's content blob.
func (d *DiskStorage) PathFor(nodeID uint64) string {
	return filepath.Join(d.baseDir, BlobKeyForInode(nodeID))
}

func (d *DiskStorage) Write(nodeID uint64, content []byte) error {
	start := time.Now()
	attrs := metric.WithAttributes(
		attribute.String("backend", BackendDisk),
		attribute.String("operation", "write"),
	)
	if observability.StorageOpsCounter != nil {
		observability.StorageOpsCounter.Add(context.Background(), 1, attrs)
	}
	defer func() {
		if observability.StorageLatencyHist != nil {
			observability.StorageLatencyHist.Record(context.Background(), time.Since(start).Seconds(), attrs)
		}
	}()

	path := d.PathFor(nodeID)
	tmpPath := path + ".tmp"

	if err := os.WriteFile(tmpPath, content, 0o644); err != nil {
		if observability.StorageErrorsCounter != nil {
			observability.StorageErrorsCounter.Add(context.Background(), 1, attrs)
		}
		return fmt.Errorf("write temp file %q: %w", tmpPath, err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		if observability.StorageErrorsCounter != nil {
			observability.StorageErrorsCounter.Add(context.Background(), 1, attrs)
		}
		return fmt.Errorf("rename temp file %q to %q: %w", tmpPath, path, err)
	}
	if observability.StorageBytesCounter != nil {
		observability.StorageBytesCounter.Add(context.Background(), int64(len(content)), attrs)
	}
	return nil
}

// WriteAt updates part of a blob in place, creating it if needed. Unlike Write,
// it does not replace the blob atomically: a crash can leave a partial update.
func (d *DiskStorage) WriteAt(nodeID uint64, data []byte, offset int64) (err error) {
	start := time.Now()
	attrs := metric.WithAttributes(
		attribute.String("backend", BackendDisk),
		attribute.String("operation", "write"),
	)
	if observability.StorageOpsCounter != nil {
		observability.StorageOpsCounter.Add(context.Background(), 1, attrs)
	}
	defer func() {
		if err != nil && observability.StorageErrorsCounter != nil {
			observability.StorageErrorsCounter.Add(context.Background(), 1, attrs)
		}
		if err == nil && observability.StorageBytesCounter != nil {
			observability.StorageBytesCounter.Add(context.Background(), int64(len(data)), attrs)
		}
		if observability.StorageLatencyHist != nil {
			observability.StorageLatencyHist.Record(context.Background(), time.Since(start).Seconds(), attrs)
		}
	}()

	f, err := os.OpenFile(d.PathFor(nodeID), os.O_WRONLY|os.O_CREATE, 0o644)
	if err != nil {
		return fmt.Errorf("open blob for inode %d: %w", nodeID, err)
	}
	if _, err := f.WriteAt(data, offset); err != nil {
		f.Close()
		return fmt.Errorf("write blob for inode %d at %d: %w", nodeID, offset, err)
	}
	return f.Close()
}

func (d *DiskStorage) Read(nodeID uint64) ([]byte, error) {
	start := time.Now()
	attrs := metric.WithAttributes(
		attribute.String("backend", BackendDisk),
		attribute.String("operation", "read"),
	)
	if observability.StorageOpsCounter != nil {
		observability.StorageOpsCounter.Add(context.Background(), 1, attrs)
	}
	defer func() {
		if observability.StorageLatencyHist != nil {
			observability.StorageLatencyHist.Record(context.Background(), time.Since(start).Seconds(), attrs)
		}
	}()

	path := d.PathFor(nodeID)
	content, err := os.ReadFile(path)
	if err != nil {
		if observability.StorageErrorsCounter != nil {
			observability.StorageErrorsCounter.Add(context.Background(), 1, attrs)
		}
		return nil, err
	}
	if observability.StorageBytesCounter != nil {
		observability.StorageBytesCounter.Add(context.Background(), int64(len(content)), attrs)
	}
	return content, nil
}

func (d *DiskStorage) Delete(nodeID uint64) error {
	start := time.Now()
	attrs := metric.WithAttributes(
		attribute.String("backend", BackendDisk),
		attribute.String("operation", "delete"),
	)
	if observability.StorageOpsCounter != nil {
		observability.StorageOpsCounter.Add(context.Background(), 1, attrs)
	}
	defer func() {
		if observability.StorageLatencyHist != nil {
			observability.StorageLatencyHist.Record(context.Background(), time.Since(start).Seconds(), attrs)
		}
	}()

	path := d.PathFor(nodeID)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		if observability.StorageErrorsCounter != nil {
			observability.StorageErrorsCounter.Add(context.Background(), 1, attrs)
		}
		return fmt.Errorf("delete %q: %w", path, err)
	}
	return nil
}
