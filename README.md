# PeteFS

**Why didn't they just use FUSE?**

XTX Markets [wrote their own filesystem](https://www.xtxmarkets.com/tech/2025-ternfs/) and mainly use it through a Linux kernel module. FUSE lets an ordinary program act as a filesystem, which sounds far easier. I didn't know FUSE well enough to say why they passed on it, so I wrote a small FUSE filesystem in Go to find out.

It works as a normal folder, sorts files into directories by extension, and reports what it's doing to Prometheus and Grafana. It's for learning, so please don't keep anything important in it.

## The problem: every small write saved the whole file

PeteFS stores each file's contents on disk. When a program writes a big file, Linux doesn't hand it over in one go. It sends pieces of up to 128 KB, and PeteFS has to save each one.

My first version took a shortcut: whenever a piece arrived, it saved the **entire file** again. You'd never notice with a small file. But a 50 MB file arrives in 400 pieces, and every save is bigger than the last:

| Piece | File so far | Saved to disk |
|---|---|---|
| 1st | 128 KB | 128 KB |
| 200th | 25 MB | 25 MB |
| 400th | 50 MB | 50 MB |
| **All 400 added up** | | **10 GB** |

So storing 50 MB wrote 10 GB to the SSD, 200 times too much. This is called write amplification, and it gets worse as files grow.

## The fix: save only the piece that changed

Now PeteFS writes each piece straight to its place in the file on disk, and leaves the rest alone. Storing 50 MB writes 50 MB, and takes 0.2 seconds instead of 6.6.

Here are both versions in Grafana, with a program adding 2.5 MB to a file every second. The old version runs first, and the lines drop when the fixed one takes over:

![Grafana dashboard: write amplification climbs past 900x on the old version, then drops to 1x when the fixed version starts](docs/images/write-amplification.gif)

*Replayed from recorded metrics, faster than real time.*

## Results

| | Before | After | Without PeteFS |
|---|---|---|---|
| Write 50 MB | 6.6 s | 0.21 s | 0.016 s |
| Written to the SSD for those 50 MB | 10,026 MB | 50 MB | 50 MB |
| 4 KB random writes in a 10 MB file | 287/s | 11,432/s | 486,824/s |
| Create 1,000 files of 4 KB | 2,015/s | 2,199/s | 53,987/s |
| Read 50 MB | 135 MB/s | 136 MB/s | 3,777 MB/s |

Median of 3 runs on a laptop (i5-1334U, NVMe SSD, ext4, Linux 7.0, Go 1.27), with tracing off. Nothing is flushed with `fsync`, so the times include Linux's write cache. PeteFS reads from its copy in memory. The last column's read comes from the SSD.

**What the fix cost.** Saving the entire file had one advantage: it replaced the old copy in one step, so a power cut would normally leave either the old version or the new one. That was never guaranteed, because PeteFS doesn't call `fsync`. Now a power cut could also leave a mix of the two. I haven't tested a real power cut. Killing PeteFS halfway through a write lost nothing that it had already accepted.

**What it didn't fix.** Reads and small files are no faster, and PeteFS is still about 13 times slower than writing straight to the SSD.

## Why my dashboard didn't show it

- **There was no graph for it.** I tracked what programs wrote and what reached the disk, but never compared the two. There's now a write amplification panel.
- **Storage latency was wrong.** It showed a median of 2.5 seconds for operations that took about 2 milliseconds. The default histogram buckets start at 5 seconds, so every measurement fell into the first one and Grafana estimated a value inside it. The buckets now start at 5 microseconds.

## What doesn't work

- **Files disappear on restart** in the default `memory` mode. Use `postgres` mode to keep them.
- **`rm`, `mv` and links** fail with an I/O error. So do tools that need them, such as `git`, and editors that save by renaming.
- **`fsync`** fails with an I/O error too.
- **`foo.txt` is stored as `txt/foo.txt`.** The original path works for about a minute, then only the new one does.
- **Every file is also kept whole in memory.** Files are saved to disk, but all reads come from the copy in memory. Each file can be up to 1 GiB.
- **`chmod`, `chown` and setting timestamps** appear to work but change nothing.

## Try it

You need Linux, Go, FUSE (`fusermount`) and optionally [Task](https://taskfile.dev/).

```bash
task run                       # mounts at /tmp/petefs_mount
echo hello > /tmp/petefs_mount/note.txt
cat /tmp/petefs_mount/txt/note.txt
```

If you installed Task from snap on Ubuntu, `task run` can't mount. Run `task build`, then `./build/petefs /tmp/petefs_mount`.

To watch it in Grafana, with Docker installed:

```bash
task monitoring:start          # http://localhost:3000, admin/admin
```

Prometheus reaches PeteFS through Docker's bridge, so the metrics port (2223) listens on every network interface. Use `PETEFS_METRICS=false` to turn it off.

### Keep files between restarts

```bash
export PETEFS_METADATA_BACKEND=postgres
export PETEFS_PG_DSN='postgres://user:password@localhost:5432/petefs?sslmode=disable'
export PETEFS_DATA_DIR="$HOME/petefs-data"
task run
```

The file tree is stored in Postgres and the contents in `PETEFS_DATA_DIR`. Use a different data directory for each mode, because both number their files the same way.

### Run the benchmark

This compares v0.2.0 with your copy. The work directory should be on a real disk, not `/tmp`. Each run writes about 20 GB, because of the old version.

```bash
task build
go build -o build/bench ./bench
git worktree add .worktrees/before v0.2.0
(cd .worktrees/before && go build -o ../../build/petefs-before ./src)
bench/run.sh 3 "$HOME/petefs-bench" before=build/petefs-before after=build/petefs
```

## How it's built

- **`cmd/petefs/`** answers FUSE requests. Each file and directory is a node with its own read/write lock.
- **`internal/storage`** saves file contents, one file on disk per inode.
- **`internal/metadata`** keeps the file tree, in memory or in Postgres.
- **`internal/observability`** has the logs, metrics and traces.

`petefs --help` lists the options. They can also be set as [environment variables](CLAUDE.md#environment-variables).

```bash
task check              # format, vet and unit tests
task test:integration   # Postgres tests, needs Docker
```

## Next

- `rm`, `mv` and `fsync`.
- [Large files in object storage](docs/multi_tier_ideas.md), so they don't have to stay in memory.
