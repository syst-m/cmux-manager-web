#!/usr/bin/env python3
"""The test harness for e2e/lib/coverage.py — F113's guard.

F113 is the reason this file exists, and its shape is the argument for it: the
tool's route mapping sent `/machines/new` to `MachineDetail`, because a
three-segment path satisfies `len(segs) > 2` and matched neither `logs` nor
`terminal` before falling through to the detail fallback. The wizard therefore
never appeared as journey-covered, MachineDetail was credited for a leg it never
hosted, and **nothing went red** — `coverage-check` diffs a generated file
against the tree that generated it, and a stale-but-self-consistent COVERAGE.md
passes that diff no matter how wrong the mapping underneath it is.

So this suite pins the one property the diff-graded gate cannot see: that a
route maps to the page that renders it. The four shapes F113 names are the
minimum, and they are written as a table rather than four test methods because
the value is in the *pairing* — `/machines/x` → `MachineDetail` and
`/machines/new` → `CreateMachine` together are what distinguish "the reserved
segment is checked" from "the fallback happens to be right today".

The second half pins the same mapping from the *spec* side (`spec_routes`),
which carries its own copy of the ranking and drifted in the same direction as
`page_for_path` did — one fix in one function would have left the two
disagreeing, and a tool that answers two questions two ways is worse than one
that answers one question wrongly.

Third: a reserved segment must be a *closed* set. `MACHINE_RESERVED_PAGES` is
the single source in this file; both mappers read it, and the test asserts the
Go/web declarations still hold the same values. That is the only guard the
three-list duplication has — see the note under the mapping in coverage.py.

Stdlib unittest only: this repo has no Python dependency manifest, so pytest is
not invited (`make scripts-test` sets that precedent for scripts/, and
`make coverage-check` now runs this file for the same reason).
"""

from __future__ import annotations

import os
import re
import sys
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
REPO_ROOT = os.path.dirname(os.path.dirname(HERE))
if HERE not in sys.path:
    sys.path.insert(0, HERE)

import coverage as cov  # noqa: E402  (path set above; linters cannot follow it)

# ——— the table F113 pins —————————————————————————————————————————————————————
#
# (path, page that renders it). `None` is a claim too: a path outside the
# machine subtree must not be silently absorbed by the machine fallback.
ROUTE_TABLE = (
    ("/machines/new", "CreateMachine"),        # F113: the misroute itself
    ("/machines/x", "MachineDetail"),          # the fallback still works
    ("/machines/x/logs", "Logs"),
    ("/machines/x/terminal", "TerminalPage"),
    ("/machines", "Machines"),                 # the list, not a detail
    ("/overview", "Overview"),
    ("/", "Login"),
)

# The same routes as they appear inside a spec: `open(page, …)` / `goto(…)`.
# The interpolation hole is the interesting row — `/machines/${id}` must stay
# MachineDetail, which is why `rest` drops holes before the reserved check.
SPEC_ROUTE_TABLE = (
    ("open(page, '/machines/new');", {"CreateMachine"}),
    ("open(page, '/machines/x');", {"MachineDetail"}),
    ("open(page, '/machines/x/logs');", {"Logs"}),
    ("open(page, '/machines/x/terminal');", {"TerminalPage"}),
    ("open(page, '/machines');", {"Machines"}),
    ("await page.goto(`/machines/${id}/logs`);", {"Logs"}),
    ("await page.goto(`/machines/${id}`);", {"MachineDetail"}),
)

# The Go and web declarations the mapping must agree with. Read as source, not
# imported: coverage.py speaks no other language, so the agreement is graded by
# text and this test is what makes a two-of-three drift loud.
GO_RESERVED = os.path.join(REPO_ROOT, "internal", "api", "sessions.go")
WEB_RESERVED = os.path.join(REPO_ROOT, "web", "src", "pages", "CreateMachine.tsx")


