package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/syst-m/cmux-manager-web/internal/lease"
	"github.com/syst-m/cmux-manager-web/internal/logx"
)

// postgres.go is M7's implementation of Store: the same six repositories memory.go carries, over
// the cnpg Cluster WP95 ships.
//
// The rule the two files share is that **a handler cannot tell which driver answered**: same
// method sets, same return shapes, same ErrNotFound wrapping, same guards. The memory
// implementations are what `go test ./...` exercises (this file's tests sit behind the
// integration tag), so every behavior pinned in memory_test.go is a behavior claimed for this
// driver too.
//
// Two deliberate shapes:
//
//   - The connection is built pgx.ParseConfig(dsn) → stdlib.OpenDB(*cc), **not**
//     sql.Open("pgx", dsn): a malformed DSN fails at the call that built it, with no server
//     listening. TestOpenPostgresBadDSN (postgres_test.go, untagged) is the proof the pattern was
//     chosen for its reason and not just named. OpenDB is lazy — it does not dial — and ships
//     database/sql's defaults (unlimited open connections, 2 idle), so the pool bounds are set
//     here, explicitly.
//   - The leases table stores no cleartext token (api.md §8.1: a UI that could re-read it is a
//     token-export machine), so a Postgres Get returns an empty Token field by design and
//     lease.DTOWithToken remains the only cleartext path.

// Postgres is the Postgres Store. The repositories are thin: each holds the pool and the clock,
// and translates between rows and the domain structs the memory driver returns.
type Postgres struct {
	cfg        Config
	db         *sql.DB
	leases     *PostgresLeases
	audit      *PostgresAudit
	history    *PostgresConfigHistory
	users      *PostgresUsers
	namespaces *PostgresNamespaceGrants
	terminals  *PostgresTerminalSessions
}

// OpenPostgres opens the Postgres store cfg describes: parses the DSN, bounds the pool, and
// applies the schema. Schema verification lives here rather than in Ping — a per-table probe in
// /readyz would be six queries per probe per pod, and folding a migration failure into readiness
// turns a schema problem into a flapping endpoint. ctx bounds the schema apply.
func OpenPostgres(ctx context.Context, cfg Config) (Store, error) {
	cfg = cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	// pgx.ParseConfig — not pgconn.ParseConfig wrapped in a ConnConfig literal — because the
	// ConnConfig created-by-ParseConfig flag is unexported: a hand-built literal panics at the
	// first connect ("config must be created by ParseConfig").
	cc, err := pgx.ParseConfig(cfg.URL)
	if err != nil {
		// redactDSN, not the bare URL (F6): the parse fails *before* ConnConfig exists, so
		// cc.Host/cc.Database cannot name the target — the error is the one place the raw DSN
		// reaches the log, and a bad DSN from the manifest's secret usually carries the password
		// in its userinfo. The error must say which DSN broke without re-printing the credential.
		return nil, fmt.Errorf("store: parse postgres url %q: %w", truncate(redactDSN(cfg.URL), 64), err)
	}
	db := stdlib.OpenDB(*cc)
	pool := cfg.PoolSize
	if pool <= 0 {
		pool = DefaultPoolSize
	}
	db.SetMaxOpenConns(pool)
	idle := pool / 2
	if idle < 2 {
		idle = 2
	}
	db.SetMaxIdleConns(idle)
	// The lifetime is the one that costs an outage to discover unaided: a cnpg switchover demotes
	// a pod, and a pooled connection to the demoted replica keeps getting handed out.
	db.SetConnMaxLifetime(time.Hour)

	p := &Postgres{
		cfg:        cfg,
		db:         db,
		leases:     &PostgresLeases{cfg: cfg, db: db},
		audit:      &PostgresAudit{cfg: cfg, db: db},
		history:    &PostgresConfigHistory{cfg: cfg, db: db},
		users:      &PostgresUsers{cfg: cfg, db: db},
		namespaces: &PostgresNamespaceGrants{cfg: cfg, db: db},
		terminals:  &PostgresTerminalSessions{cfg: cfg, db: db},
	}
	// DefaultSchemaTimeout, not DefaultPingTimeout: the probe and the apply are different
	// workloads (F3) — see the constant's note.
	applyCtx, cancel := context.WithTimeout(ctx, DefaultSchemaTimeout)
	defer cancel()
	if _, err := db.ExecContext(applyCtx, Schema); err != nil {
		// The schema never landed: the pool goes away with the error, not with the caller.
		_ = db.Close()
		return nil, fmt.Errorf("store: apply postgres schema: %w", err)
	}
	return p, nil
}

// Leases returns the lease repository.
func (p *Postgres) Leases() lease.Repository { return p.leases }

// Audit returns the audit-log repository.
func (p *Postgres) Audit() AuditRepository { return p.audit }

