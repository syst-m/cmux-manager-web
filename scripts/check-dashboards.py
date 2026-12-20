#!/usr/bin/env python3
"""scripts/check-dashboards.py — parse every Grafana dashboard JSON under deploy/grafana/.

The `verify` target used to inline this as `@python3 - <<'PY'` followed by the body on the
following recipe lines. A Makefile runs each recipe line in its own shell, so the heredoc
never had a body on its own line: bash warned "here-document at line 1 delimited by
end-of-file (wanted `PY')", python read empty stdin and exited 0, and the *next* line —
`import glob, json, sys` — was executed as a shell command. That failed with
`import: command not found`, and `make verify` stopped at Error 127 before reaching the
two checks that follow it. The dashboard JSON was therefore never parsed by any gate, and
the target that existed to parse it had never completed.

The repo's other two content checks are scripts for the same reason (check-openapi.py,
gen-licenses.py, both invoked by `make lint`); this is the third, and `make verify` calls it
the same way.
"""

import glob
import json
import sys

files = glob.glob("deploy/grafana/*.json")
if not files:
    print("FAIL: no dashboard JSON under deploy/grafana/")
    sys.exit(1)

bad = []
for f in files:
    try:
        json.load(open(f))
    except Exception as e:
        bad.append(f"{f}: {e}")

print(f"dashboard JSON: {'FAIL ' + str(bad) if bad else 'ok (' + str(len(files)) + ' files)'}")
sys.exit(1 if bad else 0)
