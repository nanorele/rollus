// Package scanner walks the filesystem and emits batches of FileData for the
// database, tuned for raw enumeration speed:
//
//   - The walk itself is parallel: directories are read concurrently by a
//     bounded pool, which matters on both SSDs and network shares.
//   - No per-file stat syscalls: the DirEntry metadata that the directory
//     enumeration already produced (size, timestamps on Windows) is reused.
//   - No per-file content reads: files initially get a size-derived
//     pseudo-hash ("sz:<bytes>"). Only files whose exact byte size collides
//     with another file can possibly be duplicates, and just those are
//     content-hashed (SHA-256 of the first megabyte, matching the original
//     C++ semantics) by ResolveDuplicates after the scan.
package scanner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"rollus/internal/db"
)

const (
	defaultBatchSize   = 2000
	defaultHashBytes   = 1 << 20  // 1 MB, matching the original
	defaultMaxFileSize = 10 << 30 // 10 GB cap
)

// Options configures a scan. Callbacks are invoked from scanner goroutines and
// must be safe to call concurrently.
type Options struct {
	Roots         []string            // directories to scan; empty => all drives
	ExistingPaths map[string]struct{} // full paths to skip (already catalogued)
	BatchSize     int
	Workers       int
	HashBytes     int64
	MaxFileSize   int64
	OnBatch       func([]db.FileData) // receives each completed batch
	OnProgress    func(found, processed int64, status string)
}

func (o *Options) applyDefaults() {
	if o.BatchSize <= 0 {
		o.BatchSize = defaultBatchSize
	}
	if o.Workers <= 0 {
		o.Workers = runtime.NumCPU()
	}
	if o.HashBytes <= 0 {
		o.HashBytes = defaultHashBytes
	}
	if o.MaxFileSize <= 0 {
		o.MaxFileSize = defaultMaxFileSize
	}
	if len(o.Roots) == 0 {
		o.Roots = Drives()
	}
}

// skipDirNames are directory base names never descended into.
var skipDirNames = map[string]struct{}{
	"system volume information": {},
	"$recycle.bin":              {},
	"recycler":                  {},
	"windows":                   {},
	"program files":             {},
	"program files (x86)":       {},
	"programdata":               {},
	"recovery":                  {},
}

func shouldSkipDir(name string) bool {
	l := strings.ToLower(name)
	if strings.HasPrefix(l, ".") {
		return true
	}
	_, ok := skipDirNames[l]
	return ok
}

// Scan runs the scan to completion or until ctx is cancelled. It returns
// ctx.Err() on cancellation, nil on a full walk.
func Scan(ctx context.Context, opt Options) error {
	opt.applyDefaults()

	results := make(chan db.FileData, 4096)

	var found, processed int64
	progress := func(status string) {
		if opt.OnProgress != nil {
			opt.OnProgress(atomic.LoadInt64(&found), atomic.LoadInt64(&processed), status)
		}
	}

	// Producers: walk all roots with a bounded pool of directory readers.
	go func() {
		defer close(results)
		var wg sync.WaitGroup
		// Directory enumeration is metadata-I/O bound, not CPU bound; a fixed
		// pool keeps NTFS/network queues busy without thrashing.
		sem := make(chan struct{}, max(opt.Workers, 8))
		var walk func(dir string)
		walk = func(dir string) {
			if ctx.Err() != nil {
				return
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				return // unreadable directory — skip it, keep walking
			}
			for _, e := range entries {
				if e.IsDir() {
					if shouldSkipDir(e.Name()) {
						continue
					}
					sub := dir + string(os.PathSeparator) + e.Name()
					select {
					case sem <- struct{}{}:
						wg.Add(1)
						go func() {
							defer wg.Done()
							defer func() { <-sem }()
							walk(sub)
						}()
					default:
						walk(sub) // pool busy: recurse inline
					}
					continue
				}
				if !e.Type().IsRegular() {
					continue
				}
				path := dir + string(os.PathSeparator) + e.Name()
				if _, skip := opt.ExistingPaths[filepath.ToSlash(path)]; skip {
					continue
				}
				// The DirEntry already carries the metadata the directory
				// enumeration produced; no extra stat syscall per file.
				info, err := e.Info()
				if err != nil {
					continue
				}
				fd, ok := fileData(path, info, opt)
				if !ok {
					continue
				}
				if n := atomic.AddInt64(&found, 1); n%2000 == 0 {
					progress("Found " + itoa(int(n)) + " files")
				}
				atomic.AddInt64(&processed, 1)
				select {
				case results <- fd:
				case <-ctx.Done():
					return
				}
			}
		}
		for _, root := range opt.Roots {
			if ctx.Err() != nil {
				return
			}
			walk(filepath.Clean(root))
		}
		wg.Wait()
	}()

	// Collector: batch results and emit.
	batch := make([]db.FileData, 0, opt.BatchSize)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		if opt.OnBatch != nil {
			out := make([]db.FileData, len(batch))
			copy(out, batch)
			opt.OnBatch(out)
		}
		batch = batch[:0]
	}
	for fd := range results {
		batch = append(batch, fd)
		if len(batch) >= opt.BatchSize {
			flush()
			progress("Scanning…")
		}
	}
	flush()
	progress("Done")
	return ctx.Err()
}

// SizeHash returns the pseudo-hash a file of the given byte size receives at
// scan time. Files sharing an exact size are the only possible duplicates;
// ResolveDuplicates replaces colliding pseudo-hashes with content hashes.
func SizeHash(size int64) string {
	return "sz:" + strconv.FormatInt(size, 10)
}

// IsSizeHash reports whether h is a scan-time pseudo-hash.
func IsSizeHash(h string) bool { return strings.HasPrefix(h, "sz:") }

// fileData builds FileData from directory-enumeration metadata alone: no stat,
// no content read. Returns false if the file should be skipped.
func fileData(path string, info fs.FileInfo, opt Options) (db.FileData, bool) {
	size := info.Size()
	if size > opt.MaxFileSize {
		return db.FileData{}, false
	}
	dir := filepath.ToSlash(filepath.Dir(path))
	name := info.Name()
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))

	fd := db.FileData{
		Name:         name,
		Directory:    dir,
		Extension:    ext,
		SizeMB:       float64(size) / (1024 * 1024),
		FileType:     db.DetermineFileType(ext, dir),
		CreationTime: creationTime(info),
	}
	if size == 0 {
		fd.Hash = "empty"
	} else {
		fd.Hash = SizeHash(size)
	}
	return fd, true
}

// hashFile returns the hex SHA-256 of the first limit bytes of the file.
func hashFile(path string, limit int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.CopyN(h, f, limit); err != nil && err != io.EOF {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