// ConfigHistory returns the config-revision repository.
func (p *Postgres) ConfigHistory() ConfigRepository { return p.history }

// Users returns the user repository.
func (p *Postgres) Users() UsersRepository { return p.users }

// Namespaces returns the namespace-grant repository.
func (p *Postgres) Namespaces() NamespaceRepository { return p.namespaces }

// TerminalSessions returns the terminal-session metadata repository.
func (p *Postgres) TerminalSessions() TerminalSessionRepository { return p.terminals }

// Driver reports DriverPostgres.
func (p *Postgres) Driver() Driver { return DriverPostgres }

// Ping is the readiness probe's datastore half: a bounded PingContext, because the probe must not
// be able to hang the pod.
func (p *Postgres) Ping(ctx context.Context) error {
	pingCtx, cancel := context.WithTimeout(ctx, DefaultPingTimeout)
	defer cancel()
	if err := p.db.PingContext(pingCtx); err != nil {
		return fmt.Errorf("store: ping postgres: %w", err)
	}
	return nil
}

// Close drains the pool.
func (p *Postgres) Close() error { return p.db.Close() }

var _ Store = (*Postgres)(nil)

// ——— leases ———

// leaseCols is the column list every leases read scans, in one place: the struct order
// (v, id, …) minus the token, which the table never holds.
const leaseCols = `id, v, session_id, session_uid, token_hash, token_fingerprint, port,
	issued_at, expires_at, previous_token_hash, previous_expires_at, state`

// scanLease scans one lease row. Token stays the empty string — by design (api.md §8.1).
func scanLease(scan func(dest ...any) error) (lease.Lease, error) {
	var (
		l           lease.Lease
		prevExpires sql.NullTime
	)
	if err := scan(&l.ID, &l.V, &l.SessionID, &l.SessionUID, &l.TokenHash, &l.TokenFingerprint,
		&l.Port, &l.IssuedAt, &l.ExpiresAt, &l.PreviousTokenHash, &prevExpires, &l.State); err != nil {
		return lease.Lease{}, err
	}
	if prevExpires.Valid {
		l.PreviousExpiresAt = prevExpires.Time
	}
	return l, nil
}

// PostgresLeases is the Postgres lease.Repository.
type PostgresLeases struct {
	cfg Config
	db  *sql.DB
}

// Put inserts or replaces a lease, with the same two guards MemoryLeases.Put carries.
func (l *PostgresLeases) Put(ctx context.Context, doc lease.Lease) error {
	if doc.ID == "" {
		return fmt.Errorf("store: put lease with an empty id: %w", ErrInvalidConfig)
	}
	if doc.TokenHash == "" {
		return fmt.Errorf("store: put lease %s with no token hash: %w", doc.ID, ErrInvalidConfig)
	}
	_, err := l.db.ExecContext(ctx, `
		INSERT INTO leases (id, v, session_id, session_uid, token_hash, token_fingerprint, port,
		                    issued_at, expires_at, previous_token_hash, previous_expires_at, state)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		ON CONFLICT (id) DO UPDATE SET
		    v = EXCLUDED.v,
		    session_id = EXCLUDED.session_id,
		    session_uid = EXCLUDED.session_uid,
		    token_hash = EXCLUDED.token_hash,
		    token_fingerprint = EXCLUDED.token_fingerprint,
		    port = EXCLUDED.port,
		    issued_at = EXCLUDED.issued_at,
		    expires_at = EXCLUDED.expires_at,
		    previous_token_hash = EXCLUDED.previous_token_hash,
		    previous_expires_at = EXCLUDED.previous_expires_at,
		    state = EXCLUDED.state`,
		doc.ID, doc.V, doc.SessionID, doc.SessionUID, doc.TokenHash, doc.TokenFingerprint,
		doc.Port, doc.IssuedAt.UTC(), doc.ExpiresAt.UTC(), doc.PreviousTokenHash,
		nullTime(doc.PreviousExpiresAt), doc.State)
	return err
}

// Get returns a lease by id, or ErrNotFound.
func (l *PostgresLeases) Get(ctx context.Context, id string) (lease.Lease, error) {
	row := l.db.QueryRowContext(ctx, `SELECT `+leaseCols+` FROM leases WHERE id = $1`, id)
	doc, err := scanLease(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return lease.Lease{}, fmt.Errorf("store: lease %s: %w", id, ErrNotFound)
	}
	return doc, err
}

