package main

// sweep_test.go — WP17's test for the lease expiry sweep's caller.
//
// lease.Issuer.Expire's own doc comment (internal/lease/issuer.go) says it "needs a caller —
// main.go runs it on a ticker and tests call it directly", and lease.go says StateExpired is set
// by the sweep and never inferred at read time. Before WP17 main.go had no such caller: only the
// serve goroutine existed. The sweep implementation was complete and unreachable, so on a running
// server a lease past expiresAt kept State: active forever — store.ListBySession reported leases
// that were gone, the LeasesActive gauge never came down, and the documented state transition
// never happened. Auth still rejected the stale token, because ActiveAt() does the time comparison
// at read time — which is exactly why the gap was invisible in normal use.
//
// The suite runs the sweep the way main.go now runs it: the same runLeaseSweep the serve path
// starts, over the same store.Memory buildDeps wires, with a pinned clock so a 12h-TTL lease can
// be walked past its deadline without sleeping 12 hours. The load-bearing assertion is the first
// one: nothing but the sweep sets StateExpired, so "a lease that was active, outlived its TTL, and
// is now expired" is a state a pre-WP17 main.go could never reach.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/lease"
	"github.com/syst-m/cmux-manager-web/internal/store"
)

// sweepOrigin is the fixed clock origin the sweep tests pin — the same convention as
// internal/lease/rotation_test.go's t0: the state machine is the part worth testing, and 12h is
// not a fast suite.
var sweepOrigin = time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)

// sweepTick is the ticker period the tests run runLeaseSweep on. The production interval is
// derived from the lease TTL (leaseSweepInterval); the tests do not care about the cadence, only
// that the sweep fires repeatedly, so a few milliseconds keeps each test to a handful of ticks.
const sweepTick = 5 * time.Millisecond

// sweepClock is the Config.Now seam, identical in shape to the lease package's own fakeClock:
// no mutex, because every advance happens before the sweep goroutine starts and is never touched
// again while it runs.
type sweepClock struct{ t time.Time }

func (c *sweepClock) Now() time.Time { return c.t }

func (c *sweepClock) advance(d time.Duration) { c.t = c.t.Add(d) }

// sweepIssuer wires an Issuer the way buildDeps does — lease.DefaultConfig with Now pinned to the
// test's clock — over the given repository.
func sweepIssuer(t *testing.T, clk *sweepClock, repo lease.Repository) *lease.Issuer {
	t.Helper()
	cfg := lease.DefaultConfig()
	cfg.Now = clk.Now
	cfg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	iss, err := lease.NewIssuer(cfg, repo)
	if err != nil {
		t.Fatalf("lease.NewIssuer: %v", err)
	}
	return iss
}

// sweepMemoryIssuer wires the issuer to the real memory store, both on the pinned clock.
func sweepMemoryIssuer(t *testing.T, clk *sweepClock) *lease.Issuer {
	t.Helper()
	mem := store.NewMemoryWithConfig(store.Config{Now: clk.Now})
	return sweepIssuer(t, clk, mem.Leases())
}

// mustIssueSweepLease issues a lease for the standard session and fails the test on error.
func mustIssueSweepLease(t *testing.T, iss *lease.Issuer, session string, ttl time.Duration) lease.Lease {
	t.Helper()
	l, err := iss.Issue(context.Background(), lease.IssueRequest{
		SessionID: session, SessionUID: "uid-" + session, TTL: ttl, Actor: "sweep-test",
	})
	if err != nil {
		t.Fatalf("Issue(%s, ttl=%s): %v", session, ttl, err)
	}
	return l
}

// lockedBuffer is the slog sink the sweep's log assertions read from. The sweep writes from its
// own goroutine while the test reads, so it takes a lock rather than being a bare bytes.Buffer.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// countLines returns how many times substr appears in the log buffer. The assertions match the
// text handler's msg="lease sweep" form with its closing quote, so the "lease sweep failed"
// warnings never count as successes.
func countLines(buf *lockedBuffer, substr string) int {
	return strings.Count(buf.String(), substr)
}

// waitForSweep polls until cond() is true or the budget runs out, then fails the test naming the
// condition and dumping the sweep's log. The sweep writes the store while the test reads it;
// polling (rather than sleeping) keeps the assertion about the state, not about how long the
// store takes to be swept.
func waitForSweep(t *testing.T, logs *lockedBuffer, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after 5s waiting for: %s\nlog:\n%s", what, logs.String())
		}
		time.Sleep(time.Millisecond)
	}
}

