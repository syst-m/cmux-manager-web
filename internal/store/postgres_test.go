package store

// postgres_test.go — the untagged third of M7's test split. postgres.go's round-trip tests need
// a server and live behind the integration tag in postgres_integration_test.go; what stays here
// is the one test that needs none: the DSN is parsed before anything dials, so a malformed DSN
// fails OpenPostgres on a machine with no Postgres at all.
//
// The file exists because of the shape OpenDB chose. sql.Open("pgx", dsn) is the one-liner, but
// it stores the DSN and defers parsing to the first connection — a typo in the manifest's secret
// surfaces as a CrashLoop-backoff's first *query* failure, wrapped three layers deep. The
// pgconn.ParseConfig → stdlib.OpenDB(*cc) pair parses at the call that builds the connection, so
// the failure names the DSN. This test is what says the pattern was chosen for its reason and not
// just named: the bad-DSN rows below must fail at OpenPostgres with no server listening.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestOpenPostgresBadDSN(t *testing.T) {
	cases := []struct {
		name string
		url  string
		// want in the error message names which side failed: the parse, or the dial the
		// schema apply had to make.
		want string
	}{
		{
			name: "not a DSN at all",
			url:  "://not-a-dsn",
			want: "parse postgres url",
		},
		{
			name: "an unknown sslmode",
			url:  "postgres://cmxweb@localhost/db?sslmode=bogus",
			want: "parse postgres url",
		},
		{
			// A DSN that parses perfectly and points at nothing: OpenDB is lazy, so the
			// failure arrives at the schema apply, still without a server.
			name: "a host that does not resolve",
			url:  "postgres://cmxweb@db-that-does-not-resolve.invalid/cmxweb_test",
			want: "apply postgres schema",
		},
		{
			// The classic closed port: nothing listens, nothing resolves ambiguously, and
			// the connect refusal arrives without root and without a firewall.
			name: "a closed port",
			url:  "postgres://cmxweb@127.0.0.1:1/cmxweb_test",
			want: "apply postgres schema",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, err := OpenPostgres(context.Background(), Config{Driver: DriverPostgres, URL: tc.url})
			if st != nil {
				// OpenPostgres closed its own pool on the schema-apply failure; Close is
				// idempotent for database/sql, but keep the assertion first so the error
				// message names what came back.
				t.Errorf("OpenPostgres(%q) = %v, want nil store", tc.url, st)
				_ = st.Close()
			}
			if err == nil {
				t.Fatalf("OpenPostgres(%q) = %v, want an error", tc.url, st)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("OpenPostgres(%q) err = %v, want it to mention %q", tc.url, err, tc.want)
			}
			// Neither row is a config rejection: Validate passed both (a DSN is present),
			// so the failure is the driver's, not the config's.
			if errors.Is(err, ErrInvalidConfig) {
				t.Errorf("OpenPostgres(%q) err wraps ErrInvalidConfig — a DSN-bearing config must fail at parse or schema time, not at Validate", tc.url)
			}
		})
	}
}

// ——— the Upsert contract (M8/WP99) ———

// The second untagged test: PostgresUsers.Upsert's statement and argument contract, captured at
// the database/sql driver seam without a server. The round-trip lives behind the integration tag;
// what must hold *everywhere* is the shape — the resolve-first SELECT, the INSERT … ON CONFLICT
// (id) DO UPDATE with userCols' column list in order, the ten arguments in column order, and
// last_seen_at as NULL unless the caller set it. A recording driver answers the resolve query with
// whatever row the test arms it with, so both the minted-id path and the resolved-id path are one
// function apart.

// recorder captures every statement a *sql.DB sends through the recording driver.
type recorder struct {
	mu    sync.Mutex
	stmts []stmtCall
	// resolvedID is the value the canned "SELECT id FROM users WHERE username" query answers
	// with; empty means it answers with no row (the user does not exist yet).
	resolvedID string
	// execErr, when set, is what every ExecContext answers with: a server that refuses the
	// write. A *pgconn.PgError with Code 23505 arms the unique-violation mapping without a
	// server in the loop.
	execErr error
	// queryRows, when armed, is what every QueryContext answers with: a canned result set for
	// the multi-column reads the resolvedID row cannot shape — F88's ListForSubs scans
	// namespace/sub/username/granted_at, four columns the "id" row never had.
	queryRows [][]driver.Value
}