// GetByTokenHash resolves a token hash to its lease — the handshake lookup.
//
// Two statements, in that order: the exact token_hash match first, the grace window second. This
// is the contract memory.go:116-122 documents, and the reason it is written as two queries: the
// single-pass `WHERE token_hash = $1 OR previous_token_hash = $1 LIMIT 1` form resolves the
// rotation grace window nondeterministically — iteration order picks which row answers there, and
// the planner picks here. An exact match must exhaust the first statement before any
// previous_token_hash window is consulted.
func (l *PostgresLeases) GetByTokenHash(ctx context.Context, tokenHash string) (lease.Lease, error) {
	doc, err := scanLease(l.db.QueryRowContext(ctx,
		`SELECT `+leaseCols+` FROM leases WHERE token_hash = $1`, tokenHash).Scan)
	if err == nil {
		return doc, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return lease.Lease{}, err
	}
	// A rotated lease also answers for the token inside its grace window (§8.2), so the lookup
	// has to consider it or rotation silently invalidates the old file early.
	doc, err = scanLease(l.db.QueryRowContext(ctx,
		`SELECT `+leaseCols+` FROM leases WHERE previous_token_hash = $1 AND previous_expires_at > $2`,
		tokenHash, l.cfg.Now().UTC()).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return lease.Lease{}, fmt.Errorf("store: no lease with token hash %s: %w", truncate(tokenHash, 24), ErrNotFound)
	}
	return doc, err
}

// ListBySession returns every lease for a session, newest first. The tiebreak is F5's: issued_at
// alone leaves same-instant renewals in planner-chosen order — timestamptz collisions are common
// at renewal cadences, and the order is what the rotation path reads — so seq (insertion order)
// breaks the tie deterministically, newest insertion first, the same reading memory's stable sort
// gives.
func (l *PostgresLeases) ListBySession(ctx context.Context, sessionID string) ([]lease.Lease, error) {
	rows, err := l.db.QueryContext(ctx,
		`SELECT `+leaseCols+` FROM leases WHERE session_id = $1 ORDER BY issued_at DESC, seq DESC`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []lease.Lease
	for rows.Next() {
		doc, err := scanLease(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, doc)
	}
	return out, rows.Err()
}

// Delete removes a lease; a missing one is ErrNotFound.
func (l *PostgresLeases) Delete(ctx context.Context, id string) error {
	res, err := l.db.ExecContext(ctx, `DELETE FROM leases WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("store: delete lease %s: %w", id, ErrNotFound)
	}
	return nil
}

// Sessions lists every session with stored leases — the same extra MemoryLeases.Sessions offers
// the expiry sweep, beyond the lease.Repository interface.
func (l *PostgresLeases) Sessions(ctx context.Context) []string {
	rows, err := l.db.QueryContext(ctx, `SELECT DISTINCT session_id FROM leases ORDER BY session_id`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil
		}
		out = append(out, id)
	}
	return out
}

// ——— audit ———

// auditCols is the column list every audit read scans; `"at"` is quoted in every one of them.
const auditCols = `id, "at", event, actor, actor_mode, session, request_id, source_ip, user_agent,
	action, target, "before", "after", result, dry_run, duration_ms, extra`

// scanAudit scans one audit row, rebuilding the logx.AuditEvent exactly. "at" is the TEXT column
// the schema declares, so At round-trips byte-for-byte — the reason the column is text and not
// TIMESTAMPTZ. The JSONB columns decode to their maps (a NULL or undecodable one is nil — the diff
// fields are optional payloads, not a place to fail a read), and duration_ms's NULL is the nil
// *int64.
func scanAudit(scan func(dest ...any) error) (logx.AuditEvent, error) {
	var (
		ev                   logx.AuditEvent
		before, after, extra []byte
		duration             sql.NullInt64
	)
	if err := scan(&ev.ID, &ev.At, &ev.Event, &ev.Actor, &ev.ActorMode, &ev.Session, &ev.RequestID,
		&ev.SourceIP, &ev.UserAgent, &ev.Action, &ev.Target, &before, &after, &ev.Result,
		&ev.DryRun, &duration, &extra); err != nil {
		return logx.AuditEvent{}, err
	}
	ev.Before = jsonMap(before)
	ev.After = jsonMap(after)
	ev.Extra = jsonMap(extra)
	if duration.Valid {
		ms := duration.Int64
		ev.DurationMS = &ms
	}
	return ev, nil
}

// PostgresAudit is the Postgres AuditRepository. The ring cap the memory driver needs is not one
// here: F-08 called the Postgres table "the durable history", and the durable history accumulates
// by design (retention is an operations question, not a repository one).
type PostgresAudit struct {
	cfg Config
	db  *sql.DB
}

// Append records one event, with the same stamping and guards MemoryAudit.Append carries.
func (a *PostgresAudit) Append(ctx context.Context, ev logx.AuditEvent) error {
	if ev.Event == "" && ev.Action == "" {
		return fmt.Errorf("store: audit event with neither an event nor an action: %w", ErrInvalidConfig)
	}
	if ev.At == "" {
		ev.At = a.cfg.Now().Format(time.RFC3339)
	}
	if ev.ID == "" {
		ev.ID = NewID("audit")
	}
	_, err := a.db.ExecContext(ctx, `
		INSERT INTO audit_log (id, "at", event, actor, actor_mode, session, request_id, source_ip,
		                       user_agent, action, target, "before", "after", result, dry_run,
		                       duration_ms, extra)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)`,
		ev.ID, ev.At, ev.Event, ev.Actor, ev.ActorMode, ev.Session, ev.RequestID,
		ev.SourceIP, ev.UserAgent, ev.Action, ev.Target, jsonOrNull(ev.Before), jsonOrNull(ev.After),
		ev.Result, ev.DryRun, ev.DurationMS, jsonOrNull(ev.Extra))
	return err
}

// List returns the newest page matching q, and the number of events matching it in total.
func (a *PostgresAudit) List(ctx context.Context, q AuditQuery) ([]logx.AuditEvent, int, error) {
	limit, offset, err := page(q.Limit, q.Cursor)
	if err != nil {
		return nil, 0, err
	}
	where, args := auditWhere(q)
	var total int
	if err := a.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if offset >= total {
		return []logx.AuditEvent{}, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	rows, err := a.db.QueryContext(ctx,
		`SELECT `+auditCols+` FROM audit_log`+where+` ORDER BY seq DESC LIMIT $`+strconv.Itoa(len(args)+1)+` OFFSET $`+strconv.Itoa(len(args)+2),
		append(args, end-offset, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]logx.AuditEvent, 0, end-offset)
	for rows.Next() {
		ev, err := scanAudit(rows.Scan)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, ev)
	}
	return out, total, rows.Err()
}

// auditWhere builds the filter clause and its arguments. An empty query field means "any" — the
// same reading matchAudit gives in memory. The window bounds cast "at" to timestamptz for the
// comparison: the text column keeps At byte-exact, and the cast makes the comparison chronological
// instead of lexicographic (which only agrees with time while every value shares one offset).
// Rows whose At does not parse are dropped — an Append accepts any string the caller hands it, and
// matchAudit simply skips it.
//
// The guard is F7: a CASE that evaluates the shape test *then* the cast, with ELSE FALSE. The
// previous `regex AND cast` spelling asked PostgreSQL to short-circuit AND, and SQL gives no
// evaluation-order guarantee — the planner is free to cast first, and one bad row takes the whole
// windowed read down with a cast error. CASE is the construct with the order promised.
func auditWhere(q AuditQuery) (string, []any) {
	var where []string
	var args []any
	bind := func(cond string, v any) {
		where = append(where, strings.Replace(cond, "$N", "$"+strconv.Itoa(len(args)+1), 1))
		args = append(args, v)
	}
	if q.Session != "" {
		bind(`session = $N`, q.Session)
	}
	if q.Action != "" {
		bind(`action = $N`, q.Action)
	}
	if q.Actor != "" {
		bind(`actor = $N`, q.Actor)
	}
	if !q.From.IsZero() {
		bind(`CASE WHEN "at" ~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}[Tt]' THEN "at"::timestamptz >= $N ELSE FALSE END`, q.From)
	}
	if !q.To.IsZero() {
		bind(`CASE WHEN "at" ~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}[Tt]' THEN "at"::timestamptz <= $N ELSE FALSE END`, q.To)
	}
	if len(where) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(where, " AND "), args
}

