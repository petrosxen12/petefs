package main

import (
	"fmt"

	"github.com/petrosxen12/petefs/src/internal/metadata"
)

// Build-time variables injected via ldflags:
//
//	go build -ldflags "-X main.version=1.0.0 -X main.commit=abc123 -X main.buildDate=2026-04-11"
var (
	version   = "dev"
	commit    = "unknown"
	buildDate = "unknown"
)

// VersionString returns a formatted multi-line version string.
func VersionString() string {
	return fmt.Sprintf("petefs %s\ncommit: %s\nbuilt:  %s\nschema: v%d", version, commit, buildDate, metadata.MetadataFormatVersion)
}
