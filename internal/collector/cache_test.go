package collector

// cache_test.go — the two helpers prometheus.go's `do` sequences between cache and wire: the
// TTL map of data-flow.md §5 and the singleflight of §4.7, plus the formatting helpers the
// package owns.
//
// What is pinned: an entry lives exactly its TTL and not a nanosecond longer; ttl<=0 and nil
// results are never stored (a misconfigured `cache: 0` must not freeze the cache shut); the
// sweep-on-write keeps the map bounded without a background goroutine; concurrent identical
// queries collapse into one call, a panicking fetch is reported as an error rather than
// taking the process down, and the completed call leaves no stale map entry behind.

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCacheTTLWindow(t *testing.T) {
	c := newCache()
	res := &Result{ResultType: "vector"}

	if _, ok := c.get("k"); ok {
		t.Error("a miss came back as a hit")
	}
	c.put("k", res, 50*time.Millisecond)
	if got, ok := c.get("k"); !ok || got != res {
		t.Errorf("put/get round-trip failed: (%v, %v)", got, ok)
	}
	time.Sleep(60 * time.Millisecond)
	if _, ok := c.get("k"); ok {
		t.Error("an entry outlived its 50ms TTL")
	}
}

func TestCacheNoStorePaths(t *testing.T) {
	c := newCache()
	res := &Result{ResultType: "vector"}

	c.put("zero", res, 0)
	c.put("negative", res, -time.Second)
	c.put("nil", nil, time.Hour)
	for _, key := range []string{"zero", "negative", "nil"} {
		if _, ok := c.get(key); ok {
			t.Errorf("put(%q) stored something the guard is supposed to refuse", key)
		}
	}
	if len(c.entries) != 0 {
		t.Errorf("the map holds %d entries after three refused puts", len(c.entries))
	}
}

// TestCacheSweepOnWrite: expired entries disappear when the next put happens, which is the whole
// mechanism standing in for a janitor goroutine.
func TestCacheSweepOnWrite(t *testing.T) {
	c := newCache()
	res := &Result{ResultType: "vector"}
	c.put("fresh", res, time.Hour)
	c.put("stale", res, time.Nanosecond)
	time.Sleep(2 * time.Millisecond)
	c.put("another", res, time.Hour) // the write that sweeps
	if _, ok := c.entries["stale"]; ok {
		t.Error("the stale entry survived the sweep-on-write")
	}
	if _, ok := c.entries["fresh"]; !ok {
		t.Error("the sweep took the fresh entry with it")
	}
}

func TestInflightDeduplicates(t *testing.T) {
	var calls atomic.Int64
	f := newInflight()
	release := make(chan struct{})
	started := make(chan struct{}, 1)

	const n = 8
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := f.do("q", func() (*Result, error) {
				if calls.Add(1) == 1 {
					started <- struct{}{}
					<-release
				}
				return &Result{ResultType: "vector"}, nil
			})
			errs[i] = err
			if res == nil {
				t.Errorf("waiter %d got a nil result", i)
			}
		}()
	}
	<-started
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Errorf("%d concurrent do() calls ran the fetch %d times, want 1", n, got)
	}
	for i, err := range errs {
		if err != nil {
			t.Errorf("waiter %d: %v", i, err)
		}
	}
}

// TestInflightPanicAndCleanup: a fetch that panics becomes an error naming the key, and either
// way the call leaves the map — the next do() for the same key must run afresh.
func TestInflightPanicAndCleanup(t *testing.T) {
	f := newInflight()
	_, err := f.do("boom", func() (*Result, error) { panic("decoder exploded") })
	if err == nil {
		t.Fatal("a panicking fetch returned no error")
	}
	if !strings.Contains(err.Error(), "boom") || !strings.Contains(err.Error(), "panicked") {
		t.Errorf("err = %q, want it to name the key and the panic", err)
	}
	if len(f.calls) != 0 {
		t.Errorf("the map still holds %d calls after completion", len(f.calls))
	}

	var runs int
	res, err := f.do("boom", func() (*Result, error) {
		runs++
		return &Result{ResultType: "scalar"}, nil
	})
	if err != nil || res == nil || runs != 1 {
		t.Errorf("the follow-up call = (%v, %v), runs = %d", res, err, runs)
	}
}

func TestFormatDuration(t *testing.T) {
	cases := []struct {
		in   time.Duration
		want string
	}{
		{45 * time.Second, "45s"},
		{time.Minute, "1m"},
		{90 * time.Second, "1m30s"},
		{45 * time.Minute, "45m"},
		{time.Hour, "1h"},
		{90 * time.Minute, "1h30m"},
		{48 * time.Hour, "48h"},
	}
	for _, tc := range cases {
		if got := formatDuration(tc.in); got != tc.want {
			t.Errorf("formatDuration(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