// ——— config history ———

// PostgresConfigHistory is the Postgres ConfigRepository.
type PostgresConfigHistory struct {
	cfg Config
	db  *sql.DB
}

// AppendRevision records a revision, with the same stamping and guards MemoryConfigHistory
// carries; a duplicate rev id is the ErrInvalidConfig the index check gives in memory.
func (h *PostgresConfigHistory) AppendRevision(ctx context.Context, rev ConfigRevision) error {
	if rev.Target == "" {
		return fmt.Errorf("store: config revision with no target: %w", ErrInvalidConfig)
	}
	if rev.RevID == "" {
		rev.RevID = NewID("rev")
	}
	if rev.At.IsZero() {
		rev.At = h.cfg.Now()
	}
	// The changes column is NOT NULL: a nil slice encodes as `[]`, never as the text `null`
	// json.Marshal would produce.
	changes := []byte("[]")
	if rev.Changes != nil {
		b, err := json.Marshal(rev.Changes)
		if err != nil {
			return fmt.Errorf("store: encode changes for revision %s: %w", rev.RevID, err)
		}
		changes = b
	}
	_, err := h.db.ExecContext(ctx, `
		INSERT INTO config_revisions (rev_id, "at", actor_id, actor_username, message, target, changes)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		rev.RevID, rev.At.UTC(), rev.Actor.ID, rev.Actor.Username, rev.Message, rev.Target, changes)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" { // unique_violation
		return fmt.Errorf("store: config revision %s already exists: %w", rev.RevID, ErrInvalidConfig)
	}
	return err
}

// ListRevisions returns a page of revisions for a target, newest first. An empty target returns
// every revision.
func (h *PostgresConfigHistory) ListRevisions(ctx context.Context, target string, limit int, cursor string) ([]ConfigRevision, int, error) {
	n, offset, err := page(limit, cursor)
	if err != nil {
		return nil, 0, err
	}
	var where string
	var args []any
	if target != "" {
		where, args = ` WHERE target = $1`, []any{target}
	}
	var total int
	if err := h.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM config_revisions`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if offset >= total {
		return []ConfigRevision{}, total, nil
	}
	end := offset + n
	if end > total {
		end = total
	}
	rows, err := h.db.QueryContext(ctx,
		`SELECT rev_id, "at", actor_id, actor_username, message, target, changes FROM config_revisions`+
			where+` ORDER BY seq DESC LIMIT $`+strconv.Itoa(len(args)+1)+` OFFSET $`+strconv.Itoa(len(args)+2),
		append(args, end-offset, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]ConfigRevision, 0, end-offset)
	for rows.Next() {
		var (
			rev     ConfigRevision
			revID   string
			at      time.Time
			changes []byte
		)
		if err := rows.Scan(&revID, &at, &rev.Actor.ID, &rev.Actor.Username, &rev.Message, &rev.Target, &changes); err != nil {
			return nil, 0, err
		}
		rev.RevID, rev.At = revID, at.UTC()
		rev.Changes = jsonChanges(changes)
		out = append(out, rev)
	}
	return out, total, rows.Err()
}

// Revision returns one revision by id, or ErrNotFound.
func (h *PostgresConfigHistory) Revision(ctx context.Context, revID string) (ConfigRevision, error) {
	var (
		rev     ConfigRevision
		id      string
		at      time.Time
		changes []byte
	)
	err := h.db.QueryRowContext(ctx,
		`SELECT rev_id, "at", actor_id, actor_username, message, target, changes FROM config_revisions WHERE rev_id = $1`,
		revID).Scan(&id, &at, &rev.Actor.ID, &rev.Actor.Username, &rev.Message, &rev.Target, &changes)
	if errors.Is(err, sql.ErrNoRows) {
		return ConfigRevision{}, fmt.Errorf("store: config revision %s: %w", revID, ErrNotFound)
	}
	if err != nil {
		return ConfigRevision{}, err
	}
	rev.RevID, rev.At = id, at.UTC()
	rev.Changes = jsonChanges(changes)
	return rev, nil
}

// ——— users ———

// PostgresUsers is the Postgres UsersRepository.
type PostgresUsers struct {
	cfg Config
	db  *sql.DB
}

// userCols is the column list every users read scans. groups is JSONB: exact round-trip for the
// []string the repository owns, without depending on the driver's text-array decoding.
const userCols = `id, username, display_name, email, source, sub, groups, role, password_hash, last_seen_at`

// scanUser scans one user row. last_seen_at's NULL is the zero time — the column is nullable
// exactly because an account never seen is a state the table must hold.
func scanUser(scan func(dest ...any) error) (User, error) {
	var (
		u        User
		groups   []byte
		lastSeen sql.NullTime
	)
	if err := scan(&u.ID, &u.Username, &u.DisplayName, &u.Email, &u.Source, &u.Sub, &groups,
		&u.Role, &u.PasswordHash, &lastSeen); err != nil {
		return User{}, err
	}
	u.Groups = jsonStrings(groups)
	if lastSeen.Valid {
		u.LastSeenAt = lastSeen.Time
	}
	return u, nil
}

// List returns a page of users newest-first, plus the total.
func (u *PostgresUsers) List(ctx context.Context, limit int, cursor string) ([]User, int, error) {
	n, offset, err := page(limit, cursor)
	if err != nil {
		return nil, 0, err
	}
	var total int
	if err := u.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&total); err != nil {
		return nil, 0, err
	}
	if offset >= total {
		return []User{}, total, nil
	}
	end := offset + n
	if end > total {
		end = total
	}
	rows, err := u.db.QueryContext(ctx,
		`SELECT `+userCols+` FROM users ORDER BY seq DESC LIMIT $1 OFFSET $2`, n, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]User, 0, end-offset)
	for rows.Next() {
		user, err := scanUser(rows.Scan)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, user)
	}
	return out, total, rows.Err()
}

