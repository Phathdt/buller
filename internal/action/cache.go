package action

import (
	"fmt"
	"sync"
	"time"
)

// cacheEntry holds the resolved on-disk location of a fetched action.
type cacheEntry struct {
	dir       string
	sha       string
	fetchedAt time.Time
}

// ActionCache is an in-memory cache keyed by "owner/repo@ref" that maps
// action references to their cloned on-disk directories. It is safe for
// concurrent use.
type ActionCache struct {
	baseDir string
	mu      sync.RWMutex
	entries map[string]cacheEntry
}

// NewActionCache creates a new ActionCache that stores clones under baseDir.
func NewActionCache(baseDir string) *ActionCache {
	return &ActionCache{
		baseDir: baseDir,
		entries: make(map[string]cacheEntry),
	}
}

// cacheKey returns the canonical key for a given owner/repo/ref triple.
func cacheKey(owner, repo, ref string) string {
	return fmt.Sprintf("%s/%s@%s", owner, repo, ref)
}

// Get returns the on-disk directory for the given action reference if it is
// present in the cache, and reports whether the entry was found.
func (c *ActionCache) Get(owner, repo, ref string) (dir string, hit bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	entry, ok := c.entries[cacheKey(owner, repo, ref)]
	if !ok {
		return "", false
	}
	return entry.dir, true
}

// Put stores the resolved directory for a fetched action.
// sha is the commit SHA resolved at fetch time and is recorded for diagnostics.
func (c *ActionCache) Put(owner, repo, ref, sha, dir string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[cacheKey(owner, repo, ref)] = cacheEntry{
		dir:       dir,
		sha:       sha,
		fetchedAt: time.Now(),
	}
}
