package store

// memory_test.go — WP11's internal/store tests, extended by WP96. v1 is memory and M7 made
// Postgres real: this file drives the memory implementation — the three repositories api.md §2.1
// says v1 does not read from the cluster (leases, audit, config history) plus M7's three (users,
// namespace grants, terminal sessions), the Open() seam that decides which one, and the pagination
// contract the router's list endpoints read. The Postgres driver's own round-trip tests live in
// postgres_integration_test.go, behind the integration tag.
//
// The properties pinned here are the silent-regression kind: the pagination default (a wrong
// DefaultPageSize is a real bug class — api.md §1.3 fixes it at 50), the MaxPageSize guard
// against `?limit=1000000`, the ErrInvalidConfig/ErrNotFound sentinels the handlers map to status
// codes, and the audit record's field set (actor, action, target, the dry_run flag the confirm
// gate depends on). The go.mod boundary test moved with M7: from "no Postgres dep" to "exactly
// the driver postgres.go names" — see TestGoModCarriesExactlyTheDriversItsNamed.

import (
	"context"
	"errors"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/lease"
	"github.com/syst-m/cmux-manager-web/internal/logx"
)

// newTestStore returns a memory store with the clock pinned to at.
func newTestStore(t *testing.T, at time.Time) *Memory {
	t.Helper()
	m := NewMemoryWithConfig(Config{Now: func() time.Time { return at }})
	if m == nil {
		t.Fatal("NewMemoryWithConfig returned nil")
	}
	return m
}

var (
	revIDRe  = regexp.MustCompile(`^rev_[0-9a-f]{8}$`)
	auditID  = regexp.MustCompile(`^audit_[0-9a-f]{8}$`)
	idPrefix = regexp.MustCompile(`^[a-z]+_[0-9a-f]{8}$`)
)

// ——— Open and the v1 boundary ———

// TestOpenDrivers: Open answers the driver the config names. Empty means memory; an unknown
// string is invalid config. The postgres cases are M7's: without a DSN, invalid config; with one,
// the store opens — and since stdlib.OpenDB is lazy, a DSN nobody answers is a *successful* Open
// whose failure surfaces at the first query. So the row asserts the failure that can happen
// before any query: the malformed-DSN parse, and nothing else. (A DSN that parses but points at
// 127.0.0.1:1 is the untagged TestOpenPostgresBadDSN's territory: it must fail *at* OpenPostgres,
// through the schema apply, not at Validate.)
func TestOpenDrivers(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
		// want is the expected error identity for rows that must fail. For the malformed-DSN
		// row, wantErr says the failure must not be ErrInvalidConfig — the config is valid;
		// the DSN is not.
		want    error
		wantErr bool
	}{
		{"empty driver defaults to memory", Config{}, nil, false},
		{"memory", Config{Driver: DriverMemory}, nil, false},
		{"postgres without a DSN", Config{Driver: DriverPostgres}, ErrInvalidConfig, false},
		{"postgres with a malformed DSN", Config{Driver: DriverPostgres, URL: "://not-a-dsn"}, nil, true},
		{"unknown driver", Config{Driver: "etcd"}, ErrInvalidConfig, false},
		{"typo'd memory", Config{Driver: "Memory"}, ErrInvalidConfig, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, err := Open(context.Background(), tc.cfg)
			if tc.want == nil && !tc.wantErr {
				if err != nil {
					t.Fatalf("Open(%q): %v", tc.cfg.Driver, err)
				}
				// The assertion is on the interface, not on *Memory: Open may answer with
				// either driver's implementation, and the contract a handler sees is Store.
				if got := st.Driver(); got != DriverMemory {
					t.Errorf("Driver() = %q, want memory", got)
				}
				if err := st.Ping(context.Background()); err != nil {
					t.Errorf("Ping: %v", err)
				}
				if err := st.Close(); err != nil {
					t.Errorf("Close: %v", err)
				}
				return
			}
			if st != nil {
				t.Errorf("Open(%q) = %v, want nil store", tc.cfg.Driver, st)
			}
			if err == nil {
				t.Fatalf("Open(%q) = %v, want an error", tc.cfg.Driver, st)
			}
			if tc.wantErr {
				if errors.Is(err, ErrInvalidConfig) {
					t.Errorf("Open(%q) err = %v — the malformed DSN must fail at parse/schema time, not at Validate", tc.cfg.Driver, err)
				}
				return
			}
			if !errors.Is(err, tc.want) {
				t.Errorf("Open(%q) err = %v, not errors.Is %v", tc.cfg.Driver, err, tc.want)
			}
		})
	}
}

