#!/usr/bin/env python3
"""Generate docs/licenses/ from the two dependency manifests.

The third-party license audit is committed as docs/licenses/ and regenerated in CI
(.github/workflows/ci.yml pins go-licenses and runs `make licenses-check`). Two
things have to be true for that to be a gate rather than a report:

  1. The output has to be deterministic — no `# Generated: <timestamp>` line. Git
     already records when the file changed; a timestamp inside it costs the diff
     test that makes `make licenses-check` real.
  2. It has to cover both halves: the Go module set *and* the SPA's license set.
     `web/package-lock.json` carries an SPDX `license` field on every package
     entry, so the SPA half is exact rather than inferred from package.json's
     direct deps.

Sources, both committed, so the generator needs no toolchain and no network:

  go.mod                 Go 1.17+ lists every module a build needs, direct and
                         indirect, and `make tidy-check` enforces the list is
                         complete. That guarantee is what lets this read the file
                         instead of shelling out to `go list -m all`.
  web/package-lock.json  npm's lockfile — see above.

go-licenses: when the binary is on PATH and the toolchain it loads agrees with
the one GOTOOLCHAIN=auto re-execs, `go-licenses report ./...` runs and its output
is written to docs/licenses/go-licenses-report.csv. When it cannot run — not on
PATH, or a GOROOT env that mismatches the toolchain (the F66/F70 class: 103
`does not have module info` errors and a fatal `F1222`, exit 1, no stdout) — the
Go manifest says so in its header, and the script *names the artefact it could not
produce* and the reason: in write mode as a note, in --check as a FAIL finding.
A missing expected artefact is a failure, never a shrunk denominator: --check
before WP87 silently dropped the CSV from the comparison set and printed
`ok: ... (2 files)` while the healthy tree graded 3 (F70's sub-defect).
EXPECTED_OUTPUTS below is the set the gate grades. CI installs the tool (pinned at
GO_LICENSES_VERSION), so the committed files are generated *with* it; a local run
on a broken toolchain fails --check until the mismatch is fixed.

Cross-package inputs: go.mod is the apicontract package's (WP4) and
web/package-lock.json is the web-app package's (WP5) this wave. A missing input
names the file and the owner — it never exits 0 silently.

Usage: gen-licenses.py [--check]
  no args    write the files
  --check    regenerate and diff against the committed files; exit 1 on any
             difference. This is `make licenses-check`.
"""

from __future__ import annotations

import csv
import io
import json
import os
import re
import shutil
import subprocess
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
OUT_DIR = os.path.join(ROOT, "docs", "licenses")
GO_MOD = os.path.join(ROOT, "go.mod")
LOCK = os.path.join(ROOT, "web", "package-lock.json")
GO_LICENSES = shutil.which("go-licenses")

# The full expected output set. Both modes iterate this list, so --check can never
# grade fewer files than the script claims to produce: an artefact it cannot write
# is a finding naming the file and the reason, not a dropped row.
EXPECTED_OUTPUTS = (
    "go-dependencies.txt",
    "go-licenses-report.csv",
    "web-dependencies.txt",
)

MODULE_LICENSE = "Apache-2.0"  # the project's own; a decision, not a parsed fact

# Where a dependency's license `go-licenses` reports as unknown but the license is
# unambiguous on disk, add ("module": (license_url, spdx_id)) here. Applied inside
# run_go_licenses(), never by editing the committed CSV — --check would catch the
# hand-edit the moment go-licenses was installed. Empty in wave 1: no modules have
# been resolved yet. (The sibling repo kept this table for modernc.org/mathutil.)
LICENSE_OVERRIDES: dict[str, tuple[str, str]] = {}


def die(msg: str) -> "NoReturn":
    print("gen-licenses: FAIL: " + msg, file=sys.stderr)
    sys.exit(1)


def parse_go_mod(path: str) -> tuple[str, list[tuple[str, str, str]]]:
    """Return (module path, [(module, version, direct|indirect), ...]).

    Handles both require forms Go emits: a single-line `require x v1.2.3` and a
    parenthesised block of `x v1.2.3 // indirect` lines.
    """
    module = ""
    requires: list[tuple[str, str, str]] = []
    in_block = False
    with open(path, encoding="utf-8") as fh:
        for raw in fh:
            line = raw.strip()
            if not line or line.startswith("//"):
                continue
            if not in_block and line.startswith("module "):
                module = line.split(None, 1)[1].strip()
                continue
            if not in_block and line.startswith("require ("):
                in_block = True
                continue
            if in_block:
                if line == ")":
                    in_block = False
                    continue
                parts = line.split()
                requires.append((parts[0], parts[1], _direct(line)))
                continue
            m = re.match(r"^require\s+(\S+)\s+(\S+)", line)
            if m:
                requires.append((m.group(1), m.group(2), _direct(m.group(0))))
    return module, requires