// Get returns one user by id, or ErrNotFound.
func (u *PostgresUsers) Get(ctx context.Context, id string) (User, error) {
	row := u.db.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = $1`, id)
	user, err := scanUser(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, fmt.Errorf("store: user %s: %w", id, ErrNotFound)
	}
	return user, err
}

// GetByUsername returns one user by username — the UNIQUE column's own lookup, the twin of the
// resolve step Upsert runs before inserting. seedUser resolves a login row by both keys.
func (u *PostgresUsers) GetByUsername(ctx context.Context, username string) (User, error) {
	row := u.db.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE username = $1`, username)
	user, err := scanUser(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, fmt.Errorf("store: user %s: %w", username, ErrNotFound)
	}
	return user, err
}

// SetRole writes the role — the same guard order MemoryUsers.SetRole gives: an invalid role is
// checked before existence, so a corrupt write never reports ErrNotFound.
func (u *PostgresUsers) SetRole(ctx context.Context, id string, role Role) error {
	if !role.Valid() {
		return fmt.Errorf("store: set role %q on user %s: %w", role, id, ErrInvalidConfig)
	}
	res, err := u.db.ExecContext(ctx, `UPDATE users SET role = $1 WHERE id = $2`, string(role), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("store: user %s: %w", id, ErrNotFound)
	}
	return nil
}

