package metadata

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"src/src/internal/observability"
)

const metadataFormatVersion = 1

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
			`create sequence if not exists inode_id_seq start with 1000`,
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
			`create table if not exists dir_entries (
				parent_inode_id bigint not null references inodes(id) on delete cascade,
				name text not null,
				child_inode_id bigint not null references inodes(id) on delete cascade,
				created_at timestamptz not null default now(),
				primary key (parent_inode_id, name),
				unique (child_inode_id)
			)`,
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

		var version int
		var rootID int64
		err = tx.QueryRowContext(ctx, `select storage_format_version, root_inode_id from fs_meta where id = 1`).Scan(&version, &rootID)
		if err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("read fs_meta: %w", err)
			}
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
			return fmt.Errorf("%w: stored=%d supported=%d", ErrMetadataFormatUnsupported, version, metadataFormatVersion)
		} else if rootID <= 0 {
			return fmt.Errorf("invalid root inode id in fs_meta: %d", rootID)
		}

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

// LoadTree bulk-loads all inode and directory-edge rows from postgres and
// returns a flat slice of RawNode records. The main package assembles the
// in-memory Node tree from these records.
func (p *PostgresMetadataStore) LoadTree(ctx context.Context) (uint64, []RawNode, error) {
	rootID, inodeRows, edgeRows, err := p.fetchTreeData(ctx)
	if err != nil {
		return 0, nil, err
	}
	return uint64(rootID), buildRawNodes(rootID, inodeRows, edgeRows), nil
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

func (p *PostgresMetadataStore) fetchTreeData(ctx context.Context) (rootID int64, inodeRows []inodeRow, edgeRows []edgeRow, err error) {
	err = p.withMetrics(ctx, "load_tree", func(ctx context.Context) error {
		tx, err := p.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
		if err != nil {
			return fmt.Errorf("begin load_tree tx: %w", err)
		}
		defer tx.Rollback()

		if err := tx.QueryRowContext(ctx, `select root_inode_id from fs_meta where id = 1`).Scan(&rootID); err != nil {
			return classifyMetadataErr(err)
		}

		rows, err := tx.QueryContext(ctx, `select id, kind, mode, size, mtime, content_backend, content_key from inodes`)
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

		edgeRowsDB, err := tx.QueryContext(ctx, `select parent_inode_id, name, child_inode_id from dir_entries`)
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
		if err := edgeRowsDB.Err(); err != nil {
			return err
		}

		return tx.Commit()
	})
	return rootID, inodeRows, edgeRows, err
}

// buildRawNodes combines inode rows and directory edges into a flat []RawNode.
// Each node's ParentID and Name come from the dir_entries edge pointing to it.
// The root node has ParentID == 0.
func buildRawNodes(rootID int64, inodes []inodeRow, edges []edgeRow) []RawNode {
	type parentInfo struct {
		parentID int64
		name     string
	}
	parentOf := make(map[int64]parentInfo, len(edges))
	for _, e := range edges {
		parentOf[e.Child] = parentInfo{e.Parent, e.Name}
	}

	result := make([]RawNode, 0, len(inodes))
	for _, r := range inodes {
		info := parentOf[r.ID]
		name := info.name
		parentID := uint64(info.parentID)
		if r.ID == rootID {
			name = "/"
			parentID = 0
		} else if info.name == "" && info.parentID == 0 {
			observability.FsLogger.Warn().
				Int64("inode_id", r.ID).
				Msg("orphaned inode has no dir_entries edge; skipping")
			continue
		}
		result = append(result, RawNode{
			InodeID:        uint64(r.ID),
			ParentID:       parentID,
			Name:           name,
			IsDir:          r.Kind == "dir",
			Mode:           os.FileMode(r.Mode),
			Size:           uint64(max(r.Size, 0)),
			StorageBackend: r.ContentBackend.String,
			StorageKey:     r.ContentKey.String,
			ModifiedAt:     r.Mtime,
		})
	}
	return result
}

func (p *PostgresMetadataStore) withMetrics(ctx context.Context, operation string, fn func(context.Context) error) error {
	start := time.Now()
	attrs := metric.WithAttributes(attribute.String("operation", operation), attribute.String("backend", string(MetadataBackendPostgres)))
	if observability.MetadataOpsCounter != nil {
		observability.MetadataOpsCounter.Add(ctx, 1, attrs)
	}
	err := fn(ctx)
	if observability.MetadataLatencyHist != nil {
		observability.MetadataLatencyHist.Record(ctx, time.Since(start).Seconds(), attrs)
	}
	if err != nil {
		if observability.MetadataErrorsCounter != nil {
			errAttrs := metric.WithAttributes(
				attribute.String("operation", operation),
				attribute.String("backend", string(MetadataBackendPostgres)),
				attribute.String("error_class", metadataErrorClass(err)),
			)
			observability.MetadataErrorsCounter.Add(ctx, 1, errAttrs)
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
	case errors.Is(err, ErrMetadataUnimplemented):
		return "unimplemented"
	default:
		return "db"
	}
}
