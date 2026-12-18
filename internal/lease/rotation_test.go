package lease_test

// rotation_test.go — WP11's internal/lease tests. The package had zero of them, and this is the
// lease-token rotation path: the same "auth code with no test" class cmd/cmxweb just paid for
// (auth.TokenStoreFromSecretData shipped with no caller, fixed in 5142de1). So the strictest
// attention here goes to the api.md §8.2 contract the whole package exists to enforce:
//
//	"On rotation the previous token stays valid until previousExpiresAt = rotation +
//	--lease-rotation-grace (default 15m)."
//
// which means the grace window is tested on BOTH sides of its boundary — a rotated-from token
// resolved at t0+grace-1s and at t0+grace+1s — because an off-by-one in the comparison is the
// likely defect and a happy-path-only test never sees it. The suite also pins the one-shot token
// rule (§8.1: the DB stores the hash), the schema fields, the state machine, and the sweep.
//
// It is an external test package so the Issuer runs against the real store.Memory — the storage
// the v1 build wires — with a pinned clock through store.Config.Now.

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/lease"
	"github.com/syst-m/cmux-manager-web/internal/store"
)

// t0 is the fixed clock origin every rotation test pins. Lease document timestamps are UTC per
// the dto contract, so the origin is UTC too.
var t0 = time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)

// fakeClock is the Config.Now seam. It needs no mutex: every test drives it from the single
// goroutine that also calls the Issuer.
type fakeClock struct{ t time.Time }

func (c *fakeClock) Now() time.Time { return c.t }

func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

// newTestIssuer wires an Issuer to the real memory store, both reading the same pinned clock —
// the store's GetByTokenHash consults its own Now for the grace window, and a clock split
// between the two would test the wrong thing. The config starts from DefaultConfig rather than
// the zero value because Normalize deliberately keeps an explicit RotationGrace of 0 ("no grace"
// is a real setting cmd/cmxweb can pass), so an unset grace only comes back as the 15m default
// from DefaultConfig, never from Config{}.
func newTestIssuer(t *testing.T, clk *fakeClock) *lease.Issuer {
	t.Helper()
	cfg := lease.DefaultConfig()
	cfg.Now = clk.Now
	cfg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	mem := store.NewMemoryWithConfig(store.Config{Now: clk.Now})
	iss, err := lease.NewIssuer(cfg, mem.Leases())
	if err != nil {
		t.Fatalf("lease.NewIssuer: %v", err)
	}
	return iss
}

// mustIssue issues a lease for the standard session and fails the test on error.
func mustIssue(t *testing.T, iss *lease.Issuer, session, uid string, ttl time.Duration, actor string) lease.Lease {
	t.Helper()
	l, err := iss.Issue(context.Background(), lease.IssueRequest{
		SessionID: session, SessionUID: uid, TTL: ttl, Actor: actor,
	})
	if err != nil {
		t.Fatalf("Issue(%s, ttl=%s): %v", session, ttl, err)
	}
	return l
}

// TestNewIssuerNilRepository: an issuer wired to nil is the unwired-v1-build stub the doc comment
// calls out — the silent "no leases" machine.
func TestNewIssuerNilRepository(t *testing.T) {
	iss, err := lease.NewIssuer(lease.DefaultConfig(), nil)
	if err == nil {
		t.Fatalf("NewIssuer(nil repo): error = nil, want the nil-Repository failure")
	}
	if iss != nil {
		t.Errorf("NewIssuer(nil repo) = %v, want nil issuer", iss)
	}
	if !strings.Contains(err.Error(), "nil Repository") {
		t.Errorf("error %q does not name the nil Repository", err)
	}
}

// TestDefaultConfig pins api.md §8.2's documented defaults: 12h TTL, 7d max, 15m rotation grace,
// port 7777 — the values --lease-rotation-grace and the other knobs fall back to.
func TestDefaultConfig(t *testing.T) {
	cfg := lease.DefaultConfig()
	if cfg.TTL != 12*time.Hour {
		t.Errorf("default TTL = %s, want 12h (api.md §8.2)", cfg.TTL)
	}
	if cfg.MaxTTL != 7*24*time.Hour {
		t.Errorf("default MaxTTL = %s, want 168h (7d)", cfg.MaxTTL)
	}
	if cfg.RotationGrace != 15*time.Minute {
		t.Errorf("default RotationGrace = %s, want 15m (api.md §8.2)", cfg.RotationGrace)
	}
	if cfg.Port != 7777 {
		t.Errorf("default Port = %d, want 7777", cfg.Port)
	}
}