// flakyLeaseRepo is the error seam: a lease Repository whose Put fails while putsFailing is
// positive. It also answers Sessions itself (the wrapped store's set is static) so that Expire's
// sessions(ctx) enumeration sees the standard session through the wrapper — the type assertion in
// issuer.go would otherwise fail on the wrapper and the sweep would find nothing to walk.
type flakyLeaseRepo struct {
	lease.Repository
	sessions    []string
	mu          sync.Mutex
	putsFailing int
}

func (r *flakyLeaseRepo) Sessions(_ context.Context) []string { return r.sessions }

func (r *flakyLeaseRepo) Put(ctx context.Context, l lease.Lease) error {
	r.mu.Lock()
	failing := r.putsFailing > 0
	if failing {
		r.putsFailing--
	}
	r.mu.Unlock()
	if failing {
		return errors.New("store: simulated write failure")
	}
	return r.Repository.Put(ctx, l)
}

// startSweep runs runLeaseSweep exactly the way serve() starts it — a goroutine under a
// cancellable context — and returns a cancel function plus a channel closed when the goroutine
// has returned. Every test registers the cancel via t.Cleanup and most assert the channel
// closes, so the "stops on cancellation" property is asserted rather than assumed.
func startSweep(t *testing.T, iss *lease.Issuer, interval time.Duration, logger *slog.Logger) (context.CancelFunc, <-chan struct{}) {
	t.Helper()
	runCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		runLeaseSweep(runCtx, iss, interval, logger)
		close(done)
	}()
	return cancel, done
}

// TestLeaseSweepExpiresLeasePastDeadline is the bar the package doc sets: create a lease, advance
// the clock past its expiresAt, run the sweep the way main.go now runs it, and assert State is
// now expired. Before WP17 this assertion was impossible — nothing in the running server ever
// called Expire, so the lease sat at State: active past its deadline for the life of the process.
func TestLeaseSweepExpiresLeasePastDeadline(t *testing.T) {
	clk := &sweepClock{t: sweepOrigin}
	iss := sweepMemoryIssuer(t, clk)
	ctx := context.Background()

	l := mustIssueSweepLease(t, iss, "s-expire", time.Hour)
	if l.State != lease.StateActive {
		t.Fatalf("fresh lease state = %q, want active", l.State)
	}

	// Past the deadline, still active on disk: only the sweep may move it.
	clk.advance(2 * time.Hour)

	logs := &lockedBuffer{}
	logger := slog.New(slog.NewTextHandler(logs, nil))
	cancel, done := startSweep(t, iss, sweepTick, logger)
	t.Cleanup(func() { cancel(); <-done })

	waitForSweep(t, logs, "the swept lease is expired", func() bool {
		got, err := iss.Get(ctx, l.ID)
		return err == nil && got.State == lease.StateExpired
	})

	got, err := iss.Get(ctx, l.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.State != lease.StateExpired {
		t.Errorf("state after the sweep = %q, want expired (api.md §8.2: expiry is a state transition, not inferred at read time)", got.State)
	}

	// Poll the log rather than the store: runLeaseSweep's Expire commits the state change to the
	// store before it returns, and the "lease sweep" line is written after it returns, so a wait
	// on StateExpired can release while the log line being counted below does not exist yet. The
	// log line is the thing the assertions read, so it is the thing the wait must watch.
	waitForSweep(t, logs, "the sweep success line to be logged", func() bool {
		return countLines(logs, `msg="lease sweep"`) >= 1
	})

	// Idempotent: the next sweep changes nothing. The goroutine has already ticked many times by
	// here; the direct call proves the second half in the only countable form, and the log proves
	// it through the wiring — many ticks ran, exactly one logged, because every later tick found
	// the transition already done.
	if n, err := iss.Expire(ctx); err != nil || n != 0 {
		t.Errorf("direct Expire after the sweep = (%d, %v), want (0, nil): the transition must not repeat", n, err)
	}
	if got, want := countLines(logs, `msg="lease sweep"`), 1; got != want {
		t.Errorf(`sweep success lines = %d, want %d: a tick after the first change must find 0 leases to move and log nothing`, got, want)
	}
}

// TestLeaseSweepStopsOnContextCancel: the goroutine exits when its context is cancelled, not only
// when the process dies. The 10s interval guarantees no tick fires during the test, so the
// channel closing after cancel() is unambiguously the cancellation path — the sweep did no work
// to stop, it just stopped.
func TestLeaseSweepStopsOnContextCancel(t *testing.T) {
	clk := &sweepClock{t: sweepOrigin}
	iss := sweepMemoryIssuer(t, clk)

	// Issue an unexpired lease: nothing this sweep could do matters to the assertion, and the
	// cancel test must not be passing simply because the sweep already expired it.
	mustIssueSweepLease(t, iss, "s-cancel", 0)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cancel, done := startSweep(t, iss, 10*time.Second, logger)
	t.Cleanup(cancel)

	select {
	case <-done:
		t.Fatal("runLeaseSweep returned before its context was ever cancelled")
	default:
	}

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("runLeaseSweep outlived its cancelled context: the sweep goroutine leaks past shutdown")
	}
}

