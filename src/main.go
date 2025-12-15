package main

import (
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"bazil.org/fuse"
	"bazil.org/fuse/fs"
)

// Logger for filesystem operations
var logger *log.Logger

func NewFS() *FS {
	logger.Println("Creating new filesystem")

	now := time.Now()
	fs := &FS{}

	// Create root directory node
	rootDir := &Node{
		ID:       1,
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
		Name:     "hello.txt",
		Mode:     0644, // Regular file mode
		Size:     uint64(len(content)),
		ModTime:  now,
		Parent:   rootDir,
		Children: nil, // Files don't have children
		Content:  content,
	}
	rootDir.Children["hello.txt"] = helloFile

	logger.Printf("Created root directory with %d children", len(rootDir.Children))

	fs.root = rootDir
	return fs
}

func main() {
	// Initialize logger
	logger = log.New(os.Stderr, "[PETEFS] ", log.LstdFlags|log.Lshortfile)

	if len(os.Args) != 2 {
		log.Fatalf("Usage: %s MOUNTPOINT\n", os.Args[0])
	}
	mountpoint := os.Args[1]

	logger.Printf("Starting PeteFS - Mounting on: %s", mountpoint)
	fmt.Printf("Mounting on: %s\n", mountpoint)

	// Ensure the mountpoint is unmounted before trying to mount
	fuse.Unmount(mountpoint)

	c, err := fuse.Mount(
		mountpoint,
		fuse.FSName("petefs"),
	)
	if err != nil {
		log.Fatalf("Error mounting: %v", err)
	}

	// Set up signal handling for graceful shutdown
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM, syscall.SIGINT)

	// Cleanup function
	cleanup := func() {
		logger.Println("Cleaning up and unmounting...")
		// First unmount, then close the connection
		if err := fuse.Unmount(mountpoint); err != nil {
			logger.Printf("Warning during unmount: %v (this is often normal)", err)
		}
		c.Close()
		logger.Println("Cleanup complete")
	}

	// Handle signals in a goroutine
	go func() {
		sig := <-sigChan
		logger.Printf("Received signal: %v", sig)
		cleanup()
		os.Exit(0)
	}()

	// Also ensure cleanup on normal exit
	defer cleanup()

	myfs := NewFS()
	fmt.Printf("Filesystem mounted at: %s\n", mountpoint)
	logger.Println("Press Ctrl+C to unmount and exit")

	err = fs.Serve(c, myfs)
	if err != nil {
		log.Fatal(err)
	}
}