def _direct(text: str) -> str:
    return "indirect" if "// indirect" in text else "direct"


def render_go_manifest(module: str, requires: list[tuple[str, str, str]]) -> str:
    direct = sum(1 for _, _, d in requires if d == "direct")
    indirect = len(requires) - direct
    lic_source = (
        "docs/licenses/go-licenses-report.csv"
        if GO_LICENSES
        else "go-licenses not on PATH — license names pending, module list complete"
    )
    lines = [
        "# Dependency manifest — generated by scripts/gen-licenses.py, do not edit.",
        f"# Source: go.mod (module {module})",
        f"# License names: {lic_source}",
        "#",
        f"# {len(requires)} dependencies: {direct} direct, {indirect} indirect.",
        "# `make tidy-check` is the gate that keeps this list equal to what the build",
        "# actually imports, which is why reading go.mod here is not a stale copy of",
        "# `go list -m all`.",
        "#",
        "# <module> <version> <direct|indirect>",
    ]
    rows = sorted(requires, key=lambda r: (r[0], r[1]))
    for mod, ver, kind in rows:
        lines.append(f"{mod} {ver} {kind}")
    # The module itself has no version in go.mod; `go list -m all` lists it too,
    # so it is listed here with its own license rather than dropped.
    lines.append(f"{module} - direct  # this module ({MODULE_LICENSE})")
    return "\n".join(lines) + "\n"


def render_web_manifest(lock_path: str, go_module_count: int) -> str:
    with open(lock_path, encoding="utf-8") as fh:
        lock = json.load(fh)
    packages = lock.get("packages", {})
    rows: list[tuple[str, str, str]] = []
    missing = 0
    for path, meta in packages.items():
        if not path:  # the root entry describes web/ itself
            continue
        name = meta.get("name") or path.split("node_modules/")[-1]
        version = meta.get("version", "")
        license_ = meta.get("license")
        if license_ is None:
            # npm lockfiles carry `license` on every well-formed package; a missing
            # one is a fact about the dependency, not a gap here.
            license_ = "NOASSERTION"
            missing += 1
        rows.append((name, version, str(license_)))
    rows.sort(key=lambda r: (r[0], r[1]))
    lines = [
        "# SPA dependency licenses — generated by scripts/gen-licenses.py, do not edit.",
        "# Source: web/package-lock.json",
        "#",
        f"# {len(rows)} packages, {missing} without a license field.",
        "# The Go audit alone would miss every transitive npm dep — this is the",
        f"# larger surface: {len(rows)} packages against {go_module_count} Go modules.",
        "#",
        "# <package> <version> <license>",
    ]
    for name, version, license_ in rows:
        lines.append(f"{name} {version} {license_}")
    return "\n".join(lines) + "\n"


def run_go_licenses() -> tuple["str | None", "str | None"]:
    """Return (report CSV, None) on success, or (None, reason) when the step
    cannot produce the CSV. The reason is what --check and the write-mode note
    name beside the missing artefact — F70: the failure must be loud in the
    output, not only in a shrunk file count."""
    if not GO_LICENSES:
        return None, "go-licenses is not on PATH — install it (CI pins v1.6.0)"
    try:
        proc = subprocess.run(
            [GO_LICENSES, "report", "./..."],
            cwd=ROOT,
            capture_output=True,
            text=True,
            timeout=600,
            check=True,
        )
    except subprocess.CalledProcessError as exc:
        return None, "go-licenses exited {}: {}".format(exc.returncode, _fatal_line(exc))
    except (subprocess.SubprocessError, OSError) as exc:
        return None, "go-licenses could not run: {}".format(exc)
    rows = [r for r in csv.reader(proc.stdout.splitlines()) if any(c.strip() for c in r)]
    if not rows:
        return None, "go-licenses exited 0 but produced no rows"
    buf = io.StringIO()
    writer = csv.writer(buf, lineterminator="\n")
    writer.writerow(["package", "license_url", "license"])
    for row in sorted(rows, key=lambda r: r[0]):
        row = (row + ["", ""])[:3]
        override = LICENSE_OVERRIDES.get(row[0])
        if override and row[1] in ("", "Unknown"):
            row[1], row[2] = override
        writer.writerow(row)
    return buf.getvalue(), None


