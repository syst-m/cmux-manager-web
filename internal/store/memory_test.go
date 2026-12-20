package store

// memory_test.go — WP11's internal/store tests. v1.1 is Postgres; **v1 is memory**, so this is
// the driver the binary actually runs today: the three repositories api.md §2.1 says v1 does not
// read from the cluster (leases, audit, config history), the Open() seam that decides which one,
// and the pagination contract the router's list endpoints read.
//
// The properties pinned here are the silent-regression kind: the pagination default (a wrong
// DefaultPageSize is a real bug class — api.md §1.3 fixes it at 50), the MaxPageSize guard
// against `?limit=1000000`, the ErrInvalidConfig/ErrNotFound/ErrUnsupportedDriver sentinels the
// handlers map to status codes, and the audit record's field set (actor, action, target, the
// dry_run flag the confirm gate depends on). Plus the "no Postgres dep in v1" boundary, checked
// against go.mod itself so the package's own contract statement is the thing under test.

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
// string is invalid config; postgres with or without a DSN is the honest ErrUnsupportedDriver —
// the v1.1 gap stated by the package rather than a silent fallback to a process-local map.
func TestOpenDrivers(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
		want error // nil when the store opens
	}{
		{"empty driver defaults to memory", Config{}, nil},
		{"memory", Config{Driver: DriverMemory}, nil},
		{"postgres without a DSN", Config{Driver: DriverPostgres}, ErrInvalidConfig},
		{"postgres with a DSN", Config{Driver: DriverPostgres, URL: "postgres://u@h/db"}, ErrUnsupportedDriver},
		{"unknown driver", Config{Driver: "etcd"}, ErrInvalidConfig},
		{"typo'd memory", Config{Driver: "Memory"}, ErrInvalidConfig},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, err := Open(tc.cfg)
			if tc.want == nil {
				if err != nil {
					t.Fatalf("Open(%q): %v", tc.cfg.Driver, err)
				}
				mem, ok := st.(*Memory)
				if !ok {
					t.Fatalf("Open(%q) = %T, want *Memory", tc.cfg.Driver, st)
				}
				if got := mem.Driver(); got != DriverMemory {
					t.Errorf("Driver() = %q, want memory", got)
				}
				if err := mem.Ping(context.Background()); err != nil {
					t.Errorf("Ping: %v", err)
				}
				if err := mem.Close(); err != nil {
					t.Errorf("Close: %v", err)
				}
				return
			}
			if st != nil {
				t.Errorf("Open(%q) = %v, want nil store", tc.cfg.Driver, st)
			}
			if !errors.Is(err, tc.want) {
				t.Errorf("Open(%q) err = %v, not errors.Is %v", tc.cfg.Driver, err, tc.want)
			}
		})
	}
}

// TestNoPostgresDependencyInV1 is plan.md Q6's boundary made checkable: the module carries no
// pgx and no lib/pq, because v1's store opens a connection in nothing. The day go.mod gains a
// driver this test is what says the v1 boundary moved — on purpose.
func TestNoPostgresDependencyInV1(t *testing.T) {
	b, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	for _, banned := range []string{"jackc/pgx", "lib/pq", "jackc/pgconn", "go.opentelemetry.io/otel"} {
		if strings.Contains(string(b), banned) {
			t.Errorf("go.mod carries %q — the v1 store must have no Postgres driver dependency (plan.md Q6)", banned)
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
