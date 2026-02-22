package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// Storage defines a persistence backend for file content.
type Storage interface {
	Write(nodeID uint64, content []byte) error
	Read(nodeID uint64) ([]byte, error)
	Delete(nodeID uint64) error
}

// DiskStorage persists file data as one file per inode on local disk.
type DiskStorage struct {
	baseDir string
}

const storageBackendDisk = "disk"

func NewDiskStorage(baseDir string) (*DiskStorage, error) {
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return nil, fmt.Errorf("create storage dir %q: %w", baseDir, err)
	}
	return &DiskStorage{baseDir: baseDir}, nil
}

func (d *DiskStorage) pathFor(nodeID uint64) string {
	return filepath.Join(d.baseDir, fmt.Sprintf("%d.bin", nodeID))
}

func (d *DiskStorage) Write(nodeID uint64, content []byte) error {
	start := time.Now()
	attrs := metric.WithAttributes(
		attribute.String("backend", storageBackendDisk),
		attribute.String("operation", "write"),
	)
	if storageOpsCounter != nil {
		storageOpsCounter.Add(context.Background(), 1, attrs)
	}
	defer func() {
		if storageLatencyHist != nil {
			storageLatencyHist.Record(context.Background(), time.Since(start).Seconds(), attrs)
		}
	}()

	path := d.pathFor(nodeID)
	tmpPath := path + ".tmp"

	if err := os.WriteFile(tmpPath, content, 0o644); err != nil {
		if storageErrorsCounter != nil {
			storageErrorsCounter.Add(context.Background(), 1, attrs)
		}
		return fmt.Errorf("write temp file %q: %w", tmpPath, err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		if storageErrorsCounter != nil {
			storageErrorsCounter.Add(context.Background(), 1, attrs)
		}
		return fmt.Errorf("rename temp file %q to %q: %w", tmpPath, path, err)
	}
	if storageBytesCounter != nil {
		storageBytesCounter.Add(context.Background(), int64(len(content)), attrs)
	}
	return nil
}

func (d *DiskStorage) Read(nodeID uint64) ([]byte, error) {
	start := time.Now()
	attrs := metric.WithAttributes(
		attribute.String("backend", storageBackendDisk),
		attribute.String("operation", "read"),
	)
	if storageOpsCounter != nil {
		storageOpsCounter.Add(context.Background(), 1, attrs)
	}
	defer func() {
		if storageLatencyHist != nil {
			storageLatencyHist.Record(context.Background(), time.Since(start).Seconds(), attrs)
		}
	}()

	path := d.pathFor(nodeID)
	content, err := os.ReadFile(path)
	if err != nil {
		if storageErrorsCounter != nil {
			storageErrorsCounter.Add(context.Background(), 1, attrs)
		}
		return nil, err
	}
	if storageBytesCounter != nil {
		storageBytesCounter.Add(context.Background(), int64(len(content)), attrs)
	}
	return content, nil
}

func (d *DiskStorage) Delete(nodeID uint64) error {
	start := time.Now()
	attrs := metric.WithAttributes(
		attribute.String("backend", storageBackendDisk),
		attribute.String("operation", "delete"),
	)
	if storageOpsCounter != nil {
		storageOpsCounter.Add(context.Background(), 1, attrs)
	}
	defer func() {
		if storageLatencyHist != nil {
			storageLatencyHist.Record(context.Background(), time.Since(start).Seconds(), attrs)
		}
	}()

	path := d.pathFor(nodeID)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		if storageErrorsCounter != nil {
			storageErrorsCounter.Add(context.Background(), 1, attrs)
		}
		return fmt.Errorf("delete %q: %w", path, err)
	}
	return nil
}
