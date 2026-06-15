# dedup

A blazing-fast duplicate-file finder written in Go. It walks your directories,
finds files with identical contents, and (optionally) removes the extras —
keeping one copy per set. No dependencies, single binary, runs anywhere Go runs.

```
$ dedup ~/Pictures

Scanned 12,403 files (4.1 GiB) in 1.8s
Found 47 duplicate set(s) · reclaimable: 312.4 MiB

×3  4.2 MiB each  (waste 8.4 MiB)
  keep  /home/me/Pictures/IMG_2201.jpg
  dup   /home/me/Pictures/backup/IMG_2201.jpg
  dup   /home/me/Pictures/2023/IMG_2201 (1).jpg

×2  1.1 MiB each  (waste 1.1 MiB)
  keep  /home/me/Pictures/screenshot.png
  dup   /home/me/Pictures/screenshot copy.png
  ...
```

## Why it's fast

Comparing every file against every other file would be `O(n²)` reads. `dedup`
instead uses a three-stage pipeline so that a file is only ever read in full
when it is *very likely* a duplicate:

1. **Group by size.** Two files of different sizes can't be identical, so any
   file with a unique size is dropped immediately — no reads at all.
2. **Quick hash.** Same-size files are partitioned by a SHA-256 of just their
   first 4 KB. Files that differ early (most non-duplicates) split off here.
3. **Full hash.** Only the files that *still* collide are read end-to-end and
   confirmed with a full SHA-256.

Both hashing stages run across a pool of workers (one per CPU by default), so
the tool is bound by your disk, not by a single core.

## Install

```bash
go install github.com/Tarunhawdia/dedup@latest
```

Or build from source:

```bash
git clone https://github.com/Tarunhawdia/dedup
cd dedup
go build -o dedup .      # or: make build
```

## Usage

```
dedup [flags] [path ...]
```

With no path, the current directory is scanned. **Without `--delete`, dedup only
reports** — it's a safe dry run by default.

| Flag | Description |
| --- | --- |
| `-w, --workers n` | Number of hash workers (default: CPU count) |
| `--min-size s` | Ignore files smaller than `s`, e.g. `4KB`, `1MB` (default `1`) |
| `--keep strategy` | Which copy to keep: `first` \| `oldest` \| `newest` \| `shortest` (default `first`) |
| `--follow-symlinks` | Follow symlinks that point to regular files |
| `--delete` | Delete duplicates, keeping one file per set |
| `-y, --yes` | Skip the delete confirmation prompt |
| `--json` | Output JSON instead of text |
| `--no-color` | Disable colored output |
| `-v, --verbose` | Show skipped paths and per-file actions |

### Examples

```bash
# Report duplicates in two folders, ignoring files under 1 MB
dedup --min-size 1MB ~/Pictures ~/Movies

# Delete duplicates, keeping the most recently modified copy
dedup --keep newest --delete ~/Downloads

# Machine-readable output for scripting
dedup --json ~/Documents | jq '.reclaimable'
```

Duplicate sets are sorted by reclaimable space, biggest wins first.

## Safety

- The default mode never deletes anything — it only reports.
- `--delete` always keeps exactly one file per set; it can never remove the last
  copy of a file's contents.
- Before deleting, `dedup` asks for confirmation unless you pass `--yes`.
- Files that can't be read (permissions, races) are skipped, not fatal; rerun
  with `-v` to see them.

## Project layout

```
dedup/
├── main.go                    CLI: flags, output selection, delete flow
└── internal/
    ├── finder/finder.go       the size → quick-hash → full-hash pipeline
    └── report/report.go       human-readable and JSON rendering
```

## Tests

```bash
go test ./...      # or: make test
```

## License

MIT — see [LICENSE](LICENSE).
