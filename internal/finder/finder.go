// Package finder discovers duplicate files using a fast, staged strategy.
//
// Files are first bucketed by size — two files of different sizes can never be
// identical, so unique sizes are dropped immediately. Same-size files are then
// partitioned by a quick hash of their first few kilobytes, and only the files
// that still collide are read in full and confirmed with a SHA-256 hash. The
// result: a file is only ever read end-to-end when it is very likely a
// duplicate. Both hashing stages run across a pool of workers.
package finder

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"sync"
	"time"
)

// quickHashBytes is how much of a file's head the quick-hash stage reads.
const quickHashBytes = 4096

// File is a single regular file considered for deduplication.
type File struct {
	Path    string
	Size    int64
	ModTime time.Time
}

// Set is a group of two or more files with identical content. Files[0] is the
// "keeper" chosen by the configured KeepStrategy; the rest are duplicates.
type Set struct {
	Hash  string
	Size  int64
	Files []File
}

// Duplicates returns the files in the set that would be removed (all but the
// keeper).
func (s Set) Duplicates() []File {
	if len(s.Files) < 2 {
		return nil
	}
	return s.Files[1:]
}

// Wasted returns the reclaimable bytes for this set — the space held by every
// copy except the one that is kept.
func (s Set) Wasted() int64 {
	if len(s.Files) < 2 {
		return 0
	}
	return s.Size * int64(len(s.Files)-1)
}

// KeepStrategy decides which file in a duplicate set is preserved.
type KeepStrategy string

const (
	KeepFirst    KeepStrategy = "first"    // first by path (deterministic default)
	KeepOldest   KeepStrategy = "oldest"   // earliest modification time
	KeepNewest   KeepStrategy = "newest"   // latest modification time
	KeepShortest KeepStrategy = "shortest" // shortest path
)

// Options configures a scan. The zero value is usable: workers defaults to the
// CPU count and the keep strategy defaults to KeepFirst.
type Options struct {
	Workers        int
	MinSize        int64
	FollowSymlinks bool
	Keep           KeepStrategy
	// OnError, if set, is called for each per-file error (unreadable file,
	// permission denied, ...). Such files are skipped; the scan continues.
	OnError func(path string, err error)
}

// Result summarizes a completed scan.
type Result struct {
	Sets         []Set
	FilesScanned int
	BytesScanned int64
	Reclaimable  int64
	Elapsed      time.Duration
}

