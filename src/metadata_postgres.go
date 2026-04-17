package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

type PostgresMetadataStore struct {
	db *sql.DB
}

func NewPostgresMetadataStore(dsn string) (*PostgresMetadataStore, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, fmt.Errorf("open postgres metadata db: %w", err)
	}
	return &PostgresMetadataStore{db: db}, nil
}

func (p *PostgresMetadataStore) Backend() MetadataBackend { return MetadataBackendPostgres }

func (p *PostgresMetadataStore) Init(ctx context.Context) error {
	return p.withMetrics(ctx, "init", func(ctx context.Context) error {
		if err := p.db.PingContext(ctx); err != nil {
			return fmt.Errorf("ping postgres metadata db: %w", err)
		}

		stmts := []string{
			// Auto-incrementing ID source for new inodes. Starts at 1000 to
			// leave low IDs (like 1 for root) available for bootstrapping.
			`create sequence if not exists inode_id_seq start with 1000`,

			// One row per file or directory. The check constraint ensures
			// directories never have blob pointers and files always do.
			`create table if not exists inodes (
				id bigint primary key,
				kind text not null check (kind in ('file', 'dir')),
				mode bigint not null,
				size bigint not null default 0 check (size >= 0),
				mtime timestamptz not null default now(),
				ctime timestamptz not null default now(),
				atime timestamptz not null default now(),
				content_backend text,
				content_key text,
				version bigint not null default 1,
				created_at timestamptz not null default now(),
				updated_at timestamptz not null default now(),
				check (
					(kind = 'dir' and content_backend is null and content_key is null)
					or
					(kind = 'file' and content_backend is not null and content_key is not null)
				)
			)`,

			// Directory tree edges: "parent directory X contains child Y under name N".
			// The unique(child_inode_id) constraint enforces a strict tree (no hard links).
			`create table if not exists dir_entries (
				parent_inode_id bigint not null references inodes(id) on delete cascade,
				name text not null,
				child_inode_id bigint not null references inodes(id) on delete cascade,
				created_at timestamptz not null default now(),
				primary key (parent_inode_id, name),
				unique (child_inode_id)
			)`,

			// Singleton row (id=1) that stores the schema version and root inode pointer.
			// Used at startup to verify compatibility and locate the root of the tree.
			`create table if not exists fs_meta (
				id smallint primary key default 1,
				storage_format_version integer not null,
				root_inode_id bigint not null,
				created_at timestamptz not null default now(),
				updated_at timestamptz not null default now()
			)`,
		}

		for _, stmt := range stmts {
			if _, err := p.db.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("exec metadata schema statement: %w", err)
			}
		}

		tx, err := p.db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin metadata init tx: %w", err)
		}
		defer tx.Rollback()

		// Try to read the existing format version and root pointer.
		var version int
		var rootID int64
		err = tx.QueryRowContext(ctx, `select storage_format_version, root_inode_id from fs_meta where id = 1`).Scan(&version, &rootID)
		if err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("read fs_meta: %w", err)
			}

			// Fresh database — no fs_meta row exists yet.
			// Bootstrap the root directory (inode 1) and record the format version.
			now := time.Now().UTC()
			if _, err := tx.ExecContext(ctx, `insert into inodes (id, kind, mode, size, mtime, ctime, atime) values ($1, 'dir', $2, 0, $3, $3, $3) on conflict (id) do nothing`,
				int64(1), int64(os.ModeDir|0o755), now); err != nil {
				return fmt.Errorf("insert root inode: %w", err)
			}
			if _, err := tx.ExecContext(ctx, `insert into fs_meta (id, storage_format_version, root_inode_id, created_at, updated_at) values (1, $1, 1, $2, $2)`,
				metadataFormatVersion, now); err != nil {
				return fmt.Errorf("insert fs_meta: %w", err)
			}
		} else if version != metadataFormatVersion {
			// Existing database with an incompatible format — refuse to start.
			return fmt.Errorf("%w: stored=%d supported=%d", ErrMetadataFormatUnsupported, version, metadataFormatVersion)
		} else if rootID <= 0 {
			return fmt.Errorf("invalid root inode id in fs_meta: %d", rootID)
		}
		// else: existing database with matching version — nothing to do.

		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit metadata init tx: %w", err)
		}
		return nil
	})
}

func (p *PostgresMetadataStore) AllocateInodeID(ctx context.Context) (uint64, error) {
	var id int64
	err := p.withMetrics(ctx, "allocate_inode", func(ctx context.Context) error {
		return p.db.QueryRowContext(ctx, `select nextval('inode_id_seq')`).Scan(&id)
	})
	if err != nil {
		return 0, err
	}
	return uint64(id), nil
}

