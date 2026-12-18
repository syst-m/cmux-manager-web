package collector

import (
	"sync"
	"time"
)

// cache is the "collector map" of data-flow.md §5's caching table: instant results kept for
// InstantTTL (15s) and range results for RangeTTL (60s, "keyed by query+window").
//
// It is a plain TTL map rather than a cache library because the keys are already canonical — the
// full URL query string, so two callers asking the same question collide on one entry and two
// callers asking different windows never share one.
//
// Expired entries are swept on write instead of by a background goroutine. A collector with a
// goroutine needs a lifecycle (start, stop, and a reason to exist between requests); sweeping on
// write bounds the map at "one entry per distinct query per TTL", which for an allowlisted query
// set is a bounded number by construction.
type cache struct {
	mu      sync.RWMutex
	entries map[string]cacheEntry
}

type cacheEntry struct {
	result    *Result
	expiresAt time.Time
}

func newCache() *cache { return &cache{entries: map[string]cacheEntry{}} }

// get returns a cached result if one exists and has not expired.
func (c *cache) get(key string) (*Result, bool) {
	now := time.Now()
	c.mu.RLock()
	entry, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok || now.After(entry.expiresAt) {
		return nil, false
	}
	return entry.result, true
}

// put stores a result with its TTL and drops whatever has already expired.
func (c *cache) put(key string, result *Result, ttl time.Duration) {
	if ttl <= 0 || result == nil {
		return
	}
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[key] = cacheEntry{result: result, expiresAt: now.Add(ttl)}
	for k, entry := range c.entries {
		if now.After(entry.expiresAt) {
			delete(c.entries, k)
		}
	}
}
