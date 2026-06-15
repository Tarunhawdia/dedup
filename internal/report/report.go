// Package report renders scan results as human-readable text or JSON.
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/Tarunhawdia/dedup/internal/finder"
)

// Human writes a colored, human-friendly summary of the result to w.
func Human(w io.Writer, r finder.Result, color, verbose bool) {
	c := palette(color)

	fmt.Fprintf(w, "%sScanned %s files (%s) in %s%s\n",
		c.dim, fmtInt(r.FilesScanned), HumanSize(r.BytesScanned),
		r.Elapsed.Round(time.Millisecond), c.reset)

	if len(r.Sets) == 0 {
		fmt.Fprintf(w, "%sNo duplicates found.%s\n", c.green, c.reset)
		return
	}

	fmt.Fprintf(w, "Found %s%d duplicate set(s)%s · reclaimable: %s%s%s\n\n",
		c.bold, len(r.Sets), c.reset, c.yellow, HumanSize(r.Reclaimable), c.reset)

	for _, s := range r.Sets {
		fmt.Fprintf(w, "%s×%d%s  %s each  %s(waste %s)%s\n",
			c.bold, len(s.Files), c.reset, HumanSize(s.Size),
			c.yellow, HumanSize(s.Wasted()), c.reset)
		fmt.Fprintf(w, "  %skeep%s  %s\n", c.green, c.reset, s.Files[0].Path)
		for _, f := range s.Duplicates() {
			fmt.Fprintf(w, "  %sdup %s  %s\n", c.red, c.reset, f.Path)
		}
		fmt.Fprintln(w)
	}
}

// JSON writes the result to w as indented JSON.
func JSON(w io.Writer, r finder.Result) error {
	type jsonSet struct {
		Hash       string   `json:"hash"`
		Size       int64    `json:"size"`
		Wasted     int64    `json:"wasted"`
		Keep       string   `json:"keep"`
		Duplicates []string `json:"duplicates"`
	}
	payload := struct {
		FilesScanned int       `json:"files_scanned"`
		BytesScanned int64     `json:"bytes_scanned"`
		Reclaimable  int64     `json:"reclaimable"`
		ElapsedMS    int64     `json:"elapsed_ms"`
		Sets         []jsonSet `json:"sets"`
	}{
		FilesScanned: r.FilesScanned,
		BytesScanned: r.BytesScanned,
		Reclaimable:  r.Reclaimable,
		ElapsedMS:    r.Elapsed.Milliseconds(),
		Sets:         make([]jsonSet, 0, len(r.Sets)),
	}
	for _, s := range r.Sets {
		dups := make([]string, 0, len(s.Duplicates()))
		for _, f := range s.Duplicates() {
			dups = append(dups, f.Path)
		}
		payload.Sets = append(payload.Sets, jsonSet{
			Hash:       s.Hash,
			Size:       s.Size,
			Wasted:     s.Wasted(),
			Keep:       s.Files[0].Path,
			Duplicates: dups,
		})
	}

	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(payload)
}

// HumanSize formats a byte count using binary (1024-based) units.
func HumanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for x := n / unit; x >= unit; x /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// fmtInt renders an int with thousands separators (e.g. 12403 -> "12,403").
func fmtInt(n int) string {
	s := strconv.Itoa(n)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	var b strings.Builder
	for i, ch := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(ch)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

type colors struct {
	reset, bold, dim, red, green, yellow string
}

func palette(enabled bool) colors {
	if !enabled {
		return colors{}
	}
	return colors{
		reset:  "\033[0m",
		bold:   "\033[1m",
		dim:    "\033[2m",
		red:    "\033[31m",
		green:  "\033[32m",
		yellow: "\033[33m",
	}
}