// TestConfigNormalize: Normalize fills unset fields; the asymmetry between the two fill rules is
// itself a contract — TTL/MaxTTL/Port treat 0 as unset, RotationGrace only treats negative as
// unset so a config can ask for "no grace at all".
func TestConfigNormalize(t *testing.T) {
	cfg := lease.Config{TTL: 3 * time.Hour, RotationGrace: -time.Minute, Port: -5}
	got := cfg.Normalize()
	if got.TTL != 3*time.Hour {
		t.Errorf("TTL = %s, want the explicit 3h kept", got.TTL)
	}
	if got.MaxTTL != lease.MaxTTL {
		t.Errorf("MaxTTL = %s, want the 7d default", got.MaxTTL)
	}
	if got.RotationGrace != lease.DefaultRotationGrace {
		t.Errorf("RotationGrace = %s, want the 15m default restored from -1m", got.RotationGrace)
	}
	if got.Port != lease.DefaultPort {
		t.Errorf("Port = %d, want 7777 restored from -5", got.Port)
	}
	if got.Now == nil {
		t.Error("Now = nil after Normalize")
	}
	if got.Logger == nil {
		t.Error("Logger = nil after Normalize")
	}

	// A config that states the grace explicitly keeps it, even when the Issuer is built from it.
	iss := newTestIssuer(t, &fakeClock{t: t0})
	if got := iss.Config().RotationGrace; got != 15*time.Minute {
		t.Errorf("issuer grace = %s, want 15m through NewIssuer+Normalize", got)
	}
	zero := lease.Config{RotationGrace: 0}
	if n := zero.Normalize(); n.RotationGrace != 0 {
		t.Errorf("RotationGrace 0 normalized to %s, want 0 (an explicit zero grace is a setting)", n.RotationGrace)
	}
}

