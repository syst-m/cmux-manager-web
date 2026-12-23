#!/usr/bin/env python3
"""The test harness for scripts/gen-licenses.py — the suite that replaces WP87's
deleted hand-proofs.

WP92, wave 36. F70's named residue (b), verbatim:

    *`EXPECTED_OUTPUTS` still has no test harness* — WP87's own note, unremedied;
    the generator half's property lives only in WP87's proof and its two mutants.

WP87 proved the property by hand twice — its own mutation killed the exit-code
half (`return 1` -> `return 0`), the orchestrator's killed the condition half
(`if stale or ungraded:` -> `if stale:`) — and then the proofs were deleted. The
next person to refactor gen-licenses.py can empty EXPECTED_OUTPUTS, or make it a
function of whatever the scan happened to find (which is exactly the bug), or
return a bare `None` where run_go_licenses() must carry a reason, and nothing
reproducible notices. This file pins the four properties so they survive that
edit:

  1. A missing expected output is a failure, not a shrink — --check exits nonzero
     and *names the missing file*.
  2. The expected set is not derived from the found set — a degraded scan (2 of 3
     outputs) still fails, and the denominator still says 3.
  3. A failed go-licenses call surfaces its fatal line, not a bare None/empty.
  4. The generator is deterministic — two runs over identical inputs produce
     byte-identical output (WP90 found exactly this class on the other generated
     artefact; a file graded by diff must be proven byte-stable first).

How each failure path is driven: every test runs the generator as a subprocess
inside a minimal tree — scripts/, go.mod, web/package-lock.json,
docs/licenses/ — copied out of the repo, so nothing ever writes into the real
docs/licenses/. The go-licenses failure is injected through CMX_GO_LICENSES, the
seam WP92 added to gen-licenses.py: a three-line fake tool that exits 1 after
one noise line and one F1222 fatal line, shaped exactly so _fatal_line()'s parse
of the real tool's output still applies. Test 4 runs the *real* tool with
GOROOT stripped — the generator's own documented fix for the F66/F70 env
mismatch — so the CSV leg of the comparison is graded, not silently absent.

Stdlib unittest only: this repo has no Python dependency manifest, so pytest is
not invited. `make scripts-test` runs the suite; `make -s lint` includes it.
"""

from __future__ import annotations

import os
import shutil
import subprocess
import sys
import tempfile
import unittest

REPO_ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
GENERATOR = os.path.join(REPO_ROOT, "scripts", "gen-licenses.py")

# The one line the fake tool prints after its noise, and the string the tests
# assert surfaces in the generator's output. Chosen long and unique so no
# incidental match can satisfy an assertion.
FAKE_FATAL = "fake go-licenses: injected GOROOT mismatch (WP92 harness)"

EXPECTED = (
    "go-dependencies.txt",
    "go-licenses-report.csv",
    "web-dependencies.txt",
)


def write_fake_go_licenses(path: str) -> None:
    """A go-licenses that cannot run: one E-line of noise, one F1222 fatal, exit 1.
    The shape mirrors the real tool's (F66/F70 class), so the generator's
    _fatal_line() parse — not a test-side shortcut — extracts the reason."""
    with open(path, "w", encoding="utf-8") as fh:
        fh.write(
            "#!/bin/sh\n"
            'echo \'E1222 12:00:00.000001  424242  library.go:101] '
            '"github.com/x/y" does not have module info for paths: /fake\' >&2\n'
            f"echo 'F1222 12:00:00.000002  424242  library.go:101] {FAKE_FATAL}' >&2\n"
            "exit 1\n"
        )
    os.chmod(path, 0o755)


