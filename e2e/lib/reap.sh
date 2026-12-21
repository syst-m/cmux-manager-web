#!/usr/bin/env bash
# e2e/lib/reap.sh — the e2e reaper, in two halves.
#
#   usage: reap.sh <checkout-root> [kill|report]     (default mode: kill)
#
# One half kills **processes**; one sweeps **scratch directories**.
#
# 1. Processes. The `cmxweb serve` and `fake-kube-api.mjs` processes a killed e2e run left behind,
#    matched against *this checkout's* paths. The predicate is the one server.sh grew in WP43:
#    `pgrep -a` prints "pid argv…", so the awk fields are the command line's own words, and a
#    process matches only if this ROOT's binary is argv[1] with `serve` at argv[2], or `node` is
#    argv[1] with this ROOT's fake API at argv[2]. A whole-line match cannot make that
#    distinction — make's recipe shell carries the expanded recipe in its argv, and the
#    preflight's own pgrep pattern is text in it. So no self-pid guard is needed here: the
#    killer is a separate process whose argv is this script's path, and even a process that
#    merely *quotes* the pattern reads as argv[1]="-c" and cannot match. (server.sh's header,
#    §0, is where a version of this check that lacked the distinction killed its own invoker.)
#
# 2. Scratch directories. `/tmp/cmxweb-e2e.*` dirs a killed run left. Each carries a
#    `server.pid` that server.sh writes as it starts (one pid per line: its own, the fake
#    API's, the server's). The liveness test is **the record, not the clock**: any recorded pid
#    still answering `kill -0` means the dir belongs to a live run — possibly another
#    checkout's, which is exactly why the sweep is not scoped by path. A dir whose record is
#    dead belongs to a dead run and is reaped.
#    One refinement the first version paid for: the sweep must not count a pid **the reaper just
#    killed** as evidence of life. The postflight kills and sweeps in the same breath, and cmxweb
#    shuts down politely (main.go's 30s shutdownBudget) — a graceful shutdown in flight would read
#    as "live run" and spare the very directory the reaper had just orphaned. So a recorded pid is
#    live only if it answers `kill -0` *and* is not in the set this invocation just killed.
#    A dir with *no* record is spared for GRACE_MINUTES: that window is the instant between
#    mktemp and the first pid line, and it is also the shape every dir created *before* this
#    harness wrote pid files had — 68 such dirs had accumulated on the box by 2026-12-21, and
#    they are the sweep's primary target, so the grace has to stay short (30 minutes is
#    generous next to the webServer timeout of 180s and the milliseconds the record takes to
#    land). A kept-logs dir (`E2E_KEEP_LOGS=1`) of a live server is spared by its pid; of a
#    dead run it is reaped, which is what a kept log is once nobody is writing it.
#
# Why a reaper exists at all: server.sh kills its own children through the EXIT trap, and the
# trap is a signal handler — SIGKILL reaches no handler (server.sh's header, §0). Playwright's
# webServer teardown kills server.sh without its children, so cleanup runs on none of the three
# populations: measured on 2026-12-21, a clean 47/47 `make e2e` left 1 fake-kube-api + 1
# cmxweb + 1 scratch dir alive. The Makefile calls this script once before the run (so the port
# probe sees a free port and the build is never reused over a leftover) and once after it (so
# the run's own leftovers do not outlive the run). Both ends pass their own checkout as ROOT: a
# leftover is only *this* tree's to kill — another checkout's live server on another port is
# not collateral. The directory half needs no such scoping because a pid either lives or does
# not, whatever tree wrote it.
set -u

# Every word of output goes to stderr, where it belongs next to the other e2e narration:
# server.sh's own log is on stderr and flows through `[WebServer]`, and `make e2e` prints its
# recipe's stderr as it goes — both call sites read as one dialect, no capture layer needed.
say() { printf '%s\n' "$*" >&2; }

ROOT="${1:?usage: reap.sh <checkout-root> [kill|report]}"
MODE="${2:-kill}"
GRACE_MINUTES="${REAP_GRACE_MINUTES:-30}"
TMPROOT="${TMPDIR:-/tmp}"

killed=0
swept=0
kept=0
killed_pids=" "

killed_now() { case "$killed_pids" in *" $1 "*) return 0 ;; esac; return 1; }

# ——— the processes of this checkout ————————————————————————————————————————————
# Same predicate, same fields as server.sh's WP43 leak check — the awk test is the point.
leaked_pids() {
  pgrep -a -f 'cmxweb serve|fake-kube-api\.mjs' 2>/dev/null | awk -v root="$ROOT" '
    ($2 == root "/bin/cmxweb" && $3 == "serve") || ($2 == "node" && $3 == root "/e2e/fake-kube-api.mjs")
  ' || true
}

while IFS= read -r line; do
  [ -n "$line" ] || continue
  pid="${line%% *}"
  if [ "$MODE" = kill ]; then
    # Group first: `set -m` gave each job its own group, so this reaches everything under it
    # (a `make build` interrupted mid-compile leaves its compiler under the same roof). The
    # plain kill is the fallback for a process whose group is gone — and for one that is
    # already dead, which is why both ends are `|| true`: a dead target must not make the
    # reaper exit non-zero.
    kill -- "-$pid" 2>/dev/null || kill "$pid" 2>/dev/null || true
    killed_pids="$killed_pids$pid "
    killed=$((killed + 1))
    say "e2e/reap: killed leftover process: $line"
  else
    say "e2e/reap: leftover process (reported): $line"
  fi
done <<EOF
$(leaked_pids)
EOF

# ——— the scratch directories of dead runs ——————————————————————————————————————
for d in "$TMPROOT"/cmxweb-e2e.*/; do
  d="${d%/}"
  [ -d "$d" ] || continue
  pidfile="$d/server.pid"

  live=0
  if [ -r "$pidfile" ]; then
    while read -r pid; do
      case "$pid" in '' | *[!0-9]*) continue ;; esac
      if kill -0 "$pid" 2>/dev/null && ! killed_now "$pid"; then live=1; break; fi
    done <"$pidfile"
  fi
  if [ "$live" = 1 ]; then
    kept=$((kept + 1))
    continue
  fi
  # No (or empty) record: the dir is only shielded by the grace window while it could still
  # be a run in the milliseconds before its first pid line lands.
  if [ ! -s "$pidfile" ] && [ -n "$(find "$d" -maxdepth 0 -mmin "-$GRACE_MINUTES" 2>/dev/null)" ]; then
    kept=$((kept + 1))
    continue
  fi

  if [ "$MODE" = kill ]; then
    rm -rf -- "$d" 2>/dev/null || true
    if [ -d "$d" ]; then
      say "e2e/reap: could not remove stale scratch dir: $d"
    else
      swept=$((swept + 1))
      say "e2e/reap: swept stale scratch dir: $d"
    fi
  else
    say "e2e/reap: stale scratch dir (reported): $d"
  fi
done

# ——— the summary ————————————————————————————————————————————————————————————————
# Kill mode is silent when there was nothing to reap — the summary lines only when the reaper did
# something — so a clean box's run does not narrate its own cleanliness.
if [ "$MODE" = kill ]; then
  [ "$killed" -eq 0 ] && [ "$swept" -eq 0 ] && exit 0
  say "e2e/reap: reaped $killed process(es) and $swept stale scratch dir(s); $kept live dir(s) kept"
else
  say "e2e/reap: report only — $killed process(es), $swept stale scratch dir(s), $kept live dir(s)"
fi
exit 0