// TestGoModCarriesExactlyTheDriversItsNamed is the go.mod boundary test M7 replaced
// TestNoPostgresDependencyInV1 with (plan.md Q6 → plan.md §9): v1 carried no driver because the
// store opened a connection in nothing; M7 (WP96) made the postgres branch real, so the
// boundary is now narrower and load-bearing the other way — go.mod carries the driver postgres.go
// names, and exactly one driver: pgx/v5 is the dependency, and a second driver library appearing
// alongside it is the drift this catches.
func TestGoModCarriesExactlyTheDriversItsNamed(t *testing.T) {
	b, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	if !strings.Contains(string(b), "github.com/jackc/pgx/v5") {
		t.Error("go.mod lacks github.com/jackc/pgx/v5 — postgres.go's driver dependency (M7/WP96)")
	}
	for _, banned := range []string{"lib/pq", "jackc/pgconn/v", "go.opentelemetry.io/otel"} {
		if strings.Contains(string(b), banned) {
			t.Errorf("go.mod carries %q alongside pgx/v5 — postgres.go names exactly one driver; a second is drift", banned)
		}
	}
}

// ——— leases repository ———

func TestMemoryLeasesPutGetDelete(t *testing.T) {
	m := newTestStore(t, t0)
	repo := m.Leases()
	ctx := context.Background()

	l, err := lease.NewWithToken("cmux-dev-0", "uid-aaaa", "tok-a")
	if err != nil {
		t.Fatalf("NewWithToken: %v", err)
	}
	if err := repo.Put(ctx, l); err != nil {
		t.Fatalf("Put: %v", err)
	}
	got, err := repo.Get(ctx, l.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.ID != l.ID || got.TokenHash != l.TokenHash {
		t.Errorf("Get returned %+v, want the put document", got)
	}

	if _, err := repo.Get(ctx, "lease_nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get(unknown): err = %v, want ErrNotFound", err)
	}
	if err := repo.Delete(ctx, "lease_nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Delete(unknown): err = %v, want ErrNotFound", err)
	}
	if err := repo.Delete(ctx, l.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := repo.Get(ctx, l.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get after Delete: err = %v, want ErrNotFound", err)
	}

	// The two validation guards: a lease with no id or no hash is a corrupt row, not a Put.
	if err := repo.Put(ctx, lease.Lease{TokenHash: "sha256:x"}); !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("Put without id: err = %v, want ErrInvalidConfig", err)
	}
	if err := repo.Put(ctx, lease.Lease{ID: "lease_x"}); !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("Put without token hash: err = %v, want ErrInvalidConfig", err)
	}
}

