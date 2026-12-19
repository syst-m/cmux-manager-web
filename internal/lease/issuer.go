package lease

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/logx"
	"github.com/syst-m/cmux-manager-web/internal/metrics"
)

// issuer.go is the v1.1 behaviour half: api.md §8.2's four endpoints (issue, list, revoke, rotate)
// plus the two background rules the spec attaches to them — the expiry sweep ("Expiry sets
// state: expired") and the pod-identity check that orphans a lease whose pod was replaced.
//
// Everything the Issuer knows about the world comes through Repository, which is why v1 can ship
// the package at all: plan.md Q6 puts the database in v1.1, so the Issuer depends on an interface
// and internal/store supplies the implementation (in-memory in v1, Postgres in v1.1) without the
// Issuer's signature moving.

// Repository is the storage seam for leases — internal/store's lease repository, whichever
// implementation the build wires (store.Memory now, store.Postgres in v1.1).
//
// GetByTokenHash is here because api.md §8.2 makes it a requirement rather than a convenience:
// "the hash lets the server audit token use without being able to steal tokens from its own
// database", and the WS-PTY handshake validates a presented token server-side. A store that could
// only list-by-session would have to scan every lease to answer that, so the lookup is part of the
// contract instead of an accident of the implementation.
type Repository interface {
	// Put inserts or replaces a lease. The cleartext token is what Put receives; a Postgres
	// implementation stores the hash and drops the cleartext, which is the point of §8.1.
	Put(ctx context.Context, l Lease) error
	// Get returns the lease with id, or an error matching store.ErrNotFound.
	Get(ctx context.Context, id string) (Lease, error)
	// GetByTokenHash resolves a presented cleartext token to its lease — the handshake check.
	GetByTokenHash(ctx context.Context, tokenHash string) (Lease, error)
	// ListBySession returns every lease for a session, newest first (api.md §8.2's list endpoint).
	ListBySession(ctx context.Context, sessionID string) ([]Lease, error)
	// Delete removes a lease. v1.1's retention policy is an open question, so Delete exists without
	// the Issuer calling it: revocation flips state, it does not erase the audit trail.
	Delete(ctx context.Context, id string) error
}

// IssueReason is the `reason` label on cmxweb_leases_issued_total, whose enum observability.md
// §1.2 fixes as initial|rotation|reissue.
type IssueReason string

const (
	// IssueInitial is the first lease ever issued for a session.
	IssueInitial IssueReason = "initial"
	// IssueRotation is the new lease produced by a rotate.
	IssueRotation IssueReason = "rotation"
	// IssueReissue is any later issue while another lease still exists for the session.
	IssueReissue IssueReason = "reissue"
)

// Valid reports whether r is in observability.md §1.2's enum.
func (r IssueReason) Valid() bool {
	switch r {
	case IssueInitial, IssueRotation, IssueReissue:
		return true
	default:
		return false
	}
}

// RevokeReason is the `reason` label on cmxweb_leases_revoked_total: expiry|explicit|rotation.
type RevokeReason string

const (
	// RevokeExpiry is the sweep retiring a lease past its expiresAt.
	RevokeExpiry RevokeReason = "expiry"
	// RevokeExplicit is a POST /leases/{id}:revoke.
	RevokeExplicit RevokeReason = "explicit"
	// RevokeRotation is the old lease being superseded by a rotate once its grace closes.
	RevokeRotation RevokeReason = "rotation"
)

// Valid reports whether r is in observability.md §1.2's enum.
func (r RevokeReason) Valid() bool {
	switch r {
	case RevokeExpiry, RevokeExplicit, RevokeRotation:
		return true
	default:
		return false
	}
}

// Config is the Issuer's knobs. `--lease-rotation-grace` is the only one the Deployment passes; the
// rest come from the spec's defaults so a config with no lease block still issues 12h leases.
type Config struct {
	// TTL is the default lease lifetime (api.md §8.2: 12h).
	TTL time.Duration
	// MaxTTL caps a caller-requested ttl (api.md §8.2: 7d).
	MaxTTL time.Duration
	// RotationGrace is how long a rotated-from token stays valid (api.md §8.2, default 15m).
	RotationGrace time.Duration
	// Port is the WS-PTY port written into the document (DefaultPort).
	Port int
	// Now is the clock. It is a field rather than a time.Now() call so a test can pin expiry
	// instead of sleeping: the state machine is the part worth testing and 12h is not a fast suite.
	Now func() time.Time
	// Logger receives issue/revoke/rotate lines; nil means the package default.
	Logger *slog.Logger
}

