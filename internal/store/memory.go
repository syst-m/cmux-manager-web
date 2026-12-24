package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/lease"
	"github.com/syst-m/cmux-manager-web/internal/logx"
)

// memory.go is Store's in-process implementation: six repositories behind the same interfaces the
// Postgres implementation in postgres.go satisfies.
//
// It is not a fake. api.md §2.1 makes audit, config history and leases the three things v1 did not
// read from the cluster, and M7 added users, namespace grants and terminal-session metadata. The
// choices are "an in-process store with the real interface" or "endpoints that always answer
// empty"; the first let the lease issuer, the audit reader and the config-history endpoints be
// exercised before the driver landed. Postgres is now the default deployment target and memory is
// what runs until WP97's `db:` config selects the driver — and what every `go test ./...` run
// exercises, because postgres_test.go sits behind the integration build tag.

// Memory is the default Store. Every repository is a mutex over a slice or a map — the same shape a
// single-replica internal tool needs and nothing more.
type Memory struct {
	cfg        Config
	leases     *MemoryLeases
	audit      *MemoryAudit
	history    *MemoryConfigHistory
	users      *MemoryUsers
	namespaces *MemoryNamespaceGrants
	terminals  *MemoryTerminalSessions
}

// NewMemory returns a memory store on DefaultConfig.
func NewMemory() *Memory { return NewMemoryWithConfig(DefaultConfig()) }

// NewMemoryWithConfig returns a memory store with cfg's clock and logger.
func NewMemoryWithConfig(cfg Config) *Memory {
	cfg = cfg.Normalize()
	return &Memory{
		cfg:        cfg,
		leases:     newMemoryLeases(cfg),
		audit:      newMemoryAudit(cfg),
		history:    newMemoryConfigHistory(cfg),
		users:      newMemoryUsers(cfg),
		namespaces: newMemoryNamespaceGrants(cfg),
		terminals:  newMemoryTerminalSessions(cfg),
	}
}

// Leases returns the lease repository.
func (m *Memory) Leases() lease.Repository { return m.leases }

// Audit returns the audit-log repository.
func (m *Memory) Audit() AuditRepository { return m.audit }

// ConfigHistory returns the config-revision repository.
func (m *Memory) ConfigHistory() ConfigRepository { return m.history }

// Users returns the user repository.
func (m *Memory) Users() UsersRepository { return m.users }

// Namespaces returns the namespace-grant repository.
func (m *Memory) Namespaces() NamespaceRepository { return m.namespaces }

// TerminalSessions returns the terminal-session metadata repository.
func (m *Memory) TerminalSessions() TerminalSessionRepository { return m.terminals }

// Driver reports DriverMemory.
func (m *Memory) Driver() Driver { return DriverMemory }

// Ping always succeeds for a memory store — /readyz calls it unconditionally (probes.go), and the
// gate costs the memory driver nothing.
func (m *Memory) Ping(_ context.Context) error { return nil }

// Close is a no-op: there is no pool to drain.
func (m *Memory) Close() error { return nil }

// Config returns the normalised config the store was built with.
func (m *Memory) Config() Config { return m.cfg }

var _ Store = (*Memory)(nil)

// ——— leases ———

// MemoryLeases is the in-memory lease.Repository. It keeps the full document, cleartext token
// included, which is the one place v1 holds more than the hash: Postgres stores the hash and drops
// the token (api.md §8.1), and M3's driver implements that by not persisting the field.
type MemoryLeases struct {
	cfg  Config
	mu   sync.RWMutex
	byID map[string]lease.Lease
}

func newMemoryLeases(cfg Config) *MemoryLeases {
	return &MemoryLeases{cfg: cfg, byID: map[string]lease.Lease{}}
}

