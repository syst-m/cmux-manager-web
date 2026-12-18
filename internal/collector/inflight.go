package collector

import (
	"fmt"
	"sync"
)

// inflight is the singleflight of data-flow.md §4.7's proxy box: "concurrent identical queries
// share one upstream request".
//
// It matters because the SPA fans out: a session list that renders twenty sparklines issues twenty
// range queries, and the overview page issues the same handful for every browser open on the
// cluster. Without dedup, ten browsers polling at the same second is ten upstream queries per
// panel; with it, one.
//
// The shape mirrors golang.org/x/sync/singleflight.Group.Do: the first caller runs the function and
// everyone else with the same key waits for its result. A waiter's own context cannot cancel the
// shared request — only the leader's context bounds it — which is the same tradeoff the standard
// package makes, and the reason the leader's ctx is the one threaded through in prometheus.go.
type inflight struct {
	mu    sync.Mutex
	calls map[string]*inflightCall
}

type inflightCall struct {
	done   chan struct{}
	result *Result
	err    error
}

func newInflight() *inflight {
	return &inflight{calls: map[string]*inflightCall{}}
}

// do runs fn for key, or joins the call already running for it.
func (f *inflight) do(key string, fn func() (*Result, error)) (*Result, error) {
	f.mu.Lock()
	if call, ok := f.calls[key]; ok {
		f.mu.Unlock()
		<-call.done
		return call.result, call.err
	}
	call := &inflightCall{done: make(chan struct{})}
	f.calls[key] = call
	f.mu.Unlock()

	// The leader runs the fetch in its own goroutine so the call exists before it can fail: a
	// synchronous call here would leave the map entry unregistered for the duration of the request,
	// which is exactly the window a second caller would arrive in.
	go func() {
		defer close(call.done)
		defer func() {
			if p := recover(); p != nil {
				call.result, call.err = nil, fmt.Errorf("collector: query %s panicked: %v", key, p)
			}
		}()
		call.result, call.err = fn()
	}()
	<-call.done

	f.mu.Lock()
	if cur, ok := f.calls[key]; ok && cur == call {
		delete(f.calls, key)
	}
	f.mu.Unlock()
	return call.result, call.err
}