// TestLeaseSweepErrorDoesNotStopTheSweep: a failed sweep is logged and the loop continues — one
// transient store error must never escape into runServers' errCh and take the process down. The
// first three Puts fail, so the first three sweeps error; the fourth succeeds and expires the
// lease. Both halves must hold: the errors were logged (the loop survived them) and the sweep
// still converged once the store recovered.
func TestLeaseSweepErrorDoesNotStopTheSweep(t *testing.T) {
	clk := &sweepClock{t: sweepOrigin}
	mem := store.NewMemoryWithConfig(store.Config{Now: clk.Now})
	flaky := &flakyLeaseRepo{Repository: mem.Leases(), sessions: []string{"s-flaky"}}
	iss := sweepIssuer(t, clk, flaky)

	l := mustIssueSweepLease(t, iss, "s-flaky", time.Hour)
	flaky.mu.Lock()
	flaky.putsFailing = 3
	flaky.mu.Unlock()

	clk.advance(2 * time.Hour)

	logs := &lockedBuffer{}
	logger := slog.New(slog.NewTextHandler(logs, nil))
	cancel, done := startSweep(t, iss, sweepTick, logger)
	t.Cleanup(func() { cancel(); <-done })

	// The wait watches the log content the assertions below count, not the store state: Expire
	// commits the expiry before it returns and runLeaseSweep logs "lease sweep" after it returns,
	// so a wait on StateExpired releases in the window where the store says expired but the log
	// line does not exist yet — exactly the window this test used to count zero success lines.
	// By the time the first success line exists, the three failures are behind it (the flaky Puts
	// ran on the first three ticks) and no further success can follow (later ticks find n == 0),
	// so both counts are settled the moment this condition releases.
	waitForSweep(t, logs, "the recovered sweep to log its success line", func() bool {
		return countLines(logs, `msg="lease sweep"`) >= 1
	})

	// The store agrees with the log: the recovered sweep did not merely write a line, it expired
	// the lease. (This is also what the wait used to poll for; asserting it here keeps the state
	// half of the proposition without making it the release condition.)
	if got, err := iss.Get(context.Background(), l.ID); err != nil || got.State != lease.StateExpired {
		t.Errorf("state after the recovered sweep = (%q, %v), want (expired, nil)", got.State, err)
	}
	if got, want := countLines(logs, `msg="lease sweep failed"`), 3; got != want {
		t.Errorf(`sweep failure lines = %d, want %d: each failing sweep must log one warning, then the next tick retries`, got, want)
	}
	if got, want := countLines(logs, `msg="lease sweep"`), 1; got != want {
		t.Errorf(`sweep success lines = %d, want %d`, got, want)
	}
}

// TestLeaseSweepIntervalDerivedFromTTL: the production ticker period is derived from the lease
// config, not fixed by a magic number. It is a twelfth of the TTL — 1h at the api.md §8.2
// default of 12h — so a lease can sit in the wrong state for at most 8.3% of its lifetime, with
// a floor so a config with a tiny TTL cannot turn the ticker into a busy loop.
func TestLeaseSweepIntervalDerivedFromTTL(t *testing.T) {
	// The default config: TTL 12h.
	iss := sweepMemoryIssuer(t, &sweepClock{t: sweepOrigin})
	if got := leaseSweepInterval(iss); got != time.Hour {
		t.Errorf("leaseSweepInterval(default 12h TTL) = %s, want 1h (TTL/12)", got)
	}

	// A TTL so small the twelfth falls under a minute must come back as the floor, not as a
	// ticker spinning hundreds of times per second.
	tinyCfg := lease.Config{TTL: time.Minute, MaxTTL: time.Hour, Port: lease.DefaultPort, Now: func() time.Time { return sweepOrigin }}
	tiny, err := lease.NewIssuer(tinyCfg, store.NewMemoryWithConfig(store.Config{}).Leases())
	if err != nil {
		t.Fatalf("lease.NewIssuer: %v", err)
	}
	if got := leaseSweepInterval(tiny); got != time.Minute {
		t.Errorf("leaseSweepInterval(1m TTL) = %s, want the 1m floor", got)
	}
}