func (p *PostgresMetadataStore) createInodeEntry(ctx context.Context, parentID uint64, name string, mode os.FileMode, inodeID uint64, now time.Time, isDir bool, backend, key string) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	ts := now.UTC()
	var inodeInsert string
	var inodeArgs []any
	if isDir {
		inodeInsert = `insert into inodes (id, kind, mode, size, mtime, ctime, atime, version, created_at, updated_at)
			values ($1, 'dir', $2, 0, $3, $3, $3, 1, $3, $3)`
		inodeArgs = []any{int64(inodeID), int64(mode | os.ModeDir), ts}
	} else {
		inodeInsert = `insert into inodes (id, kind, mode, size, mtime, ctime, atime, content_backend, content_key, version, created_at, updated_at)
			values ($1, 'file', $2, 0, $3, $3, $3, $4, $5, 1, $3, $3)`
		inodeArgs = []any{int64(inodeID), int64(mode &^ os.ModeDir), ts, backend, key}
	}
	if _, err := tx.ExecContext(ctx, inodeInsert, inodeArgs...); err != nil {
		return classifyMetadataErr(err)
	}
	if _, err := tx.ExecContext(ctx, `insert into dir_entries (parent_inode_id, name, child_inode_id) values ($1, $2, $3)`,
		int64(parentID), name, int64(inodeID)); err != nil {
		return classifyMetadataErr(err)
	}
	return tx.Commit()
}

func (p *PostgresMetadataStore) CreateDir(ctx context.Context, parentID uint64, name string, mode os.FileMode, inodeID uint64, now time.Time) error {
	return p.withMetrics(ctx, "create_dir", func(ctx context.Context) error {
		return p.createInodeEntry(ctx, parentID, name, mode, inodeID, now, true, "", "")
	})
}

func (p *PostgresMetadataStore) CreateFile(ctx context.Context, parentID uint64, name string, mode os.FileMode, inodeID uint64, now time.Time, backend, key string) error {
	return p.withMetrics(ctx, "create_file", func(ctx context.Context) error {
		return p.createInodeEntry(ctx, parentID, name, mode, inodeID, now, false, backend, key)
	})
}

func (p *PostgresMetadataStore) UpdateFileAfterWrite(ctx context.Context, inodeID uint64, size uint64, mtime time.Time) error {
	return p.withMetrics(ctx, "write_metadata", func(ctx context.Context) error {
		res, err := p.db.ExecContext(ctx, `update inodes
			set size = $1, mtime = $2, atime = $2, version = version + 1, updated_at = $2
			where id = $3 and kind = 'file'`,
			int64(size), mtime.UTC(), int64(inodeID))
		if err != nil {
			return classifyMetadataErr(err)
		}
		rows, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if rows == 0 {
			return ErrMetadataNotFound
		}
		return nil
	})
}

// LoadTree reconstructs the full in-memory filesystem tree from postgres.
// It runs once at startup and follows four phases:
//
//  1. fetchTreeData  — bulk-load all inodes, dir_entries, and root ID from postgres.
//  2. buildNodes     — create disconnected Node structs; load file content from disk.
//  3. wireTree       — apply dir_entry edges to connect parent→child relationships.
//  4. syncInodeCounter — advance the global atomic counter past any restored ID.
//
// Known inefficiencies (acceptable for MVP, tracked for follow-up):
//   - Phase 1 loads the entire dataset into memory with no pagination.
//     A JOIN between inodes and dir_entries would halve the round-trips.
//   - Phase 2 reads each file's blob from disk sequentially (N disk reads).
//     Parallelizing with a bounded goroutine pool would speed up startup.
//   - Phase 4 only exists because the global inodeCounter and the postgres
//     sequence are two independent allocators. A cleaner fix is to fence off
//     nextInode() entirely in postgres mode.
func (p *PostgresMetadataStore) LoadTree(ctx context.Context, f *FS) (*Node, error) {
	rootID, inodeRows, edgeRows, err := p.fetchTreeData(ctx)
	if err != nil {
		return nil, err
	}

	nodes, err := buildNodes(inodeRows, f)
	if err != nil {
		return nil, err
	}

	root, err := wireTree(nodes, edgeRows, rootID)
	if err != nil {
		return nil, err
	}

	syncInodeCounterFromInt64Map(nodes, rootID)
	return root, nil
}

type inodeRow struct {
	ID             int64
	Kind           string
	Mode           int64
	Size           int64
	Mtime          time.Time
	ContentBackend sql.NullString
	ContentKey     sql.NullString
}

type edgeRow struct {
	Parent int64
	Name   string
	Child  int64
}

// fetchTreeData bulk-loads the root inode ID, all inode rows, and all directory
// edges from postgres in three sequential queries.
func (p *PostgresMetadataStore) fetchTreeData(ctx context.Context) (rootID int64, inodeRows []inodeRow, edgeRows []edgeRow, err error) {
	err = p.withMetrics(ctx, "load_tree", func(ctx context.Context) error {
		if err := p.db.QueryRowContext(ctx, `select root_inode_id from fs_meta where id = 1`).Scan(&rootID); err != nil {
			return classifyMetadataErr(err)
		}

		rows, err := p.db.QueryContext(ctx, `select id, kind, mode, size, mtime, content_backend, content_key from inodes`)
		if err != nil {
			return classifyMetadataErr(err)
		}
		defer rows.Close()
		for rows.Next() {
			var r inodeRow
			if err := rows.Scan(&r.ID, &r.Kind, &r.Mode, &r.Size, &r.Mtime, &r.ContentBackend, &r.ContentKey); err != nil {
				return err
			}
			inodeRows = append(inodeRows, r)
		}
		if err := rows.Err(); err != nil {
			return err
		}

		edgeRowsDB, err := p.db.QueryContext(ctx, `select parent_inode_id, name, child_inode_id from dir_entries`)
		if err != nil {
			return classifyMetadataErr(err)
		}
		defer edgeRowsDB.Close()
		for edgeRowsDB.Next() {
			var e edgeRow
			if err := edgeRowsDB.Scan(&e.Parent, &e.Name, &e.Child); err != nil {
				return err
			}
			edgeRows = append(edgeRows, e)
		}
		return edgeRowsDB.Err()
	})
	return rootID, inodeRows, edgeRows, err
}

