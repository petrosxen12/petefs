# Metadata Migrations (Future)

Keep migrations boring. Metadata correctness matters more than migration cleverness.

## Rules

- Postgres schema changes are forward-only SQL migrations.
- `fs_meta.storage_format_version` is the runtime compatibility gate.
- PeteFS must fail fast on unsupported metadata format versions.
- Do not silently perform destructive upgrades on startup.
- No downgrade path is assumed unless a migration explicitly provides one.

## Startup Behavior

- Empty DB: create schema, bootstrap root inode, write `storage_format_version = 1`
- Existing DB: validate `storage_format_version`
- Unsupported version: refuse startup/mount and log stored vs supported versions

## Migration File Shape (planned)

Use numbered SQL files so the tool can be chosen later:

- `migrations/0001_init.sql`
- `migrations/0002_<short_name>.sql`

## Release Notes Requirement

Any release that changes metadata schema or format should call out:

- whether the format version changed
- whether startup on old binaries is still safe
- whether rollback is safe

## Tooling

Tool is intentionally not chosen yet. The format above works with common options (`golang-migrate`, `goose`, custom runner).