type stmtCall struct {
	query string
	args  []driver.Value
}

func (r *recorder) record(q string, args []driver.NamedValue) {
	r.mu.Lock()
	defer r.mu.Unlock()
	vals := make([]driver.Value, len(args))
	for i, a := range args {
		vals[i] = a.Value
	}
	r.stmts = append(r.stmts, stmtCall{query: strings.TrimSpace(q), args: vals})
}

func (r *recorder) calls() []stmtCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]stmtCall(nil), r.stmts...)
}

// recordingDriver is a minimal driver.Conn: database/sql routes ExecContext and QueryContext
// straight to the ExecerContext/QueryerContext implementations, so Prepare/Close/Begin exist only
// to satisfy the interface.
type recordingDriver struct{}

func (recordingDriver) Open(string) (driver.Conn, error) {
	recMu.Lock()
	rec, n := recActive, recSeq
	recMu.Unlock()
	if n == 0 {
		return nil, errors.New("recording driver: no active recorder")
	}
	return &recordingConn{rec: rec}, nil
}

// recActive/recSeq: the one instance the Open above hands out. Tests arm it before sql.Open, and
// each sql.DB it gets keeps its own connection, so two tests never share a live pool.
var (
	recMu      sync.Mutex
	recActive  *recorder
	recSeq     int
	recDrivers sync.Once
)

type recordingConn struct{ rec *recorder }

func (c *recordingConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("recording driver: Prepare is not reached — ExecerContext takes precedence")
}
func (c *recordingConn) Close() error              { return nil }
func (c *recordingConn) Begin() (driver.Tx, error) { return nil, errors.New("no transactions here") }

func (c *recordingConn) ExecContext(_ context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	c.rec.record(q, args)
	c.rec.mu.Lock()
	execErr := c.rec.execErr
	c.rec.mu.Unlock()
	if execErr != nil {
		return nil, execErr
	}
	return recResult{}, nil
}

func (c *recordingConn) QueryContext(_ context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	c.rec.record(q, args)
	c.rec.mu.Lock()
	defer c.rec.mu.Unlock()
	if c.rec.queryRows != nil {
		return &recordingRows{cols: []string{"namespace", "sub", "username", "granted_at"}, vals: c.rec.queryRows}, nil
	}
	rows := [][]driver.Value(nil)
	if c.rec.resolvedID != "" {
		rows = [][]driver.Value{{c.rec.resolvedID}}
	}
	return &recordingRows{cols: []string{"id"}, vals: rows}, nil
}

// CheckNamedValue passes driver arguments through unconverted. database/sql's default converter
// rejects types like the []string ListForSubs sends as $1 before the driver ever sees them, while
// the real pool (pgx stdlib) accepts them; the recording driver exists to capture what a
// repository sends, not to re-litigate argument typing. (NamedValueChecker, not ColumnConverter:
// on the ExecerContext/QueryerContext path database/sql consults no Stmt, so the column converter
// is never reached — the connection's NamedValueChecker is the hook that runs.)
func (recordingConn) CheckNamedValue(*driver.NamedValue) error { return nil }

type recResult struct{}

func (recResult) LastInsertId() (int64, error) { return 0, nil }
func (recResult) RowsAffected() (int64, error) { return 1, nil }

type recordingRows struct {
	cols []string
	vals [][]driver.Value
	pos  int
}

func (r *recordingRows) Columns() []string { return r.cols }
func (r *recordingRows) Close() error      { return nil }
func (r *recordingRows) Next(dest []driver.Value) error {
	if r.pos >= len(r.vals) {
		return io.EOF
	}
	copy(dest, r.vals[r.pos])
	r.pos++
	return nil
}

