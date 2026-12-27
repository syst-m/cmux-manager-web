package store

import "time"

// schema.go carries the Postgres half of M7's two constants and the schema itself.
//
// The schema is a Go const, not a filesystem migrations dir: the M7 row's `MigrationsDir` names a
// path, but the container is readOnlyRootFilesystem with only an emptyDir /tmp
// (30-deployment.yaml.tmpl:109), so a migrations directory would need a volume the app does not
// have and the Go half cannot add. The //go:embed migrations/*.sql conversion is the route when
// the first column change lands (the repo already embeds twice — api/embed.go, web/embed.go), and
// the schema_migrations table below makes that conversion a code change rather than a schema
// change. Until then OpenPostgres applies this DDL verbatim; every statement is idempotent.

// DefaultPoolSize is the connection-pool size when the config's PoolSize is 0. stdlib.OpenDB
// ships database/sql's defaults — unlimited open connections, 2 idle — and the unlimited half is
// the dangerous one: every pod holds a cnpg connection budget it never spends and always can.
const DefaultPoolSize = 10

// DefaultPingTimeout bounds Postgres.Ping. A readiness probe must not be able to hang the pod:
// /readyz gates on the store, so a wedged connection has to fail the probe, not stall it.
const DefaultPingTimeout = 2 * time.Second

// DefaultSchemaTimeout bounds OpenPostgres's schema apply. The wp96 review's F3: the apply used to
// borrow DefaultPingTimeout, and a readiness probe and a DDL application are not the same workload —
// the apply re-runs the whole idempotent schema on every start, takes locks while a peer pod may
// hold one, and can legitimately run slower than the table scans a probe does. Two seconds turns a
// slow start into a CrashLoop; thirty keeps "wedged" wedged and "busy" merely busy.
const DefaultSchemaTimeout = 30 * time.Second

