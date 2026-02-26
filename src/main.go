package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"bazil.org/fuse"
	"bazil.org/fuse/fs"
	"github.com/rs/zerolog/log"
)

func NewFS() (*FS, error) {
	fsLogger.Info().Msg("Creating new filesystem")

	now := time.Now()
	metadataCfg, err := LoadMetadataConfigFromEnv()
	if err != nil {
		return nil, err
	}
	storageDir := os.Getenv("PETEFS_DATA_DIR")
	if storageDir == "" {
		storageDir = filepath.Join(".", ".petefs-data")
	}
	storage, err := NewDiskStorage(storageDir)
	if err != nil {
		return nil, err
	}

	metadataStore, err := NewMetadataStore(metadataCfg)
	if err != nil {
		return nil, err
	}

	fs := &FS{storage: storage, metadata: metadataStore}
	if err := fs.metadata.Init(context.Background()); err != nil {
		return nil, err
	}
	fsLogger.Info().
		Str("backend", fs.metadata.Backend()).
		Msg("Metadata backend initialized")

	if fs.usesPostgresMetadata() {
		root, err := fs.metadata.LoadTree(context.Background(), fs)
		if err != nil {
			return nil, err
		}
		fs.root = root
		fsLogger.Info().
			Str("storage_dir", storageDir).
			Msg("Disk persistence enabled")
		return fs, nil
	}

	// Create root directory node
	rootDir := &Node{
		ID:       1,
		fs:       fs,
		Name:     "/",
		Mode:     os.ModeDir | 0755,
		Size:     0,
		ModTime:  now,
		Parent:   nil,
		Children: make(map[string]*Node),
		Content:  nil, // Directories don't have content
	}

	// Add a test directory to the root
	testDir := &Node{
		ID:       2,
		fs:       fs,
		Name:     "testdir",
		Mode:     os.ModeDir | 0755,
		Size:     0,
		ModTime:  now,
		Parent:   rootDir,
		Children: make(map[string]*Node),
		Content:  nil,
	}
	rootDir.Children["testdir"] = testDir

	// Create a test file with some content
	content := []byte("Hello, World!\n")
	helloFile := &Node{
		ID:       3,
		fs:       fs,
		Name:     "hello.txt",
		Mode:     0644, // Regular file mode
		Size:     uint64(len(content)),
		ModTime:  now,
		Parent:   rootDir,
		Children: nil, // Files don't have children
		Content:  content,
	}
	rootDir.Children["hello.txt"] = helloFile

	fsLogger.Info().
		Int("children", len(rootDir.Children)).
		Msg("Created root directory")

	fs.root = rootDir
	if err := fs.storage.Write(helloFile.ID, helloFile.Content); err != nil {
		return nil, err
	}

	fsLogger.Info().Str("storage_dir", storageDir).Msg("Disk persistence enabled")
	return fs, nil
}

func main() {
	// Initialize structured logging
	initLogger()

	// Initialize OpenTelemetry tracing
	ctx := context.Background()
	shutdownTracing, err := initTracing(ctx)
	if err != nil {
		log.Fatal().Err(err).Msg("Failed to initialize tracing")
	}
	defer func() {
		if err := shutdownTracing(ctx); err != nil {
			log.Error().Err(err).Msg("Error shutting down tracer provider")
		}
	}()

	// Initialize Prometheus metrics
	shutdownMetrics, err := initMetrics(ctx)
	if err != nil {
		log.Fatal().Err(err).Msg("Failed to initialize metrics")
	}
	defer func() {
		if err := shutdownMetrics(ctx); err != nil {
			log.Error().Err(err).Msg("Error shutting down metrics provider")
		}
	}()

	if len(os.Args) != 2 {
		log.Fatal().Msg("Usage: petefs MOUNTPOINT")
	}
	mountpoint := os.Args[1]

	fsLogger.Info().
		Str("mountpoint", mountpoint).
		Msg("Starting PeteFS")
	fmt.Printf("Mounting on: %s\n", mountpoint)

	// Ensure the mountpoint is unmounted before trying to mount
	fuse.Unmount(mountpoint)

	c, err := fuse.Mount(
		mountpoint,
		fuse.FSName("petefs"),
	)
	if err != nil {
		log.Fatal().Err(err).Msg("Failed to mount filesystem")
	}

	// Set up signal handling for graceful shutdown
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM, syscall.SIGINT)

	// Cleanup function
	cleanup := func() {
		fsLogger.Info().Msg("Cleaning up and unmounting")
		// First unmount, then close the connection
		if err := fuse.Unmount(mountpoint); err != nil {
			fsLogger.Warn().Err(err).Msg("Warning during unmount (often normal)")
		}
		c.Close()
		fsLogger.Info().Msg("Cleanup complete")
	}

	// Handle signals in a goroutine
	go func() {
		sig := <-sigChan
		fsLogger.Info().Str("signal", sig.String()).Msg("Received signal")
		cleanup()
		os.Exit(0)
	}()

	// Also ensure cleanup on normal exit
	defer cleanup()

	myfs, err := NewFS()
	if err != nil {
		log.Fatal().Err(err).Msg("Failed to initialize filesystem")
	}
	fmt.Printf("Filesystem mounted at: %s\n", mountpoint)
	fsLogger.Info().Msg("Press Ctrl+C to unmount and exit")

	err = fs.Serve(c, myfs)
	if err != nil {
		log.Fatal().Err(err).Msg("Filesystem server error")
	}
}