// DefaultConfig is the spec-shaped config: 12h TTL, 7d max, 15m rotation grace, port 7777.
func DefaultConfig() Config {
	return Config{
		TTL:           DefaultTTL,
		MaxTTL:        MaxTTL,
		RotationGrace: DefaultRotationGrace,
		Port:          DefaultPort,
		Now:           func() time.Time { return time.Now().UTC() },
	}
}

// Normalize fills the unset fields from DefaultConfig.
func (c Config) Normalize() Config {
	d := DefaultConfig()
	if c.TTL <= 0 {
		c.TTL = d.TTL
	}
	if c.MaxTTL <= 0 {
		c.MaxTTL = d.MaxTTL
	}
	if c.RotationGrace < 0 {
		c.RotationGrace = d.RotationGrace
	}
	if c.Port <= 0 {
		c.Port = d.Port
	}
	if c.Now == nil {
		c.Now = d.Now
	}
	if c.Logger == nil {
		c.Logger = logx.Named(nil, logx.LoggerLease)
	}
	return c
}

// Issuer is the v1.1 lease service — "internal/lease owns the schema" (api.md §8) and this is the
// type that owns it. One instance is built in main.go and handed to the API layer.
type Issuer struct {
	cfg  Config
	repo Repository
	log  *slog.Logger
}

// NewIssuer wires an Issuer to a Repository. A nil repository is an error rather than a nil-safe
// no-op: an issuer that silently returns "no leases" from an unwired v1 build is the kind of stub
// that survives to production and looks like a feature.
func NewIssuer(cfg Config, repo Repository) (*Issuer, error) {
	if repo == nil {
		return nil, fmt.Errorf("lease: NewIssuer called with a nil Repository")
	}
	cfg = cfg.Normalize()
	return &Issuer{cfg: cfg, repo: repo, log: cfg.Logger}, nil
}

// Config returns the normalised configuration the Issuer was built with.
func (i *Issuer) Config() Config { return i.cfg }

// IssueRequest is one issue (POST /api/v1/sessions/{id}/leases, body {"ttl": "12h"}).
type IssueRequest struct {
	// SessionID and SessionUID are the pod pair api.md §8.1 binds the lease to. The UID is required:
	// issuing against a name alone is the failure mode §8.1 names ("a recycled UID look[s] valid").
	SessionID  string
	SessionUID string
	// TTL is the requested lifetime; 0 means Config.TTL. Above Config.MaxTTL it is ErrTTLTooLong.
	TTL time.Duration
	// Actor is the authenticated principal — the `principal` metric label and the audit actor.
	Actor string
	// ActorMode is the credential kind the actor authenticated with (auth.CredentialKind), recorded
	// so an audit reader can tell a session-cookie action from a bearer-token one.
	ActorMode string
}

// Issue creates a lease and returns it **with the cleartext token** — the only time the API can
// show it (api.md §8.2: "Issue and rotate return the cleartext token exactly once").
func (i *Issuer) Issue(ctx context.Context, req IssueRequest) (Lease, error) {
	ttl := req.TTL
	if ttl <= 0 {
		ttl = i.cfg.TTL
	}
	existing, err := i.repo.ListBySession(ctx, req.SessionID)
	if err != nil {
		return Lease{}, fmt.Errorf("lease: list before issue for %s: %w", req.SessionID, err)
	}
	reason := IssueInitial
	if len(existing) > 0 {
		reason = IssueReissue
	}
	l, err := i.newLease(req.SessionID, req.SessionUID, ttl, reason)
	if err != nil {
		return Lease{}, err
	}
	if err := i.repo.Put(ctx, l); err != nil {
		return Lease{}, fmt.Errorf("lease: store issued lease %s: %w", l.ID, err)
	}
	// The post-mutation set is the pre-read the reissue check already paid for, plus the new
	// lease: no extra store read on the hot path (WP20 finding 1).
	i.observe(l, append(existing, l), req.Actor, string(reason))
	i.log.Info("lease issued",
		slog.String("session", l.SessionID),
		slog.String("lease_id", l.ID),
		slog.String("reason", string(reason)),
		slog.String("actor", req.Actor),
	)
	return l, nil
}

