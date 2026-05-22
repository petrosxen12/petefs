-- Migration: 0001_init
-- Schema version: 1
-- Creates the initial PeteFS metadata schema.

create sequence if not exists inode_id_seq start with 1000;

create table if not exists inodes (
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
);

create table if not exists dir_entries (
    parent_inode_id bigint not null references inodes(id) on delete cascade,
    name text not null,
    child_inode_id bigint not null references inodes(id) on delete cascade,
    created_at timestamptz not null default now(),
    primary key (parent_inode_id, name),
    unique (child_inode_id)
);

create table if not exists fs_meta (
    id smallint primary key default 1,
    storage_format_version integer not null,
    root_inode_id bigint not null,
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now()
);