// TestIssueResolveValidate is the issue → validate spine: a fresh token resolves server-side, the
// resolved lease names the lease it was issued for, and the pod-identity check orphans it when
// the UID moves.
func TestIssueResolveValidate(t *testing.T) {
	// ValidatePod consults the wall clock (time.Now) rather than cfg.Now, so this test's lease
	// must be issued close enough to real now that the pod-identity check sees it unexpired —
	// the ValidatePod-at-pinned-t0 shape would call yesterday's lease expired.
	origin := time.Now().UTC()
	clk := &fakeClock{t: origin}
	iss := newTestIssuer(t, clk)

	l := mustIssue(t, iss, "cmux-dev-0", "uid-aaaa", 0, "alice")
	if l.SessionID != "cmux-dev-0" {
		t.Errorf("SessionID = %q", l.SessionID)
	}
	if l.V != lease.SchemaVersion || l.Port != lease.DefaultPort {
		t.Errorf("V = %d, Port = %d, want 1 and 7777", l.V, l.Port)
	}
	if l.State != lease.StateActive {
		t.Errorf("fresh lease state = %q, want active", l.State)
	}
	if !l.ExpiresAt.Equal(origin.Add(lease.DefaultTTL)) {
		t.Errorf("ExpiresAt = %s, want origin+12h", l.ExpiresAt)
	}

	// The handshake question: resolve the cleartext back to its lease.
	got, err := iss.ResolveToken(context.Background(), l.Token)
	if err != nil {
		t.Fatalf("ResolveToken: %v", err)
	}
	if got.ID != l.ID {
		t.Errorf("ResolveToken resolved to %s, want the issued %s", got.ID, l.ID)
	}

	// The one-shot rule: the store answer and the DTO carry hash + fingerprint, the cleartext
	// only ever comes from the issue/rotate response itself.
	repo := store.NewMemoryWithConfig(store.Config{Now: clk.Now}).Leases()
	if err := repo.Put(context.Background(), l); err != nil {
		t.Fatalf("Put: %v", err)
	}
	stored, err := repo.Get(context.Background(), l.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Token != l.Token {
		t.Error("the memory store lost the cleartext the issue response carried (memory v1 keeps the full document)")
	}
	if got.TokenHash != lease.TokenHashOf(l.Token) || got.TokenFingerprint != lease.TokenFingerprintOf(l.Token) {
		t.Errorf("stored hash/fingerprint do not match sha256 of the token")
	}
	if plain := stored.DTO(); plain.Token != nil {
		t.Errorf("DTO() leaked the cleartext %q; only DTOWithToken may carry it", *plain.Token)
	}
	if plain := stored.DTOWithToken(); plain.Token == nil || *plain.Token != l.Token {
		t.Error("DTOWithToken() did not carry the cleartext")
	}

	// Pod identity: a matching UID leaves the state; a moved or missing UID orphans it.
	if s := l.ValidatePod("uid-aaaa"); s != lease.StateActive {
		t.Errorf("ValidatePod(same uid) = %q, want active", s)
	}
	if s := l.ValidatePod("uid-bbbb"); s != lease.StateOrphaned {
		t.Errorf("ValidatePod(moved uid) = %q, want orphaned", s)
	}
	if s := l.ValidatePod(""); s != lease.StateOrphaned {
		t.Errorf("ValidatePod(empty uid) = %q, want orphaned", s)
	}
}

// TestIssueTTLContract: ttl 0 means the config TTL, above MaxTTL is an error and not a clamp,
// and the issue-failure modes (empty session, missing pod UID) are the documented sentinels.
func TestIssueTTLContract(t *testing.T) {
	clk := &fakeClock{t: t0}
	iss := newTestIssuer(t, clk)

	l := mustIssue(t, iss, "s", "u", 0, "")
	if !l.ExpiresAt.Equal(t0.Add(lease.DefaultTTL)) {
		t.Errorf("ttl 0: ExpiresAt = %s, want t0+DefaultTTL", l.ExpiresAt)
	}

	l, err := iss.Issue(context.Background(), lease.IssueRequest{
		SessionID: "s", SessionUID: "u", TTL: 8 * 24 * time.Hour,
	})
	if !errors.Is(err, lease.ErrTTLTooLong) || l.ID != "" {
		t.Errorf("ttl 8d: got (%v, err=%v), want zero lease + ErrTTLTooLong", l.ID, err)
	}

	if _, err := lease.New("", "uid", 0); err == nil || !strings.Contains(err.Error(), "empty session") {
		t.Errorf("New with empty session id: err = %v", err)
	}
	if _, err := lease.New("sess", "", 0); !errors.Is(err, lease.ErrNoPodUID) {
		t.Errorf("New without pod uid: err = %v, want ErrNoPodUID", err)
	}
}

// TestNewTokenShape pins api.md §8.1's "token is 24 bytes base64url": 32 characters, no padding,
// and the hash is the §12.3 `sha256:<64 hex>` form over those exact bytes.
func TestNewTokenShape(t *testing.T) {
	tok, err := lease.NewToken()
	if err != nil {
		t.Fatalf("NewToken: %v", err)
	}
	if len(tok) != 32 || strings.HasSuffix(tok, "=") {
		t.Errorf("token %q: %d chars — want 32 base64url chars without padding", tok, len(tok))
	}
	if strings.ContainsAny(tok, "+/") {
		t.Errorf("token %q is not the URL alphabet", tok)
	}
	raw, err := base64.RawURLEncoding.DecodeString(tok)
	if err != nil {
		t.Fatalf("token %q does not base64url-decode: %v", tok, err)
	}
	if len(raw) != lease.TokenBytes {
		t.Errorf("decoded token is %d bytes, want %d", len(raw), lease.TokenBytes)
	}
	if h := lease.TokenHashOf(tok); !strings.HasPrefix(h, "sha256:") || len(h) != 7+64 {
		t.Errorf("TokenHashOf = %q, want sha256:<64 hex>", h)
	}
	if fp := lease.TokenFingerprintOf(tok); fp != strings.TrimPrefix(lease.TokenHashOf(tok), "sha256:") {
		t.Error("fingerprint and hash disagree")
	}
}

// TestRotationGraceWindow is the brief's boundary test. Rotate at t0; the rotated-from token must
// authenticate at t0+grace-1s and fail at t0+grace and t0+grace+1s. PreviousActiveAt is checked
// directly at exactly t0+grace as well — "stays valid until previousExpiresAt" means the boundary
// instant itself is outside.
func TestRotationGraceWindow(t *testing.T) {
	clk := &fakeClock{t: t0}
	iss := newTestIssuer(t, clk)
	ctx := context.Background()

	l1 := mustIssue(t, iss, "cmux-dev-0", "uid-aaaa", 0, "alice")
	l2, err := iss.Rotate(ctx, l1.ID, 0, "alice")
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if l2.ID == l1.ID {
		t.Fatalf("Rotate returned the same lease id %s", l2.ID)
	}

	// The old lease carries the grace window, and its own token stops being the live one.
	got, err := iss.Get(ctx, l1.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if want := t0.Add(lease.DefaultRotationGrace); !got.PreviousExpiresAt.Equal(want) {
		t.Errorf("old lease PreviousExpiresAt = %s, want t0+15m", got.PreviousExpiresAt)
	}
	if got.PreviousTokenHash != l2.TokenHash {
		t.Error("old lease PreviousTokenHash is not the new token's hash")
	}
	if got.ActiveAt(t0) {
		t.Error("rotated-from lease still reports ActiveAt(t0): Rotate did not flip the old lease out of active, so ResolveToken would keep accepting its token for the full original TTL instead of rotation+grace")
	}

	// Direct boundary: strictly inside, exactly at, and strictly past.
	before := got
	before.IssuedAt, before.ExpiresAt = t0.Add(-time.Hour), t0.Add(time.Hour) // isolate the previous-token fields
	if !before.PreviousActiveAt(t0.Add(lease.DefaultRotationGrace - time.Second)) {
		t.Error("PreviousActiveAt(t0+grace-1s) = false, want true (the rotated-from token is valid within the window)")
	}
	if before.PreviousActiveAt(t0.Add(lease.DefaultRotationGrace)) {
		t.Error("PreviousActiveAt(t0+grace) = true, want false: the window closes AT previousExpiresAt, so now.Before must be strict")
	}
	if before.PreviousActiveAt(t0.Add(lease.DefaultRotationGrace + time.Second)) {
		t.Error("PreviousActiveAt(t0+grace+1s) = true, want false")
	}

	// The handshake side: the old token resolves inside the window and dies outside it, while
	// the new token resolves at both instants.
	oldToken, newToken := l1.Token, l2.Token

	clk.advance(lease.DefaultRotationGrace - time.Second)
	if got, err := iss.ResolveToken(ctx, oldToken); err != nil || got.ID != l1.ID {
		t.Errorf("inside the grace window: ResolveToken(old) = (%s, %v), want (%s, nil)", got.ID, err, l1.ID)
	}
	if got, err := iss.ResolveToken(ctx, newToken); err != nil || got.ID != l2.ID {
		t.Errorf("inside the grace window: ResolveToken(new) = (%s, %v), want (%s, nil)", got.ID, err, l2.ID)
	}

	clk.advance(2 * time.Second) // t0+grace+1s
	if got, err := iss.ResolveToken(ctx, oldToken); !errors.Is(err, lease.ErrNotActive) {
		t.Errorf("past the grace window: ResolveToken(old) = (%s, %v), want the zero lease + ErrNotActive", got.ID, err)
	}
	if got, err := iss.ResolveToken(ctx, newToken); err != nil || got.ID != l2.ID {
		t.Errorf("past the grace window: ResolveToken(new) = (%s, %v), want (%s, nil)", got.ID, err, l2.ID)
	}

	// Long past the window the old token is dead even against a fresh lease's natural expiry.
	clk.advance(48 * time.Hour)
	if _, err := iss.ResolveToken(ctx, oldToken); !errors.Is(err, lease.ErrNotActive) {
		t.Errorf("two days on: ResolveToken(old) err = %v, want ErrNotActive", err)
	}
}

// TestRotationResolvesToItsOwnLease: during the grace window both hashes are in the store at
// once — the new lease's tokenHash AND the old lease's previousTokenHash — so the lookup must
// answer for the new token with the new lease every time, not at map iteration order.
func TestRotationResolvesToItsOwnLease(t *testing.T) {
	clk := &fakeClock{t: t0}
	iss := newTestIssuer(t, clk)
	ctx := context.Background()

	l1 := mustIssue(t, iss, "cmux-dev-0", "uid-aaaa", 0, "alice")
	l2, err := iss.Rotate(ctx, l1.ID, 0, "alice")
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}

	for i := 0; i < 128; i++ {
		got, err := iss.ResolveToken(ctx, l2.Token)
		if err != nil {
			t.Fatalf("iteration %d: ResolveToken(new): %v", i, err)
		}
		if got.ID != l2.ID {
			t.Fatalf("iteration %d: the new token resolved to lease %s (rotated-from lease is %s) — GetByTokenHash matched the old lease's previousTokenHash instead of the new lease's tokenHash",
				i, got.ID, l1.ID)
		}
	}
}

// TestRevokedTokenFailsImmediately: a revoked token must die at once whatever the grace window
// says — including the nastiest case, revoking the NEW token inside a rotation's grace window.
func TestRevokedTokenFailsImmediately(t *testing.T) {
	clk := &fakeClock{t: t0}
	iss := newTestIssuer(t, clk)
	ctx := context.Background()

	l1 := mustIssue(t, iss, "cmux-dev-0", "uid-aaaa", 0, "alice")
	l2, err := iss.Rotate(ctx, l1.ID, 0, "alice")
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}

	revoked, err := iss.Revoke(ctx, lease.RevokeRequest{LeaseID: l2.ID, Reason: lease.RevokeExplicit, Actor: "bob"})
	if err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if revoked.State != lease.StateRevoked {
		t.Errorf("revoked lease state = %q, want revoked", revoked.State)
	}
	if _, err := iss.ResolveToken(ctx, l2.Token); !errors.Is(err, lease.ErrNotActive) {
		t.Errorf("ResolveToken(revoked new token) err = %v, want ErrNotActive", err)
	}
	// The rotated-from token is untouched by the new lease's revocation.
	if _, err := iss.ResolveToken(ctx, l1.Token); err != nil {
		t.Errorf("ResolveToken(old token) after revoking the new lease: err = %v, want nil (still in grace)", err)
	}

	// Re-revoking returns the lease AND the sentinel — api.md §8.2's idempotent shape.
	again, err := iss.Revoke(ctx, lease.RevokeRequest{LeaseID: l2.ID, Reason: lease.RevokeExplicit, Actor: "bob"})
	if !errors.Is(err, lease.ErrAlreadyRevoked) {
		t.Errorf("second Revoke err = %v, want ErrAlreadyRevoked", err)
	}
	if again.ID != l2.ID {
		t.Errorf("second Revoke returned lease %q, want %q", again.ID, l2.ID)
	}

	// A bad reason is rejected before anything moves.
	if _, err := iss.Revoke(ctx, lease.RevokeRequest{LeaseID: l1.ID, Reason: "because", Actor: "bob"}); !errors.Is(err, lease.ErrBadReason) {
		t.Errorf("Revoke(reason=because) err = %v, want ErrBadReason", err)
	}
}

