package library

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
)

// CacheCleanup is what CleanCache removed.
type CacheCleanup struct {
	Items  int   // item directories removed
	Files  int   // files inside them (thumbnails and page lists)
	Bytes  int64 // total size of those files
	Failed int   // directories that couldn't be removed (see the log)
}

// ErrEmptyLibrary is returned by CleanCache when no file is listed: far more
// likely a files.txt being regenerated than a library that is really empty.
var ErrEmptyLibrary = errors.New("the file list is empty, not cleaning the cache")

// itemHashRe matches File.Hash. Anything else in the cache directory
// wasn't created by sugoi and is left alone.
var itemHashRe = regexp.MustCompile(`^[0-9a-f]{40}$`)

// CleanCache removes the cached thumbnails and page lists of items that are no
// longer in the library. Everything removed is regenerated if the item comes back.
func (lib *Library) CleanCache() (CacheCleanup, error) {
	var res CacheCleanup

	if len(lib.List) == 0 {
		return res, ErrEmptyLibrary
	}

	root := path.Join(lib.cacheDir, "thing/file")
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return res, nil
	}
	if err != nil {
		return res, err
	}

	for _, entry := range entries {
		if !entry.IsDir() || !itemHashRe.MatchString(entry.Name()) {
			continue
		}
		if _, ok := lib.ByHash[entry.Name()]; ok {
			continue
		}

		dir := filepath.Join(root, entry.Name())
		files, bytes := dirUsage(dir)

		err := os.RemoveAll(dir)
		if err != nil {
			slog.Warn("removing orphaned cache", "dir", dir, "err", err)
			res.Failed++
			continue
		}

		res.Items++
		res.Files += files
		res.Bytes += bytes
	}

	return res, nil
}

// dirUsage counts the files under dir and their size, skipping what it can't read.
func dirUsage(dir string) (files int, bytes int64) {
	filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		files++
		if info, err := d.Info(); err == nil {
			bytes += info.Size()
		}
		return nil
	})
	return files, bytes
}