// Upsert inserts or replaces a user row, keyed on id **or** username — the same method set
// discipline PostgresNamespaceGrants.Put gives (one statement, ON CONFLICT DO UPDATE), with the
// conflict target the users table's own identity.
//
// Two differences from Put, both paid for by the M8 row:
//
//   - The id is resolved before the insert when the caller left it empty, the way
//     MemoryUsers.Upsert resolves it: an existing row under that username lends its id, and NewID
//     mints one only when no row carries it. The username column is UNIQUE, so resolving first is
//     what lets the bare `ON CONFLICT (id)` cover both keys — an upsert of a username that already
//     exists lands on the row that holds it instead of violating the unique constraint. This is
//     what makes buildDeps' seeding idempotent across restarts.
//   - last_seen_at is COALESCE'd, not overwritten: the column is nullable exactly because "never
//     seen" is a state the table must hold, and a seeding write must not erase a live last_seen_at
//     by passing NULL through EXCLUDED. The caller's value wins when it sets one.
//
// The 23505 the INSERT can still raise is the UNIQUE username: an explicit id no row carries while
// the username belongs to a different row (the resolve-first path cannot produce one — ON CONFLICT
// (id) covers it). Like AppendRevision's duplicate-rev-id mapping, it comes back as ErrInvalidConfig
// so the memory driver — which rejects the same write itself — and this one agree on the error.
func (u *PostgresUsers) Upsert(ctx context.Context, user User) error {
	if user.Username == "" {
		return fmt.Errorf("store: upsert user with an empty username: %w", ErrInvalidConfig)
	}
	if user.ID == "" {
		var id string
		err := u.db.QueryRowContext(ctx, `SELECT id FROM users WHERE username = $1`, user.Username).Scan(&id)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			user.ID = NewID("u")
		case err != nil:
			return err
		default:
			user.ID = id
		}
	}
	groups := user.Groups
	if groups == nil {
		groups = []string{} // the column's own default; NULL would trip NOT NULL
	}
	b, err := json.Marshal(groups)
	if err != nil {
		return err
	}
	_, err = u.db.ExecContext(ctx, `
		INSERT INTO users (id, username, display_name, email, source, sub, groups, role, password_hash, last_seen_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (id) DO UPDATE SET
		    username = EXCLUDED.username,
		    display_name = EXCLUDED.display_name,
		    email = EXCLUDED.email,
		    source = EXCLUDED.source,
		    sub = EXCLUDED.sub,
		    groups = EXCLUDED.groups,
		    role = EXCLUDED.role,
		    password_hash = EXCLUDED.password_hash,
		    last_seen_at = COALESCE(EXCLUDED.last_seen_at, users.last_seen_at)`,
		user.ID, user.Username, user.DisplayName, user.Email, user.Source, user.Sub,
		b, string(user.Role), user.PasswordHash, nullTime(user.LastSeenAt))
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" { // unique_violation
		return fmt.Errorf("store: upsert user %q: username already taken: %w", user.Username, ErrInvalidConfig)
	}
	return err
}

// ——— namespace grants ———

// PostgresNamespaceGrants is the Postgres NamespaceRepository.
type PostgresNamespaceGrants struct {
	cfg Config
	db  *sql.DB
}

