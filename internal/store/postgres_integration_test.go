//go:build integration

// postgres_integration_test.go — M7's round-trip suite for the Postgres driver. The file is
// the repo's second behind-the-integration-tag test alongside test/integration_test.go: same
// contract, inverted — that one skips without a cluster, this one skips without a server.
//
// The gate is $CMXW_TEST_DSN, and the tests are written to pass against **any** reachable
// Postgres, not specifically a cnpg one: OpenPostgres applies the idempotent Schema, the
// helper below clears the tables it needs, and the only server-specific surface under test is
// the one every driver shares (JSONB, timestamptz, ON CONFLICT).
//
// What is pinned here is the driver half of "a handler cannot tell which driver answered":
// the same guards, the same ErrNotFound wrapping, the same empty-slice-vs-nil return shapes
// memory_test.go pins for the memory implementation, plus the two Postgres-only facts the
// schema pays for — the leases table holds no token column (Get returns Token ""), and the
// window-filtered audit read must not be taken down by an event whose "at" does not parse.

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/lease"
	"github.com/syst-m/cmux-manager-web/internal/logx"
)

// openTestPostgres returns a store on the developer's Postgres, skipping the caller's test when
// $CMXW_TEST_DSN is unset, and clears the seven tables so repeated runs are order-independent.
func openTestPostgres(t *testing.T) *Postgres {
	t.Helper()
	dsn := os.Getenv("CMXW_TEST_DSN")
	if dsn == "" {
		t.Skipf("no $CMXW_TEST_DSN (e.g. postgres://cmxweb:cmxweb@localhost:5432/cmxweb_test): %v", skipHint())
	}
	now := func() time.Time { return t0 }
	st, err := OpenPostgres(context.Background(), Config{Driver: DriverPostgres, URL: dsn, Now: now})
	if err != nil {
		t.Fatalf("OpenPostgres($CMXW_TEST_DSN): %v", err)
	}
	p, ok := st.(*Postgres)
	if !ok {
		t.Fatalf("OpenPostgres = %T, want *Postgres", st)
	}
	t.Cleanup(func() { _ = p.Close() })
	ctx := context.Background()
	for _, table := range []string{"users", "namespace_grants", "terminal_sessions", "leases", "audit_log", "config_revisions"} {
		if _, err := p.db.ExecContext(ctx, `DELETE FROM `+table); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}
	return p
}

// skipHint names the one env var the whole suite keys on, so the skip message reads the same as
// test/integration_test.go's ("no kubeconfig at …").
func skipHint() string { return "set $CMXW_TEST_DSN to run the Postgres suite" }

