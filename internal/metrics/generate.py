#!/usr/bin/env python3
"""Generate internal/metrics/*.go — one file per cmxweb_* metric family.

docs/deployment.md §2 specifies the package as "the cmxweb_* registry; one family per file" and
docs/observability.md §1.2 tabulates the families with their types and label sets. This script is
that table, transcribed, so the package layout is enforced rather than maintained by hand: adding a
metric means adding a row here and re-running, and `--check` fails the build if a committed file has
drifted from its row (the same contract internal/api/dto/generate.py has for dto.go).

    python3 internal/metrics/generate.py           # rewrite the family files
    python3 internal/metrics/generate.py --check   # exit 1 if any file differs

registry.go (the single prometheus.Registry plus the ObserveHTTP/SetBuildInfo/IncAuthEvent/
IncAction helpers) is hand-written and not emitted here.
"""

import os
import subprocess
import sys

HERE = os.path.dirname(os.path.abspath(__file__))

# (file, Go name, metric, type, labels, help) — names and label sets verbatim from
# docs/observability.md §1.2; the help text is the doc's own description of the series.
FAMILIES = [
    ("build_info", "BuildInfo", "cmxweb_build_info", "gauge", ["version", "commit"],
     "Build identity from internal/version, ldflags-injected. Permanently 1: the series attaches "
     "dimensions rather than measuring a quantity (observability.md §1.3)."),
    ("sessions", "Sessions", "cmxweb_sessions", "gauge", ["namespace", "session", "runtime"],
     "Sessions present in the informer cache; runtime is cmux or orca."),
    ("session_ready", "SessionReady", "cmxweb_session_ready", "gauge",
     ["namespace", "session", "runtime", "node"],
     "1 when the session's pod reports Ready, 0 otherwise."),
    ("session_started", "SessionStarted", "cmxweb_session_started", "gauge", ["namespace", "session"],
     "Pod status.startTime as unix seconds."),
    ("session_restarts", "SessionRestarts", "cmxweb_session_restarts", "gauge", ["namespace", "session"],
     "Sum of containerStatuses[].restartCount across the session's pods."),
    ("session_resource_limit", "SessionResourceLimit", "cmxweb_session_resource_limit", "gauge",
     ["namespace", "session", "resource"],
     "Live pod-spec resource limit as a float (cpu cores, memory bytes). The config-drift surface, "
     "exposed as a metric so the alert can compare it to the declared value."),
    ("session_resource_request", "SessionResourceRequest", "cmxweb_session_resource_request", "gauge",
     ["namespace", "session", "resource"],
     "Live pod-spec resource request as a float (cpu cores, memory bytes)."),
    ("actions_total", "ActionsTotal", "cmxweb_actions_total", "counter", ["action", "actor", "session"],
     "Mutations performed through the write path; action matches the audit event's action field "
     "exactly (observability.md §6.2)."),
    ("exec_sessions", "ExecSessions", "cmxweb_exec_sessions", "gauge", ["session", "actor"],
     "In-flight pods/exec WebSockets."),
    ("exec_duration_seconds", "ExecDurationSeconds", "cmxweb_exec_duration_seconds", "histogram",
     ["session", "actor", "result"],
     "One observation per closed exec session, labelled by how it ended."),
    ("log_streams", "LogStreams", "cmxweb_log_streams", "gauge", ["session", "container"],
     "In-flight pods/log followers."),
    ("log_stream_lines_total", "LogStreamLinesTotal", "cmxweb_log_stream_lines_total", "counter",
     ["session", "container"],
     "Log lines shipped to clients."),
    ("watch_reconnects_total", "WatchReconnectsTotal", "cmxweb_watch_reconnects_total", "counter", ["watch"],
     "Informer resyncs and relists, per watched resource type."),
    ("cache_objects", "CacheObjects", "cmxweb_cache_objects", "gauge", ["resource"],
     "Objects held in each shared informer — the read path's working set."),
    ("auth_events_total", "AuthEventsTotal", "cmxweb_auth_events_total", "counter", ["mode", "result"],
     "Authentication outcomes per mode (oidc|local|token|none) and result (success|denied|error)."),
    ("http_requests_total", "HTTPRequestsTotal", "cmxweb_http_requests_total", "counter",
     ["route_group", "method", "status_class"],
     "Requests by route group (open|metrics|app), verb and status class. route_group rather than "
     "path, status_class rather than status: observability.md §1.2."),
    ("http_request_duration_seconds", "HTTPRequestDurationSeconds", "cmxweb_http_request_duration_seconds",
     "histogram", ["route_group", "method", "status_class"],
     "Handler latency by route group, verb and status class."),
    ("prometheus_query_errors_total", "PrometheusQueryErrorsTotal", "cmxweb_prometheus_query_errors_total",
     "counter", ["query"],
     "Failed upstream Prometheus queries, per named query (observability.md §5)."),
    ("prometheus_query_duration_seconds", "PrometheusQueryDurationSeconds",
     "cmxweb_prometheus_query_duration_seconds", "histogram", ["query"],
     "Upstream Prometheus query latency, per named query."),
    ("lease_seconds_remaining", "LeaseSecondsRemaining", "cmxweb_lease_seconds_remaining", "gauge",
     ["session", "principal"],
     "v1.1: seconds until a lease expires."),
    ("leases_active", "LeasesActive", "cmxweb_leases_active", "gauge", ["session"],
     "v1.1: active leases per session."),
    ("leases_issued_total", "LeasesIssuedTotal", "cmxweb_leases_issued_total", "counter",
     ["session", "principal", "reason"],
     "v1.1: leases issued; reason is initial|rotation|reissue."),
    ("leases_revoked_total", "LeasesRevokedTotal", "cmxweb_leases_revoked_total", "counter",
     ["session", "principal", "reason"],
     "v1.1: leases revoked; reason is expiry|explicit|rotation."),
    ("registry_blob_mismatch_total", "RegistryBlobMismatchTotal", "cmxweb_registry_blob_mismatch_total",
     "counter", ["registry"],
     "Local registry blob-descriptor cache disagreements (observability.md §7) — the metric behind "
     "the CmuxRegistryBlobMismatch alert."),
]