// Put inserts or replaces a binding, with the same guards MemoryNamespaceGrants.Put carries.
func (g *PostgresNamespaceGrants) Put(ctx context.Context, grant NamespaceGrant) error {
	if grant.Namespace == "" || grant.Sub == "" {
		return fmt.Errorf("store: namespace grant %q/%q: %w", grant.Namespace, grant.Sub, ErrInvalidConfig)
	}
	if grant.GrantedAt.IsZero() {
		grant.GrantedAt = g.cfg.Now()
	}
	_, err := g.db.ExecContext(ctx, `
		INSERT INTO namespace_grants (namespace, sub, username, granted_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (namespace, sub) DO UPDATE SET
		    username = EXCLUDED.username,
		    granted_at = EXCLUDED.granted_at`,
		grant.Namespace, grant.Sub, grant.Username, grant.GrantedAt.UTC())
	return err
}

// ListForSub returns every binding for a subject, sorted by namespace.
func (g *PostgresNamespaceGrants) ListForSub(ctx context.Context, sub string) ([]NamespaceGrant, error) {
	rows, err := g.db.QueryContext(ctx,
		`SELECT namespace, sub, username, granted_at FROM namespace_grants WHERE sub = $1 ORDER BY namespace`, sub)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NamespaceGrant{}
	for rows.Next() {
		var grant NamespaceGrant
		if err := rows.Scan(&grant.Namespace, &grant.Sub, &grant.Username, &grant.GrantedAt); err != nil {
			return nil, err
		}
		grant.GrantedAt = grant.GrantedAt.UTC()
		out = append(out, grant)
	}
	return out, rows.Err()
}

// ListForSubs is the bulk form of ListForSub (F88): one WHERE sub = ANY($1) read for a whole
// users-list page instead of one scan per row, grouped by sub on the way out. ORDER BY namespace
// arrives in per-sub sets already sorted, the order ListForSub promises; a sub with no rows has no
// entry, and an empty subs slice does not reach the database at all.
func (g *PostgresNamespaceGrants) ListForSubs(ctx context.Context, subs []string) (map[string][]NamespaceGrant, error) {
	out := make(map[string][]NamespaceGrant, len(subs))
	if len(subs) == 0 {
		return out, nil
	}
	rows, err := g.db.QueryContext(ctx,
		`SELECT namespace, sub, username, granted_at FROM namespace_grants WHERE sub = ANY($1) ORDER BY namespace`,
		subs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var grant NamespaceGrant
		if err := rows.Scan(&grant.Namespace, &grant.Sub, &grant.Username, &grant.GrantedAt); err != nil {
			return nil, err
		}
		grant.GrantedAt = grant.GrantedAt.UTC()
		out[grant.Sub] = append(out[grant.Sub], grant)
	}
	return out, rows.Err()
}

// Delete removes a binding; a missing one is ErrNotFound.
func (g *PostgresNamespaceGrants) Delete(ctx context.Context, sub, namespace string) error {
	res, err := g.db.ExecContext(ctx,
		`DELETE FROM namespace_grants WHERE sub = $1 AND namespace = $2`, sub, namespace)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("store: namespace grant %s/%s: %w", namespace, sub, ErrNotFound)
	}
	return nil
}

// ——— terminal sessions ———

// PostgresTerminalSessions is the Postgres TerminalSessionRepository.
type PostgresTerminalSessions struct {
	cfg Config
	db  *sql.DB
}

