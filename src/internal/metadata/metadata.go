package metadata

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/viper"
)

type MetadataBackend string

const (
	MetadataBackendMemory   MetadataBackend = "memory"
	MetadataBackendPostgres MetadataBackend = "postgres"
)

// MetadataFormatVersion is the schema version this binary supports.
// It must match fs_meta.storage_format_version in an existing Postgres database.
const MetadataFormatVersion = 1

var (
	ErrMetadataUnsupportedBackend = errors.New("unsupported metadata backend")
	ErrMetadataUnimplemented      = errors.New("metadata backend not implemented")
	ErrMetadataNotFound           = errors.New("metadata record not found")
	ErrMetadataAlreadyExists      = errors.New("metadata record already exists")
	ErrMetadataFormatUnsupported  = errors.New("unsupported metadata format version")
)

// RawNode is the persistence representation of a single inode — no FUSE types.
// The main package uses this to reconstruct the in-memory Node tree on startup.
type RawNode struct {
	InodeID        uint64
	ParentID       uint64 // 0 for the root node
	Name           string
	IsDir          bool
	Mode           os.FileMode
	Size           uint64
	StorageBackend string
	StorageKey     string
	ModifiedAt     time.Time
}

type MetadataConfig struct {
	Backend     MetadataBackend
	PostgresDSN string
}

// MetadataStore is the interface for metadata persistence backends.
// LoadTree returns the root inode ID and a flat list of all nodes; the caller
// is responsible for assembling the in-memory tree from these records.
type MetadataStore interface {
	Init(ctx context.Context) error
	Backend() MetadataBackend
	LoadTree(ctx context.Context) (rootID uint64, nodes []RawNode, err error)
	AllocateInodeID(ctx context.Context) (uint64, error)
	CreateDir(ctx context.Context, parentID uint64, name string, mode os.FileMode, inodeID uint64, now time.Time) error
	CreateFile(ctx context.Context, parentID uint64, name string, mode os.FileMode, inodeID uint64, now time.Time, backend, key string) error
	UpdateFileAfterWrite(ctx context.Context, inodeID uint64, size uint64, mtime time.Time) error
}

type MemoryMetadataStore struct{}

func (m *MemoryMetadataStore) Init(ctx context.Context) error { return nil }
func (m *MemoryMetadataStore) Backend() MetadataBackend       { return MetadataBackendMemory }
func (m *MemoryMetadataStore) LoadTree(ctx context.Context) (uint64, []RawNode, error) {
	return 0, nil, ErrMetadataUnimplemented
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
	viper.AutomaticEnv()
	viper.SetDefault("PETEFS_METADATA_BACKEND", string(MetadataBackendMemory))
	viper.SetDefault("PETEFS_PG_DSN", "")

	raw := strings.TrimSpace(strings.ToLower(viper.GetString("PETEFS_METADATA_BACKEND")))
	if raw == "" {
		raw = string(MetadataBackendMemory)
	}

	cfg := MetadataConfig{
		Backend:     MetadataBackend(raw),
		PostgresDSN: strings.TrimSpace(viper.GetString("PETEFS_PG_DSN")),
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
		return NewPostgresMetadataStore(cfg.PostgresDSN)
	default:
		return nil, fmt.Errorf("%w: %q", ErrMetadataUnsupportedBackend, cfg.Backend)
	}
}