// openRecordingDB arms the driver with rec and returns the pool every statement lands in.
func openRecordingDB(t *testing.T, rec *recorder) *sql.DB {
	t.Helper()
	recMu.Lock()
	recActive, recSeq = rec, recSeq+1
	recMu.Unlock()
	recDrivers.Do(func() { sql.Register("cmxweb-recording", recordingDriver{}) })
	db, err := sql.Open("cmxweb-recording", "recording")
	if err != nil {
		t.Fatalf("sql.Open(recording): %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// insertColumnList extracts the column list from an INSERT INTO users (…) statement.
func insertColumnList(q string) string {
	start := strings.Index(q, "INSERT INTO users (")
	if start < 0 {
		return ""
	}
	rest := q[start+len("INSERT INTO users ("):]
	end := strings.Index(rest, ")")
	if end < 0 {
		return ""
	}
	return rest[:end]
}

func TestPostgresUsersUpsertContract(t *testing.T) {
	ctx := context.Background()

	// Path 1: empty id, no row under the username — the resolve query answers with no row, so
	// the id is minted and the INSERT carries it.
	rec := &recorder{}
	db := openRecordingDB(t, rec)
	u := &PostgresUsers{cfg: Config{Now: func() time.Time { return t0 }}, db: db}

	lastSeen := t0.Add(-time.Hour).Add(3 * time.Second) // non-UTC on purpose: the arg must be UTC
	err := u.Upsert(ctx, User{
		Username:     "alice",
		DisplayName:  "Alice",
		Email:        "alice@example.test",
		Source:       "local",
		Groups:       []string{"admins"},
		Role:         RoleAdmin,
		PasswordHash: "$2a$10$deadbeef",
		LastSeenAt:   lastSeen,
	})
	if err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	calls := rec.calls()
	if len(calls) != 2 {
		t.Fatalf("Upsert sent %d statements (%q…), want the resolve-first pair", len(calls), calls[0].query)
	}
	if got := calls[0].query; got != "SELECT id FROM users WHERE username = $1" {
		t.Errorf("resolve query = %q", got)
	}
	if len(calls[0].args) != 1 || calls[0].args[0] != "alice" {
		t.Errorf("resolve args = %v, want [alice]", calls[0].args)
	}

	ins := calls[1]
	if got := insertColumnList(ins.query); got != userCols {
		t.Errorf("INSERT column list = %q, want userCols (%q)", got, userCols)
	}
	if !strings.Contains(ins.query, "ON CONFLICT (id) DO UPDATE") {
		t.Errorf("the statement must follow PostgresNamespaceGrants.Put's discipline — got:\n%s", ins.query)
	}
	if !strings.Contains(ins.query, "COALESCE(EXCLUDED.last_seen_at, users.last_seen_at)") {
		t.Errorf("last_seen_at must be COALESCE'd, not overwritten — got:\n%s", ins.query)
	}
	if len(ins.args) != 10 {
		t.Fatalf("INSERT args = %d, want 10 (userCols)", len(ins.args))
	}
	id, _ := ins.args[0].(string)
	if !idPrefix.MatchString(id) {
		t.Errorf("minted id %v does not match the package's id shape", ins.args[0])
	}
	if ins.args[1] != "alice" || ins.args[2] != "Alice" || ins.args[3] != "alice@example.test" ||
		ins.args[4] != "local" || ins.args[5] != "" || ins.args[7] != "admin" || ins.args[8] != "$2a$10$deadbeef" {
		t.Errorf("INSERT args in column order broken: %v", ins.args)
	}
	if groups, ok := ins.args[6].([]byte); !ok || string(groups) != `["admins"]` {
		t.Errorf("groups arg = %#v, want the JSON bytes [\"admins\"]", ins.args[6])
	}
	if seen, ok := ins.args[9].(time.Time); !ok || !seen.Equal(lastSeen) || seen.Location() != time.UTC {
		t.Errorf("last_seen_at arg = %#v, want the caller's %v in UTC", ins.args[9], lastSeen)
	}

	// The empty username is the same guard both drivers carry.
	if err := u.Upsert(ctx, User{}); !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("Upsert(empty username): err = %v, want ErrInvalidConfig", err)
	}

	// Path 2: the resolve query finds the row — the minted id must not appear, and a caller
	// who set nothing must send NULL for last_seen_at (nullTime's job).
	rec2 := &recorder{resolvedID: "u-resolved"}
	db2 := openRecordingDB(t, rec2)
	u2 := &PostgresUsers{cfg: Config{Now: func() time.Time { return t0 }}, db: db2}
	if err := u2.Upsert(ctx, User{Username: "bob", Role: RoleMember}); err != nil {
		t.Fatalf("Upsert(resolved): %v", err)
	}
	calls2 := rec2.calls()
	if len(calls2) != 2 {
		t.Fatalf("Upsert(resolved) sent %d statements, want 2", len(calls2))
	}
	if calls2[1].args[0] != "u-resolved" {
		t.Errorf("resolved id arg = %v, want u-resolved — the row must keep its identity", calls2[1].args[0])
	}
	if ins.args[6].([]byte) == nil || string(calls2[1].args[6].([]byte)) != "[]" {
		t.Errorf("nil groups arg = %#v, want [] (the column's own default, not NULL)", calls2[1].args[6])
	}
	if calls2[1].args[9] != nil {
		t.Errorf("last_seen_at arg = %#v, want NULL — Upsert does not own that clock", calls2[1].args[9])
	}
}

// TestPostgresNamespaceGrantsListForSubsContract is F88's untagged half: the shape the bulk read
// must send — one statement, WHERE sub = ANY($1), ORDER BY namespace, the sub slice as the single
// argument — captured at the driver seam like the Upsert contract above. If this regresses to a
// per-sub query, the users list's N+1 is back and this test says so without a cluster. The ORDER
// BY pin is F111's floor: the memory driver's sort.Slice guarantees a namespace-sorted answer, and
// without this assertion a dropped ORDER BY would leave postgres answering in arbitrary order with
// a green suite. The round-trip behind it (grouping, the UTC stamp, the two drivers agreeing)
// lives under the integration tag in postgres_integration_test.go.
func TestPostgresNamespaceGrantsListForSubsContract(t *testing.T) {
	ctx := context.Background()
	rec := &recorder{queryRows: [][]driver.Value{
		{"alpha", "sub-1", "one", t0},
		{"solo", "sub-2", "two", t0},
	}}
	db := openRecordingDB(t, rec)
	g := &PostgresNamespaceGrants{cfg: Config{Now: func() time.Time { return t0 }}, db: db}

	bulk, err := g.ListForSubs(ctx, []string{"sub-1", "sub-2"})
	if err != nil {
		t.Fatalf("ListForSubs: %v", err)
	}
	calls := rec.calls()
	if len(calls) != 1 {
		t.Fatalf("ListForSubs sent %d statements, want the one bulk read (the N+1 F88 removes): %v", len(calls), calls)
	}
	if !strings.Contains(calls[0].query, "sub = ANY($1)") {
		t.Errorf("bulk query = %q, want a single WHERE sub = ANY($1) read", calls[0].query)
	}
	// F111: the query must sort — ORDER BY namespace, after the WHERE clause, where postgres can
	// act on it. Dropping the clause, or sliding it ahead of the WHERE it would be meaningless
	// after, fails here; the memory driver's order (pinned in memory_test.go) is the contract.
	q := calls[0].query
	if !strings.Contains(q, "ORDER BY namespace") || strings.Index(q, "ORDER BY namespace") < strings.Index(q, "WHERE") {
		t.Errorf("bulk query = %q, want ORDER BY namespace after WHERE — the sort memory's sort.Slice guarantees (F111)", q)
	}
	subs, ok := calls[0].args[0].([]string)
	if !ok || len(subs) != 2 || subs[0] != "sub-1" || subs[1] != "sub-2" {
		t.Errorf("bulk args[0] = %#v, want the sub slice as the one argument", calls[0].args[0])
	}
	if len(bulk) != 2 || len(bulk["sub-1"]) != 1 || bulk["sub-1"][0].Namespace != "alpha" ||
		len(bulk["sub-2"]) != 1 || bulk["sub-2"][0].Namespace != "solo" {
		t.Errorf("ListForSubs grouped %+v, want alpha under sub-1 and solo under sub-2", bulk)
	}

	// The empty sub set must not reach the database at all.
	before := len(rec.calls())
	empty, err := g.ListForSubs(ctx, nil)
	if err != nil {
		t.Fatalf("ListForSubs(nil): %v", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Errorf("ListForSubs(nil) = %+v, want an empty non-nil map", empty)
	}
	if after := len(rec.calls()); after != before {
		t.Errorf("ListForSubs(nil) sent %d more statements; an empty sub set reads nothing", after-before)
	}
}

// TestPostgresUniqueViolationMapping is F2's untagged pair: when the server refuses a write with
// a UNIQUE violation, both writers must turn the raw 23505 into the sentinel the memory driver
// enforces itself — ErrInvalidConfig. The armed driver plays the server: the resolve query still
// answers (no row under the username) and the INSERT refuses.
func TestPostgresUniqueViolationMapping(t *testing.T) {
	ctx := context.Background()

	rec := &recorder{execErr: &pgconn.PgError{
		Code:    "23505",
		Message: `duplicate key value violates unique constraint "users_username_key"`,
	}}
	db := openRecordingDB(t, rec)
	u := &PostgresUsers{cfg: Config{Now: func() time.Time { return t0 }}, db: db}
	if err := u.Upsert(ctx, User{ID: "u-collision", Username: "alice", Role: RoleMember}); !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("Upsert under 23505: err = %v, want ErrInvalidConfig", err)
	}

	rec2 := &recorder{execErr: &pgconn.PgError{
		Code:    "23505",
		Message: `duplicate key value violates unique constraint "terminal_sessions_name_key"`,
	}}
	db2 := openRecordingDB(t, rec2)
	s := &PostgresTerminalSessions{cfg: Config{Now: func() time.Time { return t0 }}, db: db2}
	if err := s.Put(ctx, TerminalSession{Name: "term-a"}); !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("Put under 23505: err = %v, want ErrInvalidConfig", err)
	}

	// The wrap is the violation and nothing else: any other failure must surface as itself, or
	// every broken server would report a corrupt write.
	rec3 := &recorder{execErr: errors.New("disk on fire")}
	db3 := openRecordingDB(t, rec3)
	u3 := &PostgresUsers{cfg: Config{Now: func() time.Time { return t0 }}, db: db3}
	err := u3.Upsert(ctx, User{Username: "alice", Role: RoleMember})
	if err == nil || errors.Is(err, ErrInvalidConfig) {
		t.Errorf("Upsert under a non-unique failure: err = %v, want the raw error unwrapped", err)
	}
}

// TestSchemaTimeoutOutlivesPingTimeout is F3's serverless assertion: OpenPostgres's schema apply
// must not borrow the readiness probe's 2s bound. The relationship is the contract — a workload
// that re-applies the whole DDL and may wait on a peer's lock is not the workload of a probe that
// counts table rows.
func TestSchemaTimeoutOutlivesPingTimeout(t *testing.T) {
	if DefaultSchemaTimeout <= DefaultPingTimeout {
		t.Errorf("DefaultSchemaTimeout = %v, want it to outlast DefaultPingTimeout = %v", DefaultSchemaTimeout, DefaultPingTimeout)
	}
	if DefaultSchemaTimeout < 10*time.Second || DefaultSchemaTimeout > 30*time.Second {
		t.Errorf("DefaultSchemaTimeout = %v, want the review's 10–30s window", DefaultSchemaTimeout)
	}
}

// TestPostgresListBySessionTiebreak is F5's serverless assertion: the query the rotation path
// runs must break the issued_at tie explicitly. A bare ORDER BY issued_at DESC leaves same-
// instant renewals in planner-chosen order; the recording driver answers the read (empty is
// enough — the text is the contract) so the query itself is what lands under assertion.
func TestPostgresListBySessionTiebreak(t *testing.T) {
	rec := &recorder{}
	db := openRecordingDB(t, rec)
	l := &PostgresLeases{cfg: Config{Now: func() time.Time { return t0 }}, db: db}
	if _, err := l.ListBySession(context.Background(), "session-1"); err != nil {
		t.Fatalf("ListBySession: %v", err)
	}
	calls := rec.calls()
	if len(calls) != 1 {
		t.Fatalf("ListBySession sent %d statements, want 1", len(calls))
	}
	if !strings.Contains(calls[0].query, "ORDER BY issued_at DESC, seq DESC") {
		t.Errorf("ListBySession query lacks the seq tiebreak (F5):\n%s", calls[0].query)
	}
}

// TestSchemaDeclaresLeasesSessionIndex is F132's serverless assertion. The recording driver pins
// what the repository *sends*; the index lives in the DDL the driver never sees, so this is the
// const-level form of the same contract (TestSchemaTimeoutOutlivesPingTimeout's shape): the two
// halves that must stay paired — ListBySession filters on session_id, and Schema declares the
// index on the column that filter uses. Either half alone is the scan F132 filed: a WHERE with no
// index, or an index no query uses. The real-database proof (pg_indexes probe + EXPLAIN) is
// TestLeasesSessionIDIndex in postgres_integration_test.go, skipped without $CMXW_TEST_DSN.
func TestSchemaDeclaresLeasesSessionIndex(t *testing.T) {
	if !strings.Contains(Schema, "CREATE INDEX IF NOT EXISTS leases_session_id_idx ON leases (session_id);") {
		t.Errorf("Schema lacks the leases_session_id_idx CREATE INDEX line (F132) — ListBySession's " +
			"WHERE session_id = $1 plans as a sequential scan again")
	}
	// And the query the index exists for still filters on the indexed column, so the DDL line
	// above stays a pair rather than an orphan index.
	rec := &recorder{}
	db := openRecordingDB(t, rec)
	l := &PostgresLeases{cfg: Config{Now: func() time.Time { return t0 }}, db: db}
	if _, err := l.ListBySession(context.Background(), "session-1"); err != nil {
		t.Fatalf("ListBySession: %v", err)
	}
	calls := rec.calls()
	if len(calls) != 1 || !strings.Contains(calls[0].query, "WHERE session_id = $1") {
		t.Fatalf("ListBySession sent %v, want the one WHERE session_id = $1 read the index serves", calls)
	}
}

// schemaDeclaresUncommented is the stronger form of TestSchemaDeclaresLeasesSessionIndex's DDL
// half. strings.Contains passes on a `-- CREATE INDEX …` line — the statement survives in the
// const as prose while Postgres never sees it, which is precisely the falsifiability hole a pin
// is supposed to close. This checks instead that Schema contains the statement as a *live* DDL
// line: trimmed, not prefixed by a SQL comment, and equal to the statement modulo the trailing
// semicolon. What it still cannot prove is what only a cluster can: that Postgres accepts the
// statement, that the index exists in the catalog after apply, and that the planner chooses it —
// those are the drop + re-apply + pg_indexes + EXPLAIN probes in postgres_integration_test.go,
// which skip without $CMXW_TEST_DSN. No const-level check without a server proves those.
func schemaDeclaresUncommented(t *testing.T, stmt string) {
	t.Helper()
	stmt = strings.TrimSuffix(strings.TrimSpace(stmt), ";")
	for _, line := range strings.Split(Schema, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "--") {
			continue
		}
		if strings.TrimSuffix(trimmed, ";") == stmt {
			return
		}
	}
	t.Errorf("Schema has no uncommented DDL line %q — the index it declares would not be created "+
		"(a commented-out CREATE INDEX passes strings.Contains but nothing else)", stmt)
}