// newLease builds and normalises one lease for the given reason, applying Config to the fields the
// constructors default.
func (i *Issuer) newLease(sessionID, sessionUID string, ttl time.Duration, reason IssueReason) (Lease, error) {
	if !reason.Valid() {
		return Lease{}, fmt.Errorf("lease: issue reason %q: %w", reason, ErrBadReason)
	}
	l, err := New(sessionID, sessionUID, ttl)
	if err != nil {
		return Lease{}, err
	}
	l.Port = i.cfg.Port
	l.IssuedAt = i.cfg.Now()
	l.ExpiresAt = l.IssuedAt.Add(ttl)
	return l, nil
}

// List returns every lease for a session, newest first, with the token as hash + fingerprint
// (api.md §8.2's list row). The returned DTOs never carry the cleartext.
func (i *Issuer) List(ctx context.Context, sessionID string) ([]Lease, error) {
	leases, err := i.repo.ListBySession(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("lease: list %s: %w", sessionID, err)
	}
	sort.SliceStable(leases, func(a, b int) bool { return leases[a].IssuedAt.After(leases[b].IssuedAt) })
	i.observeSet(sessionID, leases)
	return leases, nil
}

// Get returns one lease by id.
func (i *Issuer) Get(ctx context.Context, leaseID string) (Lease, error) {
	l, err := i.repo.Get(ctx, leaseID)
	if err != nil {
		return Lease{}, fmt.Errorf("lease: get %s: %w", leaseID, err)
	}
	return l, nil
}

// RevokeRequest is one revoke (POST /api/v1/leases/{leaseId}:revoke, body {"reason": "pod
// replaced"}).
type RevokeRequest struct {
	LeaseID string
	// Reason is the metric enum (explicit|expiry|rotation).
	Reason RevokeReason
	// Detail is the API body's free text — "pod replaced" — kept for the audit record, where the
	// enum alone loses why a human revoked it.
	Detail string
	Actor  string
	// ActorMode is the credential kind, as in IssueRequest.
	ActorMode string
}

// Revoke flips a lease to revoked and returns it. Revoking is a state change, not a delete: the
// audit trail and the one-shot token history both need the row to survive.
func (i *Issuer) Revoke(ctx context.Context, req RevokeRequest) (Lease, error) {
	if !req.Reason.Valid() {
		return Lease{}, fmt.Errorf("lease: revoke reason %q: %w", req.Reason, ErrBadReason)
	}
	l, err := i.repo.Get(ctx, req.LeaseID)
	if err != nil {
		return Lease{}, fmt.Errorf("lease: revoke %s: %w", req.LeaseID, err)
	}
	if l.State == StateRevoked {
		return l, fmt.Errorf("lease: revoke %s: %w", req.LeaseID, ErrAlreadyRevoked)
	}
	l.State = StateRevoked
	if err := i.repo.Put(ctx, l); err != nil {
		return Lease{}, fmt.Errorf("lease: store revoked lease %s: %w", l.ID, err)
	}
	// The revocation is recorded; the gauge describes the session's set as it now stands (WP20
	// finding 1). Revoke is not the hot path Issue is, so this is the one caller pair that pays
	// for the post-mutation snapshot itself.
	set, err := i.repo.ListBySession(ctx, l.SessionID)
	if err != nil {
		return Lease{}, fmt.Errorf("lease: list after revoke for %s: %w", l.SessionID, err)
	}
	i.observe(l, set, req.Actor, string(req.Reason))
	i.log.Info("lease revoked",
		slog.String("session", l.SessionID),
		slog.String("lease_id", l.ID),
		slog.String("reason", string(req.Reason)),
		slog.String("detail", req.Detail),
		slog.String("actor", req.Actor),
	)
	return l, nil
}