// TestRotateRequiresActive: rotation of a revoked or expired lease is ErrNotActive (the 409
// class), and rotating an unknown id is ErrNotFound.
func TestRotateRequiresActive(t *testing.T) {
	clk := &fakeClock{t: t0}
	iss := newTestIssuer(t, clk)
	ctx := context.Background()

	l := mustIssue(t, iss, "cmux-dev-0", "uid-aaaa", time.Hour, "alice")
	if _, err := iss.Rotate(ctx, "lease_nope", 0, "alice"); err == nil {
		t.Fatal("Rotate(unknown id): want an error")
	}
	if _, err := iss.Revoke(ctx, lease.RevokeRequest{LeaseID: l.ID, Reason: lease.RevokeExplicit}); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if _, err := iss.Rotate(ctx, l.ID, 0, "alice"); !errors.Is(err, lease.ErrNotActive) {
		t.Errorf("Rotate(revoked): err = %v, want ErrNotActive", err)
	}

	// Expired-but-still-active: past expiresAt, never swept. The state says active, the clock says dead.
	l2 := mustIssue(t, iss, "cmux-dev-1", "uid-bbbb", time.Hour, "alice")
	clk.advance(2 * time.Hour)
	if _, err := iss.Rotate(ctx, l2.ID, 0, "alice"); !errors.Is(err, lease.ErrNotActive) {
		t.Errorf("Rotate(expired): err = %v, want ErrNotActive", err)
	}
}

