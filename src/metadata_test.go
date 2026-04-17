package main

import (
	"context"
	"testing"

	"src/src/internal/metadata"
)

func TestLoadMetadataConfigFromEnv_DefaultsToMemory(t *testing.T) {
	t.Setenv("PETEFS_METADATA_BACKEND", "")
	t.Setenv("PETEFS_PG_DSN", "")

	cfg, err := metadata.LoadMetadataConfigFromEnv()
	if err != nil {
		t.Fatalf("LoadMetadataConfigFromEnv() error = %v", err)
	}
	if cfg.Backend != metadata.MetadataBackendMemory {
		t.Fatalf("backend = %q, want %q", cfg.Backend, metadata.MetadataBackendMemory)
	}
}

func TestLoadMetadataConfigFromEnv_PostgresRequiresDSN(t *testing.T) {
	t.Setenv("PETEFS_METADATA_BACKEND", "postgres")
	t.Setenv("PETEFS_PG_DSN", "")

	if _, err := metadata.LoadMetadataConfigFromEnv(); err == nil {
		t.Fatalf("expected error for postgres backend without DSN")
	}
}

func TestLoadMetadataConfigFromEnv_InvalidBackend(t *testing.T) {
	t.Setenv("PETEFS_METADATA_BACKEND", "wat")
	t.Setenv("PETEFS_PG_DSN", "")

	if _, err := metadata.LoadMetadataConfigFromEnv(); err == nil {
		t.Fatalf("expected error for invalid metadata backend")
	}
}

func TestMemoryMetadataStoreInit(t *testing.T) {
	store := &metadata.MemoryMetadataStore{}
	if err := store.Init(context.Background()); err != nil {
		t.Fatalf("Init() error = %v", err)
	}
	if got := store.Backend(); got != metadata.MetadataBackendMemory {
		t.Fatalf("Backend() = %q, want %q", got, metadata.MetadataBackendMemory)
	}
}