def _fatal_line(exc: subprocess.CalledProcessError) -> str:
    """The one line of go-licenses output that explains the exit. The tool logs
    each load failure as an `E<date>` line and ends with a fatal `F<date>` line;
    the fatal line is the reason, the 150 error lines before it are the noise."""
    for line in (exc.stderr or "").splitlines():
        if line.startswith("F") and line[1:5].isdigit():
            return line.split("] ", 1)[-1].strip() or line
    for line in (exc.stderr or "").splitlines():
        if line.strip():
            return line.strip()
    return f"exit {exc.returncode} with no output"


def require_inputs() -> None:
    missing = []
    if not os.path.isfile(GO_MOD):
        missing.append(
            "go.mod (the apicontract package, WP4, owns it this wave) — `go build "
            "./...` cannot run in this worktree until WP4 lands, and neither can "
            "this script's Go half"
        )
    if not os.path.isfile(LOCK):
        missing.append(
            "web/package-lock.json (the web-app package, WP5, owns it this wave)"
        )
    if missing:
        die(
            "cross-package input(s) absent — the license audit cannot be generated:\n  - "
            + "\n  - ".join(missing)
        )


def main(argv: list[str]) -> int:
    check = "--check" in argv[1:]
    require_inputs()
    module, requires = parse_go_mod(GO_MOD)
    files = {
        "go-dependencies.txt": render_go_manifest(module, requires),
        "web-dependencies.txt": render_web_manifest(LOCK, len(requires)),
    }
    report, reason = run_go_licenses()
    if report is not None:
        files["go-licenses-report.csv"] = report

    if check:
        # Iterate EXPECTED_OUTPUTS, not files: a missing expected artefact is a
        # finding beside the stale ones, so --check can never grade a smaller
        # set than it claims and still print ok (F70's sub-defect).
        stale: list[str] = []
        ungraded: list[tuple[str, str]] = []
        for name in EXPECTED_OUTPUTS:
            body = files.get(name)
            if body is None:
                ungraded.append((name, reason or "generator step failed"))
                continue
            target = os.path.join(OUT_DIR, name)
            current = ""
            if os.path.exists(target):
                with open(target, encoding="utf-8") as fh:
                    current = fh.read()
            if current != body:
                stale.append(name)
        if stale or ungraded:
            print(
                "FAIL: docs/licenses does not match the manifests — run 'make licenses'\n"
                "      and commit:",
                file=sys.stderr,
            )
            for name in stale:
                print(f"  stale:    {name}", file=sys.stderr)
            for name, why in ungraded:
                print(f"  ungraded: {name} — {why}", file=sys.stderr)
            if ungraded:
                print(
                    "\n       An ungraded artefact is a failure, not a shrunk denominator: this\n"
                    f"       run graded {len(EXPECTED_OUTPUTS) - len(ungraded)} of "
                    f"{len(EXPECTED_OUTPUTS)} expected files."
                    + (
                        "\n       A GOROOT env that mismatches the GOTOOLCHAIN=auto toolchain is the\n"
                        "       usual cause; `env -u GOROOT` is the usual fix."
                        if reason and "exited" in reason
                        else ""
                    ),
                    file=sys.stderr,
                )
            return 1
        print(f"ok: docs/licenses matches the manifests ({len(EXPECTED_OUTPUTS)} files)")
        return 0

    os.makedirs(OUT_DIR, exist_ok=True)
    for name, body in files.items():
        target = os.path.join(OUT_DIR, name)
        tmp = target + ".tmp"
        with open(tmp, "w", encoding="utf-8") as fh:
            fh.write(body)
        os.replace(tmp, target)
        print(f"generated docs/licenses/{name}")
    if reason is not None:
        missing = ", ".join(n for n in EXPECTED_OUTPUTS if n not in files)
        print(
            f"note: {missing} was NOT generated — {reason}\n"
            "      The file(s) above were written; the missing one was left as committed."
            + (
                "\n      go-dependencies.txt's license-names header reverted to its pending\n"
                "      form, so --check will fail on it as well until the tool is installed."
                if GO_LICENSES is None
                else ""
            )
        )
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))