def build_tree(root: str) -> None:
    """A minimal runnable tree. gen-licenses.py derives ROOT from its own path,
    so a copy under `root/scripts/` grades `root`'s go.mod, lockfile and
    docs/licenses/ and writes into `root`'s — never the repo's. The Go packages
    (cmd/, internal/, api/) come along: without a single .go file in the tree,
    `go-licenses report ./...` matches no packages and exits 0 with an empty
    report, which would grade the CSV leg of test 4 as nothing."""
    os.makedirs(os.path.join(root, "scripts"))
    os.makedirs(os.path.join(root, "web"))
    os.makedirs(os.path.join(root, "docs", "licenses"))
    shutil.copy2(GENERATOR, os.path.join(root, "scripts", "gen-licenses.py"))
    shutil.copy2(os.path.join(REPO_ROOT, "go.mod"), os.path.join(root, "go.mod"))
    # go.sum with it: go-licenses runs `go list`, and without the checksum file
    # every external import errors `missing go.sum entry` and the tool exits 1.
    shutil.copy2(os.path.join(REPO_ROOT, "go.sum"), os.path.join(root, "go.sum"))
    shutil.copy2(
        os.path.join(REPO_ROOT, "web", "package-lock.json"),
        os.path.join(root, "web", "package-lock.json"),
    )
    # web/embed.go and web/dist are not decoration: web/ is a Go package by
    # contract and internal/api imports it, so `go list` errors `no required
    # module provides package …/web` — and go-licenses exits 1 — unless both the
    # package file and its embedded tree are present. Only those two are copied;
    # web/node_modules is a worktree symlink the tree has no use for.
    # machinetemplates/ rides along for the same reason it rides along in the
    # Dockerfile (WP104): it is a top-level Go package and internal/kube imports
    # it — drop it and the missing import breaks `go list ./...` in this tree the
    # same way, and go-licenses exits 1.
    for pkg in ("cmd", "internal", "api", "machinetemplates", os.path.join("web", "dist")):
        src = os.path.join(REPO_ROOT, pkg)
        if os.path.isdir(src):  # absent in a young worktree: not load-bearing here
            shutil.copytree(src, os.path.join(root, pkg), dirs_exist_ok=True)
    embed = os.path.join(REPO_ROOT, "web", "embed.go")
    if os.path.isfile(embed):
        shutil.copy2(embed, os.path.join(root, "web", "embed.go"))
    # The root LICENSE too: go-licenses walks up from every package directory to
    # find this repo's own license (name-matched against LICEN*/COPYING/README/
    # NOTICE), and without it every package errors `Failed to find license ...`
    # and the tool exits 1 — the same exit-0-empty and exit-1 shapes both read as
    # a healthy-tool failure.
    root_license = os.path.join(REPO_ROOT, "LICENSE")
    if os.path.isfile(root_license):
        shutil.copy2(root_license, os.path.join(root, "LICENSE"))
    committed = os.path.join(REPO_ROOT, "docs", "licenses")
    for name in sorted(os.listdir(committed)):
        shutil.copy2(
            os.path.join(committed, name), os.path.join(root, "docs", "licenses", name)
        )


def run_generator(args: list[str], tree: str, env: dict[str, str]) -> subprocess.CompletedProcess:
    return subprocess.run(
        [sys.executable, os.path.join(tree, "scripts", "gen-licenses.py"), *args],
        capture_output=True,
        text=True,
        env=env,
    )