// Put inserts or replaces a lease.
func (l *MemoryLeases) Put(_ context.Context, doc lease.Lease) error {
	if doc.ID == "" {
		return fmt.Errorf("store: put lease with an empty id: %w", ErrInvalidConfig)
	}
	if doc.TokenHash == "" {
		return fmt.Errorf("store: put lease %s with no token hash: %w", doc.ID, ErrInvalidConfig)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.byID[doc.ID] = doc
	return nil
}

// Get returns a lease by id, or ErrNotFound.
func (l *MemoryLeases) Get(_ context.Context, id string) (lease.Lease, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	doc, ok := l.byID[id]
	if !ok {
		return lease.Lease{}, fmt.Errorf("store: lease %s: %w", id, ErrNotFound)
	}
	return doc, nil
}

// GetByTokenHash resolves a token hash (or a cleartext, which hashes to the same key only if the
// caller used lease.TokenHashOf) to its lease — the handshake lookup lease.Issuer.ResolveToken
// depends on.
//
// Two passes, not one: an exact tokenHash match first, the grace window second. A rotation
// leaves a state where one string matches two things — the new lease's own tokenHash AND the old
// lease's previousTokenHash — and a single pass over a Go map resolves that nondeterministically:
// iteration order picks which row answers, so during the window the new token can resolve to the
// rotated-from lease. The exact-match pass must exhaust the store before any previousTokenHash
// window is consulted.
func (l *MemoryLeases) GetByTokenHash(_ context.Context, tokenHash string) (lease.Lease, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	for _, doc := range l.byID {
		if doc.TokenHash == tokenHash {
			return doc, nil
		}
	}
	// A rotated lease also answers for the token inside its grace window (§8.2), so the lookup
	// has to consider it or rotation silently invalidates the old file early.
	now := l.cfg.Now()
	for _, doc := range l.byID {
		if doc.PreviousTokenHash != "" && doc.PreviousTokenHash == tokenHash && now.Before(doc.PreviousExpiresAt) {
			return doc, nil
		}
	}
	return lease.Lease{}, fmt.Errorf("store: no lease with token hash %s: %w", truncate(tokenHash, 24), ErrNotFound)
}

// ListBySession returns every lease for a session, newest first.
func (l *MemoryLeases) ListBySession(_ context.Context, sessionID string) ([]lease.Lease, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	var out []lease.Lease
	for _, doc := range l.byID {
		if doc.SessionID == sessionID {
			out = append(out, doc)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].IssuedAt.After(out[j].IssuedAt) })
	return out, nil
}

// Delete removes a lease.
func (l *MemoryLeases) Delete(_ context.Context, id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.byID[id]; !ok {
		return fmt.Errorf("store: delete lease %s: %w", id, ErrNotFound)
	}
	delete(l.byID, id)
	return nil
}

// Sessions lists every session with stored leases — the optional extra lease.Issuer uses to drive
// its expiry sweep without a second repository method.
func (l *MemoryLeases) Sessions(_ context.Context) []string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	seen := map[string]bool{}
	out := make([]string, 0, len(l.byID))
	for _, doc := range l.byID {
		if seen[doc.SessionID] {
			continue
		}
		seen[doc.SessionID] = true
		out = append(out, doc.SessionID)
	}
	sort.Strings(out)
	return out
}

var _ lease.Repository = (*MemoryLeases)(nil)

// ——— audit ———

// AuditQuery is the filter set api.md §10's audit endpoint exposes: by session, by action, by
// actor, over a time window, paginated.
type AuditQuery struct {
	Session string
	Action  string
	Actor   string
	From    time.Time
	To      time.Time
	// Limit bounds the page; 0 means DefaultPageSize.
	Limit int
	// Cursor is the opaque offset the list responses echo back (dto.AuditListResponse.NextCursor).
	Cursor string
}

// DefaultPageSize is the audit and config-history page size when a request asks for none. api.md
// §1.3 fixes the API's default limit at 50.
const DefaultPageSize = 50

// MaxPageSize bounds a requested limit — the guard against `?limit=1000000` turning a v1.1 table
// scan into a request.
const MaxPageSize = 1000

// MaxAuditEvents caps the in-memory audit ring (the audit's F-08: MemoryAudit.Append grew the
// slice forever, so every audited action pinned its event — and its DTO projections — on the
// heap for the process's lifetime). Past the cap the oldest events drop, which is what a ring
// buffer does: the v1.1 Postgres table is the durable history; this one only has to answer the
// console's paginated reads. 10 000 is the report's figure — ample for a v1 process that never
// writes the sink to disk.
const MaxAuditEvents = 10000

// AuditRepository is the audit-log surface (api.md §10). The record type is logx.AuditEvent because
// that struct is documented as the one both sinks share: v1 writes it as a log line, v1.1 writes it
// to Postgres, and a call site passes the same value to either.
type AuditRepository interface {
	// Append records one event.
	Append(ctx context.Context, ev logx.AuditEvent) error
	// List returns a page of events newest-first, plus the total matching the filter (the
	// `totalCount` every list response carries).
	List(ctx context.Context, q AuditQuery) ([]logx.AuditEvent, int, error)
}

// MemoryAudit is the in-memory AuditRepository.
type MemoryAudit struct {
	cfg    Config
	mu     sync.RWMutex
	events []logx.AuditEvent
}

func newMemoryAudit(cfg Config) *MemoryAudit { return &MemoryAudit{cfg: cfg} }

// Append stamps the event if the caller left At empty, gives it an id if it has none, and stores it.
func (a *MemoryAudit) Append(_ context.Context, ev logx.AuditEvent) error {
	if ev.Event == "" && ev.Action == "" {
		return fmt.Errorf("store: audit event with neither an event nor an action: %w", ErrInvalidConfig)
	}
	if ev.At == "" {
		ev.At = a.cfg.Now().Format(time.RFC3339)
	}
	if ev.ID == "" {
		ev.ID = NewID("audit")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, ev)
	// Drop the oldest events past the cap. Amortised: one slice copy per Append once the ring
	// is full, dropping exactly the overflow.
	if overflow := len(a.events) - MaxAuditEvents; overflow > 0 {
		a.events = append(a.events[:0], a.events[overflow:]...)
	}
	return nil
}

