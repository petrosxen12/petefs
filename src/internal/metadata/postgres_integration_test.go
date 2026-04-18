//go:build integration

package metadata

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	tc "github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

// testStore and testDB are initialised once in TestMain and shared across all tests.
var (
	testStore *PostgresMetadataStore
	testDB    *sql.DB
)

func TestMain(m *testing.M) {
	ctx := context.Background()

	pgContainer, err := tcpostgres.Run(ctx,
		"postgres:16-alpine",
		tcpostgres.WithDatabase("petefs_test"),
		tcpostgres.WithUsername("postgres"),
		tcpostgres.WithPassword("postgres"),
		tc.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2),
		),
	)
	if err != nil {
		log.Fatalf("start postgres container: %v", err)
	}
	defer func() {
		if err := pgContainer.Terminate(ctx); err != nil {
			log.Printf("terminate postgres container: %v", err)
		}
	}()

	dsn, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		log.Fatalf("get connection string: %v", err)
	}

	testStore, err = NewPostgresMetadataStore(dsn)
	if err != nil {
		log.Fatalf("new postgres metadata store: %v", err)
	}
	testDB = testStore.db

	// Bootstrap the schema once so tables exist for all tests.
	// Each test truncates data and calls Init() itself as needed.
	if err := testStore.Init(ctx); err != nil {
		log.Fatalf("bootstrap schema: %v", err)
	}

	os.Exit(m.Run())
}

// truncateTables empties all data tables and resets the inode sequence.
// Call it at the very start of each test (not in t.Cleanup — see each test).
func truncateTables(t *testing.T) {
	t.Helper()
	_, err := testDB.ExecContext(context.Background(), `
		DELETE FROM dir_entries;
		DELETE FROM inodes;
		DELETE FROM fs_meta;
		ALTER SEQUENCE IF EXISTS inode_id_seq RESTART WITH 1000;
	`)
	if err != nil {
		t.Fatalf("truncate tables: %v", err)
	}
}

// Ensure the imported packages are used (they are — this silences linters
// during the scaffold phase before individual test functions reference them).
var _ = errors.New
var _ = time.Now