// Find scans the given roots and returns the duplicate sets found, ordered by
// reclaimable space (largest first).
func Find(roots []string, opts Options) (Result, error) {
	start := time.Now()
	if opts.Workers <= 0 {
		opts.Workers = runtime.NumCPU()
	}
	if opts.Keep == "" {
		opts.Keep = KeepFirst
	}

	// Stage 1 — walk every root and bucket files by size.
	bySize := map[int64][]File{}
	seen := map[string]bool{} // guard against overlapping roots
	var filesScanned int
	var bytesScanned int64

	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				reportErr(opts, path, err)
				return nil // skip unreadable entries, keep walking
			}
			if d.IsDir() {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				reportErr(opts, path, err)
				return nil
			}
			// Only consider regular files. Symlinks are followed solely when
			// asked, and only when they resolve to a regular file.
			if info.Mode()&fs.ModeSymlink != 0 {
				if !opts.FollowSymlinks {
					return nil
				}
				if info, err = os.Stat(path); err != nil || !info.Mode().IsRegular() {
					return nil
				}
			} else if !info.Mode().IsRegular() {
				return nil
			}
			if info.Size() < opts.MinSize {
				return nil
			}
			abs, err := filepath.Abs(path)
			if err != nil {
				abs = path
			}
			if seen[abs] {
				return nil
			}
			seen[abs] = true

			filesScanned++
			bytesScanned += info.Size()
			bySize[info.Size()] = append(bySize[info.Size()], File{
				Path:    path,
				Size:    info.Size(),
				ModTime: info.ModTime(),
			})
			return nil
		})
		if err != nil {
			return Result{}, err
		}
	}

	// Only files sharing a size with at least one other file can be dupes.
	var candidates []File
	for size, files := range bySize {
		if size > 0 && len(files) > 1 {
			candidates = append(candidates, files...)
		}
	}

	// Stage 2 — quick hash (head bytes) to cheaply split same-size groups.
	quick := hashFiles(candidates, opts, quickHash)
	byQuick := map[string][]File{}
	for _, f := range candidates {
		if h, ok := quick[f.Path]; ok {
			byQuick[sizeKey(f.Size, h)] = append(byQuick[sizeKey(f.Size, h)], f)
		}
	}

	// Stage 3 — full SHA-256, but only for files that still collide.
	var survivors []File
	for _, files := range byQuick {
		if len(files) > 1 {
			survivors = append(survivors, files...)
		}
	}
	full := hashFiles(survivors, opts, fullHash)
	byFull := map[string][]File{}
	for _, f := range survivors {
		if h, ok := full[f.Path]; ok {
			byFull[h] = append(byFull[h], f)
		}
	}

	// Build the result sets.
	var sets []Set
	var reclaimable int64
	for h, files := range byFull {
		if len(files) < 2 {
			continue
		}
		sortByKeep(files, opts.Keep)
		s := Set{Hash: h, Size: files[0].Size, Files: files}
		reclaimable += s.Wasted()
		sets = append(sets, s)
	}

	// All empty files are identical; group them without hashing (only when the
	// caller hasn't excluded them via MinSize).
	if zeros := bySize[0]; len(zeros) > 1 {
		sortByKeep(zeros, opts.Keep)
		sets = append(sets, Set{Hash: "empty", Size: 0, Files: zeros})
	}

	sort.Slice(sets, func(i, j int) bool {
		if sets[i].Wasted() != sets[j].Wasted() {
			return sets[i].Wasted() > sets[j].Wasted()
		}
		return sets[i].Files[0].Path < sets[j].Files[0].Path
	})

	return Result{
		Sets:         sets,
		FilesScanned: filesScanned,
		BytesScanned: bytesScanned,
		Reclaimable:  reclaimable,
		Elapsed:      time.Since(start),
	}, nil
}

// hashFiles runs fn over every file across a worker pool and returns a
// path → hash map. Files that error are reported (via opts.OnError) and omitted.
func hashFiles(files []File, opts Options, fn func(path string) (string, error)) map[string]string {
	out := make(map[string]string, len(files))
	if len(files) == 0 {
		return out
	}

	workers := opts.Workers
	if workers > len(files) {
		workers = len(files)
	}

	jobs := make(chan File)
	type result struct{ path, hash string }
	results := make(chan result)

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for f := range jobs {
				h, err := fn(f.Path)
				if err != nil {
					reportErr(opts, f.Path, err)
					continue
				}
				results <- result{f.Path, h}
			}
		}()
	}

	go func() {
		for _, f := range files {
			jobs <- f
		}
		close(jobs)
	}()
	go func() {
		wg.Wait()
		close(results)
	}()

	for r := range results {
		out[r.path] = r.hash
	}
	return out
}

// quickHash hashes the first quickHashBytes of a file.
func quickHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	buf := make([]byte, quickHashBytes)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", err
	}
	sum := sha256.Sum256(buf[:n])
	return hex.EncodeToString(sum[:]), nil
}

// fullHash hashes a file's entire contents.
func fullHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// sizeKey combines a size and a hash so that quick-hash buckets never merge
// files of different sizes (defence in depth — they already can't be here).
func sizeKey(size int64, hash string) string {
	return strconv.FormatInt(size, 10) + ":" + hash
}

// sortByKeep orders files so the preferred keeper lands at index 0.
func sortByKeep(files []File, keep KeepStrategy) {
	sort.SliceStable(files, func(i, j int) bool {
		a, b := files[i], files[j]
		switch keep {
		case KeepOldest:
			if !a.ModTime.Equal(b.ModTime) {
				return a.ModTime.Before(b.ModTime)
			}
		case KeepNewest:
			if !a.ModTime.Equal(b.ModTime) {
				return a.ModTime.After(b.ModTime)
			}
		case KeepShortest:
			if len(a.Path) != len(b.Path) {
				return len(a.Path) < len(b.Path)
			}
		}
		return a.Path < b.Path // deterministic tiebreak (and KeepFirst itself)
	})
}

func reportErr(opts Options, path string, err error) {
	if opts.OnError != nil {
		opts.OnError(path, err)
	}
}