HDR = ("// Code generated by internal/metrics/generate.py from the family table in\n"
       "// docs/observability.md §1.2. One family per file (docs/deployment.md §2). DO NOT EDIT.\n"
       "package metrics\n\n"
       'import "github.com/prometheus/client_golang/prometheus"\n\n')

CTORS = {
    "gauge": ("NewGaugeVec", "GaugeOpts"),
    "counter": ("NewCounterVec", "CounterOpts"),
    "histogram": ("NewHistogramVec", "HistogramOpts"),
}


def gofmt(src):
    """Format through the real gofmt so the committed file is byte-identical to what this script
    emits, which is what makes --check meaningful."""
    return subprocess.run(["gofmt"], input=src, capture_output=True, text=True, check=True).stdout


def render(gname, metric, typ, labels, help_text):
    ctor, opts = CTORS[typ]
    labelsrc = "[]string{" + ", ".join('"%s"' % lbl for lbl in labels) + "}"
    buckets = "\tBuckets: prometheus.DefBuckets,\n" if typ == "histogram" else ""
    body = "var %s = prometheus.%s(\n\tprometheus.%s{\n\t\tName: %s,\n\t\tHelp: %s,\n%s\t},\n\t%s,\n)\n" % (
        gname, ctor, opts, '"%s"' % metric, '"%s"' % help_text, buckets, labelsrc)
    return gofmt("%s// %s is %s.\n%s\nfunc init() { mustRegister(%s) }\n" % (HDR, gname, metric, body, gname))


def main():
    check = "--check" in sys.argv[1:]
    bad = []
    for fname, gname, metric, typ, labels, help_text in FAMILIES:
        path = os.path.join(HERE, fname + ".go")
        want = render(gname, metric, typ, labels, help_text)
        have = None
        if os.path.exists(path):
            with open(path) as fh:
                have = fh.read()
        if check:
            if have != want:
                bad.append(fname + ".go")
            continue
        if have != want:
            with open(path, "w") as fh:
                fh.write(want)
    if check and bad:
        sys.exit("generate.py --check: stale: " + " ".join(bad))
    if not check:
        print("wrote %d family files into %s" % (len(FAMILIES), HERE))


if __name__ == "__main__":
    main()