// buildNodes creates a disconnected Node for each inode row. Directories get an
// empty Children map; files get their content loaded from disk storage.
func buildNodes(rows []inodeRow, f *FS) (map[int64]*Node, error) {
	nodes := make(map[int64]*Node, len(rows))
	for _, r := range rows {
		mode := os.FileMode(r.Mode)
		node := &Node{
			ID:       uint64(r.ID),
			fs:       f,
			Name:     "",
			Mode:     mode,
			Size:     uint64(max(r.Size, 0)),
			ModTime:  r.Mtime,
			Children: nil,
		}
		if mode.IsDir() {
			node.Children = make(map[string]*Node) // initialized empty; wireTree fills it
			node.Content = nil
		} else {
			node.Content = []byte{}
			if f != nil && f.storage != nil {
				content, err := f.storage.Read(node.ID)
				if err == nil {
					node.Content = content
					node.Size = uint64(len(content))
				} else if !os.IsNotExist(err) {
					return nil, fmt.Errorf("load blob for inode %d: %w", node.ID, err)
				}
			}
		}
		nodes[r.ID] = node
	}
	return nodes, nil
}

// wireTree applies dir_entry edges to connect parent→child, then locates and
// returns the root node.
func wireTree(nodes map[int64]*Node, edges []edgeRow, rootID int64) (*Node, error) {
	for _, e := range edges {
		parent := nodes[e.Parent]
		child := nodes[e.Child]
		if parent == nil || child == nil {
			return nil, fmt.Errorf("invalid metadata graph edge parent=%d child=%d", e.Parent, e.Child)
		}
		if parent.Children == nil {
			return nil, fmt.Errorf("parent inode %d is not a directory", e.Parent)
		}
		child.Name = e.Name
		child.Parent = parent
		parent.Children[e.Name] = child
	}

	root := nodes[rootID]
	if root == nil {
		return nil, fmt.Errorf("root inode %d not found", rootID)
	}
	root.Name = "/"
	root.Parent = nil
	return root, nil
}

// syncInodeCounterFromInt64Map advances the global atomic inode counter past the highest
// restored ID so that memory-mode paths calling nextInode() don't collide.
// This variant is used by the postgres LoadTree path which works with int64 keys.
func syncInodeCounterFromInt64Map(nodes map[int64]*Node, rootID int64) {
	var maxID uint64 = uint64(rootID)
	for id := range nodes {
		if uint64(id) > maxID {
			maxID = uint64(id)
		}
	}
	for {
		current := atomic.LoadUint64(&inodeCounter)
		if current >= maxID {
			break
		}
		if atomic.CompareAndSwapUint64(&inodeCounter, current, maxID) {
			break
		}
	}
}

func (p *PostgresMetadataStore) withMetrics(ctx context.Context, operation string, fn func(context.Context) error) error {
	start := time.Now()
	attrs := metric.WithAttributes(attribute.String("operation", operation), attribute.String("backend", string(MetadataBackendPostgres)))
	if metadataOpsCounter != nil {
		metadataOpsCounter.Add(ctx, 1, attrs)
	}
	err := fn(ctx)
	if metadataLatencyHist != nil {
		metadataLatencyHist.Record(ctx, time.Since(start).Seconds(), attrs)
	}
	if err != nil {
		if metadataErrorsCounter != nil {
			errAttrs := metric.WithAttributes(
				attribute.String("operation", operation),
				attribute.String("backend", string(MetadataBackendPostgres)),
				attribute.String("error_class", metadataErrorClass(err)),
			)
			metadataErrorsCounter.Add(ctx, 1, errAttrs)
		}
	}
	return err
}

func classifyMetadataErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: %w", ErrMetadataNotFound, err)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		// 23505 is the PostgreSQL error code for unique_violation (duplicate key)
		if pgErr.Code == "23505" {
			return fmt.Errorf("%w: %w", ErrMetadataAlreadyExists, err)
		}
	}
	return err
}

func metadataErrorClass(err error) string {
	switch {
	case errors.Is(err, ErrMetadataAlreadyExists):
		return "already_exists"
	case errors.Is(err, ErrMetadataNotFound):
		return "not_found"
	case errors.Is(err, ErrMetadataFormatUnsupported):
		return "format"
	default:
		return "db"
	}
}