// TestSchemaDeclaresConfigRevisionsTargetIndex pins the config-history index pair: ListRevisions
// filters WHERE target = $1 (twice — COUNT then page) and Schema declares the index that filter
// can use. The DDL half uses schemaDeclaresUncommented, not the strings.Contains form F132's pin
// uses, so commenting the line out fails it.
func TestSchemaDeclaresConfigRevisionsTargetIndex(t *testing.T) {
	schemaDeclaresUncommented(t, "CREATE INDEX IF NOT EXISTS config_revisions_target_seq_idx ON config_revisions (target, seq)")
	rec := &recorder{}
	db := openRecordingDB(t, rec)
	h := &PostgresConfigHistory{db: db}
	// The recording driver's canned answer is a single "id" column; resolvedID "0" lets the
	// COUNT(*) read scan one zero row so ListRevisions takes its offset >= total early return
	// after one recorded statement — the text of that statement is the contract here.
	rec.resolvedID = "0"
	if _, _, err := h.ListRevisions(context.Background(), "target-1", 50, ""); err != nil {
		t.Fatalf("ListRevisions: %v", err)
	}
	calls := rec.calls()
	if len(calls) != 1 || !strings.Contains(calls[0].query, "FROM config_revisions WHERE target = $1") {
		t.Fatalf("ListRevisions sent %v, want the one WHERE target = $1 read the index serves", calls)
	}
}