class TestPageForPath(unittest.TestCase):
    def test_route_table(self):
        """Every pinned path maps to the page that renders it."""
        for path, want in ROUTE_TABLE:
            with self.subTest(path=path):
                got = cov.page_for_path(path)
                if want is None:
                    self.assertIsNone(got, f"page_for_path({path!r}) = {got!r}, want no page")
                else:
                    self.assertEqual(got, want, f"page_for_path({path!r}) misroutes")

    def test_reserved_check_precedes_the_detail_fallback(self):
        """F113's defect, stated as a mutation rather than as a result.

        Removing the reserved check makes `/machines/new` return `MachineDetail`
        — the exact failure this suite exists to name. If this assertion ever
        stops failing on that edit, the suite is not guarding the mapping.
        """
        self.assertEqual(cov.page_for_path("/machines/new"), "CreateMachine")
        self.assertNotEqual(cov.page_for_path("/machines/new"), "MachineDetail")

    def test_deeper_routes_still_win_over_a_reserved_id(self):
        """The ranking web/src/App.tsx's router applies, held here too.

        `/machines/new/logs` matches `/machines/:name/logs` — the deeper match —
        so the Logs page renders, and crediting it to CreateMachine would be the
        mirror image of the defect above. A machine named `new` cannot exist, but
        the tool must still say which component a leg on that URL mounts.
        """
        self.assertEqual(cov.page_for_path("/machines/new/logs"), "Logs")
        self.assertEqual(cov.page_for_path("/machines/new/terminal"), "TerminalPage")

    def test_the_check_is_a_table_and_not_a_hardcoded_new(self):
        """A second reserved segment routes to the page named for it.

        Not a claim that `preview` is a route today — it is not. What is pinned is
        the mechanism: the reserved set is `MACHINE_RESERVED_PAGES` and both
        mappers read it, so the next reserved segment is a one-line addition to
        three files plus a row here, not a new fallback to discover. A mapper
        that tested `segs[2] == "new"` inline would fail this.
        """
        cov.MACHINE_RESERVED_PAGES["preview"] = "CreateMachine"
        try:
            self.assertEqual(cov.page_for_path("/machines/preview"), "CreateMachine")
            self.assertEqual(cov.spec_routes("open(page, '/machines/preview');"), {"CreateMachine"})
        finally:
            del cov.MACHINE_RESERVED_PAGES["preview"]
        self.assertEqual(cov.page_for_path("/machines/preview"), "MachineDetail")


class TestSpecRoutes(unittest.TestCase):
    def test_spec_route_table(self):
        """The spec side ranks the same routes the same way."""
        for src, want in SPEC_ROUTE_TABLE:
            with self.subTest(src=src):
                self.assertEqual(cov.spec_routes(src), want)

    def test_both_mappers_agree_on_every_pinned_path(self):
        """The two copies of the ranking cannot drift apart again.

        F113 found the two functions disagreeing with the router in the same
        direction, so the guard is not "each function is right" but "the pair is
        consistent" — a future route added to one and forgotten in the other
        shows up here even if the mapping looks plausible on its own.
        """
        for path, want in ROUTE_TABLE:
            if want is None:
                continue
            with self.subTest(path=path):
                from_spec = cov.spec_routes(f"open(page, {path!r});")
                self.assertIn(want, from_spec, f"spec_routes disagrees with page_for_path on {path!r}")


class TestReservedSegmentAgreement(unittest.TestCase):
    """The three lists that must hold the same reserved set.

    coverage.py restates a set the Go router and the wizard each hold too, because
    it reads no other language. Three lists that must agree is a smell; the test
    is the only thing standing between "they agree" and "someone assumed they did".
    """

    def test_coverage_py_holds_the_web_list(self):
        with open(WEB_RESERVED, encoding="utf-8") as fh:
            web = fh.read()
        m = re.search(r"RESERVED_SEGMENTS\s*=\s*new Set\(\[(.*?)\]\)", web, re.S)
        self.assertIsNotNone(m, "web/src/pages/CreateMachine.tsx declares no RESERVED_SEGMENTS set")
        web_segs = set(re.findall(r"'([^']+)'", m.group(1)))
        self.assertEqual(
            set(cov.MACHINE_RESERVED_PAGES),
            web_segs,
            "coverage.py's reserved segments and web's RESERVED_SEGMENTS disagree — "
            "F105's reserved set moved in one list and not the other",
        )

    def test_coverage_py_holds_the_go_list(self):
        with open(GO_RESERVED, encoding="utf-8") as fh:
            go = fh.read()
        m = re.search(r"reservedSegments\s*=\s*map\[string\]bool\{(.*?)\}", go, re.S)
        self.assertIsNotNone(m, "internal/api/sessions.go declares no reservedSegments map")
        go_segs = set(re.findall(r'"([^"]+)"\s*:\s*true', m.group(1)))
        self.assertEqual(
            set(cov.MACHINE_RESERVED_PAGES),
            go_segs,
            "coverage.py's reserved segments and the Go router's reservedSegments disagree",
        )

    def test_every_reserved_segment_names_a_real_page(self):
        """A reserved segment with no page to route to would map to nothing."""
        for seg, page in cov.MACHINE_RESERVED_PAGES.items():
            with self.subTest(segment=seg):
                self.assertTrue(page, f"reserved segment {seg!r} maps to no component")
                self.assertTrue((cov.SRC / "pages" / f"{page}.tsx").exists(),
                                f"reserved segment {seg!r} maps to {page}, which web/src has no file for")


if __name__ == "__main__":
    unittest.main(verbosity=2)