func TestMemoryLeasesListBySession(t *testing.T) {
	m := newTestStore(t, t0)
	repo := m.Leases()
	ctx := context.Background()

	older, _ := lease.NewWithToken("s1", "u1", "t-old")
	older.IssuedAt = t0.Add(-time.Hour)
	newer, _ := lease.NewWithToken("s1", "u1", "t-new")
	newer.IssuedAt = t0
	other, _ := lease.NewWithToken("s2", "u2", "t-other")

	for _, l := range []lease.Lease{older, newer, other} {
		if err := repo.Put(ctx, l); err != nil {
			t.Fatalf("Put: %v", err)
		}
	}
	list, err := repo.ListBySession(ctx, "s1")
	if err != nil {
		t.Fatalf("ListBySession: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("ListBySession(s1) returned %d leases, want 2", len(list))
	}
	if list[0].ID != newer.ID || list[1].ID != older.ID {
		t.Errorf("ListBySession is not newest-first: %s then %s", list[0].ID, list[1].ID)
	}
	if list, err = repo.ListBySession(ctx, "s-none"); err != nil || len(list) != 0 {
		t.Errorf("ListBySession(unknown) = (%d leases, %v), want (0, nil)", len(list), err)
	}
}

// TestMemoryLeasesGetByTokenHash pins the handshake lookup — both halves of the post-rotation
// state. First the grace window on its own: a store holding only the rotated lease b must
// answer for b's own token and, inside the window, for the token b superseded (the value
// carried in b.PreviousTokenHash), and nothing at all once the window closes. Then the
// disambiguation the rotation actually leaves behind: with both a and b stored, a.TokenHash
// matches a.TokenHash AND b.PreviousTokenHash at once, and the lookup must resolve to a —
// the exact-match pass has to win before any grace window is considered. A single-pass
// implementation that checks both hashes in one map iteration answers this nondeterministically.
func TestMemoryLeasesGetByTokenHash(t *testing.T) {
	ctx := context.Background()

	// The grace window, with only the rotated lease stored.
	mid := newTestStore(t, t0.Add(time.Hour)) // mid-window
	b, _ := lease.NewWithToken("s", "u", "tok-b")
	b.PreviousTokenHash = "sha256:token-of-the-previous-holder"
	b.PreviousExpiresAt = t0.Add(2 * time.Hour)
	if err := mid.Leases().Put(ctx, b); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if got, err := mid.Leases().GetByTokenHash(ctx, b.TokenHash); err != nil || got.ID != b.ID {
		t.Errorf("GetByTokenHash(b.TokenHash) = (%s, %v), want (%s, nil)", got.ID, err, b.ID)
	}
	if got, err := mid.Leases().GetByTokenHash(ctx, b.PreviousTokenHash); err != nil || got.ID != b.ID {
		t.Errorf("inside the grace window: GetByTokenHash(previous) = (%s, %v), want (%s, nil)", got.ID, err, b.ID)
	}

	closed := NewMemoryWithConfig(Config{Now: func() time.Time { return t0.Add(3 * time.Hour) }})
	if err := closed.Leases().Put(ctx, b); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if _, err := closed.Leases().GetByTokenHash(ctx, b.PreviousTokenHash); !errors.Is(err, ErrNotFound) {
		t.Errorf("past the grace window: GetByTokenHash(previous) err = %v, want ErrNotFound", err)
	}

	// The disambiguation: the exact state a rotation leaves behind, both leases stored.
	both := newTestStore(t, t0.Add(time.Hour))
	a, _ := lease.NewWithToken("s", "u", "tok-a")
	b2, _ := lease.NewWithToken("s", "u", "tok-b")
	b2.PreviousTokenHash = a.TokenHash
	b2.PreviousExpiresAt = t0.Add(2 * time.Hour)
	for _, l := range []lease.Lease{a, b2} {
		if err := both.Leases().Put(ctx, l); err != nil {
			t.Fatalf("Put: %v", err)
		}
	}
	got, err := both.Leases().GetByTokenHash(ctx, a.TokenHash)
	if err != nil {
		t.Fatalf("GetByTokenHash(a.TokenHash): %v", err)
	}
	if got.ID != a.ID {
		t.Errorf("GetByTokenHash(a.TokenHash) = %s (the rotated-from lease %s is %s), want %s — the grace-window match ran before the exact-match match", got.ID, got.ID, b2.ID, a.ID)
	}

	if _, err := both.Leases().GetByTokenHash(ctx, "sha256:unknown"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetByTokenHash(unknown): err = %v, want ErrNotFound", err)
	}
}

func TestMemoryLeasesSessions(t *testing.T) {
	m := newTestStore(t, t0)
	repo := m.Leases()
	ctx := context.Background()
	for i, s := range []string{"s-b", "s-a", "s-b", "s-c"} {
		l, _ := lease.NewWithToken(s, "u", "t")
		l.ID = "lease_" + string(rune('0'+i)) + s // deterministic distinct ids
		if err := repo.Put(ctx, l); err != nil {
			t.Fatalf("Put: %v", err)
		}
	}
	got := repo.(*MemoryLeases).Sessions(ctx)
	want := []string{"s-a", "s-b", "s-c"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("Sessions() = %v, want the deduplicated sorted set %v", got, want)
	}
}

// ——— audit repository ———

func TestMemoryAuditAppend(t *testing.T) {
	m := newTestStore(t, t0)
	audit := m.Audit()
	ctx := context.Background()

	if err := audit.Append(ctx, logx.AuditEvent{}); !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("Append with neither event nor action: err = %v, want ErrInvalidConfig", err)
	}
	if err := audit.Append(ctx, logx.AuditEvent{Action: "session.restart", Actor: "alice"}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	list, total, err := audit.List(ctx, AuditQuery{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 1 || len(list) != 1 {
		t.Fatalf("List = (%d, %d), want (1, 1)", len(list), total)
	}
	if !auditID.MatchString(list[0].ID) {
		t.Errorf("Append did not mint an id: %q", list[0].ID)
	}
	if want := t0.Format(time.RFC3339); list[0].At != want {
		t.Errorf("Append stamped At = %q, want %q", list[0].At, want)
	}

	// A caller-supplied id and timestamp survive untouched.
	ev := logx.AuditEvent{ID: "audit_deadbeef", At: "2026-01-01T00:00:00Z", Event: "lease.revoke", Action: "revoke"}
	if err := audit.Append(ctx, ev); err != nil {
		t.Fatalf("Append: %v", err)
	}
	list, _, err = audit.List(ctx, AuditQuery{Action: "revoke"})
	if err != nil {
		t.Fatalf("List filtered: %v", err)
	}
	if len(list) != 1 || list[0].ID != "audit_deadbeef" {
		t.Errorf("filtered List = %+v", list)
	}
}

// TestMemoryAuditRecordFields is the confirm-gate contract: a write records actor, action,
// target and the dry_run flag, and the before/after maps ride through the repository intact so
// the §10 reader can answer "who ran what in whose shell" with the pre-change value attached.
func TestMemoryAuditRecordFields(t *testing.T) {
	m := newTestStore(t, t0)
	audit := m.Audit()
	ctx := context.Background()

	dry := logx.AuditEvent{
		Event: "session.scale", Action: "scale", Actor: "alice", ActorMode: "oidc",
		Session: "cmux-dev-0", Target: "statefulset/cmux-dev-0",
		Before: map[string]any{"replicas": 1}, After: map[string]any{"replicas": 0},
		Result: "ok", DryRun: true,
	}
	if err := audit.Append(ctx, dry); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if err := audit.Append(ctx, logx.AuditEvent{
		Event: "session.restart", Action: "restart", Actor: "bob", Result: "denied",
	}); err != nil {
		t.Fatalf("Append: %v", err)
	}

	list, _, err := audit.List(ctx, AuditQuery{Session: "cmux-dev-0", Action: "scale", Actor: "alice"})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("filtered List = %d events, want 1", len(list))
	}
	got := list[0]
	if got.Session != "cmux-dev-0" || got.Action != "scale" || got.Actor != "alice" ||
		got.ActorMode != "oidc" || got.Target != "statefulset/cmux-dev-0" || got.Result != "ok" {
		t.Errorf("the record lost a field: %+v", got)
	}
	if !got.DryRun {
		t.Error("dry_run = false on an event appended with DryRun: true — the confirm gate cannot tell a dry run from a real one")
	}
	if len(got.Before) != 1 || got.Before["replicas"] != 1 || len(got.After) != 1 {
		t.Errorf("before/after did not ride through: %v / %v", got.Before, got.After)
	}

	// The DTO projection keeps what the wire type carries.
	entry := AuditDTO(got)
	if entry.Action != "scale" || entry.Actor.Via != "oidc" || entry.SessionID == nil || *entry.SessionID != "cmux-dev-0" {
		t.Errorf("AuditDTO lost fields: %+v", entry)
	}
	if entry.Before == nil || entry.After == nil {
		t.Error("AuditDTO dropped the before/after diff")
	}
}

// TestMemoryAuditPagination: the default page size (api.md §1.3's 50), the 1000 ceiling the
// ?limit=1000000 guard needs, cursor offsets, and the error on a non-numeric cursor.
func TestMemoryAuditPagination(t *testing.T) {
	m := newTestStore(t, t0)
	audit := m.Audit()
	ctx := context.Background()
	for i := 0; i < 1001; i++ {
		if err := audit.Append(ctx, logx.AuditEvent{
			Action: "restart", Actor: "alice", Session: "s",
		}); err != nil {
			t.Fatalf("Append %d: %v", i, err)
		}
	}

	page, total, err := audit.List(ctx, AuditQuery{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 1001 {
		t.Errorf("total = %d, want 1001", total)
	}
	if len(page) != DefaultPageSize || DefaultPageSize != 50 {
		t.Errorf("default page = %d events (DefaultPageSize = %d), want 50 per api.md §1.3", len(page), DefaultPageSize)
	}

	page, _, err = audit.List(ctx, AuditQuery{Limit: 5000})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(page) != MaxPageSize || MaxPageSize != 1000 {
		t.Errorf("limit=5000 returned %d events (MaxPageSize = %d), want the 1000 ceiling", len(page), MaxPageSize)
	}

	page, _, err = audit.List(ctx, AuditQuery{Limit: 10, Cursor: "3"})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(page) != 10 {
		t.Errorf("cursor=3 limit=10 returned %d, want 10", len(page))
	}
	page, _, err = audit.List(ctx, AuditQuery{Limit: 10, Cursor: "1000"})
	if err != nil || len(page) != 1 {
		t.Errorf("cursor=1000 returned %d events (err %v), want the 1 event past the offset", len(page), err)
	}
	if page, _, err = audit.List(ctx, AuditQuery{Cursor: "99999"}); err != nil || len(page) != 0 {
		t.Errorf("cursor past the end returned %d events (err %v), want an empty page and the total", len(page), err)
	}
	if _, _, err = audit.List(ctx, AuditQuery{Cursor: "abc"}); !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("cursor=abc: err = %v, want ErrInvalidConfig", err)
	}
	if _, _, err = audit.List(ctx, AuditQuery{Cursor: "-1"}); !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("cursor=-1: err = %v, want ErrInvalidConfig", err)
	}
}

// TestMemoryAuditTimeWindow: From/To bound the window at second granularity, and an event whose
// At does not parse drops out of a windowed query rather than taking the reader down.
func TestMemoryAuditTimeWindow(t *testing.T) {
	m := newTestStore(t, t0)
	audit := m.Audit()
	ctx := context.Background()

	early := t0.Add(-2 * time.Hour).Format(time.RFC3339)
	late := t0.Add(-1 * time.Hour).Format(time.RFC3339)
	if err := audit.Append(ctx, logx.AuditEvent{Action: "restart", At: early}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if err := audit.Append(ctx, logx.AuditEvent{Action: "restart", At: late}); err != nil {
		t.Fatalf("Append: %v", err)
	}

	_, total, err := audit.List(ctx, AuditQuery{From: t0.Add(-90 * time.Minute), To: t0})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 1 {
		t.Errorf("window [t0-90m, t0] matched %d events, want the 1 inside it", total)
	}
	_, total, err = audit.List(ctx, AuditQuery{})
	if err != nil || total != 2 {
		t.Errorf("unwindowed total = %d (err %v), want 2", total, err)
	}
}

// TestMemoryAuditRingCap is the audit's F-08: Append used to grow the slice without bound, so
// every audited action pinned its event on the heap for the process's lifetime. The ring now caps
// at MaxAuditEvents and drops the oldest — and List builds its result at the page window's size,
// so the allocation scales with the page, not the store.
func TestMemoryAuditRingCap(t *testing.T) {
	st := newTestStore(t, t0)
	audit := st.Audit()
	ctx := context.Background()

	total := MaxAuditEvents + 500
	for i := 0; i < total; i++ {
		if err := audit.Append(ctx, logx.AuditEvent{
			Action: "cap.probe", Actor: "alice",
			Target: "evt-" + strconv.Itoa(i),
		}); err != nil {
			t.Fatalf("Append %d: %v", i, err)
		}
	}

	// The ring is bounded: the 500 oldest events dropped.
	_, got, err := audit.List(ctx, AuditQuery{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if got != MaxAuditEvents {
		t.Errorf("total after %d appends = %d, want the %d cap", total, got, MaxAuditEvents)
	}

	// Newest-first order survives the ring: the freshest event is the one just appended.
	page, _, err := audit.List(ctx, AuditQuery{Limit: 1})
	if err != nil {
		t.Fatalf("List(Limit 1): %v", err)
	}
	if page[0].Target != "evt-"+strconv.Itoa(total-1) {
		t.Errorf("newest event = %q, want evt-%d", page[0].Target, total-1)
	}

	// The oldest survivor: the window [total-MaxPageSize, total) in newest order ends at the
	// first event that outlived the ring, evt-(total-MaxAuditEvents).
	page, _, err = audit.List(ctx, AuditQuery{Limit: MaxPageSize, Cursor: strconv.Itoa(MaxAuditEvents - MaxPageSize)})
	if err != nil {
		t.Fatalf("List(oldest window): %v", err)
	}
	if len(page) != MaxPageSize {
		t.Fatalf("oldest window returned %d events, want %d", len(page), MaxPageSize)
	}
	if want := "evt-" + strconv.Itoa(total-MaxAuditEvents); page[MaxPageSize-1].Target != want {
		t.Errorf("oldest survivor = %q, want %q (the ring dropped the rest)", page[MaxPageSize-1].Target, want)
	}

	// List's allocation scales with the page: the returned slice holds the window and nothing
	// more. The pre-fix implementation allocated the whole store and sliced it, so the capacity
	// rode along at ~total and the assertion failed by the overflow.
	page, _, err = audit.List(ctx, AuditQuery{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if cap(page) > MaxPageSize {
		t.Errorf("default page capacity = %d, want <= MaxPageSize (%d): List is allocating "+
			"proportionally to the store, not the page (F-08)", cap(page), MaxPageSize)
	}
}

// ——— config history repository ———

func TestMemoryConfigHistory(t *testing.T) {
	m := newTestStore(t, t0)
	hist := m.ConfigHistory()
	ctx := context.Background()

	if err := hist.AppendRevision(ctx, ConfigRevision{}); !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("AppendRevision with no target: err = %v, want ErrInvalidConfig", err)
	}
	if err := hist.AppendRevision(ctx, ConfigRevision{Target: "session/cmux-dev-0"}); err != nil {
		t.Fatalf("AppendRevision: %v", err)
	}

	page, total, err := hist.ListRevisions(ctx, "session/cmux-dev-0", 0, "")
	if err != nil {
		t.Fatalf("ListRevisions: %v", err)
	}
	if total != 1 || len(page) != 1 {
		t.Fatalf("ListRevisions = (%d, %d)", len(page), total)
	}
	if !revIDRe.MatchString(page[0].RevID) {
		t.Errorf("AppendRevision did not mint a rev id: %q", page[0].RevID)
	}
	if !page[0].At.Equal(t0) {
		t.Errorf("At = %s, want the pinned clock", page[0].At)
	}

	// Duplicate ids are a corrupt row, not an overwrite.
	if err := hist.AppendRevision(ctx, ConfigRevision{RevID: page[0].RevID, Target: "other"}); !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("duplicate RevID: err = %v, want ErrInvalidConfig", err)
	}

	// Newest first across targets, target filter, and the empty-target whole-history view.
	if err := hist.AppendRevision(ctx, ConfigRevision{
		Target: "session/cmux-dev-0", Message: "second",
		Changes: []ConfigChange{{Path: "replicas", Before: 1, After: 0}},
	}); err != nil {
		t.Fatalf("AppendRevision: %v", err)
	}
	if err := hist.AppendRevision(ctx, ConfigRevision{Target: "namespace"}); err != nil {
		t.Fatalf("AppendRevision: %v", err)
	}
	page, total, err = hist.ListRevisions(ctx, "", 0, "")
	if err != nil || total != 3 || len(page) != 3 {
		t.Fatalf("empty-target ListRevisions = (%d, %d, %v), want 3 of 3", len(page), total, err)
	}
	if page[0].Target != "namespace" {
		t.Errorf("history is not newest-first: %q leads", page[0].Target)
	}
	page, total, err = hist.ListRevisions(ctx, "session/cmux-dev-0", 0, "")
	if err != nil || total != 2 {
		t.Errorf("targeted total = %d (err %v), want 2", total, err)
	}
	rev, err := hist.Revision(ctx, page[0].RevID)
	if err != nil || rev.Message != "second" {
		t.Errorf("the targeted list should lead with the second revision: Revision(%s) = (%+v, %v)", page[0].RevID, rev, err)
	}
	if _, err := hist.Revision(ctx, "rev_nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Revision(unknown): err = %v, want ErrNotFound", err)
	}

	// The DTO projections: the revision row and the diff view of the same row.
	d := ConfigRevisionDTO(rev)
	if d.RevID != rev.RevID || d.Target != "session/cmux-dev-0" || d.Message != "second" ||
		!strings.HasSuffix(d.At, "Z") {
		t.Errorf("ConfigRevisionDTO lost fields: %+v", d)
	}
	diff := ConfigDiffDTO(ConfigRevision{
		RevID: "rev_x", Target: "t",
		Changes: []ConfigChange{{Path: "replicas", Before: 1, After: 0}, {Path: "image", Before: "a", After: "b"}},
	})
	if len(diff.Changes) != 2 || diff.Changes[0].Path != "replicas" || diff.Changes[1].After != "b" {
		t.Errorf("ConfigDiffDTO lost the change set: %+v", diff.Changes)
	}
}

// ——— users repository (M8/WP99) ———

// TestMemoryUsersUpsert pins the semantics M8's Upsert owes: insert-or-replace keyed on id **or**
// username, the id minted when the caller left it empty, and the seq insertion order preserved
// across a replace. The mutation that must fail here is deleting the replace branches and leaving
// insert-only: the second upsert of the same username then appends a duplicate row instead of
// passing silently — the unique-constraint violation the Postgres driver throws and the memory
// driver has to enforce itself.
func TestMemoryUsersUpsert(t *testing.T) {
	m := newTestStore(t, t0)
	users := m.Users()
	ctx := context.Background()

	// Insert: an empty id is minted, and the row is reachable by Get and by List.
	if err := users.Upsert(ctx, User{Username: "alice", DisplayName: "Alice", Role: RoleAdmin}); err != nil {
		t.Fatalf("Upsert(insert): %v", err)
	}
	if err := users.Upsert(ctx, User{Username: "bob", Source: "oidc", Sub: "sub-bob", Role: RoleMember}); err != nil {
		t.Fatalf("Upsert(insert): %v", err)
	}
	if _, total, _ := users.List(ctx, 0, ""); total != 2 {
		t.Fatalf("List total = %d after two inserts, want 2", total)
	}

	// Replace by id: the row takes the new fields and keeps its position.
	page, _, _ := users.List(ctx, 0, "")
	var aliceRow User
	for _, u := range page {
		if u.Username == "alice" {
			aliceRow = u
		}
	}
	if aliceRow.ID == "" {
		t.Fatal("Upsert did not mint an id")
	}
	if !idPrefix.MatchString(aliceRow.ID) {
		t.Errorf("minted id %q does not match the package's id shape", aliceRow.ID)
	}
	if err := users.Upsert(ctx, User{ID: aliceRow.ID, Username: "alice", DisplayName: "Alice A.", Role: RoleMember}); err != nil {
		t.Fatalf("Upsert(replace by id): %v", err)
	}
	got, err := users.Get(ctx, aliceRow.ID)
	if err != nil {
		t.Fatalf("Get after replace-by-id: %v", err)
	}
	if got.DisplayName != "Alice A." || got.Role != RoleMember {
		t.Errorf("replace-by-id left the row stale: %+v", got)
	}

	// Replace by username: an empty id resolves to the existing row, not a second one. The
	// replace is whole-row — like Postgres' DO UPDATE SET … = EXCLUDED.* — so the caller
	// re-asserts the fields it still holds; that is what buildDeps' seeding does.
	if err := users.Upsert(ctx, User{Username: "bob", Source: "oidc", Sub: "sub-bob", DisplayName: "Bob B.", Role: RoleMember}); err != nil {
		t.Fatalf("Upsert(replace by username): %v", err)
	}
	page, total, _ := users.List(ctx, 0, "")
	if total != 2 || len(page) != 2 {
		t.Fatalf("replace-by-username left %d rows (page %d), want 2 — the insert-only mutation lands here", total, len(page))
	}
	var bobRow User
	for _, u := range page {
		if u.Username == "bob" {
			bobRow = u
		}
	}
	if bobRow.DisplayName != "Bob B." || bobRow.Sub != "sub-bob" {
		t.Errorf("replace-by-username lost fields: %+v", bobRow)
	}

	// Seq order: the replaced rows hold their original positions — bob was inserted after alice,
	// so bob is newest and leads the newest-first List even after being upserted.
	if page[0].Username != "bob" {
		t.Errorf("List order = [%s %s], want bob first: the upsert moved the row", page[0].Username, page[1].Username)
	}

	// The OIDC-only row: empty password_hash is a state the table holds, exactly as the User
	// docblock promises — the shape LocalUsers structurally refuses to index.
	if err := users.Upsert(ctx, User{Username: "carol", Source: "oidc", Sub: "sub-carol", Role: RoleReadOnly}); err != nil {
		t.Fatalf("Upsert(oidc-only): %v", err)
	}
	if _, total, _ := users.List(ctx, 0, ""); total != 3 {
		t.Fatalf("List total = %d after the OIDC-only insert, want 3", total)
	}
	// Re-upsert the OIDC row by username: still one row, still no password.
	if err := users.Upsert(ctx, User{Username: "carol", Source: "oidc", Sub: "sub-carol", Role: RoleReadOnly}); err != nil {
		t.Fatalf("Upsert(oidc-only, again): %v", err)
	}
	if _, total, _ := users.List(ctx, 0, ""); total != 3 {
		t.Errorf("List total = %d after re-upserting the OIDC row, want 3", total)
	}

	// The guard: an empty username is a corrupt write, not a row with no name.
	if err := users.Upsert(ctx, User{DisplayName: "nameless"}); !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("Upsert(empty username): err = %v, want ErrInvalidConfig", err)
	}

	// F2: the UNIQUE username. An explicit id no row carries while the username belongs to a
	// different row is a conflicting write — the error PostgresUsers.Upsert maps from a raw
	// 23505 — not a silent renaming of alice's row.
	if err := users.Upsert(ctx, User{ID: "u-collision", Username: "alice", Role: RoleMember}); !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("Upsert(conflicting username): err = %v, want ErrInvalidConfig", err)
	}
	if _, total, _ := users.List(ctx, 0, ""); total != 3 {
		t.Errorf("List total = %d after the refused conflict, want 3 — the row count must not move", total)
	}

	// LastSeenAt is the caller's to set: not stamped on insert.
	if err := users.Upsert(ctx, User{ID: "u-seen", Username: "dave", Role: RoleMember}); err != nil {
		t.Fatalf("Upsert(dave): %v", err)
	}
	dave, _ := users.Get(ctx, "u-seen")
	if !dave.LastSeenAt.IsZero() {
		t.Errorf("Upsert stamped LastSeenAt = %v; the repository does not own that clock", dave.LastSeenAt)
	}
}

// ——— namespace grants repository ———

// TestMemoryNamespaceGrantsListForSubs pins the bulk read F88 added: the §9.1 users list fills a
// whole page's User.namespaces from one ListForSubs, so the contract is the map's — one entry per
// sub that holds grants, each set sorted by namespace like ListForSub's, no entry for a sub with
// nothing, and no read at all for an empty sub set.
func TestMemoryNamespaceGrantsListForSubs(t *testing.T) {
	m := newTestStore(t, t0)
	ctx := context.Background()
	// Put in an order the sort must undo: beta before alpha, like the round-trip test.
	for _, g := range []NamespaceGrant{
		{Namespace: "beta", Sub: "sub-1", Username: "one"},
		{Namespace: "alpha", Sub: "sub-1", Username: "one"},
		{Namespace: "solo", Sub: "sub-2", Username: "two"},
		{Namespace: "elsewhere", Sub: "sub-3", Username: "three"},
	} {
		if err := m.Namespaces().Put(ctx, g); err != nil {
			t.Fatalf("Put(%s): %v", g.Namespace, err)
		}
	}

	bulk, err := m.Namespaces().ListForSubs(ctx, []string{"sub-1", "sub-2", "sub-nobody"})
	if err != nil {
		t.Fatalf("ListForSubs: %v", err)
	}
	if len(bulk) != 2 {
		t.Fatalf("ListForSubs = %d entries, want 2 (sub-nobody holds nothing)", len(bulk))
	}
	if got := bulk["sub-1"]; len(got) != 2 || got[0].Namespace != "alpha" || got[1].Namespace != "beta" {
		t.Errorf("sub-1 grants = %+v, want [alpha beta] — sorted by namespace like ListForSub", got)
	}
	if got := bulk["sub-2"]; len(got) != 1 || got[0].Namespace != "solo" || got[0].Username != "two" {
		t.Errorf("sub-2 grants = %+v, want exactly the solo/solo row", got)
	}
	if _, ok := bulk["sub-nobody"]; ok {
		t.Errorf("ListForSubs keyed a sub with no grants; a missing set must be a missing key")
	}

	// An empty sub set reads nothing and answers an empty map, not a nil.
	empty, err := m.Namespaces().ListForSubs(ctx, nil)
	if err != nil {
		t.Fatalf("ListForSubs(nil): %v", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Errorf("ListForSubs(nil) = %+v, want an empty non-nil map", empty)
	}
}

// ——— terminal sessions repository ———

// TestMemoryTerminalSessionsListUnfiltered pins the unfiltered read the wp96 review's F1 caught:
// the page walk guarded its namespace filter inside the loop — `for namespace != "" && …` — and an
// empty filter short-circuits the guard before the cursor ever decrements, so every slot of the
// page repeats the same last row. The contract is now written the way ListRevisions writes it:
// collect the matches newest-first, then window-slice the result.
func TestMemoryTerminalSessionsListUnfiltered(t *testing.T) {
	m := newTestStore(t, t0)
	terms := m.TerminalSessions()
	ctx := context.Background()

	for _, ts := range []TerminalSession{
		{Name: "term-a", Namespace: "ns-1"},
		{Name: "term-b", Namespace: "ns-2"},
	} {
		if err := terms.Put(ctx, ts); err != nil {
			t.Fatalf("Put(%s): %v", ts.Name, err)
		}
	}

	page, total, err := terms.List(ctx, "", 0, "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 2 {
		t.Fatalf("List total = %d, want 2", total)
	}
	if len(page) != 2 || page[0].Name != "term-b" || page[1].Name != "term-a" {
		names := make([]string, len(page))
		for i, s := range page {
			names[i] = s.Name
		}
		t.Errorf("unfiltered page = [%s], want [term-b term-a] — F1's repeat lands here", strings.Join(names, " "))
	}

	// The same read paged: the two pages must be disjoint.
	first, _, _ := terms.List(ctx, "", 1, "")
	second, _, _ := terms.List(ctx, "", 1, "1")
	if len(first) != 1 || len(second) != 1 || first[0].Name == second[0].Name {
		t.Errorf("paged unfiltered read = [%s], [%s], want two distinct sessions", first[0].Name, second[0].Name)
	}

	// The filtered read is the contract it always claimed to be.
	only, totalOnly, _ := terms.List(ctx, "ns-1", 0, "")
	if totalOnly != 1 || len(only) != 1 || only[0].Name != "term-a" {
		t.Errorf("List(ns-1) = %+v (total %d), want only term-a", only, totalOnly)
	}
}

// TestMemoryTerminalSessionsPutNameConflict is F2's write half: terminal_sessions.name is UNIQUE
// and Put's conflict target covers (id) alone, so a write that names a session another row
// already carries must be refused — the ErrInvalidConfig PostgresTerminalSessions.Put maps out of
// the raw 23505 — and not appended as a second row the schema would refuse. A rename by id must
// keep the refusal honest in the other direction: the moved name has to leave the old slot.
func TestMemoryTerminalSessionsPutNameConflict(t *testing.T) {
	m := newTestStore(t, t0)
	terms := m.TerminalSessions()
	ctx := context.Background()

	for _, ts := range []TerminalSession{
		{Name: "term-a", Namespace: "ns-1"},
		{Name: "term-b", Namespace: "ns-2"},
	} {
		if err := terms.Put(ctx, ts); err != nil {
			t.Fatalf("Put(%s): %v", ts.Name, err)
		}
	}

	if err := terms.Put(ctx, TerminalSession{Name: "term-a", Namespace: "ns-9"}); !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("Put(duplicate name): err = %v, want ErrInvalidConfig", err)
	}
	if _, total, _ := terms.List(ctx, "", 0, ""); total != 2 {
		t.Errorf("List total = %d after the refused conflict, want 2 — the row count must not move", total)
	}

	// Rename by id: term-a takes a new name, and the refusal must follow the name, not the slot.
	page, _, _ := terms.List(ctx, "", 0, "")
	var termA TerminalSession
	for _, s := range page {
		if s.Namespace == "ns-1" {
			termA = s
		}
	}
	if termA.ID == "" {
		t.Fatal("Put did not mint an id")
	}
	if err := terms.Put(ctx, TerminalSession{ID: termA.ID, Name: "term-renamed", Namespace: "ns-1"}); err != nil {
		t.Fatalf("Put(rename by id): %v", err)
	}
	if err := terms.Put(ctx, TerminalSession{ID: "ts-other", Name: "term-renamed", Namespace: "ns-9"}); !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("Put(duplicate of the renamed name): err = %v, want ErrInvalidConfig — the move left the name behind", err)
	}
	if _, total, _ := terms.List(ctx, "", 0, ""); total != 2 {
		t.Errorf("List total = %d after the rename, want 2", total)
	}
}

// ——— shared helpers ———

func TestStoreNewIDShape(t *testing.T) {
	seen := map[string]bool{}
	for _, prefix := range []string{"rev", "audit", "tok"} {
		id := NewID(prefix)
		if !idPrefix.MatchString(id) || !strings.HasPrefix(id, prefix+"_") {
			t.Fatalf("NewID(%q) = %q, want %s_<8 hex>", prefix, id, prefix)
		}
		seen[id] = true
	}
	if len(seen) != 3 {
		t.Errorf("three ids produced %d distinct values", len(seen))
	}
}

var t0 = time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
