//go:build integration

package metadata

import (
	// Ensure testcontainers-go and its postgres module are tracked as direct
	// dependencies in go.mod so that integration tests can spin up ephemeral
	// PostgreSQL containers. The blank imports below prevent go mod tidy from
	// pruning the packages before the full integration test suite is written.
	_ "github.com/testcontainers/testcontainers-go"
	_ "github.com/testcontainers/testcontainers-go/modules/postgres"
)
