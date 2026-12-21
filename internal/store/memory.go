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

// memory.go is v1's implementation of Store: three in-process repositories behind the same
// interfaces the v1.1 Postgres implementation will satisfy.
//
// It is not a fake. api.md §2.1 makes audit, config history and leases the three things v1 does not
// read from the cluster, and plan.md Q6 says the database that would hold them is v1.1 — so the
// choices are "an in-process store with the real interface" or "three endpoints that always answer
// empty". The first keeps M3 from inventing a second API surface when the driver lands, and it lets
// the lease issuer, the audit reader and the config-history endpoints be exercised today.

// Memory is the v1 Store. Every repository is a mutex over a slice or a map — the same shape a
// single-replica internal tool needs and nothing more.
type Memory struct {
	cfg     Config
	leases  *MemoryLeases
	audit   *MemoryAudit
	history *MemoryConfigHistory
}

// NewMemory returns a memory store on DefaultConfig.
func NewMemory() *Memory { return NewMemoryWithConfig(DefaultConfig()) }

// NewMemoryWithConfig returns a memory store with cfg's clock and logger.
func NewMemoryWithConfig(cfg Config) *Memory {
	cfg = cfg.Normalize()
	return &Memory{
		cfg:     cfg,
		leases:  newMemoryLeases(cfg),
		audit:   newMemoryAudit(cfg),
		history: newMemoryConfigHistory(cfg),
	}
}

// Leases returns the lease repository.
func (m *Memory) Leases() lease.Repository { return m.leases }

// Audit returns the audit-log repository.
func (m *Memory) Audit() AuditRepository { return m.audit }

// ConfigHistory returns the config-revision repository.
func (m *Memory) ConfigHistory() ConfigRepository { return m.history }

// Driver reports DriverMemory.
func (m *Memory) Driver() Driver { return DriverMemory }

// Ping always succeeds for a memory store; it exists so the readiness check can call the store
// unconditionally once v1.1 makes it conditional.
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
