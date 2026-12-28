package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"bazil.org/fuse"
	"bazil.org/fuse/fs"
	"github.com/petrosxen12/petefs/src/internal/metadata"
	"github.com/petrosxen12/petefs/src/internal/observability"
	"github.com/petrosxen12/petefs/src/internal/storage"
	"github.com/spf13/viper"
)

func NewFS(ctx context.Context) (*FS, error) {
	observability.FsLogger.Info().Msg("Creating new filesystem")

	now := time.Now()
	ensureConfig()
	metadataCfg, err := metadata.LoadMetadataConfigFromEnv()
	if err != nil {
		return nil, err
	}
	storageDir := viper.GetString("PETEFS_DATA_DIR")
	st, err := storage.NewDiskStorage(storageDir)
	if err != nil {
		return nil, err
	}

	metadataStore, err := metadata.NewMetadataStore(metadataCfg)
	if err != nil {
		return nil, err
	}

	fs := &FS{storage: st, metadata: metadataStore}
	if err := fs.metadata.Init(ctx); err != nil {
		return nil, err
	}
	observability.FsLogger.Info().
		Str("backend", string(fs.metadata.Backend())).
		Msg("Metadata backend initialized")

	if fs.usesPostgresMetadata() {
		rootID, raws, err := fs.metadata.LoadTree(ctx)
		if err != nil {
			return nil, err
		}
		root, err := buildNodeTree(raws, rootID, fs)
		if err != nil {
			return nil, err
		}
		fs.root = root
		observability.FsLogger.Info().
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

	observability.FsLogger.Info().
		Int("children", len(rootDir.Children)).
		Msg("Created root directory")

	fs.root = rootDir
	if err := fs.storage.Write(helloFile.ID, helloFile.Content); err != nil {
		return nil, err
	}

	observability.FsLogger.Info().Str("storage_dir", storageDir).Msg("Disk persistence enabled")
	return fs, nil
}

// mountAndServeFS mounts the FUSE filesystem at mountpoint, sets up signal
// handling for graceful shutdown, and blocks until the server exits.
func mountAndServeFS(ctx context.Context, mountpoint string) error {
	// Ensure the mountpoint is unmounted before trying to mount
	fuse.Unmount(mountpoint)

	c, err := fuse.Mount(mountpoint, fuse.FSName("petefs"))
	if err != nil {
		return fmt.Errorf("mount failed: %w", err)
	}

	// Set up signal handling for graceful shutdown
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM, syscall.SIGINT)

	cleanup := func() {
		observability.FsLogger.Info().Msg("Cleaning up and unmounting")
		if err := fuse.Unmount(mountpoint); err != nil {
			observability.FsLogger.Warn().Err(err).Msg("Warning during unmount (often normal)")
		}
		c.Close()
		observability.FsLogger.Info().Msg("Cleanup complete")
	}

	go func() {
		sig := <-sigChan
		observability.FsLogger.Info().Str("signal", sig.String()).Msg("Received signal")
		cleanup()
		os.Exit(0)
	}()
	defer cleanup()

	myfs, err := NewFS(ctx)
	if err != nil {
		return fmt.Errorf("filesystem init failed: %w", err)
	}

	fmt.Printf("PeteFS %s mounted at: %s (metadata: %s)\n", version, mountpoint, myfs.metadata.Backend())
	observability.FsLogger.Info().Msg("Press Ctrl+C to unmount and exit")

	if err := fs.Serve(c, myfs); err != nil {
		return fmt.Errorf("filesystem server error: %w", err)
	}
	return nil
}

func main() {
	Execute()
}
