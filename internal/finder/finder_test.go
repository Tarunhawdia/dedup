package finder

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func write(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFindDuplicates(t *testing.T) {
	dir := t.TempDir()
	dup := []byte("the quick brown fox jumps over the lazy dog")
	write(t, filepath.Join(dir, "a.txt"), dup)
	write(t, filepath.Join(dir, "sub", "b.txt"), dup)
	write(t, filepath.Join(dir, "sub", "c.txt"), dup)
	write(t, filepath.Join(dir, "unique.txt"), []byte("i am one of a kind"))
	// Same byte length as unique.txt but different content — must NOT match.
	write(t, filepath.Join(dir, "decoy.txt"), []byte("i am two of a kind"))

	res, err := Find([]string{dir}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Sets) != 1 {
		t.Fatalf("want 1 duplicate set, got %d", len(res.Sets))
	}
	s := res.Sets[0]
	if len(s.Files) != 3 {
		t.Fatalf("want 3 files in the set, got %d", len(s.Files))
	}
	if want := int64(len(dup)) * 2; s.Wasted() != want {
		t.Fatalf("wasted = %d, want %d", s.Wasted(), want)
	}
	if res.Reclaimable != s.Wasted() {
		t.Fatalf("reclaimable = %d, want %d", res.Reclaimable, s.Wasted())
	}
	if len(s.Duplicates()) != 2 {
		t.Fatalf("want 2 duplicates, got %d", len(s.Duplicates()))
	}
}

func TestNoDuplicates(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "a.txt"), []byte("alpha"))
	write(t, filepath.Join(dir, "b.txt"), []byte("bravo"))

	res, err := Find([]string{dir}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Sets) != 0 {
		t.Fatalf("want no sets, got %d", len(res.Sets))
	}
	if res.FilesScanned != 2 {
		t.Fatalf("want 2 files scanned, got %d", res.FilesScanned)
	}
}

func TestKeepShortest(t *testing.T) {
	dir := t.TempDir()
	data := []byte("duplicate me please")
	write(t, filepath.Join(dir, "a-much-longer-name.txt"), data)
	write(t, filepath.Join(dir, "x.txt"), data)

	res, err := Find([]string{dir}, Options{Keep: KeepShortest})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Sets) != 1 {
		t.Fatalf("want 1 set, got %d", len(res.Sets))
	}
	if got := filepath.Base(res.Sets[0].Files[0].Path); got != "x.txt" {
		t.Fatalf("kept %q, want x.txt", got)
	}
}

func TestKeepNewest(t *testing.T) {
	dir := t.TempDir()
	data := []byte("same content here")
	older := filepath.Join(dir, "old.txt")
	newer := filepath.Join(dir, "new.txt")
	write(t, older, data)
	write(t, newer, data)

	old := time.Now().Add(-48 * time.Hour)
	recent := time.Now().Add(-1 * time.Hour)
	if err := os.Chtimes(older, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(newer, recent, recent); err != nil {
		t.Fatal(err)
	}

	res, err := Find([]string{dir}, Options{Keep: KeepNewest})
	if err != nil {
		t.Fatal(err)
	}
	if got := filepath.Base(res.Sets[0].Files[0].Path); got != "new.txt" {
		t.Fatalf("kept %q, want new.txt", got)
	}
}

func TestMinSizeExcludesSmallFiles(t *testing.T) {
	dir := t.TempDir()
	small := []byte("tiny")
	write(t, filepath.Join(dir, "a.txt"), small)
	write(t, filepath.Join(dir, "b.txt"), small)

	res, err := Find([]string{dir}, Options{MinSize: 1024})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Sets) != 0 {
		t.Fatalf("want 0 sets (filtered by min-size), got %d", len(res.Sets))
	}
}