// Rotate issues a replacement lease and revokes the old one, whose token stays authenticatable
// only through the grace window (api.md §8.2: "On rotation the previous token stays valid until
// `previousExpiresAt` = rotation + `--lease-rotation-grace`"). It returns the **new** lease with
// its cleartext token; the old lease keeps authenticating until its grace closes, and from
// rotation onward its State is revoked so ActiveAt() answers false from the first instant — the
// grace window lives solely in PreviousActiveAt, never in the old token's own ActiveAt.
func (i *Issuer) Rotate(ctx context.Context, leaseID string, ttl time.Duration, actor string) (Lease, error) {
	if ttl <= 0 {
		ttl = i.cfg.TTL
	}
	old, err := i.repo.Get(ctx, leaseID)
	if err != nil {
		return Lease{}, fmt.Errorf("lease: rotate %s: %w", leaseID, err)
	}
	if old.State != StateActive {
		return Lease{}, fmt.Errorf("lease: rotate %s in state %s: %w", leaseID, old.State, ErrNotActive)
	}
	now := i.cfg.Now()
	if old.Expired(now) {
		return Lease{}, fmt.Errorf("lease: rotate %s: %w", leaseID, ErrNotActive)
	}
	fresh, err := i.newLease(old.SessionID, old.SessionUID, ttl, IssueRotation)
	if err != nil {
		return Lease{}, err
	}
	if err := i.repo.Put(ctx, fresh); err != nil {
		return Lease{}, fmt.Errorf("lease: store rotated lease %s: %w", fresh.ID, err)
	}
	// The old lease is revoked — it no longer owns an active token — and carries the new lease's
	// grace window: that is what "a session mid-serve picks up the rotated file without a hard 401
	// window" costs, and it is why the schema has previousTokenHash at all. Both fields are
	// load-bearing: without the state flip, ActiveAt() keeps checking the original expiresAt and
	// ResolveToken accepts the rotated-from token for the full original TTL instead of rotation +
	// grace; the grace window is what PreviousActiveAt (and the repository's token-hash lookup)
	// consults for the rotation-to-grace overlap.
	old.State = StateRevoked
	old.PreviousTokenHash = fresh.TokenHash
	old.PreviousExpiresAt = now.Add(i.cfg.RotationGrace)
	if err := i.repo.Put(ctx, old); err != nil {
		return Lease{}, fmt.Errorf("lease: record rotation on %s: %w", old.ID, err)
	}
	// Both puts are done, so the session's set is complete and current: the revoked old lease,
	// the fresh one, and any others (WP20 finding 1).
	set, err := i.repo.ListBySession(ctx, old.SessionID)
	if err != nil {
		return Lease{}, fmt.Errorf("lease: list after rotate for %s: %w", old.SessionID, err)
	}
	i.observe(fresh, set, actor, string(IssueRotation))
	i.log.Info("lease rotated",
		slog.String("session", old.SessionID),
		slog.String("lease_id", old.ID),
		slog.String("new_lease_id", fresh.ID),
		slog.String("actor", actor),
	)
	return fresh, nil
}

// ResolveToken answers the WS-PTY handshake's question — "is this token one I issued and is it
// still good" — without the caller knowing the lease id. api.md §8.2 puts the check server-side so
// "a dead token fails the connect, never the handshake parse".
func (i *Issuer) ResolveToken(ctx context.Context, token string) (Lease, error) {
	if token == "" {
		return Lease{}, fmt.Errorf("lease: empty token: %w", ErrNoToken)
	}
	l, err := i.repo.GetByTokenHash(ctx, TokenHashOf(token))
	if err != nil {
		return Lease{}, fmt.Errorf("lease: resolve token: %w", err)
	}
	now := i.cfg.Now()
	switch {
	case l.ActiveAt(now):
		return l, nil
	case l.PreviousActiveAt(now):
		// The rotated-from token: still accepted inside the grace window (§8.2).
		return l, nil
	default:
		return l, fmt.Errorf("lease: token for lease %s is %s: %w", l.ID, l.State, ErrNotActive)
	}
}

