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


# ——— the three axes F145 asked for —————————————————————————————————————————————
#
# The route table above guards the mapping the *old* grader got wrong. These guard the three
# axes the rewrite added, and every one of them is written as a mutation the suite must catch:
# `coverage-check` diffs a generated file against the tree that generated it, so a wrong
# generator produces a stale-but-self-consistent COVERAGE.md and passes its own diff forever.

class TestMechanicalFixes(unittest.TestCase):
    """The two false negatives F145 names, as pairs."""

    def test_a_tag_token_selector_in_a_string_is_a_selector(self):
        """`aside.sidebar` was invisible: the guard read the dot as member access."""
        for src, want in (
            ("await expect(page.locator('aside.sidebar')).toBeVisible();", "sidebar"),
            ("await expect(page.locator('table.table tbody tr')).toHaveCount(3);", "table"),
            ("await page.click('button.btn');", "btn"),
            ("await expect(trend.locator('svg.spark')).toHaveCount(2);", "spark"),
        ):
            with self.subTest(src=src):
                self.assertIn(want, cov.spec_class_tokens(src))

    def test_optional_chaining_is_still_not_a_selector(self):
        """The guard the fix must not break: `body.error?.code` is not `.code`."""
        self.assertNotIn("code", cov.code_class_tokens("const c = body.error?.code;"))
        self.assertNotIn("code", cov.code_class_tokens("const c = row!.code;"))

    def test_prose_abbreviations_do_not_become_class_tokens(self):
        """`e.g. ade-sandbox` is prose, and a `.g` token would be evidence of nothing."""
        self.assertNotIn("g", cov.selector_class_tokens("const hint = 'e.g. ade-sandbox';"))

    def test_lib_files_are_evidence(self):
        """`session.ts:190` is the assertion 16 of 21 legs make on the shell."""
        g = cov.Grader()
        g.inventory(); g.harness(); g.specs()
        lib = [ls for ls in g.lib_specs if ls["name"] == "session.ts"][0]
        hits = [r for r in lib["recs"] if "sidebar" in r.tokens and r.matcher == "toBeVisible"]
        self.assertTrue(hits, "session.ts's `expect(page.locator('aside.sidebar')).toBeVisible()` "
                              "is not parsed — the lib side of the evidence is invisible again")


class TestAxis1Reachability(unittest.TestCase):
    def setUp(self):
        self.g = cov.Grader()
        self.g.inventory(); self.g.harness()

    def test_topology_maps_each_base_url_to_its_profile(self):
        self.assertEqual(
            self.g.consts, {"BASE_URL": "local", "OFF_BASE_URL": "off", "OIDC_BASE_URL": "oidc"}
        )

    def test_three_profiles_are_started_and_more_are_accepted(self):
        """The 3-of-6 topology is the finding, not a rounding error."""
        self.assertEqual(self.g.started, ["local", "off", "oidc"])
        self.assertIn("both", self.g.unstarted)
        self.assertEqual(sorted(self.g.accepted), ["both", "local", "none", "off", "oidc", "token"])

    def test_projects_claim_files_by_match_and_ignore(self):
        names = {p["name"]: p for p in self.g.projects}
        self.assertEqual(cov.spec_projects("16-oidc-login.spec.ts", self.g.projects), ["chromium-oidc"])
        self.assertEqual(cov.spec_projects("17-tenancy.spec.ts", self.g.projects), ["chromium-tenancy"])
        self.assertEqual(cov.spec_projects("01-login.spec.ts", self.g.projects), ["chromium"])

    def test_an_absolute_operand_only_leg_is_not_credited_with_the_project_profile(self):
        """14 and 15 navigate exclusively to OFF_BASE_URL; calling them local legs is how a
        component covered only where its defect cannot appear reads as covered."""
        self.g.specs()
        by_name = {s["name"]: s for s in self.g.leg_specs}
        self.assertEqual(by_name["14-login-form.spec.ts"]["profiles"], {"off"})
        self.assertEqual(by_name["15-logout.spec.ts"]["profiles"], {"off"})
        self.assertEqual(by_name["01-login.spec.ts"]["profiles"], {"local"})
        # 17 is both: relative navigations resolve against the local server, and one leg walks
        # the issuer by absolute URL.
        self.assertEqual(by_name["17-tenancy.spec.ts"]["profiles"], {"local", "oidc"})

    def test_a_skip_gated_file_is_not_coverage(self):
        self.g.specs()
        by_name = {s["name"]: s for s in self.g.leg_specs}
        self.assertTrue(all(l["skip_gated"] for l in by_name["16-oidc-login.spec.ts"]["legs"]))
        self.assertFalse(any(l["skip_gated"] for l in by_name["01-login.spec.ts"]["legs"]))


