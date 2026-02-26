package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

type MetadataBackend string

const (
	MetadataBackendMemory   MetadataBackend = "memory"
	MetadataBackendPostgres MetadataBackend = "postgres"

	metadataFormatVersion = 1
)

var (
	ErrMetadataUnsupportedBackend = errors.New("unsupported metadata backend")
	ErrMetadataUnimplemented      = errors.New("metadata backend not implemented")
	ErrMetadataNotFound           = errors.New("metadata record not found")
	ErrMetadataAlreadyExists      = errors.New("metadata record already exists")
	ErrMetadataFormatUnsupported  = errors.New("unsupported metadata format version")
)

type MetadataConfig struct {
	Backend    MetadataBackend
	PostgresDSN string
}

type MetadataInodeRecord struct {
	ID             uint64
	Kind           string
	Name           string
	Mode           os.FileMode
	Size           uint64
	ModTime        time.Time
	ContentBackend string
	ContentKey     string
}

type MetadataStore interface {
	Init(ctx context.Context) error
	Backend() string
	LoadTree(ctx context.Context, f *FS) (*Node, error)
	AllocateInodeID(ctx context.Context) (uint64, error)
	CreateDir(ctx context.Context, parentID uint64, name string, mode os.FileMode, inodeID uint64, now time.Time) error
	CreateFile(ctx context.Context, parentID uint64, name string, mode os.FileMode, inodeID uint64, now time.Time, backend, key string) error
	UpdateFileAfterWrite(ctx context.Context, inodeID uint64, size uint64, mtime time.Time) error
}

type MemoryMetadataStore struct{}

func (m *MemoryMetadataStore) Init(ctx context.Context) error { return nil }
func (m *MemoryMetadataStore) Backend() string               { return string(MetadataBackendMemory) }
func (m *MemoryMetadataStore) LoadTree(ctx context.Context, f *FS) (*Node, error) {
	return nil, ErrMetadataUnimplemented
}
func (m *MemoryMetadataStore) AllocateInodeID(ctx context.Context) (uint64, error) {
	return 0, ErrMetadataUnimplemented
}
func (m *MemoryMetadataStore) CreateDir(ctx context.Context, parentID uint64, name string, mode os.FileMode, inodeID uint64, now time.Time) error {
	return ErrMetadataUnimplemented
}
func (m *MemoryMetadataStore) CreateFile(ctx context.Context, parentID uint64, name string, mode os.FileMode, inodeID uint64, now time.Time, backend, key string) error {
	return ErrMetadataUnimplemented
}
func (m *MemoryMetadataStore) UpdateFileAfterWrite(ctx context.Context, inodeID uint64, size uint64, mtime time.Time) error {
	return ErrMetadataUnimplemented
}

func LoadMetadataConfigFromEnv() (MetadataConfig, error) {
	raw := strings.TrimSpace(strings.ToLower(os.Getenv("PETEFS_METADATA_BACKEND")))
	if raw == "" {
		raw = string(MetadataBackendMemory)
	}

	cfg := MetadataConfig{
		Backend:    MetadataBackend(raw),
		PostgresDSN: strings.TrimSpace(os.Getenv("PETEFS_PG_DSN")),
	}

	switch cfg.Backend {
	case MetadataBackendMemory:
		return cfg, nil
	case MetadataBackendPostgres:
		if cfg.PostgresDSN == "" {
			return cfg, fmt.Errorf("PETEFS_PG_DSN is required when PETEFS_METADATA_BACKEND=postgres")
		}
		return cfg, nil
	default:
		return cfg, fmt.Errorf("%w: %q", ErrMetadataUnsupportedBackend, raw)
	}
}

func NewMetadataStore(cfg MetadataConfig) (MetadataStore, error) {
	switch cfg.Backend {
	case MetadataBackendMemory:
		return &MemoryMetadataStore{}, nil
	case MetadataBackendPostgres:
		return nil, fmt.Errorf("%w: postgres metadata backend will be added in a follow-up commit", ErrMetadataUnimplemented)
	default:
		return nil, fmt.Errorf("%w: %q", ErrMetadataUnsupportedBackend, cfg.Backend)
	}
}
