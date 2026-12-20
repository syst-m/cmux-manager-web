package collector

import (
	"sync"
	"time"
)

// cache is the "collector map" of data-flow.md §5's caching table: instant results kept for
// InstantTTL (15s) and range results for RangeTTL (60s, "keyed by query+window").
//
// It is a plain TTL map rather than a cache library because the keys are already canonical — the
// query string the caller asked for, built by cacheKey in prometheus.go, so two callers asking the
// same question collide on one entry and two callers asking different windows never share one.
//
// Expired entries are swept on write instead of by a background goroutine. A collector with a
// goroutine needs a lifecycle (start, stop, and a reason to exist between requests); sweeping on
// write bounds the map at "one entry per distinct query per TTL".
//
// The audit's F-04 showed that bound is not a bound: the key names the window, so 60 requests with
// 60 distinct windows mint 60 entries — and the proof drove it to hundreds. maxCacheEntries is the
// hard cap; put evicts soonest-to-expire entries (an LRU approximation: equal TTLs put the oldest
// insert first) once the cap is passed, so the map is bounded by count rather than by query
// cardinality. WP42 took the same defect from the other end: while the key also carried the
// client's own `time=` stamp, the "one entry per distinct query" bound was per distinct query *per
// nanosecond*, which is why the instant cache held entries nothing ever read.
const maxCacheEntries = 1024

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

// put stores a result with its TTL, drops whatever has already expired, and — once maxCacheEntries
// is passed — evicts soonest-to-expire entries until the cap holds. The eviction loop runs only
// when the map is full, so the common put stays O(1).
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
	for len(c.entries) > maxCacheEntries {
		oldestKey, oldest := "", time.Time{}
		for k, entry := range c.entries {
			if k == key {
				continue // the entry just stored must survive its own put
			}
			if oldestKey == "" || entry.expiresAt.Before(oldest) {
				oldestKey, oldest = k, entry.expiresAt
			}
		}
		if oldestKey == "" {
			break
		}
		delete(c.entries, oldestKey)
	}
}