func TestPostgresLeasesRoundTrip(t *testing.T) {
	p := openTestPostgres(t)
	ctx := context.Background()
	repo := p.Leases()

	l, err := lease.NewWithToken("cmux-dev-0", "uid-aaaa", "tok-a")
	if err != nil {
		t.Fatalf("lease.NewWithToken: %v", err)
	}
	// NewWithToken stamps time.Now(); timestamptz keeps microseconds, so a nanosecond-stamped
	// field would never round-trip byte-equal. Pin the timestamps the way every other test in
	// the package pins the clock — the comparison below then tests the driver, not the wall.
	l.IssuedAt, l.ExpiresAt = t0, t0.Add(12*time.Hour)
	l.PreviousTokenHash = "prev-hash"
	l.PreviousExpiresAt = t0.Add(time.Hour)
	if err := repo.Put(ctx, l); err != nil {
		t.Fatalf("Put: %v", err)
	}

	got, err := repo.Get(ctx, l.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Token != "" {
		t.Errorf("Get returned Token %q — the table stores no cleartext token (api.md §8.1)", got.Token)
	}
	got.Token = l.Token // the field the Get deliberately leaves empty; the rest must match
	if got.V != l.V || got.ID != l.ID || got.SessionID != l.SessionID || got.SessionUID != l.SessionUID ||
		got.TokenHash != l.TokenHash || got.TokenFingerprint != l.TokenFingerprint || got.Port != l.Port ||
		!got.IssuedAt.Equal(l.IssuedAt) || !got.ExpiresAt.Equal(l.ExpiresAt) ||
		got.PreviousTokenHash != l.PreviousTokenHash || !got.PreviousExpiresAt.Equal(l.PreviousExpiresAt) ||
		got.State != l.State {
		t.Errorf("Get returned %+v, want the put document (minus Token)", got)
	}

	if _, err := repo.Get(ctx, "lease-nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get(missing) err = %v, want ErrNotFound", err)
	}

	// The two-query GetByTokenHash: the exact match first…
	byHash, err := repo.GetByTokenHash(ctx, l.TokenHash)
	if err != nil {
		t.Fatalf("GetByTokenHash(exact): %v", err)
	}
	if byHash.ID != l.ID {
		t.Errorf("GetByTokenHash(exact) = %s, want %s", byHash.ID, l.ID)
	}
	// …then the grace window: the rotated lease answers for its old token while the
	// window is open (t0+1h above; the store's clock is pinned at t0).
	byPrev, err := repo.GetByTokenHash(ctx, "prev-hash")
	if err != nil {
		t.Fatalf("GetByTokenHash(grace): %v", err)
	}
	if byPrev.ID != l.ID {
		t.Errorf("GetByTokenHash(grace) = %s, want %s", byPrev.ID, l.ID)
	}
	if _, err := repo.GetByTokenHash(ctx, "never-seen"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetByTokenHash(missing) err = %v, want ErrNotFound", err)
	}

	if err := repo.Put(ctx, lease.Lease{ID: "lease-other", V: 1, SessionID: "other", TokenHash: "h2"}); err != nil {
		t.Fatalf("Put(other): %v", err)
	}
	docs, err := repo.ListBySession(ctx, "cmux-dev-0")
	if err != nil {
		t.Fatalf("ListBySession: %v", err)
	}
	if len(docs) != 1 || docs[0].ID != l.ID {
		t.Errorf("ListBySession = %+v, want only the put lease", docs)
	}

	// Sessions is beyond the lease.Repository interface, exactly as MemoryLeases.Sessions is —
	// the expiry sweep's list.
	ls, ok := repo.(*PostgresLeases)
	if !ok {
		t.Fatalf("Leases() = %T, want *PostgresLeases", repo)
	}
	if ids := ls.Sessions(ctx); len(ids) != 2 || ids[0] != "cmux-dev-0" || ids[1] != "other" {
		t.Errorf("Sessions() = %v, want [cmux-dev-0 other]", ids)
	}

	if err := repo.Delete(ctx, l.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := repo.Delete(ctx, l.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Delete(twice) err = %v, want ErrNotFound", err)
	}
}

// seedUser inserts a user row directly — the repository's write path is M8's, and an integration
// test that could only write through the repository could not seed one at all. groups goes
// through the jsonOrNull-style rule the column enforces: NOT NULL, so a nil slice encodes as
// `[]`, never as the text `null` json.Marshal would produce.
func seedUser(t *testing.T, p *Postgres, u User) {
	t.Helper()
	groups := []byte("[]")
	if u.Groups != nil {
		b, err := json.Marshal(u.Groups)
		if err != nil {
			t.Fatalf("seed user %s: encode groups: %v", u.ID, err)
		}
		groups = b
	}
	_, err := p.db.ExecContext(context.Background(), `
		INSERT INTO users (id, username, display_name, email, source, sub, groups, role, password_hash, last_seen_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		u.ID, u.Username, u.DisplayName, u.Email, u.Source, u.Sub, groups, string(u.Role),
		u.PasswordHash, nullTime(u.LastSeenAt))
	if err != nil {
		t.Fatalf("seed user %s: %v", u.ID, err)
	}
}

func TestPostgresUsersRoundTrip(t *testing.T) {
	p := openTestPostgres(t)
	ctx := context.Background()
	seen := t0.Add(-48 * time.Hour)
	seedUser(t, p, User{ID: "u-old", Username: "old", Source: "oidc", Sub: "sub-old", Groups: []string{"admins"}, Role: RoleMember, LastSeenAt: seen})
	seedUser(t, p, User{ID: "u-new", Username: "new", DisplayName: "New Person", Role: RoleMember})

	users, total, err := p.Users().List(ctx, 0, "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 2 {
		t.Fatalf("List total = %d, want 2", total)
	}
	if len(users) != 2 || users[0].ID != "u-new" || users[1].ID != "u-old" {
		t.Fatalf("List returned %+v, want u-new then u-old (newest-first)", users)
	}

	old, err := p.Users().Get(ctx, "u-old")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if old.Groups == nil || len(old.Groups) != 1 || old.Groups[0] != "admins" {
		t.Errorf("Get(u-old).Groups = %v, want [admins]", old.Groups)
	}
	if old.LastSeenAt.IsZero() || !old.LastSeenAt.Equal(seen) {
		t.Errorf("Get(u-old).LastSeenAt = %v, want %v", old.LastSeenAt, seen)
	}
	fresh, err := p.Users().Get(ctx, "u-new")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !fresh.LastSeenAt.IsZero() {
		t.Errorf("Get(u-new).LastSeenAt = %v, want the zero time", fresh.LastSeenAt)
	}
	if _, err := p.Users().Get(ctx, "u-ghost"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get(ghost) err = %v, want ErrNotFound", err)
	}

	if err := p.Users().SetRole(ctx, "u-new", RoleAdmin); err != nil {
		t.Fatalf("SetRole: %v", err)
	}
	admin, err := p.Users().Get(ctx, "u-new")
	if err != nil {
		t.Fatalf("Get after SetRole: %v", err)
	}
	if admin.Role != RoleAdmin {
		t.Errorf("role = %q, want admin", admin.Role)
	}
	if err := p.Users().SetRole(ctx, "u-new", Role("wizard")); !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("SetRole(wizard) err = %v, want ErrInvalidConfig", err)
	}
	if err := p.Users().SetRole(ctx, "u-ghost", RoleAdmin); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetRole on missing user err = %v, want ErrNotFound", err)
	}

	// F2: users.username is UNIQUE and Upsert's conflict target is (id) alone whenever the caller
	// carries an id. An explicit id no row carries while the username belongs to a different row
	// is the raw 23505 Upsert wraps — the same write memory's own rejection refuses.
	if err := p.Users().Upsert(ctx, User{ID: "u-collision", Username: "old", Role: RoleMember}); !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("Upsert(conflicting username) err = %v, want ErrInvalidConfig", err)
	}
	// The refused write left nothing behind, and a fresh username under the same id lands.
	if err := p.Users().Upsert(ctx, User{ID: "u-collision", Username: "fresh", Role: RoleMember}); err != nil {
		t.Fatalf("Upsert(fresh) after the refused collision: %v", err)
	}
}

func TestPostgresNamespaceGrantsRoundTrip(t *testing.T) {
	p := openTestPostgres(t)
	ctx := context.Background()

	if err := p.Namespaces().Put(ctx, NamespaceGrant{Namespace: "alpha", Sub: "sub-1", Username: "one"}); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if err := p.Namespaces().Put(ctx, NamespaceGrant{Namespace: "beta", Sub: "sub-1", Username: "one"}); err != nil {
		t.Fatalf("Put: %v", err)
	}
	// Upsert: the same (namespace, sub) key replaces, not duplicates.
	if err := p.Namespaces().Put(ctx, NamespaceGrant{Namespace: "beta", Sub: "sub-1", Username: "uno"}); err != nil {
		t.Fatalf("Put(upsert): %v", err)
	}

	grants, err := p.Namespaces().ListForSub(ctx, "sub-1")
	if err != nil {
		t.Fatalf("ListForSub: %v", err)
	}
	if len(grants) != 2 {
		t.Fatalf("ListForSub = %+v, want 2 grants", grants)
	}
	if grants[0].Namespace != "alpha" || grants[1].Namespace != "beta" {
		t.Errorf("ListForSub order = [%s %s], want [alpha beta]", grants[0].Namespace, grants[1].Namespace)
	}
	if grants[1].Username != "uno" {
		t.Errorf("upserted grant username = %q, want uno", grants[1].Username)
	}
	if grants[0].GrantedAt.IsZero() {
		t.Error("GrantedAt was not stamped — memory stamps, so Postgres must")
	}
	if got, err := p.Namespaces().ListForSub(ctx, "sub-nobody"); err != nil || len(got) != 0 {
		t.Errorf("ListForSub(nobody) = (%+v, %v), want empty", got, err)
	}

	// F88's bulk read, round-tripped: one read keyed on sub, each set sorted by namespace, a
	// sub with no grants absent from the map. (Skips without a cluster, like the rest of this
	// file — the statement shape is pinned untagged in postgres_test.go.)
	bulk, err := p.Namespaces().ListForSubs(ctx, []string{"sub-1", "sub-nobody"})
	if err != nil {
		t.Fatalf("ListForSubs: %v", err)
	}
	if len(bulk) != 1 {
		t.Fatalf("ListForSubs = %d entries, want 1 (sub-nobody holds nothing): %+v", len(bulk), bulk)
	}
	if got := bulk["sub-1"]; len(got) != 2 || got[0].Namespace != "alpha" || got[1].Namespace != "beta" {
		t.Errorf("ListForSubs[sub-1] = %+v, want [alpha beta] — sorted like ListForSub", got)
	}
	if empty, err := p.Namespaces().ListForSubs(ctx, nil); err != nil || len(empty) != 0 {
		t.Errorf("ListForSubs(nil) = (%+v, %v), want an empty map", empty, err)
	}

	// F111: pin the two drivers' *agreement*, the other half of the statement-shape pin in
	// postgres_test.go. Seed sub-2 in a non-alphabetical insertion order (zeta before mike) so a
	// postgres query without its ORDER BY cannot pass by coincidence — insertion order and sorted
	// order disagree here — and then require the memory driver, handed the identical seed, to
	// answer row-for-row in the same order. The memory driver is the contract: every store-level
	// test has ever seen its order.
	for _, ns := range []string{"zeta", "mike"} {
		if err := p.Namespaces().Put(ctx, NamespaceGrant{Namespace: ns, Sub: "sub-2", Username: "two"}); err != nil {
			t.Fatalf("Put(%s/sub-2): %v", ns, err)
		}
	}
	bulk2, err := p.Namespaces().ListForSubs(ctx, []string{"sub-2"})
	if err != nil {
		t.Fatalf("ListForSubs(sub-2): %v", err)
	}
	pgOrder := make([]string, 0, len(bulk2["sub-2"]))
	for _, g := range bulk2["sub-2"] {
		pgOrder = append(pgOrder, g.Namespace)
	}
	if len(pgOrder) != 2 || pgOrder[0] != "mike" || pgOrder[1] != "zeta" {
		t.Fatalf("ListForSubs[sub-2] order = %v, want [mike zeta] — the INSERT order was zeta-first", pgOrder)
	}
	mem := newMemoryNamespaceGrants(DefaultConfig())
	for _, ns := range []string{"zeta", "mike"} {
		if err := mem.Put(ctx, NamespaceGrant{Namespace: ns, Sub: "sub-2", Username: "two"}); err != nil {
			t.Fatalf("memory Put(%s/sub-2): %v", ns, err)
		}
	}
	memBulk, err := mem.ListForSubs(ctx, []string{"sub-2"})
	if err != nil {
		t.Fatalf("memory ListForSubs(sub-2): %v", err)
	}
	memOrder := make([]string, 0, len(memBulk["sub-2"]))
	for _, g := range memBulk["sub-2"] {
		memOrder = append(memOrder, g.Namespace)
	}
	if !reflect.DeepEqual(pgOrder, memOrder) {
		t.Errorf("the drivers disagree on the same seed: postgres = %v, memory = %v — they must answer alike", pgOrder, memOrder)
	}

	if err := p.Namespaces().Put(ctx, NamespaceGrant{Namespace: "", Sub: "sub-1"}); !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("Put(empty namespace) err = %v, want ErrInvalidConfig", err)
	}
	if err := p.Namespaces().Delete(ctx, "sub-1", "beta"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := p.Namespaces().Delete(ctx, "sub-1", "beta"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Delete(twice) err = %v, want ErrNotFound", err)
	}
}

func TestPostgresTerminalSessionsRoundTrip(t *testing.T) {
	p := openTestPostgres(t)
	ctx := context.Background()

	first := TerminalSession{Name: "term-a", Namespace: "ns-1", Owner: "one", Socket: "/run/a.sock"}
	if err := p.TerminalSessions().Put(ctx, first); err != nil {
		t.Fatalf("Put: %v", err)
	}
	second := TerminalSession{Name: "term-b", Namespace: "ns-2", Owner: "two"}
	if err := p.TerminalSessions().Put(ctx, second); err != nil {
		t.Fatalf("Put: %v", err)
	}
	// The minted ids and the stamped CreatedAt are the two fields Put fills when the caller
	// does not: read them back through List rather than the record we passed in.
	listed, total, err := p.TerminalSessions().List(ctx, "", 0, "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 2 || len(listed) != 2 {
		t.Fatalf("List total = %d, want 2", total)
	}
	if listed[0].Name != "term-b" || listed[1].Name != "term-a" {
		t.Fatalf("List order = [%s %s], want newest-first", listed[0].Name, listed[1].Name)
	}
	if listed[0].ID == "" || !idPrefix.MatchString(listed[0].ID) {
		t.Errorf("Put did not mint an id: %q", listed[0].ID)
	}
	if listed[0].CreatedAt.IsZero() {
		t.Error("Put did not stamp CreatedAt")
	}

	nsListed, _, err := p.TerminalSessions().List(ctx, "ns-1", 0, "")
	if err != nil {
		t.Fatalf("List(ns-1): %v", err)
	}
	if len(nsListed) != 1 || nsListed[0].Name != "term-a" {
		t.Errorf("List(ns-1) = %+v, want only term-a", nsListed)
	}

	got, err := p.TerminalSessions().Get(ctx, listed[0].ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Name != "term-b" || got.Owner != "two" || !got.LastSeenAt.IsZero() {
		t.Errorf("Get = %+v, want the put row", got)
	}
	if _, err := p.TerminalSessions().Get(ctx, "ts-ghost"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get(ghost) err = %v, want ErrNotFound", err)
	}

	// F2: terminal_sessions.name is UNIQUE and Put's conflict target is (id) alone — a write
	// that names a session another row already carries is the raw 23505 Put wraps, the same
	// refusal memory enforces itself.
	if err := p.TerminalSessions().Put(ctx, TerminalSession{Name: "term-a", Namespace: "ns-9"}); !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("Put(duplicate name) err = %v, want ErrInvalidConfig", err)
	}

	if err := p.TerminalSessions().Put(ctx, TerminalSession{}); !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("Put(empty name) err = %v, want ErrInvalidConfig", err)
	}
	if err := p.TerminalSessions().Delete(ctx, listed[0].ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := p.TerminalSessions().Delete(ctx, listed[0].ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Delete(twice) err = %v, want ErrNotFound", err)
	}
}

func TestPostgresAuditRoundTrip(t *testing.T) {
	p := openTestPostgres(t)
	ctx := context.Background()

	Append := func(ev logx.AuditEvent) error { return p.Audit().Append(ctx, ev) }
	if err := Append(logx.AuditEvent{Event: "session.start", Actor: "frank", Session: "s-1", Action: "start"}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	dur := int64(42)
	if err := Append(logx.AuditEvent{Event: "config.update", Actor: "frank", Action: "update",
		Before:     map[string]any{"replicas": 1.0},
		After:      map[string]any{"replicas": 3.0},
		DryRun:     true,
		DurationMS: &dur,
		Extra:      map[string]any{"source": "api"}}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if err := Append(logx.AuditEvent{Action: "delete", Actor: "jane", Session: "s-2"}); err != nil {
		t.Fatalf("Append: %v", err)
	}

	events, total, err := p.Audit().List(ctx, AuditQuery{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 3 || len(events) != 3 {
		t.Fatalf("List total = %d, want 3", total)
	}
	if events[0].Action != "delete" || events[2].Action != "start" {
		t.Errorf("List order wrong: newest-first violated (%s … %s)", events[0].Action, events[2].Action)
	}
	rich := events[1]
	if rich.ID == "" || rich.At == "" {
		t.Errorf("Append did not stamp id and At: %+v", rich)
	}
	if !rich.DryRun || rich.DurationMS == nil || *rich.DurationMS != 42 {
		t.Errorf("DurationMS/DryRun round-trip failed: %+v", rich)
	}
	if rich.Before["replicas"] != 1.0 || rich.After["replicas"] != 3.0 || rich.Extra["source"] != "api" {
		t.Errorf("JSONB round-trip failed: before=%v after=%v extra=%v", rich.Before, rich.After, rich.Extra)
	}
	if err := p.Audit().Append(ctx, logx.AuditEvent{}); !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("Append(neither event nor action) err = %v, want ErrInvalidConfig", err)
	}
}

func TestPostgresAuditQueryWindows(t *testing.T) {
	p := openTestPostgres(t)
	ctx := context.Background()
	day := 24 * time.Hour

	// Three events on three known dates; the window filters and the unparseable-"at" guard
	// are both exercised against one another below.
	mk := func(at time.Time, action string) {
		err := p.Audit().Append(ctx, logx.AuditEvent{Action: action, At: at.Format(time.RFC3339)})
		if err != nil {
			t.Fatalf("Append: %v", err)
		}
	}
	mk(t0.Add(-2*day), "old")
	mk(t0.Add(-1*day), "mid")
	mk(t0, "new")
	// The row that must not take the windowed read down: an At the schema accepts as text.
	if err := p.Audit().Append(ctx, logx.AuditEvent{Action: "garbage", At: "yesterday-ish"}); err != nil {
		t.Fatalf("Append: %v", err)
	}

	// Unfiltered: everything is there.
	_, total, err := p.Audit().List(ctx, AuditQuery{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 4 {
		t.Fatalf("List total = %d, want 4", total)
	}

	// Windowed: the garbage row drops out instead of erroring the query — memory's
	// matchAudit skips unparseable events, and the SQL must too.
	events, total, err := p.Audit().List(ctx, AuditQuery{From: t0.Add(-3 * day)})
	if err != nil {
		t.Fatalf("List(from): %v", err)
	}
	if total != 3 {
		t.Fatalf("List(from) total = %d, want 3 (the garbage row excluded)", total)
	}
	for _, ev := range events {
		if ev.Action == "garbage" {
			t.Error("windowed List returned the row with an unparseable At")
		}
	}

	events, _, err = p.Audit().List(ctx, AuditQuery{To: t0.Add(-2 * day)})
	if err != nil {
		t.Fatalf("List(to): %v", err)
	}
	if len(events) != 1 || events[0].Action != "old" {
		t.Errorf("List(to) = %+v, want only the old event", events)
	}

	events, _, err = p.Audit().List(ctx, AuditQuery{Session: "s-1", Action: "start"})
	if err != nil {
		t.Fatalf("List(filters): %v", err)
	}
	if len(events) != 0 {
		t.Errorf("List(session/action) = %+v, want none (that row lives in the other test's table run)", events)
	}
}

func TestPostgresConfigHistoryRoundTrip(t *testing.T) {
	p := openTestPostgres(t)
	ctx := context.Background()

	if err := p.ConfigHistory().AppendRevision(ctx, ConfigRevision{
		Target:  "config.yaml",
		Message: "scale replicas",
		Actor:   ConfigActor{ID: "u-1", Username: "frank"},
		Changes: []ConfigChange{{Path: "replicas", Before: 1.0, After: 3.0}},
	}); err != nil {
		t.Fatalf("AppendRevision: %v", err)
	}
	if err := p.ConfigHistory().AppendRevision(ctx, ConfigRevision{
		Target: "config.yaml", RevID: "rev-fixed", Message: "rotate token",
		Actor: ConfigActor{ID: "u-1", Username: "frank"},
	}); err != nil {
		t.Fatalf("AppendRevision: %v", err)
	}

	// The minted rev id must carry the same prefix the memory driver mints.
	revs, total, err := p.ConfigHistory().ListRevisions(ctx, "config.yaml", 0, "")
	if err != nil {
		t.Fatalf("ListRevisions: %v", err)
	}
	if total != 2 || len(revs) != 2 {
		t.Fatalf("ListRevisions total = %d, want 2", total)
	}
	minted := revs[1] // oldest first index is [1]: newest-first order
	if !idPrefix.MatchString(minted.RevID) {
		t.Errorf("AppendRevision did not mint a rev id: %q", minted.RevID)
	}
	if minted.At.IsZero() {
		t.Error("AppendRevision did not stamp At")
	}

	// The NOT NULL changes column: nil encodes as `[]`, never the text `null`.
	second, err := p.ConfigHistory().Revision(ctx, "rev-fixed")
	if err != nil {
		t.Fatalf("Revision: %v", err)
	}
	if len(second.Changes) != 0 {
		t.Errorf("Revision(rev-fixed).Changes = %+v, want empty", second.Changes)
	}
	if len(minted.Changes) != 1 || minted.Changes[0].Path != "replicas" {
		t.Errorf("Revision.Changes round-trip failed: %+v", minted.Changes)
	}
	if second.Actor.Username != "frank" || second.Message != "rotate token" {
		t.Errorf("Revision actor/message round-trip failed: %+v", second)
	}

	if _, err := p.ConfigHistory().Revision(ctx, "rev-ghost"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Revision(ghost) err = %v, want ErrNotFound", err)
	}
	if err := p.ConfigHistory().AppendRevision(ctx, ConfigRevision{RevID: "rev-fixed", Target: "x"}); !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("AppendRevision(duplicate rev id) err = %v, want ErrInvalidConfig", err)
	}
	if err := p.ConfigHistory().AppendRevision(ctx, ConfigRevision{}); !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("AppendRevision(no target) err = %v, want ErrInvalidConfig", err)
	}

	other, total, err := p.ConfigHistory().ListRevisions(ctx, "config.yaml", 1, "")
	if err != nil {
		t.Fatalf("ListRevisions(page): %v", err)
	}
	if total != 2 || len(other) != 1 {
		t.Errorf("ListRevisions(page) total = %d len = %d, want 2 and 1", total, len(other))
	}
	none, _, err := p.ConfigHistory().ListRevisions(ctx, "no-such-target", 0, "")
	if err != nil {
		t.Fatalf("ListRevisions(other target): %v", err)
	}
	if len(none) != 0 {
		t.Errorf("ListRevisions(other target) = %+v, want empty", none)
	}
}

// TestNamespaceGrantsSubIndex is M8/C2's Postgres half: the schema's only index whose leading
// column is not namespace-leading, and the reason it exists is that the auth resolver runs
// WHERE sub = $1 on every authenticated request.
//
// The drop-and-reapply half is what makes the index falsifiable on a reused dev server: the table
// clear above deletes rows, and an index survives a deleted schema line unnoticed. Re-applying
// Schema is exactly what OpenPostgres does on every start — if the CREATE INDEX line is gone, the
// index does not come back, and the pg_indexes probe below is the one that sees it.
//
// The EXPLAIN half pins a connection and turns enable_seqscan off inside a transaction that rolls
// back: this is not a test of what the planner *prefers* at this cardinality, but that the index
// exists and the query ListForSub runs can be served by it.
func TestNamespaceGrantsSubIndex(t *testing.T) {
	p := openTestPostgres(t)
	ctx := context.Background()

	conn, err := p.db.Conn(ctx)
	if err != nil {
		t.Fatalf("Conn: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	if _, err := conn.ExecContext(ctx, `DROP INDEX IF EXISTS namespace_grants_sub_idx`); err != nil {
		t.Fatalf("DROP INDEX: %v", err)
	}
	if _, err := conn.ExecContext(ctx, Schema); err != nil {
		t.Fatalf("re-apply Schema: %v", err)
	}
	var name string
	err = conn.QueryRowContext(ctx,
		`SELECT indexname FROM pg_indexes WHERE schemaname = current_schema() AND tablename = 'namespace_grants' AND indexname = 'namespace_grants_sub_idx'`).
		Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		t.Fatal("namespace_grants_sub_idx did not come back after DROP + re-apply of Schema — the CREATE INDEX line is missing from schema.go")
	} else if err != nil {
		t.Fatalf("pg_indexes probe: %v", err)
	}

	// Seed for the planner: 5000 grants across 500 subjects — exactly ten per subject, which the
	// read-back below asserts.
	if _, err := conn.ExecContext(ctx,
		`INSERT INTO namespace_grants (namespace, sub, username, granted_at) SELECT 'ns-' || g, 'sub-' || (g % 500), '', now() FROM generate_series(1, 5000) AS g`); err != nil {
		t.Fatalf("seed namespace_grants: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `ANALYZE namespace_grants`); err != nil {
		t.Fatalf("ANALYZE namespace_grants: %v", err)
	}

	// The data half first, through the repository itself: the index must not change the answer.
	grants, err := p.Namespaces().ListForSub(ctx, "sub-7")
	if err != nil {
		t.Fatalf("ListForSub: %v", err)
	}
	if len(grants) != 10 {
		t.Errorf("ListForSub(sub-7) = %d grants, want exactly 10 of the 5000 seeded", len(grants))
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`SET LOCAL enable_seqscan = off`); err != nil {
		t.Fatalf("SET LOCAL enable_seqscan: %v", err)
	}
	var plan string
	err = conn.QueryRowContext(ctx,
		`EXPLAIN SELECT namespace, sub, username, granted_at FROM namespace_grants WHERE sub = $1`, "sub-7").Scan(&plan)
	if err != nil {
		t.Fatalf("EXPLAIN: %v", err)
	}
	if !strings.Contains(plan, "namespace_grants_sub_idx") {
		t.Errorf("ListForSub's plan does not use the index:\n%s", plan)
	}
}

// TestLeasesSessionIDIndex is F132's Postgres half, in the same shape as TestNamespaceGrantsSubIndex:
// ListBySession's WHERE session_id = $1 had no index to use and planned as a sequential scan on a
// table that only grows, and F131's dual-spelling read took the scan twice per lease-list request.
//
// The drop-and-reapply half is what makes the index falsifiable on a reused dev server: an index
// survives a deleted schema line unnoticed, while Re-applying Schema is exactly what OpenPostgres
// does on every start — if the CREATE INDEX line is gone, the index does not come back.
//
// The EXPLAIN half pins the same transaction-rolled-back shape as the grants test. At 5000 rows
// across 500 sessions the session-index path (ten rows plus a tiny sort) dominates the only
// ordering alternative there is — a full leases_pkey scan to satisfy ORDER BY without one — so
// with enable_seqscan off the planner's choice *is* the contract being asserted.
func TestLeasesSessionIDIndex(t *testing.T) {
	p := openTestPostgres(t)
	ctx := context.Background()

	conn, err := p.db.Conn(ctx)
	if err != nil {
		t.Fatalf("Conn: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	if _, err := conn.ExecContext(ctx, `DROP INDEX IF EXISTS leases_session_id_idx`); err != nil {
		t.Fatalf("DROP INDEX: %v", err)
	}
	if _, err := conn.ExecContext(ctx, Schema); err != nil {
		t.Fatalf("re-apply Schema: %v", err)
	}
	var name string
	err = conn.QueryRowContext(ctx,
		`SELECT indexname FROM pg_indexes WHERE schemaname = current_schema() AND tablename = 'leases' AND indexname = 'leases_session_id_idx'`).
		Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		t.Fatal("leases_session_id_idx did not come back after DROP + re-apply of Schema — the CREATE INDEX line is missing from schema.go")
	} else if err != nil {
		t.Fatalf("pg_indexes probe: %v", err)
	}

	// Seed for the planner: 5000 leases across 500 sessions — exactly ten per session.
	if _, err := conn.ExecContext(ctx,
		`INSERT INTO leases (id, v, session_id, token_hash, issued_at, expires_at, state)
		 SELECT 'lease-' || g, 1, 'session-' || (g % 500), 'hash-' || g, now(), now() + interval '12 hours', 'active'
		 FROM generate_series(1, 5000) AS g`); err != nil {
		t.Fatalf("seed leases: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `ANALYZE leases`); err != nil {
		t.Fatalf("ANALYZE: %v", err)
	}

	// The data half first, through the repository itself: the index must not change the answer.
	docs, err := p.Leases().ListBySession(ctx, "session-7")
	if err != nil {
		t.Fatalf("ListBySession: %v", err)
	}
	if len(docs) != 10 {
		t.Errorf("ListBySession(session-7) = %d leases, want exactly 10 of the 5000 seeded", len(docs))
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`SET LOCAL enable_seqscan = off`); err != nil {
		t.Fatalf("SET LOCAL enable_seqscan: %v", err)
	}
	var plan string
	err = conn.QueryRowContext(ctx,
		`EXPLAIN SELECT `+leaseCols+` FROM leases WHERE session_id = $1 ORDER BY issued_at DESC, seq DESC`,
		"session-7").Scan(&plan)
	if err != nil {
		t.Fatalf("EXPLAIN: %v", err)
	}
	if !strings.Contains(plan, "leases_session_id_idx") {
		t.Errorf("ListBySession's plan does not use the index:\n%s", plan)
	}
}

// TestConfigRevisionsTargetIndex is the config-history index's Postgres half, in the same
// drop-and-reapply shape as TestLeasesSessionIDIndex: ListRevisions runs WHERE target = $1 twice
// per request against a table keyed only by seq and rev_id, so both reads were sequential scans.
// If the CREATE INDEX line is ever deleted from schema.go, the DROP below makes the index vanish
// and the re-applied Schema fails to bring it back — the pg_indexes probe is the one that sees it.
//
// The EXPLAIN half pins the same transaction-rolled-back shape. The assertion is existence and
// usability, not planner preference at this cardinality: with enable_seqscan off the composite
// index (equality on target, ordering on seq) is the only access path that serves
// WHERE target = $1 ORDER BY seq DESC.
func TestConfigRevisionsTargetIndex(t *testing.T) {
	p := openTestPostgres(t)
	ctx := context.Background()

	conn, err := p.db.Conn(ctx)
	if err != nil {
		t.Fatalf("Conn: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	if _, err := conn.ExecContext(ctx, `DROP INDEX IF EXISTS config_revisions_target_seq_idx`); err != nil {
		t.Fatalf("DROP INDEX: %v", err)
	}
	if _, err := conn.ExecContext(ctx, Schema); err != nil {
		t.Fatalf("re-apply Schema: %v", err)
	}
	var name string
	err = conn.QueryRowContext(ctx,
		`SELECT indexname FROM pg_indexes WHERE schemaname = current_schema() AND tablename = 'config_revisions' AND indexname = 'config_revisions_target_seq_idx'`).
		Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		t.Fatal("config_revisions_target_seq_idx did not come back after DROP + re-apply of Schema — the CREATE INDEX line is missing from schema.go")
	} else if err != nil {
		t.Fatalf("pg_indexes probe: %v", err)
	}

	// Seed for the planner: 5000 revisions across 500 targets — exactly ten per target.
	if _, err := conn.ExecContext(ctx,
		`INSERT INTO config_revisions (rev_id, "at", target, changes)
		 SELECT 'rev-' || g, now(), 'target-' || (g % 500), '[]' FROM generate_series(1, 5000) AS g`); err != nil {
		t.Fatalf("seed config_revisions: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `ANALYZE config_revisions`); err != nil {
		t.Fatalf("ANALYZE: %v", err)
	}

	// The data half first, through the repository itself: the index must not change the answer.
	revs, total, err := p.ConfigHistory().ListRevisions(ctx, "target-7", 50, "")
	if err != nil {
		t.Fatalf("ListRevisions(target-7): %v", err)
	}
	if total != 10 || len(revs) != 10 {
		t.Errorf("ListRevisions(target-7) = %d revisions (total %d), want exactly 10 of the 5000 seeded", len(revs), total)
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`SET LOCAL enable_seqscan = off`); err != nil {
		t.Fatalf("SET LOCAL enable_seqscan: %v", err)
	}
	var plan string
	err = conn.QueryRowContext(ctx,
		`EXPLAIN SELECT rev_id, "at", actor_id, actor_username, message, target, changes FROM config_revisions WHERE target = $1 ORDER BY seq DESC`,
		"target-7").Scan(&plan)
	if err != nil {
		t.Fatalf("EXPLAIN: %v", err)
	}
	if !strings.Contains(plan, "config_revisions_target_seq_idx") {
		t.Errorf("ListRevisions's plan does not use the index:\n%s", plan)
	}
}

// TestTerminalSessionsNamespaceIndex is the session-list index's Postgres half, same
// drop-and-reapply shape: PostgresTerminalSessions.List runs WHERE namespace = $1 twice per
// request against a table keyed only by id and name, so the filtered read was a sequential scan.
// The EXPLAIN half asserts existence and usability under enable_seqscan off, not planner
// preference at this cardinality.
func TestTerminalSessionsNamespaceIndex(t *testing.T) {
	p := openTestPostgres(t)
	ctx := context.Background()

	conn, err := p.db.Conn(ctx)
	if err != nil {
		t.Fatalf("Conn: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	if _, err := conn.ExecContext(ctx, `DROP INDEX IF EXISTS terminal_sessions_namespace_seq_idx`); err != nil {
		t.Fatalf("DROP INDEX: %v", err)
	}
	if _, err := conn.ExecContext(ctx, Schema); err != nil {
		t.Fatalf("re-apply Schema: %v", err)
	}
	var name string
	err = conn.QueryRowContext(ctx,
		`SELECT indexname FROM pg_indexes WHERE schemaname = current_schema() AND tablename = 'terminal_sessions' AND indexname = 'terminal_sessions_namespace_seq_idx'`).
		Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		t.Fatal("terminal_sessions_namespace_seq_idx did not come back after DROP + re-apply of Schema — the CREATE INDEX line is missing from schema.go")
	} else if err != nil {
		t.Fatalf("pg_indexes probe: %v", err)
	}

	// Seed for the planner: 5000 sessions across 500 namespaces — exactly ten per namespace.
	if _, err := conn.ExecContext(ctx,
		`INSERT INTO terminal_sessions (id, name, namespace, created_at)
		 SELECT 'ts-' || g, 'name-' || g, 'ns-' || (g % 500), now() FROM generate_series(1, 5000) AS g`); err != nil {
		t.Fatalf("seed terminal_sessions: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `ANALYZE terminal_sessions`); err != nil {
		t.Fatalf("ANALYZE: %v", err)
	}

	// The data half first, through the repository itself: the index must not change the answer.
	sessions, total, err := p.TerminalSessions().List(ctx, "ns-7", 50, "")
	if err != nil {
		t.Fatalf("List(ns-7): %v", err)
	}
	if total != 10 || len(sessions) != 10 {
		t.Errorf("List(ns-7) = %d sessions (total %d), want exactly 10 of the 5000 seeded", len(sessions), total)
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`SET LOCAL enable_seqscan = off`); err != nil {
		t.Fatalf("SET LOCAL enable_seqscan: %v", err)
	}
	var plan string
	err = conn.QueryRowContext(ctx,
		`EXPLAIN SELECT id, name, socket, machine, namespace, owner, created_at, last_seen_at FROM terminal_sessions WHERE namespace = $1 ORDER BY seq DESC`,
		"ns-7").Scan(&plan)
	if err != nil {
		t.Fatalf("EXPLAIN: %v", err)
	}
	if !strings.Contains(plan, "terminal_sessions_namespace_seq_idx") {
		t.Errorf("List's plan does not use the index:\n%s", plan)
	}
}