class TestAxis2Interaction(unittest.TestCase):
    def test_a_multiline_expect_is_one_record_and_order_survives(self):
        src = """
await loc.click();
await expect(
  page.locator('.x'),
  'because',
).toHaveText('done');
await expect(page).toHaveCount(0);
"""
        recs = cov.parse_records(src)
        self.assertEqual([r.kind for r in recs], ["action", "assert", "assert"])
        self.assertEqual(recs[1].matcher, "toHaveText")
        self.assertEqual(recs[1].expected, "done")

    def test_a_locator_built_in_one_statement_resolves_in_the_next(self):
        """`const confirm = confirmOf(page); … await confirm.click();` — without the
        variable table the click carries no locator and every guarded write reads untested."""
        src = """
const confirm = page.locator('.dialog-actions > button').nth(1);
await confirm.click();
"""
        recs = cov.parse_records(src)
        self.assertIn("dialog-actions", recs[-1].tokens)

    def test_a_regex_literal_is_a_label(self):
        self.assertEqual(cov.label_key("^Restart$"), "restart")
        self.assertEqual(cov.label_key("Revoke ${ns}"), "revoke")
        self.assertIsNone(cov.label_key("·"))

    def test_an_assertion_repeated_after_an_action_is_not_a_consequence(self):
        """13-confirm-dialog: the leg asserts the state label, clicks Confirm, and asserts
        the same label again. That passes whether or not the pod restarted."""
        g = cov.Grader(); g.inventory(); g.harness(); g.specs(); g.grade_interaction()
        before = cov.Rec("assert", 1, "x"); before.matcher = "toHaveText"; before.tokens = {"dot"}; before.expected = "m.stateLabel"
        after = cov.Rec("assert", 9, "y"); after.matcher = "toHaveText"; after.tokens = {"dot"}; after.expected = "m.stateLabel"
        self.assertTrue(g._vacuous(after, [before]))
        self.assertFalse(g._vacuous(after, []))

    def test_the_tree_reports_type_to_confirm_as_two_of_six_gate_only(self):
        """The audit's claim, re-derived with wp-users-rbac's two new call sites: Machines',
        NamespaceGrantPanel's and UsersAdmin's token revoke are driven to completion (18, 17,
        22), MachineDetail's owner guard is driven by 23 (it quotes the hint's own sentence),
        and ConfigAndKeys' two still stop at `toBeEnabled()` — six sites, four driven, two
        gate-only. The counts are pinned because a *silent* verdict flip is the failure this
        test exists to catch, not because the old pair of numbers was sacred."""
        g = cov.Grader().build()
        ttc = [c for c in g.components if c["name"] == "TypeToConfirm"][0]
        verdicts = sorted(cs["verdict"] for cs in ttc["sites"])
        self.assertEqual(verdicts.count("gate-only"), 2, verdicts)
        self.assertEqual(verdicts.count("driven"), 4, verdicts)

    def test_the_tree_reports_a_control_clicked_without_a_consequence(self):
        g = cov.Grader().build()
        md = [c for c in g.components if c["name"] == "MachineDetail"][0]
        by_key = {ct["key"]: ct for ct in md["controls"]}
        self.assertIn("restart", by_key)
        self.assertNotEqual(by_key["restart"]["verdict"], "driven",
                            "Restart reads as driven: the vacuity rule stopped working")
        for key in ("pause", "resume", "rollout"):
            self.assertEqual(by_key[key]["verdict"], "not driven", key)


