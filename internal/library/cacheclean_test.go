package library

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/blamoo/sugoi/internal/config"
)

func TestCleanCache(t *testing.T) {
	const key = "{{LIB}}/collection/item.cbz"
	cfg := &config.Config{CacheDir: t.TempDir()}
	lib := New(cfg, []string{key})
	root := filepath.Join(cfg.CacheDir, "thing", "file")

	// no cache directory yet
	if res, err := lib.CleanCache(); err != nil || res != (CacheCleanup{}) {
		t.Fatalf("without a cache: %+v, %v", res, err)
	}

	write := func(elem ...string) string {
		t.Helper()
		name := filepath.Join(append([]string{root}, elem...)...)
		if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte("12345"), 0644); err != nil {
			t.Fatal(err)
		}
		return name
	}

	live := NewFile(cfg, key).Hash
	gone := NewFile(cfg, "{{LIB}}/removed.cbz").Hash
	kept := []string{
		write(live, ".files"),
		write(live, "sub", "1.png"),
		write("not-an-item", "1.png"),
		write("loose.txt"),
	}
	write(gone, ".files")
	write(gone, "sub", "1.png")

	res, err := lib.CleanCache()
	if err != nil {
		t.Fatal(err)
	}
	if want := (CacheCleanup{Items: 1, Files: 2, Bytes: 10}); res != want {
		t.Errorf("CleanCache = %+v, want %+v", res, want)
	}
	if _, err := os.Stat(filepath.Join(root, gone)); !os.IsNotExist(err) {
		t.Errorf("orphaned directory still there: %v", err)
	}
	for _, name := range kept {
		if _, err := os.Stat(name); err != nil {
			t.Errorf("should have been kept: %v", err)
		}
	}

	if res, err := lib.CleanCache(); err != nil || res != (CacheCleanup{}) {
		t.Errorf("second run: %+v, %v", res, err)
	}
}

func TestCleanCacheRefusesEmptyLibrary(t *testing.T) {
	cfg := &config.Config{CacheDir: t.TempDir()}
	lib := New(cfg, nil)
	dir := filepath.Join(cfg.CacheDir, "thing", "file", NewFile(cfg, "{{LIB}}/item.cbz").Hash)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}

	if _, err := lib.CleanCache(); !errors.Is(err, ErrEmptyLibrary) {
		t.Errorf("err = %v, want ErrEmptyLibrary", err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Errorf("cache removed with an empty library: %v", err)
	}
}