// TestSchemaDeclaresTerminalSessionsNamespaceIndex pins the session-list index pair:
// PostgresTerminalSessions.List filters WHERE namespace = $1 (COUNT then page) and Schema
// declares the index that filter can use. Same uncommented-line form as above.
func TestSchemaDeclaresTerminalSessionsNamespaceIndex(t *testing.T) {
	schemaDeclaresUncommented(t, "CREATE INDEX IF NOT EXISTS terminal_sessions_namespace_seq_idx ON terminal_sessions (namespace, seq)")
	rec := &recorder{}
	db := openRecordingDB(t, rec)
	s := &PostgresTerminalSessions{db: db}
	rec.resolvedID = "0" // one zero row answers the COUNT(*), same as above
	if _, _, err := s.List(context.Background(), "ns-1", 50, ""); err != nil {
		t.Fatalf("List: %v", err)
	}
	calls := rec.calls()
	if len(calls) != 1 || !strings.Contains(calls[0].query, "FROM terminal_sessions WHERE namespace = $1") {
		t.Fatalf("List sent %v, want the one WHERE namespace = $1 read the index serves", calls)
	}
}

// TestRedactDSNAndTheBadDSNMessage is F6's assertion pair: the redactor's own shapes, and the
// guarantee that matters at the log — a manifest secret that failed to parse names the DSN in the
// error without printing the password.
func TestRedactDSNAndTheBadDSNMessage(t *testing.T) {
	cases := []struct{ in, want string }{
		{"postgres://cmxweb:s3cr3t@localhost/db", "postgres://cmxweb:***@localhost/db"},
		{"postgres://cmxweb:s3cr3t@db:5432/cmxweb?sslmode=verify-full", "postgres://cmxweb:***@db:5432/cmxweb?sslmode=verify-full"},
		{"postgres://cmxweb@localhost/db", "postgres://cmxweb@localhost/db"}, // no password: untouched
		{"://not-a-dsn", "://not-a-dsn"},                                              // no userinfo at all
		{"postgres://cmxweb:pw@host/db@weird", "postgres://cmxweb:***@host/db@weird"}, // first @ wins
	}
	for _, tc := range cases {
		if got := redactDSN(tc.in); got != tc.want {
			t.Errorf("redactDSN(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// The error half: a DSN that carries a password and fails the parse must name itself in the
	// message with the password masked.
	st, err := OpenPostgres(context.Background(), Config{Driver: DriverPostgres, URL: "postgres://cmxweb:s3cr3t@localhost:1/cmxweb_test?sslmode=bogus"})
	if st != nil {
		_ = st.Close()
		t.Errorf("OpenPostgres returned %v, want nil on a parse failure", st)
	}
	if err == nil {
		t.Fatal("OpenPostgres on a bogus DSN = nil error")
	}
	if strings.Contains(err.Error(), "s3cr3t") {
		t.Errorf("the parse error printed the password: %v", err)
	}
	if !strings.Contains(err.Error(), "cmxweb:***@localhost") {
		t.Errorf("the parse error did not name the redacted DSN: %v", err)
	}
}

// TestAuditWhereGuardsTheCast is F7's assertion: the window bounds may short-circuit the shape
// guard only through a construct with the evaluation order *promised* — CASE WHEN — because SQL's
// AND gives no such guarantee and the planner is free to cast a bad row first. auditWhere is a
// package-level function, so the query text lands under assertion directly, with no server.
func TestAuditWhereGuardsTheCast(t *testing.T) {
	from := t0.Add(-24 * time.Hour)
	to := t0.Add(24 * time.Hour)
	where, args := auditWhere(AuditQuery{From: from, To: to})
	if len(args) != 2 {
		t.Fatalf("auditWhere sent %d args, want 2", len(args))
	}
	if got := strings.Count(where, `CASE WHEN "at" ~ `); got != 2 {
		t.Errorf("auditWhere has %d CASE-guarded casts, want 2:\n%s", got, where)
	}
	if strings.Contains(where, `AND "at"::timestamptz`) {
		t.Errorf("auditWhere still spells the guard as regex AND cast — evaluation order unpromised:\n%s", where)
	}
	if !strings.Contains(where, `THEN "at"::timestamptz >= $1 ELSE FALSE END`) ||
		!strings.Contains(where, `THEN "at"::timestamptz <= $2 ELSE FALSE END`) {
		t.Errorf("the CASE arms lost their comparison or ELSE FALSE:\n%s", where)
	}
}
