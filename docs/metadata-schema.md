# Metadata Schema (Postgres)

PeteFS stores metadata in Postgres and file bytes in disk blobs. The join key is the PeteFS inode ID. We never use host filesystem inode numbers from the blob files.

## Tables

- `fs_meta`: metadata format/version gate and root inode pointer
- `inodes`: file/dir metadata keyed by PeteFS inode ID
- `dir_entries`: directory tree edges (`parent + name -> child`)
- `inode_id_seq`: durable inode allocator in `postgres` mode

## Schema (v1)

```sql
create sequence if not exists inode_id_seq start with 1000;

create table if not exists fs_meta (
  id smallint primary key default 1,
  storage_format_version integer not null,
  root_inode_id bigint not null,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now()
);

create table if not exists inodes (
  id bigint primary key, -- PeteFS inode ID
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
);

create table if not exists dir_entries (
  parent_inode_id bigint not null references inodes(id) on delete cascade,
  name text not null,
  child_inode_id bigint not null references inodes(id) on delete cascade,
  created_at timestamptz not null default now(),
  primary key (parent_inode_id, name),
  unique (child_inode_id)
);
```

## Invariants

- A directory cannot contain duplicate names (`dir_entries` primary key).
- An inode has one parent in v1 (strict tree, no hard links).
- File rows must point to blob storage (`content_backend`, `content_key`).
- Directory rows must not have blob pointers.
- PeteFS inode IDs are the canonical IDs in memory, in Postgres, and in blob keys.

## Hot Paths

- Lookup: read `dir_entries(parent_inode_id, name)` then `inodes(id)`
- Create/Mkdir: insert `inodes` row + `dir_entries` row in one transaction
- Write metadata update: update `inodes.size`, `mtime`, `atime`, `version`
- Startup restore: load all `inodes` and `dir_entries`, rebuild the `Node` tree

## Not Stored Here

- File bytes (they stay in `DiskStorage`)
- Host filesystem inode numbers of `.bin` files
