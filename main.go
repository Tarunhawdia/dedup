// Command dedup finds — and optionally removes — duplicate files.
//
// It groups files by size, partitions each group by a quick hash of the file's
// head, then confirms matches with a full SHA-256 hash, so a file is only ever
// read end-to-end when it is very likely a duplicate. Hashing runs across a
// pool of workers sized to the machine's CPU count.
//
// Usage:
//
//	dedup [flags] [path ...]
//
// With no path, the current directory is scanned. Without --delete, dedup only
// reports what it found (a safe dry run).
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/Tarunhawdia/dedup/internal/finder"
	"github.com/Tarunhawdia/dedup/internal/report"
)

type config struct {
	workers int
	minSize int64
	keep    string
	follow  bool
	del     bool
	yes     bool
	json    bool
	noColor bool
	verbose bool
	roots   []string
}

func main() {
	cfg := parseFlags()

	keep := finder.KeepStrategy(cfg.keep)
	switch keep {
	case finder.KeepFirst, finder.KeepOldest, finder.KeepNewest, finder.KeepShortest:
	default:
		fmt.Fprintf(os.Stderr, "dedup: invalid --keep %q (want first|oldest|newest|shortest)\n", cfg.keep)
		os.Exit(2)
	}

	var scanErrs int
	opts := finder.Options{
		Workers:        cfg.workers,
		MinSize:        cfg.minSize,
		FollowSymlinks: cfg.follow,
		Keep:           keep,
		OnError: func(path string, err error) {
			scanErrs++
			if cfg.verbose {
				fmt.Fprintf(os.Stderr, "skip %s: %v\n", path, err)
			}
		},
	}

	res, err := finder.Find(cfg.roots, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "dedup: %v\n", err)
		os.Exit(1)
	}

	if cfg.json {
		if err := report.JSON(os.Stdout, res); err != nil {
			fmt.Fprintf(os.Stderr, "dedup: %v\n", err)
			os.Exit(1)
		}
	} else {
		report.Human(os.Stdout, res, !cfg.noColor && isTerminal(os.Stdout), cfg.verbose)
	}

	if scanErrs > 0 && !cfg.verbose {
		fmt.Fprintf(os.Stderr, "(%d path(s) skipped; rerun with -v to see them)\n", scanErrs)
	}

	if cfg.del && len(res.Sets) > 0 && !cfg.json {
		runDelete(res, cfg)
	}
}

// runDelete removes the duplicate copies in each set, keeping one file per set.
func runDelete(res finder.Result, cfg config) {
	var victims []finder.File
	for _, s := range res.Sets {
		victims = append(victims, s.Duplicates()...)
	}
	if len(victims) == 0 {
		return
	}

	if !cfg.yes {
		fmt.Printf("\nDelete %d duplicate file(s), reclaiming %s? [y/N] ",
			len(victims), report.HumanSize(res.Reclaimable))
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "y") {
			fmt.Println("Aborted. No files deleted.")
			return
		}
	}

	var freed int64
	var removed, failed int
	for _, f := range victims {
		if err := os.Remove(f.Path); err != nil {
			fmt.Fprintf(os.Stderr, "  failed: %s: %v\n", f.Path, err)
			failed++
			continue
		}
		freed += f.Size
		removed++
		if cfg.verbose {
			fmt.Printf("  removed %s\n", f.Path)
		}
	}

	fmt.Printf("\nDeleted %d file(s), reclaimed %s", removed, report.HumanSize(freed))
	if failed > 0 {
		fmt.Printf(" (%d failed)", failed)
	}
	fmt.Println(".")
}

func parseFlags() config {
	var cfg config
	var minSizeStr string

	fs := flag.NewFlagSet("dedup", flag.ExitOnError)
	fs.IntVar(&cfg.workers, "workers", 0, "number of hash workers (default: CPU count)")
	fs.IntVar(&cfg.workers, "w", 0, "alias of --workers")
	fs.StringVar(&minSizeStr, "min-size", "1", "ignore files smaller than this (e.g. 4KB, 1MB)")
	fs.StringVar(&cfg.keep, "keep", "first", "which copy to keep: first|oldest|newest|shortest")
	fs.BoolVar(&cfg.follow, "follow-symlinks", false, "follow symlinks that point to regular files")
	fs.BoolVar(&cfg.del, "delete", false, "delete duplicates, keeping one file per set")
	fs.BoolVar(&cfg.yes, "yes", false, "skip the delete confirmation prompt")
	fs.BoolVar(&cfg.yes, "y", false, "alias of --yes")
	fs.BoolVar(&cfg.json, "json", false, "output JSON instead of text")
	fs.BoolVar(&cfg.noColor, "no-color", false, "disable colored output")
	fs.BoolVar(&cfg.verbose, "verbose", false, "show skipped paths and per-file actions")
	fs.BoolVar(&cfg.verbose, "v", false, "alias of --verbose")

	fs.Usage = func() {
		fmt.Fprint(os.Stderr, `dedup — find and remove duplicate files

Usage:
  dedup [flags] [path ...]

With no path, the current directory is scanned. Without --delete, dedup only
reports what it found (a safe dry run).

Flags:
  -w, --workers n        number of hash workers (default: CPU count)
      --min-size s       ignore files smaller than s, e.g. 4KB, 1MB (default 1)
      --keep strategy    which copy to keep: first|oldest|newest|shortest (default first)
      --follow-symlinks  follow symlinks to regular files
      --delete           delete duplicates, keeping one file per set
  -y, --yes              skip the delete confirmation prompt
      --json             output JSON instead of text
      --no-color         disable colored output
  -v, --verbose          show skipped paths and per-file actions

Examples:
  dedup ~/Downloads
  dedup --min-size 1MB ~/Pictures ~/Movies
  dedup --keep newest --delete ~/Pictures
`)
	}

	_ = fs.Parse(os.Args[1:])

	cfg.roots = fs.Args()
	if len(cfg.roots) == 0 {
		cfg.roots = []string{"."}
	}

	size, err := parseSize(minSizeStr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "dedup: %v\n", err)
		os.Exit(2)
	}
	cfg.minSize = size

	return cfg
}

// parseSize parses a human-readable size such as "512", "4KB", "1.5MB", "2G".
func parseSize(s string) (int64, error) {
	s = strings.TrimSpace(strings.ToUpper(s))
	if s == "" {
		return 0, nil
	}

	mult := int64(1)
	switch {
	case strings.HasSuffix(s, "KB"), strings.HasSuffix(s, "K"):
		mult = 1 << 10
	case strings.HasSuffix(s, "MB"), strings.HasSuffix(s, "M"):
		mult = 1 << 20
	case strings.HasSuffix(s, "GB"), strings.HasSuffix(s, "G"):
		mult = 1 << 30
	case strings.HasSuffix(s, "TB"), strings.HasSuffix(s, "T"):
		mult = 1 << 40
	}
	s = strings.TrimRight(s, "KMGTB")
	s = strings.TrimSpace(s)

	val, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid --min-size %q", s)
	}
	return int64(val * float64(mult)), nil
}

// isTerminal reports whether f is attached to a terminal (so colors are useful).
func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}