// Schema is the M7 DDL: the seven tables the store needs, in dependency order of nothing and
// importance of some. Column names mirror the Go struct fields in snake_case, because the
// repositories scan rows into structs and a mismatch compiles fine and reads the wrong value.
// Where a Go struct exists (lease.Lease, logx.AuditEvent, store.ConfigRevision) the struct is the
// spec; where none exists (User, NamespaceGrant, TerminalSession) this DDL is the spec and the
// record types in memory.go are defined alongside it.
//
// Conventions the DDL encodes, each paid for by a decision above:
//
//   - "at", "before" and "after" are quoted everywhere — in the DDL and in every generated
//     query. AT is a keyword (AT TIME ZONE), and quoting removes the class rather than requiring
//     a reader to remember which three identifiers are the safe ones.
//   - The leases table has **no token column**: the DB stores the hash and drops the cleartext
//     (api.md §8.1 — "a UI that could re-read it in cleartext is a token-export machine"), so a
//     Postgres Get returns an empty Token field by design, and lease.DTOWithToken stays the only
//     cleartext path.
//   - The seq columns give the repositories an insertion order independent of timestamps: a
//     pinned clock in a test, or two events in the same second in production, must not make
//     "newest first" ambiguous. The audit table's seq is load-bearing twice — F-08 called
//     Postgres "the durable history", and the durable history is ordered.
const Schema = `
CREATE TABLE IF NOT EXISTS users (
    seq           BIGSERIAL PRIMARY KEY,
    id            TEXT NOT NULL UNIQUE,
    username      TEXT NOT NULL UNIQUE,
    display_name  TEXT NOT NULL DEFAULT '',
    email         TEXT NOT NULL DEFAULT '',
    source        TEXT NOT NULL DEFAULT '',
    sub           TEXT NOT NULL DEFAULT '',
    groups        JSONB NOT NULL DEFAULT '[]',
    role          TEXT NOT NULL DEFAULT 'read-only',
    password_hash TEXT NOT NULL DEFAULT '',
    last_seen_at  TIMESTAMPTZ
);

CREATE TABLE IF NOT EXISTS namespace_grants (
    seq         BIGSERIAL PRIMARY KEY,
    namespace   TEXT NOT NULL,
    sub         TEXT NOT NULL,
    username    TEXT NOT NULL DEFAULT '',
    granted_at  TIMESTAMPTZ NOT NULL,
    UNIQUE (namespace, sub)
);

-- M8 (C2): the UNIQUE above is namespace-leading, so the query the auth resolver runs on *every*
-- authenticated request — WHERE sub = $1, via ListForSub — had nothing to use and would plan as a
-- sequential scan. This is the index it needs. No schema_migrations row: every statement in this
-- file is idempotent and OpenPostgres re-applies the whole DDL on every start, so the bare
-- statement is the ledger entry.
CREATE INDEX IF NOT EXISTS namespace_grants_sub_idx ON namespace_grants (sub);

CREATE TABLE IF NOT EXISTS terminal_sessions (
    seq          BIGSERIAL PRIMARY KEY,
    id           TEXT NOT NULL UNIQUE,
    name         TEXT NOT NULL UNIQUE,
    socket       TEXT NOT NULL DEFAULT '',
    machine      TEXT NOT NULL DEFAULT '',
    namespace    TEXT NOT NULL DEFAULT '',
    owner        TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL,
    last_seen_at TIMESTAMPTZ
);

-- PostgresTerminalSessions.List lists a namespace's sessions: WHERE namespace = $1, run twice
-- per request (COUNT(*) for the total, then the ORDER BY seq DESC page) — and the only keys
-- this table had were id's and name's UNIQUE, so the filtered read was a sequential scan on a
-- table that only grows. Same idempotent-statement shape as namespace_grants_sub_idx above: no
-- schema_migrations row, the statement is the ledger entry.
--
-- Composite (namespace, seq), not plain (namespace): one namespace's session history accumulates
-- for the life of the table, and the page query orders by seq DESC with LIMIT/OFFSET — a plain
-- (namespace) index must gather every matching row and top-N sort it, while (namespace, seq)
-- lets a backward index walk serve the page in order and skip the offset. The COUNT half wants
-- no different shape: the equality column leads both indexes. One BIGINT of write-side width,
-- paid once per session create. A single trailing sort column needs no DESC in the definition —
-- Postgres walks a btree backward for the DESC ordering.
CREATE INDEX IF NOT EXISTS terminal_sessions_namespace_seq_idx ON terminal_sessions (namespace, seq);

CREATE TABLE IF NOT EXISTS leases (
    seq                 BIGSERIAL PRIMARY KEY,
    id                  TEXT NOT NULL UNIQUE,
    v                   INTEGER NOT NULL,
    session_id          TEXT NOT NULL,
    session_uid         TEXT NOT NULL DEFAULT '',
    token_hash          TEXT NOT NULL,
    token_fingerprint   TEXT NOT NULL DEFAULT '',
    port                INTEGER NOT NULL DEFAULT 0,
    issued_at           TIMESTAMPTZ NOT NULL,
    expires_at          TIMESTAMPTZ NOT NULL,
    previous_token_hash TEXT NOT NULL DEFAULT '',
    previous_expires_at TIMESTAMPTZ,
    state               TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS leases_token_hash_idx ON leases (token_hash);
CREATE INDEX IF NOT EXISTS leases_previous_token_hash_idx ON leases (previous_token_hash);

-- F132: ListBySession runs WHERE session_id = $1 ORDER BY issued_at DESC, seq DESC — one read per
-- lease-list request per spelling F131 added — and with no index on session_id the planner took a
-- sequential scan on a table that only grows (the sweep flips state; nothing calls Delete). Same
-- idempotent-statement shape as namespace_grants_sub_idx above: no schema_migrations row, the
-- statement is the ledger entry.
--
-- Plain (session_id), not a composite (session_id, issued_at DESC, seq DESC): the equality
-- predicate is what selects the rows, and one session's rows are few — a machine's renewals and
-- rotations, not the whole table — so Postgres top-N sorts the handful the index returns for
-- nothing the composite would buy, while the composite's extra width is paid on the write side by
-- every issue, rotate and sweep that rewrites a lease row.
CREATE INDEX IF NOT EXISTS leases_session_id_idx ON leases (session_id);

CREATE TABLE IF NOT EXISTS audit_log (
    seq         BIGSERIAL PRIMARY KEY,
    id          TEXT NOT NULL UNIQUE,
    "at"        TEXT NOT NULL DEFAULT '',
    event       TEXT NOT NULL DEFAULT '',
    actor       TEXT NOT NULL DEFAULT '',
    actor_mode  TEXT NOT NULL DEFAULT '',
    session     TEXT NOT NULL DEFAULT '',
    request_id  TEXT NOT NULL DEFAULT '',
    source_ip   TEXT NOT NULL DEFAULT '',
    user_agent  TEXT NOT NULL DEFAULT '',
    action      TEXT NOT NULL DEFAULT '',
    target      TEXT NOT NULL DEFAULT '',
    "before"    JSONB,
    "after"     JSONB,
    result      TEXT NOT NULL DEFAULT '',
    dry_run     BOOLEAN NOT NULL DEFAULT false,
    duration_ms BIGINT,
    extra       JSONB
);

CREATE TABLE IF NOT EXISTS config_revisions (
    seq            BIGSERIAL PRIMARY KEY,
    rev_id         TEXT NOT NULL UNIQUE,
    "at"           TIMESTAMPTZ NOT NULL,
    actor_id       TEXT NOT NULL DEFAULT '',
    actor_username TEXT NOT NULL DEFAULT '',
    message        TEXT NOT NULL DEFAULT '',
    target         TEXT NOT NULL DEFAULT '',
    changes        JSONB NOT NULL DEFAULT '[]'
);

-- The config-history view lists one target's revisions: ListRevisions runs WHERE target = $1
-- twice per request (COUNT(*) for the total, then the ORDER BY seq DESC page) — and the table's
-- only keys were seq's PRIMARY KEY and rev_id's UNIQUE, so both reads were sequential scans on
-- a table that grows with every config write. Same idempotent-statement shape as
-- namespace_grants_sub_idx above: no schema_migrations row, the statement is the ledger entry.
--
-- Composite (target, seq), for the same reason as terminal_sessions_namespace_seq_idx above —
-- and where F132 chose plain (session_id) for the opposite reason: a session's rows are a
-- machine's renewals and rotations, a handful, while one target's revision history accumulates
-- for the life of the table and the OFFSET grows with it. A plain (target) index would gather
-- every matching revision and sort; (target, seq) serves the page in order and skips the
-- offset. The COUNT half wants no different shape: the equality column leads both indexes, and
-- both are index-only for it. The write-side width is one BIGINT per revision, paid once per
-- admin config write.
CREATE INDEX IF NOT EXISTS config_revisions_target_seq_idx ON config_revisions (target, seq);

-- The migration ledger. M7 records one baseline row; the //go:embed migrations/*.sql conversion
-- gives this table its real job — one row per applied file, applied_at proving it landed.
CREATE TABLE IF NOT EXISTS schema_migrations (
    version    INTEGER PRIMARY KEY,
    name       TEXT NOT NULL,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO schema_migrations (version, name)
VALUES (1, 'm7-baseline')
ON CONFLICT (version) DO NOTHING;
`