// List returns the newest page matching q, and the number of events matching it in total.
func (a *MemoryAudit) List(_ context.Context, q AuditQuery) ([]logx.AuditEvent, int, error) {
	limit, offset, err := page(q.Limit, q.Cursor)
	if err != nil {
		return nil, 0, err
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	// F-08: count the matches first, then allocate the result at the page window's size — not at
	// len(a.events), which made every read allocate the whole store and copy it into the page.
	total := 0
	for i := range a.events {
		if matchAudit(a.events[i], q) {
			total++
		}
	}
	if offset >= total {
		return []logx.AuditEvent{}, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	// The window, pre-sized to the page: each match is placed at its own slot, so the matches
	// before the offset are never copied into it at all.
	matching := make([]logx.AuditEvent, end-offset)
	n := 0
	for i := len(a.events) - 1; i >= 0; i-- {
		if !matchAudit(a.events[i], q) {
			continue
		}
		if n >= end {
			break // the page is full; the window's bound is exact because total was counted above
		}
		if n >= offset {
			matching[n-offset] = a.events[i]
		}
		n++
	}
	return matching, total, nil
}

// matchAudit applies the filter set. An empty field in the query means "any".
func matchAudit(ev logx.AuditEvent, q AuditQuery) bool {
	if q.Session != "" && ev.Session != q.Session {
		return false
	}
	if q.Action != "" && ev.Action != q.Action {
		return false
	}
	if q.Actor != "" && ev.Actor != q.Actor {
		return false
	}
	if !q.From.IsZero() || !q.To.IsZero() {
		at, err := time.Parse(time.RFC3339, ev.At)
		if err != nil {
			return false
		}
		if !q.From.IsZero() && at.Before(q.From) {
			return false
		}
		if !q.To.IsZero() && at.After(q.To) {
			return false
		}
	}
	return true
}

var _ AuditRepository = (*MemoryAudit)(nil)

// AuditDTO projects an audit record onto its wire type (dto.AuditEntry, api.md §10). It lives here
// rather than in the handler so the projection is one function shared by the list and any future
// single-record endpoint.
func AuditDTO(ev logx.AuditEvent) dto.AuditEntry {
	out := dto.AuditEntry{
		ID:     ev.ID,
		At:     ev.At,
		Actor:  dto.AuditActor{ID: ev.Actor, Username: ev.Actor, Via: ev.ActorMode},
		Action: ev.Action,
		// WP41 item 4's wire half: the flag was on logx.AuditEvent since WP41 and
		// dropped here, so GET /audit could not show it.
		DryRun: ev.DryRun,
	}
	if ev.Session != "" {
		session := ev.Session
		out.SessionID = &session
	}
	if ev.RequestID != "" {
		req := ev.RequestID
		out.RequestID = &req
	}
	if ev.UserAgent != "" {
		ua := ev.UserAgent
		out.UserAgent = &ua
	}
	if ev.Before != nil {
		before := any(ev.Before)
		out.Before = &before
	}
	if ev.After != nil {
		after := any(ev.After)
		out.After = &after
	}
	return out
}

// ——— config history ———

// ConfigActor is who changed a config revision — dto.ConfigRevisionActor's domain twin.
type ConfigActor struct {
	ID       string
	Username string
}

// ConfigChange is one field-level change in a revision: the path, and the redacted before/after
// pair. api.md §12.3's rule applies here — for a secret the values are fingerprints, never values.
type ConfigChange struct {
	Path   string
	Before any
	After  any
}

// ConfigRevision is one entry of api.md §4.11's history: an id, a timestamp, an actor, a message,
// the target it changed, and the changes themselves (the diff endpoint's body).
type ConfigRevision struct {
	RevID   string
	At      time.Time
	Actor   ConfigActor
	Message string
	Target  string
	Changes []ConfigChange
}

// ConfigRepository is the config-history surface (api.md §4.11's history + diff endpoints).
type ConfigRepository interface {
	// AppendRevision records a write. Every v1.1 config write (api.md §4.9, §4.10) produces one.
	AppendRevision(ctx context.Context, rev ConfigRevision) error
	// ListRevisions returns a page of revisions for a target, newest first, plus the total.
	ListRevisions(ctx context.Context, target string, limit int, cursor string) ([]ConfigRevision, int, error)
	// Revision returns one revision by id.
	Revision(ctx context.Context, revID string) (ConfigRevision, error)
}

// MemoryConfigHistory is the in-memory ConfigRepository.
type MemoryConfigHistory struct {
	cfg       Config
	mu        sync.RWMutex
	revisions []ConfigRevision
	index     map[string]int
}

func newMemoryConfigHistory(cfg Config) *MemoryConfigHistory {
	return &MemoryConfigHistory{cfg: cfg, index: map[string]int{}}
}

// AppendRevision records a revision, stamping the clock and generating an id when the caller left
// them empty.
func (h *MemoryConfigHistory) AppendRevision(_ context.Context, rev ConfigRevision) error {
	if rev.Target == "" {
		return fmt.Errorf("store: config revision with no target: %w", ErrInvalidConfig)
	}
	if rev.RevID == "" {
		rev.RevID = NewID("rev")
	}
	if rev.At.IsZero() {
		rev.At = h.cfg.Now()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, dup := h.index[rev.RevID]; dup {
		return fmt.Errorf("store: config revision %s already exists: %w", rev.RevID, ErrInvalidConfig)
	}
	h.index[rev.RevID] = len(h.revisions)
	h.revisions = append(h.revisions, rev)
	return nil
}

// ListRevisions returns a page of revisions for a target, newest first. An empty target returns
// every revision (api.md §4.11's history covers both the per-session and the namespace-wide view).
func (h *MemoryConfigHistory) ListRevisions(_ context.Context, target string, limit int, cursor string) ([]ConfigRevision, int, error) {
	n, offset, err := page(limit, cursor)
	if err != nil {
		return nil, 0, err
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	var matching []ConfigRevision
	for i := len(h.revisions) - 1; i >= 0; i-- {
		if target != "" && h.revisions[i].Target != target {
			continue
		}
		matching = append(matching, h.revisions[i])
	}
	if offset >= len(matching) {
		return []ConfigRevision{}, len(matching), nil
	}
	end := offset + n
	if end > len(matching) {
		end = len(matching)
	}
	return matching[offset:end], len(matching), nil
}

// Revision returns one revision by id, or ErrNotFound.
func (h *MemoryConfigHistory) Revision(_ context.Context, revID string) (ConfigRevision, error) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	i, ok := h.index[revID]
	if !ok {
		return ConfigRevision{}, fmt.Errorf("store: config revision %s: %w", revID, ErrNotFound)
	}
	return h.revisions[i], nil
}

var _ ConfigRepository = (*MemoryConfigHistory)(nil)

// ConfigRevisionDTO projects a revision onto dto.ConfigRevision (api.md §4.11).
func ConfigRevisionDTO(rev ConfigRevision) dto.ConfigRevision {
	return dto.ConfigRevision{
		RevID:   rev.RevID,
		At:      rev.At.UTC().Format(time.RFC3339),
		Actor:   dto.ConfigRevisionActor{ID: rev.Actor.ID, Username: rev.Actor.Username},
		Message: rev.Message,
		Target:  rev.Target,
	}
}

// ConfigDiffDTO projects a revision onto dto.ConfigDiffResponse — the diff endpoint's body, which
// is the same revision seen field by field.
func ConfigDiffDTO(rev ConfigRevision) dto.ConfigDiffResponse {
	out := dto.ConfigDiffResponse{
		RevID:  rev.RevID,
		Target: rev.Target,
	}
	for _, c := range rev.Changes {
		out.Changes = append(out.Changes, dto.ConfigDiffResponseChanges{
			Path:   c.Path,
			Before: c.Before,
			After:  c.After,
		})
	}
	return out
}

// ——— users ———

// Role is a stored user role (api.md §9.1). The store owns the type rather than aliasing dto.Role:
// the domain type exists whether or not the wire type does, and UserDTO is the only bridge between
// the two.
type Role string

const (
	// RoleReadOnly reads everything and acts nothing (api.md §9.1's load-bearing split).
	RoleReadOnly Role = "read-only"
	// RoleMember is read-only plus lifecycle actions and the terminal.
	RoleMember Role = "member"
	// RoleAdmin is everything.
	RoleAdmin Role = "admin"
)

// Valid reports whether r is one of the three documented roles — the same guard shape
// lease.State.Valid gives: a typo'd role write is a row no query can classify.
func (r Role) Valid() bool {
	switch r {
	case RoleReadOnly, RoleMember, RoleAdmin:
		return true
	default:
		return false
	}
}

// User is one account row. M7 defines the type; M8 migrates auth.LocalUsers' accounts and the
// OIDC first-login seeding into the table. PasswordHash is why the table can hold both: a
// local account carries a bcrypt hash, an OIDC-only account carries the empty string — the shape
// LocalUsers structurally refuses to index, which is exactly the migration M8 performs.
type User struct {
	ID           string
	Username     string
	DisplayName  string
	Email        string
	Source       string // oidc | local | both (api.md §9.2)
	Sub          string
	Groups       []string
	Role         Role
	PasswordHash string
	LastSeenAt   time.Time
}

// UsersRepository is the user surface: api.md §9.1's list and §9.2's role write, plus M8's upsert.
// M7 defines the repository and moves no read onto it; M8 (WP99) makes "handleUsers becomes
// store-driven" true — buildDeps seeds the table from the auth Secret via Upsert, and the read path
// moves onto it the same milestone (C1). An empty username is ErrInvalidConfig.
type UsersRepository interface {
	// List returns a page of users newest-first, plus the total.
	List(ctx context.Context, limit int, cursor string) ([]User, int, error)
	// Get returns one user by id, or ErrNotFound.
	Get(ctx context.Context, id string) (User, error)
	// GetByUsername returns one user by username — the schema's UNIQUE second key — or
	// ErrNotFound. The WP101 review added it: seedUser resolves a login row by both keys before
	// building it, and Upsert resolves an empty id from the username but never reads one back.
	GetByUsername(ctx context.Context, username string) (User, error)
	// SetRole writes §9.2's role change. An invalid role is ErrInvalidConfig.
	SetRole(ctx context.Context, id string, role Role) error
	// Upsert inserts or replaces a user row, keyed on `id` **or** `username`. M8 added it for
	// first-login seeding (WP101) and the store migration: both are re-asserted writes, so every
	// restart upserts the local accounts and a second login does not duplicate them. An empty id
	// is resolved from the username — the same key PostgresUsers.Upsert resolves — and minted when
	// no row carries it; LastSeenAt is the caller's to set, not the repository's to stamp.
	Upsert(ctx context.Context, user User) error
}

// MemoryUsers is the in-memory UsersRepository.
type MemoryUsers struct {
	cfg   Config
	mu    sync.RWMutex
	users []User
	index map[string]int
	// byName mirrors index keyed on username — the second key Upsert replaces on. The schema's
	// UNIQUE (username) makes it a real second identity, and case-sensitive on both drivers.
	byName map[string]int
}

func newMemoryUsers(cfg Config) *MemoryUsers {
	return &MemoryUsers{cfg: cfg, index: map[string]int{}, byName: map[string]int{}}
}

// List returns a page of users newest-first, and the number of users in total.
func (u *MemoryUsers) List(_ context.Context, limit int, cursor string) ([]User, int, error) {
	n, offset, err := page(limit, cursor)
	if err != nil {
		return nil, 0, err
	}
	u.mu.RLock()
	defer u.mu.RUnlock()
	total := len(u.users)
	if offset >= total {
		return []User{}, total, nil
	}
	end := offset + n
	if end > total {
		end = total
	}
	// Newest-first, the same contract the audit and config-history lists carry.
	out := make([]User, end-offset)
	for i := range out {
		out[i] = u.users[total-1-offset-i]
	}
	return out, total, nil
}

// Get returns one user by id, or ErrNotFound.
func (u *MemoryUsers) Get(_ context.Context, id string) (User, error) {
	u.mu.RLock()
	defer u.mu.RUnlock()
	i, ok := u.index[id]
	if !ok {
		return User{}, fmt.Errorf("store: user %s: %w", id, ErrNotFound)
	}
	return u.users[i], nil
}

// GetByUsername returns one user by username — the byName mirror, the second key Upsert replaces
// on. seedUser resolves a login row by it when the subject's id misses the index.
func (u *MemoryUsers) GetByUsername(_ context.Context, username string) (User, error) {
	u.mu.RLock()
	defer u.mu.RUnlock()
	i, ok := u.byName[username]
	if !ok {
		return User{}, fmt.Errorf("store: user %s: %w", username, ErrNotFound)
	}
	return u.users[i], nil
}

// SetRole writes the role. The validation mirrors the write path M8 gives it: an empty or unknown
// role is a corrupt write, not a clamp.
func (u *MemoryUsers) SetRole(_ context.Context, id string, role Role) error {
	if !role.Valid() {
		return fmt.Errorf("store: set role %q on user %s: %w", role, id, ErrInvalidConfig)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	i, ok := u.index[id]
	if !ok {
		return fmt.Errorf("store: user %s: %w", id, ErrNotFound)
	}
	u.users[i].Role = role
	return nil
}

// Upsert inserts or replaces a user row, keyed on id **or** username. M8 (WP99) added it: the
// store migration and first-login seeding are re-asserted writes, so upserting the same row twice
// replaces rather than duplicates — the mutation that would break it (insert-only) turns the second
// write of the same username into a unique violation instead of a silent pass.
//
//   - An empty id is resolved the way the username is the identity: an existing row under that
//     username lends its id, otherwise NewID mints one. This is what makes buildDeps' seeding
//     idempotent across restarts on the Postgres driver.
//   - A replace keeps the row's position in the slice, so the seq insertion order (and List's
//     newest-first reading of it) survives the upsert. It is whole-row, like Postgres'
//     DO UPDATE SET … = EXCLUDED.*: fields the caller omits are the caller's to lose.
//   - An explicit id no row carries while the username belongs to a different row is a
//     conflicting write and an error (F2) — the UNIQUE the Postgres driver raises a raw 23505
//     for. Rejected, not reassigned: the discipline MemoryConfigHistory gives a duplicate
//     rev id.
//
// LastSeenAt is not stamped here — the schema treats "never seen" as a state the table must hold,
// and the repository has no claim to when a user was last seen.
func (u *MemoryUsers) Upsert(_ context.Context, user User) error {
	if user.Username == "" {
		return fmt.Errorf("store: upsert user with an empty username: %w", ErrInvalidConfig)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if user.ID == "" {
		if j, ok := u.byName[user.Username]; ok {
			user.ID = u.users[j].ID
		} else {
			user.ID = NewID("u")
		}
	}
	if i, ok := u.index[user.ID]; ok {
		old := u.users[i]
		u.users[i] = user // same position: seq order preserved
		delete(u.byName, old.Username)
		u.byName[user.Username] = i
		return nil
	}
	// The table's UNIQUE on username (the wp96 review's F2): an explicit id no row carries while
	// the username belongs to a different row is a conflicting write — the error PostgresUsers.Upsert
	// maps from the raw 23505 the INSERT raises. Rejected, not silently reassigned: the same
	// discipline MemoryConfigHistory gives a duplicate rev id. (The resolve-first path above can
	// never land here: a resolved id always hits the index branch.)
	if j, ok := u.byName[user.Username]; ok {
		return fmt.Errorf("store: upsert user %q: username already held by user %s: %w", user.Username, u.users[j].ID, ErrInvalidConfig)
	}
	u.users = append(u.users, user)
	u.index[user.ID] = len(u.users) - 1
	u.byName[user.Username] = len(u.users) - 1
	return nil
}

var _ UsersRepository = (*MemoryUsers)(nil)

// UserDTO projects a user onto its wire type (dto.User, api.md §9.1). It lives in the store for the
// same reason AuditDTO and ConfigRevisionDTO do: the projection is one function shared by the list
// and any future single-user endpoint. TokenCount has no domain counterpart — the count belongs to
// the token store — and DisplayName/Email/PasswordHash have no dto.User fields: a repository
// returning a DTO would have to pick one shape and lose the other, so the DTO carries the domain
// type and the projection drops what the wire does not (the ConfigRevision precedent).
func UserDTO(u User) dto.User {
	out := dto.User{
		ID:       u.ID,
		Username: u.Username,
		Source:   u.Source,
		Sub:      u.Sub,
		Groups:   u.Groups,
		Role:     dto.Role(u.Role),
	}
	if !u.LastSeenAt.IsZero() {
		out.LastSeenAt = u.LastSeenAt.UTC().Format(time.RFC3339)
	}
	return out
}

// ——— namespace grants ———

// NamespaceGrant is one namespace↔user binding (D2): one namespace per user, cmux-u-<name>,
// labelled cmux.io/tenant. Seeded from the freeidp groups claim at first login and **keyed on
// sub** — F64 pins the claim: a binding keyed on the wrong one moves a user's entire namespace set
// the day freeidp renames them.
type NamespaceGrant struct {
	Namespace string
	Sub       string
	Username  string
	GrantedAt time.Time
}

// NamespaceRepository is D2's binding rows.
type NamespaceRepository interface {
	// Put inserts or replaces a binding. An empty namespace or sub is ErrInvalidConfig.
	Put(ctx context.Context, g NamespaceGrant) error
	// ListForSub returns every binding for a subject — the set M8's /api/v1/me answers with —
	// sorted by namespace.
	ListForSub(ctx context.Context, sub string) ([]NamespaceGrant, error)
	// ListForSubs is the bulk form of ListForSub (F88): the bindings for many subjects in one
	// read, keyed on sub, each subject's set sorted by namespace. A subject with no bindings has
	// no entry, and an empty subs slice reads nothing. The §9.1 users list fills a whole page's
	// User.namespaces from this, so the page's cost stops scaling with the page size.
	ListForSubs(ctx context.Context, subs []string) (map[string][]NamespaceGrant, error)
	// Delete removes a binding; a missing one is ErrNotFound.
	Delete(ctx context.Context, sub, namespace string) error
}

// MemoryNamespaceGrants is the in-memory NamespaceRepository.
type MemoryNamespaceGrants struct {
	cfg   Config
	mu    sync.RWMutex
	byKey map[string]NamespaceGrant // sub\x00namespace → grant
}

func newMemoryNamespaceGrants(cfg Config) *MemoryNamespaceGrants {
	return &MemoryNamespaceGrants{cfg: cfg, byKey: map[string]NamespaceGrant{}}
}

// grantKey is the map key: NUL-separated so no username can forge another's key.
func grantKey(sub, namespace string) string { return sub + "\x00" + namespace }

// Put inserts or replaces a binding, stamping the clock when the caller left GrantedAt empty.
func (g *MemoryNamespaceGrants) Put(_ context.Context, grant NamespaceGrant) error {
	if grant.Namespace == "" || grant.Sub == "" {
		return fmt.Errorf("store: namespace grant %q/%q: %w", grant.Namespace, grant.Sub, ErrInvalidConfig)
	}
	if grant.GrantedAt.IsZero() {
		grant.GrantedAt = g.cfg.Now()
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.byKey[grantKey(grant.Sub, grant.Namespace)] = grant
	return nil
}

// ListForSub returns every binding for a subject, sorted by namespace.
func (g *MemoryNamespaceGrants) ListForSub(_ context.Context, sub string) ([]NamespaceGrant, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	out := make([]NamespaceGrant, 0, len(g.byKey))
	for _, grant := range g.byKey {
		if grant.Sub == sub {
			out = append(out, grant)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Namespace < out[j].Namespace })
	return out, nil
}

// ListForSubs is the bulk form of ListForSub (F88): one pass over the table under one read lock,
// grouped by sub — the N+1 the §9.1 users list used to pay, one ListForSub scan per row, answered
// here as a single sweep.
func (g *MemoryNamespaceGrants) ListForSubs(_ context.Context, subs []string) (map[string][]NamespaceGrant, error) {
	want := make(map[string]struct{}, len(subs))
	for _, sub := range subs {
		want[sub] = struct{}{}
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	out := make(map[string][]NamespaceGrant, len(subs))
	for _, grant := range g.byKey {
		if _, ok := want[grant.Sub]; ok {
			out[grant.Sub] = append(out[grant.Sub], grant)
		}
	}
	for _, grants := range out {
		sort.Slice(grants, func(i, j int) bool { return grants[i].Namespace < grants[j].Namespace })
	}
	return out, nil
}

// Delete removes a binding; a missing one is ErrNotFound.
func (g *MemoryNamespaceGrants) Delete(_ context.Context, sub, namespace string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	key := grantKey(sub, namespace)
	if _, ok := g.byKey[key]; !ok {
		return fmt.Errorf("store: namespace grant %s/%s: %w", namespace, sub, ErrNotFound)
	}
	delete(g.byKey, key)
	return nil
}

var _ NamespaceRepository = (*MemoryNamespaceGrants)(nil)

// ——— terminal sessions ———

// TerminalSession is one named tmux session's index row (D4/D5): tmux holds the bytes, the store
// holds this metadata, and D6's /api/v1/terminals/* routes read it in M10. Socket is the tmux
// socket (`-L cmux-<appuser>`) the session lives on, so sessions are scoped per app-user and one
// user cannot attach to another's on a shared machine.
type TerminalSession struct {
	ID         string
	Name       string
	Socket     string
	Machine    string
	Namespace  string
	Owner      string
	CreatedAt  time.Time
	LastSeenAt time.Time
}

// TerminalSessionRepository is D4/D5's metadata surface.
type TerminalSessionRepository interface {
	// Put inserts or replaces an index row. An empty name is ErrInvalidConfig; the id is minted
	// when the caller left it empty.
	Put(ctx context.Context, s TerminalSession) error
	// Get returns one row by id, or ErrNotFound.
	Get(ctx context.Context, id string) (TerminalSession, error)
	// List returns a page of sessions newest-first — filtered by namespace when non-empty — plus
	// the total.
	List(ctx context.Context, namespace string, limit int, cursor string) ([]TerminalSession, int, error)
	// Delete removes a row; a missing one is ErrNotFound.
	Delete(ctx context.Context, id string) error
}

// MemoryTerminalSessions is the in-memory TerminalSessionRepository.
type MemoryTerminalSessions struct {
	cfg      Config
	mu       sync.RWMutex
	sessions []TerminalSession
	index    map[string]int
	// nameIndex mirrors index keyed on name — the schema's UNIQUE (name) is a real second
	// identity, and Put has to enforce it the way index enforces id (the wp96 review's F2):
	// PostgresTerminalSessions.Put's conflict target covers (id) alone, so a name conflict
	// arrives there as a raw 23505 the driver wraps.
	nameIndex map[string]int
}

func newMemoryTerminalSessions(cfg Config) *MemoryTerminalSessions {
	return &MemoryTerminalSessions{cfg: cfg, index: map[string]int{}, nameIndex: map[string]int{}}
}

// Put inserts or replaces a row: by id when the caller carries one, and the UNIQUE name enforced
// on both keys — a write that names a session another row already carries is ErrInvalidConfig,
// not a second row the schema would refuse. (PostgresTerminalSessions.Put maps the same
// conflict out of the raw 23505 its ON CONFLICT (id) target cannot cover.)
func (s *MemoryTerminalSessions) Put(_ context.Context, ts TerminalSession) error {
	if ts.Name == "" {
		return fmt.Errorf("store: terminal session with an empty name: %w", ErrInvalidConfig)
	}
	if ts.ID == "" {
		ts.ID = NewID("ts")
	}
	if ts.CreatedAt.IsZero() {
		ts.CreatedAt = s.cfg.Now()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if i, ok := s.index[ts.ID]; ok {
		old := s.sessions[i]
		s.sessions[i] = ts
		delete(s.nameIndex, old.Name)
		s.nameIndex[ts.Name] = i
		return nil
	}
	if j, ok := s.nameIndex[ts.Name]; ok {
		return fmt.Errorf("store: terminal session %q: name already held by session %s: %w", ts.Name, s.sessions[j].ID, ErrInvalidConfig)
	}
	s.index[ts.ID] = len(s.sessions)
	s.nameIndex[ts.Name] = len(s.sessions)
	s.sessions = append(s.sessions, ts)
	return nil
}

// Get returns one row by id, or ErrNotFound.
func (s *MemoryTerminalSessions) Get(_ context.Context, id string) (TerminalSession, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	i, ok := s.index[id]
	if !ok {
		return TerminalSession{}, fmt.Errorf("store: terminal session %s: %w", id, ErrNotFound)
	}
	return s.sessions[i], nil
}

// List returns a page of sessions newest-first, filtered by namespace when non-empty, plus the
// total matching the filter.
//
// The collect-then-window shape is the one MemoryConfigHistory.ListRevisions carries, and it is
// deliberate: the previous implementation walked one cursor down and guarded the namespace skip
// inside the loop, so an empty filter — which short-circuits the guard — never decremented the
// cursor and every slot of the page repeated the same row (the wp96 review's F1, pinned by
// TestMemoryTerminalSessionsListUnfiltered). Collecting the matches first makes the unfiltered
// read and the filtered read the same walk.
func (s *MemoryTerminalSessions) List(_ context.Context, namespace string, limit int, cursor string) ([]TerminalSession, int, error) {
	n, offset, err := page(limit, cursor)
	if err != nil {
		return nil, 0, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var matching []TerminalSession
	for i := len(s.sessions) - 1; i >= 0; i-- {
		if namespace != "" && s.sessions[i].Namespace != namespace {
			continue
		}
		matching = append(matching, s.sessions[i])
	}
	total := len(matching)
	if offset >= total {
		return []TerminalSession{}, total, nil
	}
	end := offset + n
	if end > total {
		end = total
	}
	return matching[offset:end], total, nil
}

// Delete removes a row; a missing one is ErrNotFound.
func (s *MemoryTerminalSessions) Delete(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.index[id]
	if !ok {
		return fmt.Errorf("store: terminal session %s: %w", id, ErrNotFound)
	}
	delete(s.index, id)
	delete(s.nameIndex, s.sessions[i].Name)
	s.sessions = append(s.sessions[:i], s.sessions[i+1:]...)
	// Re-index what moved: the indexes store positions, and the drop shifted everything after i.
	for j := i; j < len(s.sessions); j++ {
		s.index[s.sessions[j].ID] = j
		s.nameIndex[s.sessions[j].Name] = j
	}
	return nil
}

var _ TerminalSessionRepository = (*MemoryTerminalSessions)(nil)

// ——— shared helpers ———

// NewID mints an id in the `<prefix>_<8 hex>` shape the API's identifiers use (lease_8f31c2d4,
// audit ids, revIds) so one function covers every generated identifier in the package.
func NewID(prefix string) string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
	}
	return fmt.Sprintf("%s_%s", prefix, hex.EncodeToString(b[:]))
}

// page resolves a (limit, cursor) pair to a size and an offset. The cursor is the offset encoded as
// a string, which is what dto's `nextCursor` fields allow and the simplest thing that survives a
// move to a SQL OFFSET.
func page(limit int, cursor string) (int, int, error) {
	n := limit
	if n <= 0 {
		n = DefaultPageSize
	}
	if n > MaxPageSize {
		n = MaxPageSize
	}
	offset := 0
	if cursor != "" {
		if _, err := fmt.Sscanf(cursor, "%d", &offset); err != nil || offset < 0 {
			return 0, 0, fmt.Errorf("store: cursor %q: %w", truncate(cursor, 32), ErrInvalidConfig)
		}
	}
	return n, offset, nil
}

// truncate bounds a string before it becomes an error message.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