class GenLicensesHarness(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.mkdtemp(prefix="wp92-gen-licenses-")
        self.addCleanup(shutil.rmtree, self.tmp)
        self.fake = os.path.join(self.tmp, "fake-go-licenses")
        write_fake_go_licenses(self.fake)

    def tree(self, name: str) -> str:
        root = os.path.join(self.tmp, name)
        build_tree(root)
        return root

    def broken_env(self) -> dict[str, str]:
        """The environment for the F70 failure paths: go-licenses resolves to
        the fake, which always fails, so run_go_licenses() returns
        (None, reason) and EXPECTED_OUTPUTS keeps an unproducible entry."""
        env = dict(os.environ)
        env["CMX_GO_LICENSES"] = self.fake
        return env

    # -- 1. a missing expected output is a failure, not a shrink ----------------

    def test_missing_expected_output_is_a_failure_not_a_shrink(self) -> None:
        tree = self.tree("shrink")
        proc = run_generator(["--check"], tree, self.broken_env())
        self.assertEqual(
            proc.returncode,
            1,
            f"--check exited {proc.returncode} with go-licenses-report.csv "
            "unproducible: the missing artefact shrank the denominator instead of "
            f"failing. This is F70's sub-defect — `ok ... (2 files)` over a tree "
            f"that grades 3.\n--- stdout ---\n{proc.stdout}\n--- stderr ---\n{proc.stderr}",
        )
        self.assertIn(
            "go-licenses-report.csv",
            proc.stderr,
            "--check failed but never named the missing file; a failure that does "
            "not name its artefact is the shrunk-denominator report again with the "
            "exit code patched on.\n--- stderr ---\n" + proc.stderr,
        )

    # -- 2. the expected set is not derived from the found set ------------------

    def test_expected_set_is_not_derived_from_the_found_set(self) -> None:
        tree = self.tree("derived")
        proc = run_generator(["--check"], tree, self.broken_env())
        self.assertEqual(
            proc.returncode,
            1,
            "the degraded scan (go-licenses broken: 2 of 3 outputs found) passed "
            f"--check — the expected set is a function of the found set, which is "
            f"exactly the regression this test exists to catch.\n--- stdout ---\n"
            f"{proc.stdout}\n--- stderr ---\n{proc.stderr}",
        )
        self.assertIn(
            "graded 2 of 3 expected files",
            proc.stderr,
            "the check failed but the denominator moved with the found set: it "
            "must count EXPECTED_OUTPUTS (3), never what the run happened to find "
            "(2).\n--- stderr ---\n" + proc.stderr,
        )

    # -- 3. a failed go-licenses call surfaces its error line -------------------

    def test_failed_go_licenses_call_surfaces_its_fatal_line(self) -> None:
        tree = self.tree("note")
        proc = run_generator([], tree, self.broken_env())  # write mode: the note branch
        self.assertEqual(
            proc.returncode,
            0,
            "write mode with a failed go-licenses must write what it can and note "
            f"the rest, not die. rc={proc.returncode}\n--- stdout ---\n{proc.stdout}\n"
            f"--- stderr ---\n{proc.stderr}",
        )
        self.assertIn(
            FAKE_FATAL,
            proc.stdout,
            "the note names the missing artefact but not go-licenses' fatal line: "
            "the bare-None shape WP87's second fix killed is back — the output "
            f"carries a reason-less failure. Looking for {FAKE_FATAL!r}.\n"
            f"--- stdout ---\n{proc.stdout}\n--- stderr ---\n{proc.stderr}",
        )
        self.assertIn("go-licenses-report.csv", proc.stdout)
        # The note promises the missing file "was left as committed" — hold it to it:
        # the unproducible artefact must sit in the tree untouched, not blanked.
        with open(os.path.join(tree, "docs", "licenses", "go-licenses-report.csv"), "rb") as fh:
            left = fh.read()
        with open(
            os.path.join(REPO_ROOT, "docs", "licenses", "go-licenses-report.csv"), "rb"
        ) as fh:
            committed = fh.read()
        self.assertEqual(
            left,
            committed,
            "the note said the missing artefact was left as committed, but "
            "go-licenses-report.csv changed under the failed run.",
        )

    # -- 4. byte-stable output over an unchanged tree ---------------------------

    def test_generator_output_is_byte_stable_across_runs(self) -> None:
        tool = (
            os.environ.get("CMX_GO_LICENSES")
            or shutil.which("go-licenses")
            or os.path.expanduser("~/go/bin/go-licenses")
        )
        if not tool or not os.path.exists(tool):
            self.skipTest(
                "go-licenses not found (PATH or ~/go/bin) — the CSV leg of the "
                "determinism proof cannot run; install it (CI pins "
                "GO_LICENSES_VERSION) and re-run `make scripts-test`."
            )
        env = dict(os.environ)
        env["CMX_GO_LICENSES"] = tool
        # The F66/F70 env class: a GOROOT that mismatches the GOTOOLCHAIN=auto
        # toolchain makes go-licenses fail and the CSV leg silently vanish.
        # env -u GOROOT is the generator's own documented fix.
        env.pop("GOROOT", None)
        tree_a, tree_b = self.tree("stable-a"), self.tree("stable-b")
        for tree in (tree_a, tree_b):
            proc = run_generator([], tree, env)
            self.assertEqual(
                proc.returncode, 0, f"write mode failed under the real go-licenses:\n{proc.stdout}\n{proc.stderr}"
            )
            self.assertNotIn(
                "was NOT generated",
                proc.stdout,
                "go-licenses failed under the healthy-tool leg (GOROOT mismatch?), "
                "so go-licenses-report.csv was never compared — this test would "
                f"grade 2 of 3 files, the very shrink it guards. Looking at:\n{proc.stdout}",
            )
        for name in EXPECTED:
            with open(os.path.join(tree_a, "docs", "licenses", name), "rb") as fh:
                a = fh.read()
            with open(os.path.join(tree_b, "docs", "licenses", name), "rb") as fh:
                b = fh.read()
            self.assertEqual(
                a,
                b,
                f"{name} differs between two runs over identical inputs — a "
                "generated artefact graded by diff must be deterministic; any "
                "run-to-run variance (unsorted os.listdir or dict order, a "
                "timestamp) is churn waiting to happen. WP90 found exactly this "
                "class on e2e/lib/coverage.py.",
            )


if __name__ == "__main__":
    unittest.main(verbosity=2)