// Expire is the sweep: it revokes every lease past its expiresAt and returns how many it changed.
// api.md §8.2 makes expiry a state transition ("Expiry sets `state: \"expired\"`") rather than
// something inferred at read time, which is why it needs a caller — main.go runs it on a ticker and
// tests call it directly.
func (i *Issuer) Expire(ctx context.Context) (int, error) {
	now := i.cfg.Now()
	var changed int
	// The sweep walks the sessions it can enumerate. A Postgres implementation replaces this with
	// one UPDATE ... WHERE expires_at < now; the interface stays the same because the caller only
	// cares how many moved.
	for _, session := range i.sessions(ctx) {
		leases, err := i.repo.ListBySession(ctx, session)
		if err != nil {
			return changed, fmt.Errorf("lease: sweep session %s: %w", session, err)
		}
		for j, l := range leases {
			// The sweep's two transitions: an active lease past expiresAt becomes expired
			// (api.md §8.2), and a lease whose pod UID moved becomes orphaned. The second needs the
			// live pod, which the Issuer does not hold, so the sweep checks the first and
			// Issuer.ValidatePod is the API kube's watcher calls when a pod is replaced.
			want := l.State
			if l.State == StateActive && l.Expired(now) {
				want = StateExpired
			}
			if want == l.State {
				continue
			}
			l.State = want
			if err := i.repo.Put(ctx, l); err != nil {
				return changed, fmt.Errorf("lease: store swept lease %s: %w", l.ID, err)
			}
			// Keep the iterated slice current with the store so each observation publishes the
			// session's set as it stands after the transitions applied so far (WP20 finding 1):
			// no extra read, and the final observation of the session sees the swept set whole.
			leases[j] = l
			reason := RevokeExpiry
			if want == StateOrphaned {
				reason = RevokeRotation
			}
			i.observe(l, leases, "sweep", string(reason))
			changed++
		}
	}
	return changed, nil
}

// sessions lists the sessions the issuer knows have leases, by asking the repository for the set
// through the one query it can answer cheaply. It exists so Expire does not need a second
// Repository method that only the sweep uses.
func (i *Issuer) sessions(ctx context.Context) []string {
	lister, ok := i.repo.(sessionLister)
	if !ok {
		return nil
	}
	return lister.Sessions(ctx)
}

// sessionLister is the optional extra a Repository can offer: the set of sessions with stored
// leases. store.Memory implements it; a Postgres implementation answers it with SELECT DISTINCT.
type sessionLister interface {
	Sessions(ctx context.Context) []string
}

// observe records the three lease families for one lease: the counters with the reason it was
// issued or revoked for, and the two gauges (active count, seconds remaining) observability.md
// §1.2 defines for v1.1.
//
// `set` is the session's lease set as it stands after the mutation this observation reports — the
// whole session, not the touched lease. WP20 finding 1: this used to be the synthesised
// []Lease{l}, and observeSet — documented to set the gauge from a session's lease set — could
// only ever publish 0 or 1. Each caller hands over the set it already has: Issue appends the new
// lease to the pre-read its reissue check paid for (no extra store read on the hot path), the
// sweep keeps its iterated slice current as it transitions leases, and Revoke and Rotate take the
// post-mutation snapshot ListBySession returns after their puts.
func (i *Issuer) observe(l Lease, set []Lease, actor, reason string) {
	if actor == "" {
		actor = "anonymous"
	}
	switch {
	case l.State == StateRevoked, l.State == StateExpired:
		metrics.LeasesRevokedTotal.WithLabelValues(l.SessionID, actor, reason).Inc()
	default:
		metrics.LeasesIssuedTotal.WithLabelValues(l.SessionID, actor, reason).Inc()
	}
	metrics.LeaseSecondsRemaining.WithLabelValues(l.SessionID, actor).
		Set(float64(max(0, int(time.Until(l.ExpiresAt).Seconds()))))
	i.observeSet(l.SessionID, set)
}

// observeSet sets cmxweb_leases_active{session} from a session's lease set.
func (i *Issuer) observeSet(sessionID string, leases []Lease) {
	now := i.cfg.Now()
	var active int
	for _, l := range leases {
		if l.ActiveAt(now) {
			active++
		}
	}
	metrics.LeasesActive.WithLabelValues(sessionID).Set(float64(active))
}

// ErrBadReason is a reason outside the observability.md §1.2 enums. It is an error rather than a
// silent normalisation because the label set is the contract the eight alerts query.
var ErrBadReason = sentinel("lease: reason not in the metric enum")

// ErrAlreadyRevoked reports revoking a lease that is already revoked — api.md §8.2 returns the
// lease, so the Issuer returns it *and* the error: the handler can answer 200 with the body while
// still telling the caller the call was a no-op.
var ErrAlreadyRevoked = sentinel("lease: lease already revoked")

// ErrNotActive reports rotating or resolving a lease that is not active. errors.Is callers use it
// to answer 409 rather than 404 — the lease exists, it just cannot be used.
var ErrNotActive = sentinel("lease: lease is not active")

// ErrNotFound is re-exported so a caller can check "no such lease" without importing the store
// package the Issuer happens to use.
var ErrNotFound = errors.New("lease: no such lease")