class TestAxis3Content(unittest.TestCase):
    def test_a_tone_class_is_read_from_class_names_only(self):
        """`key={`a-${k}`}` is a React key; `className={`chip chip-${tone}`}` is a tone."""
        self.assertIn("chip", [n for n in cov._tone_names("x className={`chip chip-${tone}`}")])
        self.assertNotIn("a", cov._tone_names("x key={`a-${k}`}"))

    def test_a_data_attribute_is_observed_by_its_full_name(self):
        specs = ["const s = await row.getAttribute('data-stream');"]
        self.assertTrue(cov.encoding_observed("attribute", "stream", specs))
        self.assertFalse(cov.encoding_observed("attribute", "stream", ["const s = 1;"]))

    def test_a_react_key_is_not_a_tone_family_in_the_generated_matrix(self):
        """The scoping has to survive into `build()`, not just the helper: reading tone
        families from the whole body invents `a` and `b` out of Audit's diff-row keys, and
        a grader that reports two fake tone gaps is a grader nobody reads."""
        g = cov.Grader().build()
        titles = " | ".join(gap["title"] for gap in g.gaps)
        self.assertNotIn("tone class `a`", titles)
        self.assertNotIn("tone class `b`", titles)
        self.assertIn("tone class `chip`", titles)
        self.assertIn("tone class `dot`", titles)
        self.assertIn("tone class `lv`", titles)

    def test_a_tone_family_has_to_be_named_by_the_spec(self):
        """`toHaveClass` existing somewhere in the suite is not evidence about `lv-`."""
        self.assertFalse(cov.encoding_observed("class", "lv", ["await expect(x).toHaveClass(/chip/);"]))
        self.assertTrue(cov.encoding_observed("class", "lv", ["await expect(x).toHaveClass(/lv-error/);"]))

    def test_the_tree_reports_meter_and_tone_classes_unasserted(self):
        g = cov.Grader().build()
        meter = [c for c in g.components if c["name"] == "Meter"][0]
        self.assertFalse(any(e["observed"] for e in meter["encodings"]))
        logrow = [c for c in g.components if c["name"] == "LogRow"][0]
        by_name = {e["name"]: e for e in logrow["encodings"]}
        self.assertTrue(by_name["stream"]["observed"], "05 reads data-stream; the grader lost it")
        self.assertFalse(by_name["lv"]["observed"], "no spec names the level tone family")


class TestAxis1Branches(unittest.TestCase):
    def test_the_two_arms_the_suite_never_reaches(self):
        """A collection arm the fixtures cannot produce and a failure arm no leg forces.

        The third arm this test used to pin — NamespaceGrantPanel's read-only arm, "rendered
        by no leg" — closed under wp-users-rbac: 24's first leg opens `/settings` as alice and
        asserts the member's page carries no Administration section, which renders the panel's
        read-only arm on the way (the panel Settings mounts for every visitor). The pin moved
        with the tree, which is the only honest direction for it to move: the grader's inference
        is right here, and the gap list it produces is the ground truth this suite grades."""
        g = cov.Grader().build()
        titles = " | ".join(gap["title"] for gap in g.gaps)
        self.assertIn("containers.length > 1", titles)      # Logs' picker, one-container fixtures
        self.assertIn("session.status === 'error'", titles)  # App's error arm, never forced
        self.assertNotIn("read-only arm", titles)            # 24 renders it as a member

    def test_the_skip_gated_file_is_reported_as_a_gap(self):
        """A file whose legs skip is not coverage — and the report has to say so, or the
        flag being computed is not the same thing as the grader using it."""
        g = cov.Grader().build()
        named = [gap["title"] for gap in g.gaps if "16-oidc-login" in gap["title"]]
        self.assertTrue(named, "16-oidc-login.spec.ts's skip-gated legs are not reported")
        self.assertIn("skip-gated", named[0])

    def test_a_benign_status_arm_is_not_reported_as_a_failure(self):
        """The shell's `anon` arm renders on every leg's first paint. Calling it untested is
        the noise that makes a gap list unreadable."""
        g = cov.Grader().build()
        titles = " | ".join(gap["title"] for gap in g.gaps)
        self.assertNotIn("session.status === 'anon'", titles)
        self.assertNotIn("session.status === 'checking'", titles)


if __name__ == "__main__":
    unittest.main(verbosity=2)