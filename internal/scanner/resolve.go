package scanner

// Post-scan duplicate resolution. The scan itself never reads file contents:
// every file gets a size pseudo-hash. Only files whose exact byte size is
// shared with another row can be duplicates, so this pass content-hashes just
// those (usually a tiny fraction of the library) and then refreshes the
// duplicate counters.

import (
	"context"
	"runtime"
	"sync"
	"sync/atomic"

	"rollus/internal/db"
)

// ResolveDuplicates replaces colliding size pseudo-hashes with content hashes
// and recomputes duplicates_count. onProgress (optional) receives hashed/total.
func ResolveDuplicates(ctx context.Context, d *db.DB, onProgress func(done, total int64)) error {
	cands, err := d.SizeCollisionCandidates()
	if err != nil {
		return err
	}
	if len(cands) > 0 {
		total := int64(len(cands))
		var done int64
		workers := min(max(runtime.NumCPU()-1, 2), 12)

		jobs := make(chan db.FileData, len(cands))
		for _, f := range cands {
			jobs <- f
		}
		close(jobs)

		var mu sync.Mutex
		hashes := make(map[int64]string, len(cands))
		var wg sync.WaitGroup
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for f := range jobs {
					if ctx.Err() != nil {
						return
					}
					h, err := hashFile(f.Path(), defaultHashBytes)
					if err != nil {
						// Unreadable: keep it out of any duplicate group.
						h = "unreadable:" + SizeHash(int64(f.SizeMB*1024*1024))
					}
					mu.Lock()
					hashes[f.ID] = h
					mu.Unlock()
					if n := atomic.AddInt64(&done, 1); onProgress != nil && n%200 == 0 {
						onProgress(n, total)
					}
				}
			}()
		}
		wg.Wait()
		if err := d.UpdateHashes(hashes); err != nil {
			return err
		}
		if onProgress != nil {
			onProgress(done, total)
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return d.RecomputeDuplicates()
}
