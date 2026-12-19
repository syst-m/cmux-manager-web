package lease_test

// issuer_test.go — WP20's internal/lease tests. The first is finding 1's pin: observe() ended
// with observeSet(l.SessionID, []Lease{l}), so every caller that routes through observe — Issue,
// Revoke, Rotate and the expiry sweep — published cmxweb_leases_active from the lease it had just
// touched rather than the session's set, and the gauge could only ever read 0 or 1. The bar the
// brief set: a session holding three active leases must report 3, and the brief's minimal case —
// two issues — must report 2, where the defect read 1.
//
// Like rotation_test.go it is an external package over the real store.Memory with a pinned clock;
// the fixtures there (fakeClock, newTestIssuer, mustIssue, t0) are shared.

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/syst-m/cmux-manager-web/internal/lease"
	"github.com/syst-m/cmux-manager-web/internal/metrics"
)

// leaseGauge reads cmxweb_leases_active for one session. The gauge lives in the process registry
// shared by every test in the package, so this test owns its own session name and every assertion
// reads an absolute Set() it just caused — safe under -count=N and beside the rotation tests.
func leaseGauge(session string) float64 {
	return testutil.ToFloat64(metrics.LeasesActive.WithLabelValues(session))
}

// TestLeasesActiveGaugeCountsTheWholeSessionSet drives one session through every mutation the
// Issuer makes and asserts the gauge after each:
//
//	issue x3            → 3   (pre-fix: the gauge read 1 after the last issue)
//	rotate the third    → 3   (old lease revoked, fresh lease takes its place — the count holds)
//	revoke the first    → 2
//	advance past lease 2's TTL and sweep → 1   (pre-fix: the sweep published 0)
//
// The three leases carry different TTLs (1h, 2h, 3h) so the sweep at +2h+1s expires exactly one
// of them — the one case where the pre-fix gauge and the fixed one disagree at the end too.
func TestLeasesActiveGaugeCountsTheWholeSessionSet(t *testing.T) {
	clk := &fakeClock{t: t0}
	iss := newTestIssuer(t, clk)
	const sess = "sess-wp20"
	ctx := context.Background()

	l1 := mustIssue(t, iss, sess, "uid-wp20", time.Hour, "alice")
	if got := leaseGauge(sess); got != 1 {
		t.Errorf("cmxweb_leases_active after the first issue = %v, want 1", got)
	}

	// The brief's minimal case: a second lease for the same session. Pre-fix this reads 1 —
	// observe published the lease it had just touched, not the session's set.
	mustIssue(t, iss, sess, "uid-wp20", 2*time.Hour, "alice")
	if got := leaseGauge(sess); got != 2 {
		t.Errorf("cmxweb_leases_active after the second issue = %v, want 2 — "+
			"the gauge must describe the session's lease set, not the lease just touched (WP20 finding 1)", got)
	}

	l3 := mustIssue(t, iss, sess, "uid-wp20", 3*time.Hour, "alice")
	if got := leaseGauge(sess); got != 3 {
		t.Errorf("cmxweb_leases_active after the third issue = %v, want 3", got)
	}

	// Rotate: the old lease is superseded and the fresh one takes its place, so the count holds at 3.
	fresh, err := iss.Rotate(ctx, l3.ID, 0, "alice")
	if err != nil {
		t.Fatalf("Rotate(%s): %v", l3.ID, err)
	}
	if fresh.SessionID != sess {
		t.Errorf("rotated lease carries session %q, want %q", fresh.SessionID, sess)
	}
	if got := leaseGauge(sess); got != 3 {
		t.Errorf("cmxweb_leases_active after rotating %s = %v, want 3 — "+
			"rotation supersedes one lease with another and the count must not move", l3.ID, got)
	}

	// Revoke the first: 3 drops to 2. Pre-fix the gauge fell to 2 only by coincidence of the
	// set being one small; against a real set it described the revoked lease and read 0.
	if _, err := iss.Revoke(ctx, lease.RevokeRequest{
		LeaseID: l1.ID, Reason: lease.RevokeExplicit, Detail: "wp20", Actor: "alice",
	}); err != nil {
		t.Fatalf("Revoke(%s): %v", l1.ID, err)
	}
	if got := leaseGauge(sess); got != 2 {
		t.Errorf("cmxweb_leases_active after revoking %s = %v, want 2", l1.ID, got)
	}

	// The sweep: at t0+2h+1s only l2 (TTL 2h) is past expiry — l1 is revoked and the rotated
	// lease runs 12h. Expire transitions l2, and the gauge must then count the one survivor.
	// Pre-fix the sweep's observe published [l2] alone and the gauge read 0.
	clk.advance(2*time.Hour + time.Second)
	changed, err := iss.Expire(ctx)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if changed != 1 {
		t.Fatalf("Expire changed %d lease(s), want 1", changed)
	}
	if got := leaseGauge(sess); got != 1 {
		t.Errorf("cmxweb_leases_active after the sweep = %v, want 1 — "+
			"the sweep must publish the session's set as it stands after the transition", got)
	}
}