// Put inserts or replaces an index row, with the same minting and guards
// MemoryTerminalSessions.Put carries.
func (s *PostgresTerminalSessions) Put(ctx context.Context, ts TerminalSession) error {
	if ts.Name == "" {
		return fmt.Errorf("store: terminal session with an empty name: %w", ErrInvalidConfig)
	}
	if ts.ID == "" {
		ts.ID = NewID("ts")
	}
	if ts.CreatedAt.IsZero() {
		ts.CreatedAt = s.cfg.Now()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO terminal_sessions (id, name, socket, machine, namespace, owner, created_at, last_seen_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (id) DO UPDATE SET
		    name = EXCLUDED.name,
		    socket = EXCLUDED.socket,
		    machine = EXCLUDED.machine,
		    namespace = EXCLUDED.namespace,
		    owner = EXCLUDED.owner,
		    created_at = EXCLUDED.created_at,
		    last_seen_at = EXCLUDED.last_seen_at`,
		ts.ID, ts.Name, ts.Socket, ts.Machine, ts.Namespace, ts.Owner, ts.CreatedAt.UTC(),
		nullTime(ts.LastSeenAt))
	// The conflict target covers (id) alone, so terminal_sessions' UNIQUE name arrives as a raw
	// 23505 — the F2 the memory driver enforces itself. Wrapped like AppendRevision's, so both
	// drivers refuse the same write with the same sentinel.
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" { // unique_violation
		return fmt.Errorf("store: terminal session %q: name already taken: %w", ts.Name, ErrInvalidConfig)
	}
	return err
}

// Get returns one row by id, or ErrNotFound.
func (s *PostgresTerminalSessions) Get(ctx context.Context, id string) (TerminalSession, error) {
	var (
		ts       TerminalSession
		lastSeen sql.NullTime
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, socket, machine, namespace, owner, created_at, last_seen_at FROM terminal_sessions WHERE id = $1`,
		id).Scan(&ts.ID, &ts.Name, &ts.Socket, &ts.Machine, &ts.Namespace, &ts.Owner, &ts.CreatedAt, &lastSeen)
	if errors.Is(err, sql.ErrNoRows) {
		return TerminalSession{}, fmt.Errorf("store: terminal session %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return TerminalSession{}, err
	}
	ts.CreatedAt = ts.CreatedAt.UTC()
	if lastSeen.Valid {
		ts.LastSeenAt = lastSeen.Time.UTC()
	}
	return ts, nil
}

// List returns a page of sessions newest-first — filtered by namespace when non-empty — plus the
// total. The order is the table's insertion order (seq), not created_at: a caller-supplied
// CreatedAt must not reorder the list the way memory's slice order never does.
func (s *PostgresTerminalSessions) List(ctx context.Context, namespace string, limit int, cursor string) ([]TerminalSession, int, error) {
	n, offset, err := page(limit, cursor)
	if err != nil {
		return nil, 0, err
	}
	var where string
	var args []any
	if namespace != "" {
		where, args = ` WHERE namespace = $1`, []any{namespace}
	}
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM terminal_sessions`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if offset >= total {
		return []TerminalSession{}, total, nil
	}
	end := offset + n
	if end > total {
		end = total
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, socket, machine, namespace, owner, created_at, last_seen_at FROM terminal_sessions`+
			where+` ORDER BY seq DESC LIMIT $`+strconv.Itoa(len(args)+1)+` OFFSET $`+strconv.Itoa(len(args)+2),
		append(args, end-offset, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]TerminalSession, 0, end-offset)
	for rows.Next() {
		var (
			ts       TerminalSession
			lastSeen sql.NullTime
		)
		if err := rows.Scan(&ts.ID, &ts.Name, &ts.Socket, &ts.Machine, &ts.Namespace, &ts.Owner,
			&ts.CreatedAt, &lastSeen); err != nil {
			return nil, 0, err
		}
		ts.CreatedAt = ts.CreatedAt.UTC()
		if lastSeen.Valid {
			ts.LastSeenAt = lastSeen.Time.UTC()
		}
		out = append(out, ts)
	}
	return out, total, rows.Err()
}

// Delete removes a row; a missing one is ErrNotFound.
func (s *PostgresTerminalSessions) Delete(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM terminal_sessions WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("store: terminal session %s: %w", id, ErrNotFound)
	}
	return nil
}

// ——— shared helpers ———

// nullTime maps a zero time to SQL NULL: the optional timestamps (previous_expires_at,
// last_seen_at) are empty exactly when the grace window is closed or the thing was never seen,
// and NULL is the database's spelling of that.
func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC()
}

// jsonOrNull encodes a value for a nullable JSONB column. json.Marshal renders a nil map as the
// text `null`, which is a value, not the absence of one — so `null` output means NULL.
func jsonOrNull(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil || string(b) == "null" {
		return nil
	}
	return b
}

// jsonMap decodes a nullable JSONB column into a map.
func jsonMap(b []byte) map[string]any {
	if b == nil {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return m
}

// jsonStrings decodes the users.groups JSONB column.
func jsonStrings(b []byte) []string {
	if b == nil {
		return nil
	}
	var out []string
	if json.Unmarshal(b, &out) != nil {
		return nil
	}
	return out
}

// jsonChanges decodes the config_revisions.changes JSONB column.
func jsonChanges(b []byte) []ConfigChange {
	if b == nil {
		return nil
	}
	var out []ConfigChange
	if json.Unmarshal(b, &out) != nil {
		return nil
	}
	return out
}

// redactDSN replaces the password in a URL's userinfo with *** so a DSN can be named in an error
// without the error printing the credential. postgres://user:pw@host/db becomes
// postgres://user:***@host/db. Shapes without a userinfo password come back untouched: no scheme
// separator, no "@", no ":" in the userinfo, or an "@" that appears after the path begins (a
// DSN that failed to parse may have its segments in any order — the redaction only claims the
// leading authority).
func redactDSN(raw string) string {
	i := strings.Index(raw, "://")
	if i < 0 {
		return raw
	}
	rest := raw[i+3:]
	at := strings.Index(rest, "@")
	if at < 0 {
		return raw
	}
	if slash := strings.Index(rest, "/"); slash >= 0 && slash < at {
		return raw
	}
	userinfo := rest[:at]
	colon := strings.Index(userinfo, ":")
	if colon < 0 {
		return raw
	}
	return raw[:i+3] + userinfo[:colon] + ":***@" + rest[at+1:]
}