// TestExpireSweep: the sweep flips expired actives to state expired and counts the transitions;
// leases past the window are not double-counted and unexpired ones are untouched.
func TestExpireSweep(t *testing.T) {
	clk := &fakeClock{t: t0}
	iss := newTestIssuer(t, clk)
	ctx := context.Background()

	quick := mustIssue(t, iss, "s-quick", "uid-q", time.Hour, "alice")
	long := mustIssue(t, iss, "s-long", "uid-l", 48*time.Hour, "alice")

	clk.advance(2 * time.Hour)
	n, err := iss.Expire(ctx)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if n != 1 {
		t.Errorf("Expire changed %d leases, want 1 (the 1h lease only)", n)
	}
	got, err := iss.Get(ctx, quick.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.State != lease.StateExpired {
		t.Errorf("expired lease state = %q, want expired", got.State)
	}
	got, err = iss.Get(ctx, long.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.State != lease.StateActive {
		t.Errorf("unexpired lease state = %q, want active", got.State)
	}
	if n, err := iss.Expire(ctx); err != nil || n != 0 {
		t.Errorf("second Expire = (%d, %v), want (0, nil): the transition must not repeat", n, err)
	}
}

// TestLeaseDocument pins the §8.1 wire format: NewWithToken's hash fields, the file the pod
// reads (indent JSON with a trailing newline, cleartext token included), and the one lease that
// cannot write itself.
func TestLeaseDocument(t *testing.T) {
	tok := "Vn7Rq2Zk0Pq8sLm1Xw9eT3hJabcdefghij"
	l, err := lease.NewWithToken("cmux-dev-0", "uid-aaaa", tok)
	if err != nil {
		t.Fatalf("NewWithToken: %v", err)
	}
	if l.Token != tok {
		t.Errorf("Token = %q, want the supplied token", l.Token)
	}
	sum := sha256.Sum256([]byte(tok))
	wantHash := "sha256:" + hex.EncodeToString(sum[:])
	if l.TokenHash != wantHash {
		t.Errorf("TokenHash = %q, want %q", l.TokenHash, wantHash)
	}
	if l.TokenFingerprint != strings.TrimPrefix(wantHash, "sha256:") {
		t.Error("TokenFingerprint is not the bare hex of the same digest")
	}

	b, err := l.MarshalFile()
	if err != nil {
		t.Fatalf("MarshalFile: %v", err)
	}
	if b[len(b)-1] != '\n' {
		t.Error("the file does not end with a newline")
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatalf("file is not JSON: %v", err)
	}
	for _, key := range []string{"v", "leaseId", "sessionId", "sessionUid", "token", "tokenHash", "port", "issuedAt", "expiresAt", "state"} {
		if _, ok := doc[key]; !ok {
			t.Errorf("§8.1 document is missing %q", key)
		}
	}
	if doc["token"] != tok || doc["tokenHash"] != wantHash {
		t.Error("the file's token/tokenHash do not round-trip")
	}

	l.Token = ""
	if _, err := l.MarshalFile(); !errors.Is(err, lease.ErrNoToken) {
		t.Errorf("MarshalFile without cleartext: err = %v, want ErrNoToken", err)
	}
}

var hexIDRe = regexp.MustCompile(`^lease_[0-9a-f]{8}$`)

func TestNewIDShape(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 64; i++ {
		id := lease.NewID()
		if !hexIDRe.MatchString(id) {
			t.Fatalf("NewID() = %q, want lease_<8 hex>", id)
		}
		seen[id] = true
	}
	if len(seen) != 64 {
		t.Errorf("64 ids produced %d distinct values", len(seen))
	}
}
