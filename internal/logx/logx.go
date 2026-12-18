// Package logx is the structured logging surface: slog-based JSON lines to stdout.
//
// docs/architecture.md §3 lists it as "structured logging, slog-based" and docs/deployment.md §2
// as "structured JSON logs + the audit-event writer" — both halves live here so a handler has one
// import for "log this" and "audit this".
//
// The field contract is docs/observability.md §6.1: every line carries ts, level, msg, and
// logger (api|kube|collector|lease|auth|prometheus), plus request_id and actor on anything in the
// request path. `log.format` from config.yaml selects json|text — text exists so a developer can
// read the output locally, json is what the manifest ships, because the cluster's log pipeline is
// the kubelet's and not an ELK stack this project owns.
package logx

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"
)

// Loggers is the closed set of `logger` values observability.md §6.1 defines. A handler takes one
// of these rather than a free string so the field stays a partition and not a per-file invention.
const (
	LoggerAPI       = "api"
	LoggerKube      = "kube"
	LoggerCollector = "collector"
	LoggerLease     = "lease"
	LoggerAuth      = "auth"
	LoggerProm      = "prometheus"
	LoggerAudit     = "audit"
)

// Config is the `log:` block of config.yaml (docs/deployment.md §6.3).
type Config struct {
	// Level: debug | info | warn | error. Empty means info.
	Level string
	// Format: json | text. Empty means json — the manifest value, so a missing key never
	// silently switches a pod's logs to a human format the pipeline cannot parse.
	Format string
	// Audit gates the audit-event writer (§6.2) independently of the app log.
	Audit bool
}

// ParseLevel maps a config string to a slog level; unknown values fall back to info rather than
// disabling logging, and the caller sees the normalised value back.
func ParseLevel(level string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// New builds a logger from Config. Output is stdout: the container has no filesystem to write a
// log file to (readOnlyRootFilesystem, deployment.md §6.4) and kubelet collects stdout.
func New(cfg Config) *slog.Logger {
	return NewWriter(cfg, os.Stdout)
}

// NewWriter is New with the sink injected, so tests and the request-log stream can capture output
// without swapping os.Stdout.
func NewWriter(cfg Config, w io.Writer) *slog.Logger {
	opts := &slog.HandlerOptions{Level: ParseLevel(cfg.Level)}
	var h slog.Handler
	if strings.EqualFold(strings.TrimSpace(cfg.Format), "text") {
		h = slog.NewTextHandler(w, opts)
	} else {
		h = slog.NewJSONHandler(w, opts)
	}
	return slog.New(h)
}

// Default returns a production-shaped logger (JSON at info) for wiring paths that have no config
// in hand yet — `cmxweb version` and the pre-config startup lines.
func Default() *slog.Logger { return New(Config{}) }

// Named returns a logger carrying the `logger` field observability.md §6.1 requires, using one of
// the Logger* constants.
func Named(l *slog.Logger, name string) *slog.Logger {
	if l == nil {
		l = Default()
	}
	return l.With(slog.String("logger", name))
}

// ForRequest adds the two fields that tie a log line to an audit record (§6.1): request_id is
// generated at the mux and propagated through the handler into the Kubernetes call; actor is the
// authenticated principal.
func ForRequest(l *slog.Logger, requestID, actor string) *slog.Logger {
	return l.With(slog.String("request_id", requestID), slog.String("actor", actor))
}

// AuditEvent is one audit record (observability.md §6.2). In v1 it is a JSON line with
// logger=audit; v1.1 writes the same struct to Postgres through internal/store, which is why the
// field set is a type here rather than a bag of key-value pairs at each call site.
type AuditEvent struct {
	// ID is the record's identifier — dto.AuditEntry.ID, api.md §10. A sink mints one when the
	// caller leaves it empty, so a handler can log an event without deciding on an id and the v1.1
	// row still has a primary key.
	ID         string         `json:"id,omitempty"`
	At         string         `json:"at,omitempty"` // RFC3339 UTC; stamped by the sink when empty
	Event      string         `json:"event"`        // dotted, one namespace: session.* lease.* config.* auth.* exec.*
	Actor      string         `json:"actor"`        // the authenticated principal, never the pod name
	ActorMode  string         `json:"actor_mode"`
	Session    string         `json:"session,omitempty"`
	RequestID  string         `json:"request_id,omitempty"`
	SourceIP   string         `json:"source_ip,omitempty"`
	UserAgent  string         `json:"user_agent,omitempty"`
	Action     string         `json:"action"` // matches cmxweb_actions_total{action=...} exactly
	Target     string         `json:"target,omitempty"`
	Before     map[string]any `json:"before,omitempty"`
	After      map[string]any `json:"after,omitempty"`
	Result     string         `json:"result"` // ok | denied | error
	DryRun     bool           `json:"dry_run"`
	DurationMS *int64         `json:"duration_ms,omitempty"`
	Extra      map[string]any `json:"extra,omitempty"`
}

// NewAuditID mints an audit-record id (`audit_1a2b3c4d`). It lives here rather than in
// internal/store because the v1 sink — this function — is what gives a logged event its identity,
// and store cannot be imported from logx (store imports logx for this struct).
func NewAuditID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "audit_" + strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return "audit_" + hex.EncodeToString(b[:])
}

// Audit writes one audit record through l, tagged logger=audit. The v1.1 Postgres writer takes the
// same struct, so a call site does not change when the sink is added.
//
// The sink fills ID and At when the caller left them empty: an audit record without a timestamp is
// not a record, and requiring every call site to stamp one is how a handler forgets.
func Audit(l *slog.Logger, ev AuditEvent) {
	if l == nil {
		l = Default()
	}
	if ev.ID == "" {
		ev.ID = NewAuditID()
	}
	if ev.At == "" {
		ev.At = time.Now().UTC().Format(time.RFC3339)
	}
	Named(l, LoggerAudit).Info("audit",
		slog.String("id", ev.ID),
		slog.String("at", ev.At),
		slog.String("event", ev.Event),
		slog.String("action", ev.Action),
		slog.String("actor", ev.Actor),
		slog.String("actor_mode", ev.ActorMode),
		slog.String("session", ev.Session),
		slog.String("target", ev.Target),
		slog.String("result", ev.Result),
		slog.Bool("dry_run", ev.DryRun),
		slog.Any("before", ev.Before),
		slog.Any("after", ev.After),
	)
}
