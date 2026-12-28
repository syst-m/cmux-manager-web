#!/usr/bin/env python3
"""The e2e behaviour grader (WP90's matrix, rewritten for F145).

WP90's generator answered one question — *does a string in a spec name something in a component?* —
and answered it well enough to produce `47 components found, 47 asserted by e2e, 0 asserted by
nothing` on the tree that shipped F144's defect, with `make -s lint` green. The defect was that an
anonymous browser got raw JSON at `/` instead of a login page. No string-appears test could see it:
the login card was in the mounted set the whole time, and the server never handed the document over.

So this file grades three axes, and the point of each is that it can be **wrong in the other
direction** — it is allowed to report a gap that turns out to be fine, because a grader that can only
say "covered" is the one that shipped 47/47.

**Axis 1 — reachability (configuration).** Which harness profile does each spec run against? The
answer is read out of `e2e/playwright.config.ts` (projects → `testMatch`/`testIgnore`/`baseURL`,
webServer → the auth mode each started server runs) and `e2e/lib/topology.ts` (which const is which
profile), then per spec: the project(s) that claim the file, and the profile operands the file itself
uses (`OFF_BASE_URL`, `OIDC_BASE_URL`, or nothing → the project's `baseURL`). A component is
reachable in profile P only if a leg that *targets* P mounts it and the leg is not skip-gated.
Reachability of the login surface is deliberately **not** inferred from here — that is an
observation, made by `e2e/journeys/00-reachability-probe.spec.ts`, and printed by `--reach`.

**Axis 2 — interaction, per call site.** Specs are parsed into ordered records of *actions*
(`.click()`, `.fill()`, `.selectOption()`, `.press()`, `.check()`, `page.request.*`, `callApi`,
`open`/`logIn`) and *assertions* (`toHaveText|toHaveCount|toHaveClass|toHaveAttribute|
toContainText|toBeVisible|toBeDisabled|toBeEnabled|toBeFocused|toHaveURL`, `expect.poll`).
A component is **driven** by a leg only when an action targets a locator resolving inside the
component's body (or inside a call site's own props) **and a later assertion observes a consequence**
— a locator in that body, the page URL, `.toasts`, or a request the component is known to make.
An assertion that repeats a locator/matcher/expected triple the leg already made *before* the action
is reported as **no consequence observed**, not as coverage: `13-confirm-dialog.spec.ts` clicks
Restart and then asserts the state label is the value it already had, which passes whether or not the
pod restarted. Call sites are graded individually, because `TypeToConfirm`'s four and
`ConfirmDialog`'s two do not all get the same treatment.

**Axis 3 — content.** "An element with this class exists" is not "the value rendered is checked". A
visual component's *encoded* attribute is looked for — `aria-valuenow`, a `dot-*`/`lv-*`/`chip-*`/
`meter-*` tone class, a path `d`, an `<i>` width — and graded against the assertions the suite makes
of it (`toHaveAttribute`, `getAttribute`, `toHaveClass`, `toHaveCSS`). Where the encoding is
CSS-only and the component carries no accessible attribute to stand in for it, the row says so
instead of quietly accepting the class.

Two mechanical fixes F145 names, both of which hid real evidence:

1. `spec_class_tokens`' guard (`(?<![\\w$.?!])\\.`) did not recognise a selector written as
   `tag.token` inside a quoted string, so `aside.sidebar`, `table.table`, `button.btn` and `04`'s
   `svg.spark` were invisible — which is why `Sparkline`'s only real assertion went uncounted.
   Quoted strings are now read as selectors (`STRINGS_AS_SELECTORS`), code keeps the old guard.
2. Only `e2e/journeys/*.spec.ts` was scanned. `e2e/lib/*.ts` is now read too: `session.ts`'s
   `expect(page.locator('aside.sidebar')).toBeVisible()` is made by every leg that logs in, and its
   evidence is attributed to the shell for exactly those legs.

And skip-blindness is gone: a file-level `test.skip(...)` or a per-leg `test.skip(...)` marks the leg
**skip-gated**, and a skip-gated leg is not coverage — it is a reported gap.

Determinism: the same tree produces the same bytes. The probe's observation is *not* folded into
`COVERAGE.md` — it is per-run state in a gitignored directory, and `--check` diffs a committed file
against a tree. Read it with `--reach` instead.
"""

import html
import json
import os
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SRC = ROOT / "web" / "src"
JOURNEYS = ROOT / "e2e" / "journeys"
E2E_LIB = ROOT / "e2e" / "lib"
OUT = ROOT / "e2e" / "COVERAGE.md"
CONFIG_TS = ROOT / "e2e" / "playwright.config.ts"
TOPOLOGY_TS = ROOT / "e2e" / "lib" / "topology.ts"
SERVER_SH = ROOT / "e2e" / "server.sh"
FIXTURES = ROOT / "e2e" / "fixtures" / "kube.json"
PROBE_ARTIFACT = ROOT / "e2e" / "test-results" / "reachability.json"

# A class token / literal used across bodies in more than this many files is
# shared chrome (`.hint`, `.btn`, `.table`, …) and evidences nothing in
# particular. Component-specific tokens (`.spark`, `.fp`, `.palette`, …) live
# in one or two files; the margin is deliberate.
UTILITY_MAX = 4

# ── web/src inventory ────────────────────────────────────────────────────────

def src_files():
    return sorted(
        p for p in SRC.rglob("*.tsx")
        if not p.name.endswith(".test.tsx")
    )

DECL_RE = re.compile(
    r"^(?:export )?(?:default )?(function|class)\s+([A-Z]\w*)"
    r"|^(?:export )?const\s+([A-Z]\w*)\s*(?::[^=]+)?=",
    re.M,
)
END_RE = re.compile(r"^(?:\}|\};|\);|\)\s*;)\s*$", re.M)
JSX_RE = re.compile(r"<[A-Za-z][\w.]*[\s/>]|</[A-Za-z]")

def split_components(text):
    """Top-level components of one file: (name, start_line, body_text)."""
    decls = []
    for m in DECL_RE.finditer(text):
        name = m.group(2) or m.group(3)
        start = text.count("\n", 0, m.start())
        rest = text[m.end():]
        end = m.end() + len(rest)
        end_m = END_RE.search(rest)
        if end_m:
            end = min(end, m.end() + end_m.start())
        # A one-line statement (`const TAIL = 500;`) ends at its own
        # semicolon — otherwise it swallows the rest of the file as "body".
        sem_m = re.search(r";", rest)
        if sem_m and "\n" not in rest[: sem_m.start()]:
            end = min(end, m.end() + sem_m.start() + 1)
        decls.append((name, start + 1, text[m.start():end]))
    # Keep only the PascalCase declarations whose body actually renders JSX.
    return [d for d in decls if JSX_RE.search(d[2])]

def imports_of(text, file):
    """Resolved `.tsx` files this file imports (static or lazy)."""
    out = set()
    for m in re.finditer(r"from\s+'([^']+)'|import\(\s*'([^']+)'", text):
        spec = m.group(1) or m.group(2)
        if spec.startswith("."):
            target = Path(str(file.parent / spec))
            out.add(Path(os.path.normpath(str(target))) .with_suffix(".tsx"))
    return out

# ── evidence extraction ──────────────────────────────────────────────────────

def strip_noise(text):
    """Drop comments, keep every newline so line numbers survive.

    Used for component bodies (text-node extraction) and for spec files —
    comment prose contains apostrophes ("machine's", "file's name"), and
    quote-pairing across them would shift every string literal after it.
    """
    text = re.sub(r"/\*.*?\*/", lambda m: "\n" * m.group(0).count("\n"), text, flags=re.S)
    text = re.sub(r"(?<!:)//.*$", "", text, flags=re.M)
    return text

def class_tokens(body):
    tokens = set()
    for m in re.finditer(r'className=\s*', body):
        i = m.end()
        if i >= len(body):
            continue
        ch = body[i]
        if ch in "\"'":
            j = body.find(ch, i + 1)
            inner = body[i + 1 : j] if j != -1 else body[i + 1 :]
            tokens.update(re.findall(r"\b[a-z][a-z0-9]*(?:-[a-z0-9]+)*\b", inner))
            continue
        if ch != "{":
            continue
        # Brace-match the expression: `className={tone ? `chip chip-${tone}` : 'chip'}`
        # has two closing braces, and a non-greedy `\{[^}]*\}` would stop at the
        # first — swallowing every hole-bearing className in the tree.
        depth, j = 0, i
        while j < len(body):
            if body[j] == "{":
                depth += 1
            elif body[j] == "}":
                depth -= 1
                if depth == 0:
                    break
            j += 1
        inner = body[i + 1 : j]
        # Quoted / template strings inside the expression; ${…} holes split the
        # string, so the surrounding text becomes a prefix token.
        for s in re.findall(r"[`'\"`]([^`'\"`]*)[`'\"`]", inner):
            for piece in re.split(r"\$\{[^{}]*\}", s):
                tokens.update(re.findall(r"\b[a-z][a-z0-9]*(?:-[a-z0-9]+)*\b", piece))
    return tokens

def attr_literals(body):
    lits = set()
    for m in re.finditer(r'(?:aria-label|placeholder|title)=\s*(?:"([^"]*)"|\'([^\']*)\'|\{`([^`]*)`\})', body):
        val = next((g for g in (m.group(1), m.group(2), m.group(3)) if g is not None), "")
        for piece in re.split(r"\$\{[^}]*\}", val):
            piece = piece.strip()
            if len(piece) >= 4:
                lits.add(piece)
    return lits

def data_k(body):
    return {m.group(1) for m in re.finditer(r'data-k="([^"]*)"', body)}

def text_nodes(body):
    """JSX text runs — the copy between `>` and `<`, e.g. ErrorBoundary's
    fallback line. Only true text nodes: code lines are never between tags."""
    cleaned = strip_noise(body)
    out = set()
    for m in re.finditer(r">([^<>]*)<", cleaned, re.S):
        # Entities decode here so `Config &amp; Keys` in the source meets the
        # `Config & Keys` the spec asserts.
        run = html.unescape(" ".join(m.group(1).split()))
        # Braces/parens/brackets/`=` in the run mean it is leftover code — an
        # arrow `=>` opens a pseudo text run that swallows the statement
        # around it — not authored copy.
        if any(ch in run for ch in "{}()[]|=;"):
            continue
        if len(run) >= 6 and sum(c.isalpha() for c in run) >= 6:
            out.add(run)
    return out

# ── kind classification ──────────────────────────────────────────────────────

HANDLER_RE = re.compile(
    r"on(?:Click|Change|Input|Submit|Select|Key\w*|Mouse\w*|Pointer\w*|Focus|Blur|"
    r"Touch\w*|Wheel|Drag\w*|Drop|Copy|Paste|Scroll)\s*="
)
CONTROL_RE = re.compile(r"<(?:button|input|select|textarea|a|Link|NavLink)\b|href\s*=")
DATA_RE = re.compile(
    r"\{[A-Za-z_$][\w$.?\[\]']*|\buseStore\(|\buseState\(|\bapi\.|\bWebSocket\b|\bxterm\b|this\.state"
)

def classify(body):
    interactive = bool(HANDLER_RE.search(body) or CONTROL_RE.search(body))
    data = bool(DATA_RE.search(body))
    if interactive and data:
        return "both"
    if interactive:
        return "interactive"
    return "data-presenting"

# ── routes (pinned by e2e/lib/test_coverage.py) ──────────────────────────────

TITLE_RE = re.compile(r"""\btest(?:\.describe)?\(\s*(['"`])(.+?)\1""", re.S)
STR_LIT_RE = re.compile(r"'((?:[^'\\]|\\.)*)'|\"((?:[^\"\\]|\\.)*)\"|`((?:[^`\\]|\\.)*)`")
GOTO_RE = re.compile(r"(?:open\(page,\s*|goto\(\s*(?:\w+\s*\+\s*)?)['\"`]([^'\"`]*)['\"`]")

ROUTE_PAGES = {
    "/": "Login", "/login": "Login", "/overview": "Overview", "/machines": "Machines",
    "/config": "ConfigAndKeys", "/secrets": "Secrets", "/audit": "Audit",
    "/settings": "Settings", "/attention": "Attention",
}

# F113 / F105: the `{id}` values the machine route tree *reserves* — segments the
# router itself owns rather than a machine. `new` is the M9 wizard at
# /machines/new, which is a route of the manager and not a machine.
MACHINE_RESERVED_PAGES = {"new": "CreateMachine"}

def page_for_path(path):
    path = "/" + path.strip("/")
    segs = path.split("/")
    if segs[1] == "machines" and len(segs) > 2:
        if "logs" in segs[2:]:
            return "Logs"
        if "terminal" in segs[2:]:
            return "TerminalPage"
        if segs[2] in MACHINE_RESERVED_PAGES:
            return MACHINE_RESERVED_PAGES[segs[2]]
        return "MachineDetail"
    return ROUTE_PAGES.get(path)

def spec_routes(text):
    pages = set()
    for m in GOTO_RE.finditer(text):
        raw = m.group(1).replace("…", "").strip("/")
        if not raw:
            pages.add("Login")
            continue
        segs = [s for s in raw.split("/") if s]
        while segs and segs[0].startswith("$"):
            segs = segs[1:]
        if not segs:
            # An interpolated base URL with no path (`${OFF_BASE_URL}/`) names no page.
            continue
        if segs[0] == "machines":
            rest = [s for s in segs[1:] if not s.startswith("$")]
            if not segs[1:]:
                pages.add("Machines")
            elif "logs" in rest:
                pages.add("Logs")
            elif "terminal" in rest:
                pages.add("TerminalPage")
            elif rest and rest[0] in MACHINE_RESERVED_PAGES:
                pages.add(MACHINE_RESERVED_PAGES[rest[0]])
            else:
                pages.add("MachineDetail")
        elif segs[0] in ("machines", "overview", "config", "secrets", "audit", "settings", "attention", "login"):
            p = ROUTE_PAGES.get("/" + segs[0])
            if p:
                pages.add(p)
    return pages

def spec_titles(text):
    """[(line, title)] in order of appearance."""
    out = []
    for m in TITLE_RE.finditer(text):
        line = text.count("\n", 0, m.start()) + 1
        out.append((line, " ".join(m.group(2).split())))
    return out

def spec_literals(text):
    lits = set()
    for m in STR_LIT_RE.finditer(text):
        s = next(g for g in (m.group(1), m.group(2), m.group(3)) if g is not None)
        s = re.sub(r"\$\{[^}]*\}", "", s).strip()
        if s:
            lits.add(s)
    return lits

# ── mechanical fix 1: selectors written as `tag.token` ───────────────────────
#
# WP90 read a spec's class tokens with `(?<![\w$.?!])\.([a-z][\w-]*)` so that
# `body.error?.code` would not read as a `.code` selector. The guard is right about
# code and wrong about strings: inside `'aside.sidebar'` the dot is preceded by a
# word character, so 14 files' worth of `aside.sidebar`, six `table.table`, three
# `button.btn` and 04's `svg.spark` were invisible to the grader.
#
# The fix reads quoted strings as selectors. Prose is the false-positive surface
# ("e.g.", "i.e."), so the tokens those yield are only ever *intersected* with the
# component vocabulary — a stray `g` matches no component and changes nothing — and
# the abbreviation tails are dropped by name below.
STRINGS_AS_SELECTORS = re.compile(r"'([^'\n]*)'|\"([^\"\n]*)\"|`([^`\n]*)`")
PROSE_TOKENS = {"g", "e", "i", "etc", "js", "ts", "md", "com", "www"}

def selector_class_tokens(text):
    """Class tokens named inside a quoted string that reads like a selector."""
    found = set()
    for m in STRINGS_AS_SELECTORS.finditer(text):
        s = next(g for g in m.groups() if g is not None)
        if not re.search(r"(?:^|[\s>+~,([])[a-zA-Z][\w-]*[.#][\w-]", s) and \
           not re.search(r"(?:^|[\s>+~,([])[.#][\w-]", s) and "[" not in s:
            continue
        for tok in re.findall(r"\.([a-z][a-z0-9-]*)", s):
            if tok not in PROSE_TOKENS:
                found.add(tok)
    return found

def code_class_tokens(text):
    """Class tokens named in code position — WP90's guarded scan, unchanged."""
    return {m.group(1) for m in re.finditer(r"(?<![\w$.?!])\.([a-z][a-z0-9-]*)", text)}

def spec_class_tokens(text):
    """Every class token a spec names as a `.token` selector, both positions.

    Prefix tokens matter: `.dot-ok` also evidences the prefix token `dot`. The
    caller intersects with the component vocabulary.
    """
    return selector_class_tokens(text) | code_class_tokens(text)

# ── axis 1: the harness ──────────────────────────────────────────────────────

def brace_match(text, i):
    """Index just past the bracket opened at `text[i]`, or -1. Strings are skipped."""
    depth = 0
    quote = None
    while i < len(text):
        ch = text[i]
        if quote:
            if ch == "\\":
                i += 2
                continue
            if ch == quote:
                quote = None
        elif ch in "\"'`":
            quote = ch
        elif ch == "/" and text[i + 1 : i + 2] == "/":
            j = text.find("\n", i)
            i = len(text) if j == -1 else j
            continue
        elif ch == "/" and text[i + 1 : i + 2] == "*":
            j = text.find("*/", i)
            i = len(text) if j == -1 else j + 2
            continue
        elif ch in "([{":
            depth += 1
        elif ch in ")]}":
            depth -= 1
            if depth == 0:
                return i + 1
        i += 1
    return -1

def parse_projects(text):
    """`projects:` → [{name, test_match, test_ignore, base_url}]."""
    start = text.find("projects:")
    if start == -1:
        return []
    open_bracket = text.find("[", start)
    end = brace_match(text, open_bracket)
    block = strip_noise(text[open_bracket + 1 : end])
    # Split the array into its top-level elements: each project is one object
    # literal, and the file's own comments (long, and full of braces) are gone.
    out = []
    depth, cur = 0, []
    for ch in block:
        cur.append(ch)
        if ch == "{":
            depth += 1
        elif ch == "}":
            depth -= 1
            if depth == 0:
                out.append("".join(cur))
                cur = []
        elif ch == "," and depth == 0:
            cur = []
    projects = []
    for piece in out:
        name_m = re.search(r"name:\s*'([^']+)'", piece)
        if not name_m:
            continue
        match_m = re.search(r"testMatch:\s*'([^']+)'", piece)
        ignore_m = re.search(r"testIgnore:\s*\[(.*?)\]", piece, re.S)
        base_m = re.search(r"baseURL:\s*([A-Za-z_][\w]*)", piece)
        projects.append({
            "name": name_m.group(1),
            "test_match": match_m.group(1) if match_m else None,
            "test_ignore": re.findall(r"'([^']+)'", ignore_m.group(1)) if ignore_m else [],
            "base_url": base_m.group(1) if base_m else None,
        })
    return sorted(projects, key=lambda p: p["name"])

def parse_default_base_url(text):
    """The config's top-level `use.baseURL` — what a project without an override inherits."""
    cleaned = strip_noise(text)
    m = re.search(r"\n  use:\s*\{(.*?)\n  \}", cleaned, re.S)
    if not m:
        return None
    b = re.search(r"baseURL:\s*([A-Za-z_][\w]*)", m.group(1))
    return b.group(1) if b else None

def parse_webservers(text):
    """`webServer:` → the auth mode each started entry runs (None → the script's default)."""
    start = text.find("webServer:")
    if start == -1:
        return []
    end = brace_match(text, text.find("[", start))
    block = text[start:end]
    modes = []
    for m in re.finditer(r"command:\s*'bash server\.sh'(.*?)(?:\n    \}|\Z)", block, re.S):
        auth = re.search(r"E2E_AUTH:\s*'([^']+)'", m.group(1))
        modes.append(auth.group(1) if auth else "local")
    return modes

def accepted_auth_modes():
    """The modes `e2e/server.sh` validates — the set the harness *could* start."""
    text = SERVER_SH.read_text(encoding="utf-8")
    m = re.search(r"want ([a-z|]+) \(api\.md", text)
    if not m:
        return set()
    return set(m.group(1).split("|"))

PORT_TO_PROFILE = {"PORT": "local", "OFF_PORT": "off", "OIDC_PORT": "oidc"}

def topology_profiles():
    """`{BASE_URL const: profile name}`, derived from the port each const binds to.

    The derivation is read out of the module rather than guessed from the const's name: each
    `*_BASE_URL` interpolates a `*PORT` const, and that port const is the same one
    `playwright.config.ts` hands its webServer entries. A fourth profile would need a fourth
    `PORT`-named const here, which is the file's own convention.
    """
    text = strip_noise(TOPOLOGY_TS.read_text(encoding="utf-8"))
    out = {}
    for m in re.finditer(
        r"export const (\w*BASE_URL)\s*=[^\n]*?\$\{(\w*PORT)\}", text
    ):
        const, port = m.group(1), m.group(2)
        out[const] = PORT_TO_PROFILE.get(port, port.lower().replace("_port", ""))
    return out

def spec_projects(spec_name, projects):
    """Project names whose testMatch/testIgnore claim this file (fnmatch on the glob)."""
    import fnmatch
    claimed = []
    for p in projects:
        if p["test_match"]:
            if fnmatch.fnmatch(spec_name, p["test_match"].split("/")[-1]) or fnmatch.fnmatch(
                "**/" + spec_name, p["test_match"]
            ):
                claimed.append(p["name"])
        elif not any(fnmatch.fnmatch("**/" + spec_name, pat) for pat in p["test_ignore"]):
            claimed.append(p["name"])
    return claimed or ["(unclaimed)"]

REL_NAV_RE = re.compile(r"""(?:open\(page,\s*|\.goto\(\s*)['"`]([^'"`]*)['"`]""")

def spec_profiles(spec_text, projects_by_name, const_to_profile, claimed, default_const):
    """The profile(s) a spec talks to.

    Two sources, and both matter: the **absolute operands** the file names
    (`OFF_BASE_URL + '/…'`), and the file's **relative navigations** — `open(page, '/config')`
    resolves against whichever `baseURL` the claiming project set, which is the project's own
    override when it has one and the config's top-level `use.baseURL` when it has none. A file
    that only ever navigates absolutely is *not* credited with the project's profile: 14 and 15
    touch the off server exclusively, and calling them local legs is how a component covered only
    where its defect cannot appear reads as covered.
    """
    used = set(re.findall(r"\b(OFF_BASE_URL|OIDC_BASE_URL|BASE_URL)\b", spec_text))
    profiles = {const_to_profile[c] for c in used if c in const_to_profile}
    if REL_NAV_RE.search(spec_text):
        for name in claimed:
            p = projects_by_name.get(name) or {}
            const = p.get("base_url") or default_const
            if const in const_to_profile:
                profiles.add(const_to_profile[const])
    return profiles or {"local"}

# ── axis 2: spec parsing into action/assertion records ───────────────────────

# The title is read lazily up to its own quote: a `"`-quoted title containing an
# apostrophe ("the member's session list", 07's "…the page's two destructive writes")
# is a whole test, and a character-class title pattern drops it — which silently lost
# 07's confirm-word leg, the one leg that grades ConfigAndKeys' two guards.
LEG_RE = re.compile(
    r"(?<![\w.])(?:test|it)(?:\.(?P<mode>skip|fixme|serial|only))?\(\s*"
    r"(?P<q>['\"`])(?P<title>(?:\\.|[^\\])*?)(?P=q)"
)
DESCRIBE_RE = re.compile(r"(?<![\w.])(?:test|it)\.describe\(\s*(['\"`])(.*?)\1", re.S)
# Two shapes: an arrow const (`const dialog = (page) => …`) and a declared function
# (`export async function logIn(…)`) — the latter has no `=`, so the pattern branches.
MODFUNC_RE = re.compile(
    r"^(?:export )?(?:"
    r"(?P<arrow>const|let)\s+(?P<aname>\w+)\s*(?::[^=\n]+)?=\s*(?:async\s*)?"
    r"|(?:function|async function)\s+(?P<fname>\w+)"
    r")",
    re.M,
)

ACTION_VERBS = (
    "click|dblclick|fill|type|press|selectOption|check|uncheck|setChecked|"
    "setInputFiles|hover|tap|dragTo|focus|blur|clear"
)
ACTION_RE = re.compile(r"\.(?:" + ACTION_VERBS + r")\s*\(")
METHOD_RE = re.compile(r"page\.request\.(get|head|post|put|patch|delete|fetch|Fetcher)\s*\(")
HELPER_WRITE_RE = re.compile(r"\b(?:callApi|apiBody|logInViaApi|logIn|open)\s*\(")
EXPECT_RE = re.compile(r"\bexpect(?:\.poll)?\s*\(")
# Only Playwright's own matchers count as assertions. An open `toBe\w+` also caught
# `expect(...)`-free code (`throw new Error(...)`'s string builder reads as an
# assertion here), which is how a 40-line error message became evidence.
MATCHERS = (
    "toHaveText|toHaveCount|toHaveClass|toHaveAttribute|toHaveValue|toHaveURL|toHaveTitle|"
    "toHaveCSS|toHaveId|toHaveJSProperty|toHaveScreenshot|toContainText|toContain|toBeVisible|"
    "toBeHidden|toBeEnabled|toBeDisabled|toBeChecked|toBeFocused|toBeEditable|toBeEmpty|"
    "toBeAttached|toBeInViewport|toMatchObject|toHaveLength|toBeTypeOf|toEqual|toBe|toMatch|"
    "toBeTruthy|toBeFalsy|toBeGreaterThan|toBeLessThan|toBeCloseTo"
)
MATCHER_RE = re.compile(r"\.(?P<neg>\.?not\.)?(?P<m>" + MATCHERS + r")\s*\(")
NON_ASSERT_RE = re.compile(r"\b(?:throw\s+new|new\s+Error)\s*\(")
GATE_MATCHERS = {"toBeDisabled", "toBeEnabled", "toHaveValue", "toHaveAttribute", "toHaveText"}
# The affordances that *submit* rather than open: a control behind one of these is graded
# by what follows the submission, not by what follows its own click.
SUBMIT_TOKENS = {"dialog-actions", "teardown-panel", "grant-confirm"}
URL_ASSERTIONS = {"toHaveURL", "toHaveTitle"}
ABSENCE_MATCHERS = {"toBeHidden", "toHaveCount"}

def logical_lines(text):
    """[(start_line, statement_text)] — physical lines joined while brackets are open.

    Strings and comments are skipped, so a `';'` inside a locator is not a statement
    boundary and a multi-line `expect(\\n  page.locator(...)\\n).toHaveText(x)` is one
    statement. This is what lets an action and its consequence be ordered.
    """
    out = []
    buf = []
    start_line = 0
    depth = 0
    quote = None
    line = 1
    i = 0
    n = len(text)
    while i < n:
        ch = text[i]
        if quote:
            buf.append(ch)
            if ch == "\\":
                if i + 1 < n:
                    buf.append(text[i + 1])
                    if text[i + 1] == "\n":
                        line += 1
                    i += 2
                    continue
            elif ch == quote:
                quote = None
            i += 1
            continue
        if ch in "\"'`":
            quote = ch
            buf.append(ch)
            i += 1
            continue
        if ch == "/" and text[i + 1 : i + 2] == "/":
            j = text.find("\n", i)
            i = n if j == -1 else j
            continue
        if ch == "/" and text[i + 1 : i + 2] == "*":
            j = text.find("*/", i)
            seg = text[i :] if j == -1 else text[i : j + 2]
            buf.append("\n" * seg.count("\n"))
            line += seg.count("\n")
            i = n if j == -1 else j + 2
            continue
        if ch in "([{":
            depth += 1
        elif ch in ")]}":
            depth -= 1
        if not buf or not "".join(buf).isspace():
            if not start_line:
                start_line = line
        buf.append(ch)
        if ch == "\n":
            line += 1
            if depth <= 0:
                stmt = "".join(buf)
                if stmt.strip():
                    out.append((start_line or line, stmt))
                buf = []
                start_line = 0
        i += 1
    tail = "".join(buf)
    if tail.strip():
        out.append((start_line or line, tail))
    return out

class Rec:
    """One action or assertion, in the order the leg performs it."""

    __slots__ = ("kind", "line", "text", "tokens", "lits", "matcher", "expected",
                 "method", "path", "roles", "title", "negated", "idx", "markers")

    def __init__(self, kind, line, text):
        self.kind = kind          # 'action' | 'assert' | 'nav'
        self.line = line
        self.text = text
        self.tokens = set()
        self.lits = set()
        self.markers = set()
        self.matcher = None
        self.expected = ""
        self.method = None
        self.path = None
        self.roles = set()
        self.title = ""
        self.negated = False
        self.idx = 0

    @property
    def hints(self):
        return self.tokens | self.lits

    def __repr__(self):  # pragma: no cover - debugging aid
        return f"Rec({self.kind}, {self.line}, {self.matcher or self.method or 'act'})"


REGEX_LIT_RE = re.compile(r"/((?:\[[^\]\n]*\]|[^/\\\n])+)([gimsuy]*)")
IDENT_RE = re.compile(r"(?<![\w.])([a-zA-Z_$][\w$]*)\s*(?:\(|\.|,|\)|;)")
ASSIGN_RE = re.compile(r"^(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*(?::[^=]+)?=\s*(.+)$", re.S)

BUILT_BY_RE = re.compile(r"getBy(Placeholder|Role|Label|Text|Title|AltText)\(")

def _markers(expr):
    """How a locator was built — the one thing a variable-assigned locator still says."""
    out = {m.group(1).lower() for m in BUILT_BY_RE.finditer(expr)}
    if ".locator(" in expr:
        out.add("css")
    return out

def _ctx():
    """Per-leg resolution context: locator variables and module-scope helpers.

    Two indirections the earlier grader could not see, and both are how these specs
    are written:

      * `const confirm = confirmOf(page);` then `await confirm.click();` — the click
        statement carries no locator at all, so without the variable table every
        click through a named locator reads as untargeted;
      * `const confirmOf = (page) => dialog(page).locator('.dialog-actions > button')`
        — the helper's own body holds the selector, and it calls `dialog`, which is
        another helper. Resolution is one pass over the names the statement mentions.
    """
    return {"vars": {}, "funcs": {}}

def _regex_literals(text):
    """`/^Restart$/` — a regex literal is a label the locator matches, like a string is."""
    out = set()
    for m in REGEX_LIT_RE.finditer(text):
        body = m.group(1)
        if not any(ch in body for ch in "^$\\{"):
            continue
        out.add(body)
    return out

def expr_hints(expr, ctx, depth=0):
    """Everything a statement or expression tells us about *what it touches*."""
    tokens = set(selector_class_tokens(expr) | code_class_tokens(expr))
    lits = set()
    for m in STR_LIT_RE.finditer(expr):
        s = next(g for g in m.groups() if g is not None)
        lits.add(re.sub(r"\$\{[^}]*\}", "${}", s).strip())
    lits |= _regex_literals(expr)
    roles = {
        f"{m.group(1).lower()}:{m.group(2)}"
        for m in re.finditer(r"getBy(Role|Label|Placeholder|Text|Title|AltText)\(\s*'([^']*)'", expr)
    }
    if depth < 3:
        for name in set(IDENT_RE.findall(expr)):
            if name in ctx["vars"]:
                v = ctx["vars"][name]
                tokens |= v["tokens"]; lits |= v["lits"]; roles |= v["roles"]
            elif name in ctx["funcs"]:
                v = expr_hints(ctx["funcs"][name], ctx, depth + 1)
                tokens |= v["tokens"]; lits |= v["lits"]; roles |= v["roles"]
    return {"tokens": tokens, "lits": {x for x in lits if x}, "roles": roles,
            "markers": _markers(expr)}

def parse_records(text, module_funcs=(), ctx=None, depth=0):
    """Ordered action/assertion records for one body of spec code."""
    ctx = ctx if ctx is not None else _ctx()
    ctx.setdefault("seq", 0)
    recs = []
    for line, stmt in logical_lines(text):
        clean = re.sub(r"\s+", " ", stmt).strip()
        if not clean:
            continue
        # A locator the statement binds is remembered for the statements after it.
        am = ASSIGN_RE.match(clean)
        if am:
            name, expr = am.group(1), am.group(2)
            hints = expr_hints(expr, ctx, depth)
            ctx["vars"][name] = hints
            fm = re.match(r"\(?[^)]*\)?\s*=>\s*(.+$)", expr, re.S)
            if fm:
                ctx["funcs"][name] = fm.group(1)
            continue
        is_action = bool(ACTION_RE.search(clean)) or bool(METHOD_RE.search(clean))
        is_helper = bool(HELPER_WRITE_RE.search(clean))
        is_assert = bool(EXPECT_RE.search(clean)) and not NON_ASSERT_RE.search(clean)
        if not (is_action or is_helper or is_assert):
            # A navigation is an action for ordering purposes but not a mutation.
            if "page.goto(" in clean or re.search(r"\bopen\(page\b", clean):
                rec = Rec("nav", line, clean)
            else:
                continue
        else:
            rec = Rec("assert" if is_assert else "action", line, clean)
        rec.tokens = set(selector_class_tokens(clean) | code_class_tokens(clean))
        for m in STR_LIT_RE.finditer(clean):
            s = next(g for g in m.groups() if g is not None)
            rec.lits.add(re.sub(r"\$\{[^}]*\}", "${}", s).strip())
        rec.lits |= _regex_literals(clean)
        for m in re.finditer(r"getBy(Role|Label|Placeholder|Text|Title|AltText|TestRole)\(\s*'([^']*)'", clean):
            rec.roles.add(f"{m.group(1).lower()}:{m.group(2)}")
        # Every locator the statement mentions by name contributes its hints too.
        if depth < 3:
            for name in set(IDENT_RE.findall(clean)):
                if name in ctx["vars"]:
                    v = ctx["vars"][name]
                    rec.tokens |= v["tokens"]; rec.lits |= v["lits"]; rec.roles |= v["roles"]
                    rec.markers |= v.get("markers", set())
                elif name in ctx["funcs"]:
                    v = expr_hints(ctx["funcs"][name], ctx, depth + 1)
                    rec.tokens |= v["tokens"]; rec.lits |= v["lits"]; rec.roles |= v["roles"]
                    rec.markers |= v.get("markers", set())
        rec.lits = {x for x in rec.lits if x}
        mm = METHOD_RE.search(clean)
        if mm:
            rec.method = mm.group(1)
        for m in re.finditer(r"(?:callApi|apiBody)[^,]*,\s*['\"`]([^'\"`]+)", clean):
            rec.path = m.group(1)
        pm = re.search(r"(?:request|callApi)\(\s*(?:page\.request,\s*)?['\"`]([^'\"`]+)", clean)
        if pm:
            rec.path = rec.path or pm.group(1)
        matcher_m = None
        for m in MATCHER_RE.finditer(clean):
            matcher_m = m
        if matcher_m:
            rec.matcher = matcher_m.group("m")
            rec.negated = bool(matcher_m.group("neg"))
            tail = clean[matcher_m.end() :]
            em = STR_LIT_RE.match(tail.lstrip())
            if em:
                rec.expected = next(g for g in em.groups() if g is not None)
            else:
                cm = re.match(r"\s*([^,)]+)", tail)
                rec.expected = (cm.group(1) if cm else "").strip()[:48]
        ctx["seq"] += 1
        rec.idx = ctx["seq"]
        recs.append(rec)
        # A module-scope helper the line calls is spliced in at that point, so the
        # order of actions and their consequences survives the indirection (14's
        # `submitForm` is the leg that clicks, and it lives outside the test).
        if depth < 2:
            for name, body in list(module_funcs) + list(ctx["funcs"].items()):
                if re.search(r"(?<![\w.])" + re.escape(name) + r"\s*\(", clean):
                    recs.extend(parse_records(body, (), ctx, depth + 1))
    return recs

def parse_legs(text, module_funcs=()):
    """[(title, skip_gated, start_line, records)] for every test in one spec file."""
    file_skip = re.search(r"^test\.skip\(", text, re.M) is not None
    legs = []
    for m in LEG_RE.finditer(text):
        title = m.group("title")
        mode = m.group("mode")
        idx = text.find("=>", m.end())
        if idx == -1:
            continue
        open_brace = text.find("{", idx)
        end = brace_match(text, open_brace)
        if end == -1:
            continue
        body = text[open_brace + 1 : end]
        start = text.count("\n", 0, m.start()) + 1
        skip_gated = file_skip or mode in ("skip", "fixme") or bool(re.search(r"\btest\.skip\(", body))
        # The leg gets a context seeded with the file's module-scope helpers, so a
        # `confirmOf(page)` inside the test resolves to the selector it builds.
        ctx = _ctx()
        ctx["funcs"].update(dict(module_funcs))
        recs = parse_records(strip_noise(body), module_funcs, ctx)
        legs.append({
            "title": " ".join(title.split()),
            "start": start,
            "skip_gated": skip_gated,
            "recs": recs,
            "body": body,
            "text": text,
        })
    return legs

def module_func_bodies(text):
    """[(name, body)] for top-level helpers a leg may call."""
    cleaned = strip_noise(text)
    out = []
    for m in MODFUNC_RE.finditer(cleaned):
        name = m.group("aname") or m.group("fname")
        if name[0].isupper() or name.startswith("_"):
            continue
        rest = cleaned[m.end() :]
        sem = re.search(r";", rest)
        if sem and "\n" not in rest[: sem.start()]:
            body = rest[: sem.start() + 1]
        else:
            end_m = END_RE.search(rest)
            body = rest[: end_m.start()] if end_m else rest[:400]
        # A one-line arrow helper (`const confirmOf = (page) => dialog(page).locator(…)`)
        # has no braces and is exactly what the locator-variable table needs.
        if m.group("fname"):
            # A declared function's signature line is not a statement: drop it, or its
            # `{` keeps `logical_lines` at depth 1 and the whole body becomes one record.
            brace = body.find("{")
            body = body[brace + 1 :] if brace != -1 else body
        elif "{" not in body and "=>" not in body:
            # An arrow *const* that is not a function (`const PORT = 5;`) is not a helper.
            continue
        out.append((name, body))
    return out

# ── axis 2: call sites ───────────────────────────────────────────────────────

def jsx_element(text, start):
    """The span of the JSX element opening at `text[start]` (at `<`)."""
    depth = 0
    quote = None
    i = start
    tag_open = None
    while i < len(text):
        ch = text[i]
        if quote:
            if ch == "\\":
                i += 2
                continue
            if ch == quote:
                quote = None
        elif ch in "\"'`":
            quote = ch
        elif ch == "{":
            depth += 1
        elif ch == "}":
            depth -= 1
        elif ch == ">" and depth == 0:
            if tag_open is None:
                tag_open = i
                if text[i - 1] == "/":
                    return text[start : i + 1], i + 1
            else:
                break
        i += 1
    if tag_open is None:
        return text[start : min(start + 400, len(text))], min(start + 400, len(text))
    name_m = re.match(r"<([A-Za-z][\w.]*)", text[start : tag_open + 1])
    name = name_m.group(1).split(".")[-1] if name_m else None
    if name is None:
        return text[start : tag_open + 1], tag_open + 1
    # Nesting: `<div><div>…</div></div>` — the first `</div>` is the *inner* element's, so
    # a span that stops there drops everything after it. (App's session-error arm is the
    # case: its ErrorPanel sits behind the inner `</div>`.)
    depth = 1
    i = tag_open + 1
    while i < len(text) and depth > 0:
        nxt_open = text.find(f"<{name}", i)
        nxt_close = text.find(f"</{name}", i)
        if nxt_close == -1:
            break
        # `<name` is an opening tag unless what follows is `/`, and `</name` is always a
        # close — so a nested `<div` between the two increments, and the first `</div>`
        # only ends the element when the nesting is back to zero.
        if nxt_open != -1 and nxt_open < nxt_close:
            depth += 1
            i = nxt_open + 1
        else:
            depth -= 1
            i = nxt_close + 1
    if depth > 0:
        return text[start : tag_open + 1], tag_open + 1
    end = text.find(">", i)
    return text[start : (end + 1 if end != -1 else len(text))], (end + 1 if end != -1 else len(text))

def _span_literals(span):
    """The string literals inside one JSX span, holes collapsed."""
    out = set()
    for m in STRINGS_AS_SELECTORS.finditer(span):
        s = next(g for g in m.groups() if g is not None)
        s = re.sub(r"\$\{[^}]*\}", " ", s).strip()
        if s:
            out.add(s)
    return out

def tag_spans(text):
    """Every JSX opening tag in one file with its span — the ancestor lookup below needs them."""
    out = []
    for m in re.finditer(r"<[A-Za-z][\w.]*(?=[\s/>])", text):
        span, end = jsx_element(text, m.start())
        name_m = re.match(r"<([A-Za-z][\w.]*)", span)
        out.append((m.start(), end, name_m.group(1).split(".")[-1] if name_m else "", span))
    return out

def enclosing_region(text, spans, pos):
    """The innermost JSX element that contains `pos` and is not the element at `pos`.

    A call site is a leaf (`<TypeToConfirm … />`); the affordance that *submits* it is a sibling
    a few lines below, inside the same wrapping `<div>`. Grading the leaf alone would call 18's
    teardown — which clicks `.teardown-panel .btn-danger` — undriven, because `.teardown-panel`
    is the region's class and not the leaf's.
    """
    best = None
    for start, end, name, span in spans:
        if start < pos < end:
            if best is None or start > best[0]:
                best = (start, end, name, span)
    return best[3] if best else ""

def _first_tag_at(spans, pos):
    for start, end, name, span in spans:
        if start <= pos < end:
            return start
    return -1

def call_sites(comp_name, files_texts):
    """Every `<CompName …>` usage, with the region that wraps it."""
    out = []
    for path, text in files_texts:
        spans = tag_spans(text)
        for m in re.finditer(r"(?<![\w.])<" + re.escape(comp_name) + r"(?=[\s/>])", text):
            before = text[max(0, m.start() - 40) : m.start()]
            if re.search(r"element\s*[:=]\s*\{?\s*$", before):
                continue
            line = text.count("\n", 0, m.start()) + 1
            span, _ = jsx_element(text, m.start())
            region = enclosing_region(text, spans, m.start())
            lits = _span_literals(span)
            out.append({
                "name": comp_name,
                "file": path,
                "line": line,
                "text": span,
                "region": region,
                "lits": {s for s in lits if len(s) >= 3},
                "tokens": class_tokens(span),
                "region_tokens": class_tokens(region),
                "region_lits": _span_literals(region),
                "kind": "component" if re.search(r"(?<![\w.])<[A-Z]", span[1:]) else "markup",
            })
    # `distinct` is what identifies *this* call site rather than its component: a literal of
    # six or more characters that no other call site of the same component carries.
    per_comp = {}
    for cs in out:
        per_comp.setdefault(cs["name"], []).append(cs)
    for name, group in per_comp.items():
        counts = {}
        for cs in group:
            for s in cs["lits"]:
                counts[s] = counts.get(s, 0) + 1
        for cs in group:
            cs["distinct"] = {s for s in cs["lits"] if len(s) >= 6 and counts[s] == 1}
    return out

# ── axis 2b: the controls a body renders ─────────────────────────────────────
#
# Call sites answer "was this component driven?", but a page like MachineDetail renders *one*
# ConfirmDialog for four actions and a lifecycle row of four buttons — so "driven" has to be
# asked per control, or the one action a leg happens to click covers the other three. This is the
# rule that reports Pause and Rollout as never executed while Restart is.

MUTATING_VERBS = {
    "submit", "save", "delete", "remove", "revoke", "grant", "restart", "scale", "rollout",
    "pause", "resume", "provision", "teardown", "logout", "regenerate", "apply", "reveal",
    "create", "renew", "dismiss", "confirm", "send", "stop", "start", "kill", "retry",
    "clear", "reset", "upload", "import", "export", "edit", "add", "detach", "attach",
}

def label_key(s):
    """The word a locator or a button label is matched by: `^Restart$` → `restart`."""
    s = re.sub(r"\$\{[^}]*\}", " ", s).strip().strip("^$").strip()
    m = re.search(r"[A-Za-z][A-Za-z0-9 -]{2,}", s)
    if not m:
        return None
    words = [w for w in re.split(r"[^A-Za-z]+", m.group(0)) if len(w) >= 3]
    return words[0].lower() if words else None

TONE_RE = re.compile(r"\b([a-z][a-z0-9]*)-\$\{")



def class_exprs(body):
    """The `className=` expressions of one body — where a tone class is actually rendered."""
    out = []
    for m in re.finditer(r"className=\s*", body):
        i = m.end()
        if i >= len(body):
            continue
        if body[i] in "\"'":
            j = body.find(body[i], i + 1)
            out.append(body[i + 1 : j if j != -1 else len(body)])
        elif body[i] == "{":
            j = brace_match(body, i)
            out.append(body[i + 1 : (j - 1 if j != -1 else len(body))])
    return out

def _tone_names(source):
    """The tone families `source` renders through `className`: `chip-${tone}` → `chip`.

    Scoped to `className` expressions on purpose — `key={`a-${k}`}` is a React key, and
    reading it as a tone invents tone families "a" and "b" out of Audit's diff rows.
    """
    out = set()
    for expr in class_exprs(source):
        out |= {m.group(1) for m in TONE_RE.finditer(expr)}
    return out

def control_labels(body):
    """The clickable labels a body renders: [ {label, key, mutating, tag} ]."""
    out = []
    for m in re.finditer(r"<(button|a|NavLink|Link)\b((?:[^>{}]|\{[^{}]*\})*)>((?:(?!</\1).)*)</\1>", body, re.S):
        tag, attrs, inner = m.group(1), m.group(2), m.group(3)
        labels = set()
        no_tags = re.sub(r"<[^>]*>", " ", inner)
        for m in STR_LIT_RE.finditer(no_tags):
            lit = next(g for g in m.groups() if g is not None)
            lit = re.sub(r"\$\{[^}]*\}", " ", lit).strip()
            if lit:
                labels.add(lit)
        plain = html.unescape(re.sub(r"<[^>]*>", " ", re.sub(r"\{[^{}]*\}", " ", inner)))
        plain = " ".join(plain.split())
        if len(plain) >= 3:
            labels.add(plain)
        for am in re.finditer(r'aria-label="([^"]+)"', attrs):
            labels.add(am.group(1))
        mutating = ("btn-danger" in attrs or 'type="submit"' in attrs)
        affordance = class_tokens(attrs)
        submit = 'type="submit"' in attrs
        for lab in sorted(labels):
            if lab.endswith("…") or lab.endswith("..."):
                continue
            key = label_key(lab)
            if not key:
                continue
            out.append({
                "label": lab, "key": key, "tag": tag,
                "mutating": mutating or key in MUTATING_VERBS,
                "nav": tag in ("NavLink", "Link", "a"),
                "submit": submit,
                "affordance": affordance,
            })
    # One entry per (key) — the label copy varies, the word the locator matches does not.
    seen = {}
    for c in out:
        seen.setdefault(c["key"], c)
    return sorted(seen.values(), key=lambda c: c["key"])

# ── axis 3: content encodings ────────────────────────────────────────────────

# An "encoding" is the thing that carries a visual meaning beyond the element's
# existence: an accessible value attribute, a tone class from a template, an
# inline geometry, a path's `d`.
ENCODINGS = (
    ("aria-valuenow", r"aria-valuenow", "attribute"),
    ("aria-valuetext", r"aria-valuetext", "attribute"),
    ("aria-valuemax", r"aria-valuemax", "attribute"),
    ("data-attribute", r"data-([a-z][a-z0-9-]*)=", "attribute"),
    ("tone class", TONE_RE.pattern, "class"),
    ("inline geometry", r"style=\{\{\s*width:\s*`\$\{|height:\s*`\$\{", "css"),
    ("path geometry", r"\bd=\{", "attribute"),
)

# What a spec can do to observe each kind of encoding.
def encoding_observed(kind, name, spec_texts):
    joined = "\n".join(spec_texts)
    if kind == "attribute":
        names = {name}
        if not name.startswith("data-"):
            names.add("data-" + name)
        pats = []
        for nm in names:
            pats += (
                r"toHaveAttribute\(\s*['\"]" + re.escape(nm),
                r"getAttribute\(\s*['\"]" + re.escape(nm),
                r"\[" + re.escape(nm) + r"=",
            )
        return any(re.search(p, joined) for p in pats)
    if kind == "class":
        # The tone family has to be named by the spec: `.lv-`, `/chip-/`, `.dot-ok`.
        return bool(re.search(r"[.\s'\"`/,]" + re.escape(name) + r"-[a-z]", joined))
    if kind == "css":
        return bool(re.search(r"toHaveCSS\(", joined))
    return False

# ── conditional branches (the three "arm never rendered" gaps) ───────────────

# A branch is conditional when its predicate tests something a leg cannot choose:
#   * a subject guard  — `isAdmin`, `readOnly`, a role comparison;
#   * a status guard   — `session.status === 'error'`, `err &&`, `degraded`;
#   * a collection guard — `containers.length > 1`.
SUBJECT_GUARD_RE = re.compile(r"\b(isAdmin|readOnly|isMember|role\s*===|me\?\.role)\b")
STATUS_GUARD_RE = re.compile(r"status\s*===\s*'(\w+)'|\b(err|error|degraded|failed)\s*&&")
COLLECTION_GUARD_RE = re.compile(r"\b([A-Za-z_$][\w$]*(?:\.?[\w$]+)*)\.length\s*([<>=!]=?)\s*(\d+)")

def blank_comments(text):
    """`strip_noise`, length-preserving.

    The branch scan reads predicates out of comment-free text and spans out of the original,
    so the two must agree on where every character is — and `strip_noise` deletes comments,
    which shifts every offset after the first one.
    """
    out = re.sub(r"/\*.*?\*/", lambda m: " " * len(m.group(0)), text, flags=re.S)
    out = re.sub(r"(?<!:)//.*$", lambda m: " " * len(m.group(0)), out, flags=re.M)
    return out

def short_pred(pred):
    """The predicate as a reader wants it: the clause, not the markup it ran into."""
    brace = pred.rfind("{")
    if brace != -1 and len(pred) - brace - 1 < len(pred):
        tail = pred[brace + 1 :].strip()
        if tail:
            pred = tail
    for stop in ("<", ";", "`", "=>"):
        at = pred.find(stop)
        if at != -1:
            pred = pred[:at]
    return " ".join(pred.split()).strip("(){} ").strip()[:90]

def branches(body):
    """[(kind, predicate, span)] for the conditional arms of one component body.

    Scanned backwards from every JSX element start, because the three shapes the suite
    has to see are written differently and two of them put the `<` on the next line:
    `{cond && (\n  <div …>`, `{isAdmin && (`, and `if (status === 'error') { return (`.
    """
    out = []
    seen = set()
    cleaned = blank_comments(body)
    for m in re.finditer(r"<[A-Za-z][\w.]*[\s/>]", cleaned):
        pos = m.start()
        pre = cleaned[max(0, pos - 260) : pos]
        pred = None
        # `cond && (\n  <…>` leaves the *last* operator in front of the element with only
        # the newline and the paren after it, so walk backwards until a clause appears.
        for op in ("&&", "||"):
            cut = pre.rfind(op)
            while cut != -1:
                cand = pre[cut + len(op) :]
                if cand.strip("(){} \n\t"):
                    pred = cand
                    break
                cut = pre.rfind(op, 0, cut)
            if pred:
                break
        if pred is None:
            q = pre.rfind("?")
            if q != -1 and pre[q + 1 :].strip("(){} \n\t"):
                pred = pre[q + 1 :]
            else:
                ims = list(re.finditer(r"\bif\s*\(", pre))
                if ims:
                    seg = pre[ims[-1].end() :]
                    depth, j = 1, 0
                    while j < len(seg):
                        if seg[j] == "(":
                            depth += 1
                        elif seg[j] == ")":
                            depth -= 1
                            if depth == 0:
                                break
                        j += 1
                    pred = seg[:j]
        if not pred:
            continue
        pred = " ".join(pred.replace("return (", " ").replace("&& (", " ").split())
        pred = pred.strip("(){} ").strip()
        if not pred or len(pred) > 400:
            continue
        # Classification reads the whole clause — `busy}> Revoke … )} {isAdmin` really is
        # the member arm — while the message quotes only the part before the markup it
        # ran into, so a gap's predicate is readable.
        kind = None
        if SUBJECT_GUARD_RE.search(pred):
            kind = "subject"
        elif STATUS_GUARD_RE.search(pred):
            kind = "status"
        elif COLLECTION_GUARD_RE.search(pred):
            kind = "collection"
        if not kind:
            continue

        span, _ = jsx_element(body, pos)
        key = (kind, pred)
        if key not in seen:
            seen.add(key)
            out.append((kind, pred, span))
    return out

def fixture_data():
    if not FIXTURES.exists():
        return {}
    return json.loads(FIXTURES.read_text(encoding="utf-8"))

def fixture_container_counts():
    """The max containers per pod the e2e fixtures hold — what a collection guard can see."""
    data = fixture_data()
    counts = [
        len(p.get("spec", {}).get("containers", []))
        for p in data.get("pods", [])
        if isinstance(p, dict)
    ]
    return max(counts) if counts else 0

def fixture_capacity(collection):
    """How many of X the fixtures hold, for the collection names the guard names.

    `None` means "this tool does not know" — and an unknown capacity is not evidence of a
    gap, so the rule falls back to asking whether the arm's own copy is asserted.
    """
    data = fixture_data()
    name = collection.lower()
    if "container" in name:
        return fixture_container_counts()
    if any(k in name for k in ("machine", "session", "pod")):
        return len([p for p in data.get("pods", []) if isinstance(p, dict)])
    return None

def satisfies(op, n, cap):
    if cap is None:
        return True
    return {">": cap > n, ">=": cap >= n, "<": cap < n, "<=": cap <= n,
            "==": cap == n, "!=": cap != n}.get(op, True)

# ── assembly ─────────────────────────────────────────────────────────────────

def first_line_of_literal(text, lit):
    for i, line in enumerate(text.split("\n"), 1):
        if lit in line:
            return i
    return 0

class Grader:
    """One pass over the tree: inventory, specs, legs, call sites, gaps."""

    def __init__(self):
        self.files = src_files()
        self.texts = {p: p.read_text(encoding="utf-8") for p in self.files}
        self.components = []
        self.by_file = {}
        self.gaps = []
        self._control_gaps = set()
        self.reach = {}
        self.encodings = []
        self.sites = []

    # — inventory ——————————————————————————————————————————————————————————
    def inventory(self):
        for p in self.files:
            text = self.texts[p]
            for name, line, body in split_components(text):
                tokens = class_tokens(body)
                lits = attr_literals(body) | {n for n in text_nodes(body)}
                comp = {
                    "name": name, "file": p, "line": line, "body": body,
                    "tokens": tokens, "lits": lits, "datas": data_k(body),
                    "kind": classify(body),
                }
                self.components.append(comp)
                self.by_file.setdefault(p, []).append(comp)
        # Utility filter.
        file_count = {}
        for c in self.components:
            for t in c["tokens"] | c["lits"] | c["datas"]:
                file_count.setdefault(t, set()).add(str(c["file"]))
        self.utility = {t for t, fs in file_count.items() if len(fs) > UTILITY_MAX}
        self.all_tokens = {t for c in self.components for t in c["tokens"]} - self.utility

        tsx_set = set(self.files)
        self.imports = {p: {t for t in imports_of(t, p) if t in tsx_set} for p, t in self.texts.items()}
        self.shell_files = self._shell()

    def _closure(self, start):
        seen, stack = {start}, [start]
        while stack:
            for dep in self.imports[stack.pop()]:
                if dep not in seen:
                    seen.add(dep)
                    stack.append(dep)
        return seen

    def _shell(self):
        """App.tsx and everything it imports except page files (App imports all of them)."""
        shell, stack = {SRC / "App.tsx"}, [SRC / "App.tsx"]
        while stack:
            for dep in self.imports[stack.pop()]:
                if dep not in shell and dep.parent != SRC / "pages":
                    shell.add(dep)
                    stack.append(dep)
        return shell

    # — harness ————————————————————————————————————————————————————————————
    def harness(self):
        cfg = CONFIG_TS.read_text(encoding="utf-8")
        self.projects = parse_projects(cfg)
        self.by_name = {p["name"]: p for p in self.projects}
        self.default_base = parse_default_base_url(cfg)
        self.consts = topology_profiles()
        self.started = sorted(set(parse_webservers(cfg)))
        self.accepted = accepted_auth_modes()
        self.unstarted = sorted(self.accepted - set(self.started))

    # — specs ——————————————————————————————————————————————————————————————
    def specs(self):
        self.leg_specs = []          # one entry per journeys/*.spec.ts
        self.lib_specs = []
        for spec in sorted(JOURNEYS.glob("*.spec.ts")):
            raw = spec.read_text(encoding="utf-8")
            text = strip_noise(raw)
            funcs = module_func_bodies(text)
            legs = parse_legs(text, funcs)
            claimed = spec_projects(spec.name, self.projects)
            profiles = spec_profiles(text, self.by_name, self.consts, claimed, self.default_base)
            routes = spec_routes(text)
            self.leg_specs.append({
                "name": spec.name, "path": spec, "text": text, "legs": legs,
                "projects": claimed, "profiles": profiles, "routes": routes,
                "file_skip": re.search(r"^test\.skip\(", text, re.M) is not None,
            })
        # Mechanical fix 2: e2e/lib/*.ts is evidence too. Its assertions are made by
        # whichever legs import its helpers, so they are attributed to the shell.
        for lib in sorted(E2E_LIB.glob("*.ts")):
            if lib.name in ("coverage.py", "test_coverage.py", "topology.ts"):
                continue
            raw = lib.read_text(encoding="utf-8")
            text = strip_noise(raw)
            funcs = module_func_bodies(text)
            ctx = _ctx()
            ctx["funcs"].update(dict(funcs))
            recs = []
            for _, body in funcs:
                # No splicing here: every function's own body is parsed in turn, and
                # splicing on top of that repeated each helper's records once per caller.
                recs.extend(parse_records(body, (), ctx))
            self.lib_specs.append({
                "name": lib.name, "path": lib, "text": text,
                "funcs": funcs, "recs": recs,
            })

    # — per-leg grading ——————————————————————————————————————————————————————
    def mounted(self, spec, routes):
        mounted = set()
        for stem in routes:
            page = SRC / "pages" / f"{stem}.tsx"
            if page.exists():
                mounted |= self._closure(page)
        mounted |= self.shell_files
        return mounted

    def leg_routes(self, spec, leg):
        routes = spec_routes(leg["text"])
        if not routes:
            routes = spec["routes"]
        return routes

    def gap(self, axis, title, evidence, note=""):
        self.gaps.append({"axis": axis, "title": title, "evidence": evidence, "note": note})

    # — axis 1 ——————————————————————————————————————————————————————————————
    def grade_reachability(self):
        pages = sorted({p for p in ROUTE_PAGES.values()} | set(MACHINE_RESERVED_PAGES.values()) |
                       {"Logs", "TerminalPage", "MachineDetail", "CreateMachine"})
        self.pages = pages
        per_profile = {p: set() for p in self.started}
        for spec in self.leg_specs:
            live = [lg for lg in spec["legs"] if not lg["skip_gated"]]
            if not live:
                continue
            routes = set(spec["routes"])
            for prof in spec["profiles"]:
                if prof in per_profile:
                    per_profile[prof] |= routes
        self.profile_pages = per_profile
        # Gaps: unstarted profiles, and profiles that mount only part of the tree.
        if self.unstarted:
            self.gap(
                "reachability",
                "profiles `e2e/server.sh` accepts that no webServer entry starts: "
                + ", ".join(f"`{m}`" for m in self.unstarted),
                f"e2e/server.sh (the accepted set) vs e2e/playwright.config.ts's {len(self.started)} "
                f"webServer entries ({', '.join(self.started)})",
                "A component whose rendering depends on one of these modes is graded as covered "
                "while no leg can ever mount it.",
            )
        for prof, mounted_pages in sorted(per_profile.items()):
            missing = sorted(set(pages) - mounted_pages)
            if missing:
                self.gap(
                    "reachability",
                    f"the `{prof}` profile mounts {len(mounted_pages)} of {len(pages)} pages",
                    "e2e/journeys/*.spec.ts (non-skip-gated legs only) × e2e/playwright.config.ts",
                    "never rendered on this profile: " + ", ".join(missing),
                )
        # Skip-gated files: their legs are not coverage.
        for spec in self.leg_specs:
            if spec["legs"] and all(lg["skip_gated"] for lg in spec["legs"]):
                self.gap(
                    "reachability",
                    f"`{spec['name']}` is skip-gated end to end — none of its {len(spec['legs'])} legs "
                    "counts as coverage",
                    f"e2e/journeys/{spec['name']} (file-level or per-leg `test.skip`)",
                    "The run prints a skip; a green absence is not an assertion.",
                )
            elif any(lg["skip_gated"] for lg in spec["legs"]):
                n = sum(1 for lg in spec["legs"] if lg["skip_gated"])
                self.reach.setdefault("partial", []).append(
                    f"`{spec['name']}`: {n} of {len(spec['legs'])} legs skip-gated"
                )

    # — axis 2 ——————————————————————————————————————————————————————————————
    def grade_interaction(self):
        files_texts = [(p, self.texts[p]) for p in self.files]
        self.vitest = {}
        for c in self.components:
            sib = c["file"].parent / (c["file"].stem + ".test.tsx")
            if sib.exists():
                t = sib.read_text(encoding="utf-8")
                if c["name"] in t or any(tok in t for tok in c["tokens"]):
                    self.vitest[(c["file"], c["name"])] = sib.name

        # Every leg, flattened, with the mounted set and the profiles it targets.
        legs = []
        for spec in self.leg_specs:
            for lg in spec["legs"]:
                routes = self.leg_routes(spec, lg)
                legs.append({
                    "spec": spec["name"], "title": lg["title"], "skip_gated": lg["skip_gated"],
                    "recs": lg["recs"], "profiles": spec["profiles"],
                    "mounted": self.mounted(spec, routes), "routes": routes,
                    "text": lg["text"],
                })
        # The lib legs (session.ts and friends) attach to every leg that imports them.
        lib_recs = [r for ls in self.lib_specs for r in ls["recs"]]
        for lg in legs:
            spec_text = next(s["text"] for s in self.leg_specs if s["name"] == lg["spec"])
            if "../lib/session" in spec_text:
                lg["recs"] = lg["recs"] + lib_recs
        self.legs = legs

        for comp in self.components:
            key = (comp["file"], comp["name"])
            comp["vitest"] = key in self.vitest
            comp["sites"] = []
            own = (comp["tokens"] | comp["lits"]) - self.utility
            comp["controls"] = control_labels(comp["body"])
            interactive_body = bool(comp["controls"]) or bool(HANDLER_RE.search(comp["body"]))
            for cs in (call_sites(comp["name"], files_texts) if interactive_body else []):
                cs["verdict"] = "not driven"
                cs["verdicts"] = []
                cs["legs"] = []
                cs["owner"] = cs["file"]
                comp["sites"].append(cs)
            for ctrl in comp["controls"]:
                ctrl.update(verdict="not driven", legs=[], lines=[])
            # Every leg that can mount the component's file grades it.
            for lg in legs:
                if comp["file"] not in lg["mounted"]:
                    continue
                self._grade_leg_against(comp, lg, own)

        self._grade_gaps()

    def _targets(self, rec, tokens, lits):
        if rec.tokens & tokens:
            return True
        if rec.lits & lits:
            return True
        for a in rec.lits:
            for b in lits:
                if len(a) >= 4 and len(b) >= 4 and (a in b or b in a):
                    return True
        return any(r.split(":", 1)[1] in lits for r in rec.roles)

    def _consequence(self, comp, rec, own, before):
        """Classify one assertion that follows an action.

        A consequence is a locator in the component's body, the page URL, the toast region, or a
        request the component is known to make — and it is only a consequence if the leg has not
        already asserted the same (locator, matcher, expected) *before* the action. That last
        clause is `13-confirm-dialog.spec.ts:319-327`: the leg clicks Confirm on a Restart and
        then asserts the state label is the label it already had, which passes whether or not the
        pod restarted.
        """
        if rec.matcher is None:
            return None
        body = bool(rec.tokens & own) or bool(rec.lits & (comp["lits"] | comp["tokens"]))
        toast = bool({"toasts", "toast", "toast-msg"} & (rec.tokens | rec.lits))
        url = (
            rec.matcher in URL_ASSERTIONS
            or "page.url()" in rec.text
            or any(s.startswith("/") or s.startswith("http") for s in rec.lits)
        )
        request = bool(rec.path) and rec.method not in (None, "get", "head")
        vacuous = self._vacuous(rec, before)
        absence = rec.negated or rec.matcher == "toBeHidden" or (
            rec.matcher == "toHaveCount" and rec.expected.strip() in ("0", "0 ", "")
        )
        gate = rec.matcher in GATE_MATCHERS and not (body or url or toast or request)
        return {
            "matcher": rec.matcher, "body": body, "toast": toast, "url": url,
            "request": request, "vacuous": vacuous, "absence": absence, "gate": gate,
            "line": rec.line,
        }

    def _vacuous(self, rec, seen_before):
        """The 13-confirm-dialog rule, stated as a signature equality."""
        sig = (frozenset(rec.tokens), rec.matcher, rec.expected)
        return any((frozenset(r.tokens), r.matcher, r.expected) == sig for r in seen_before if r.matcher)

    def _write_signal(self, comp, cs, rec):
        """A mutation this leg performs on behalf of this call site.

        Two shapes: a mutating request the leg issues, or a click on the call site's *submit*
        affordance — the component's own confirm control (ConfirmDialog's `.dialog-actions`
        buttons), or the region's danger/submit button when the guard's submitter is the caller
        (Machines' `.teardown-panel .btn-danger`, NamespaceGrantPanel's `Revoke …`).
        """
        if rec.method in ("post", "put", "patch", "delete"):
            return True
        if not ("click" in rec.text or "press" in rec.text or "Enter" in rec.text):
            return False
        confirm_tokens = {"dialog-actions", "btn-danger", "btn-primary"}
        region_keys = {label_key(s) for s in cs["region_lits"]} - {None}
        site_keys = {label_key(s) for s in cs["distinct"]} - {None}
        action_keys = {label_key(s) for s in rec.lits} - {None}
        action_keys |= {r.split(":", 1)[1].lower() for r in rec.roles if r.startswith("button:")}
        if rec.tokens & confirm_tokens and (region_keys | site_keys):
            return True
        return bool(action_keys & (region_keys | site_keys))

    def _grade_leg_against(self, comp, lg, own):
        actions = [r for r in lg["recs"] if r.kind == "action"]
        asserts = [r for r in lg["recs"] if r.kind == "assert"]
        if lg["skip_gated"]:
            return
        for cs in comp["sites"]:
            if cs["file"] not in lg["mounted"]:
                continue
            site_tokens = (cs["tokens"] | own) - self.utility
            site_lits = cs["distinct"] | (cs["lits"] & comp["lits"])
            region_tokens = (set(cs["region_tokens"]) | own) - self.utility
            # A guard whose word arrives as a *variable* (`getByPlaceholder(first.name)`)
            # carries no literal for a token match to find. Its component renders
            # `placeholder={word}`, so a fill into a placeholder is a fill into the guard.
            placeholder_guard = "placeholder=" in comp["body"]

            def _hits(r):
                if self._targets(r, site_tokens, site_lits):
                    return True
                if self._targets(r, region_tokens, cs["region_lits"]):
                    return True
                return placeholder_guard and "placeholder" in (r.markers | {x.lower() for x in r.tokens})

            hits = [(i, r) for i, r in enumerate(actions) if _hits(r)]
            if not hits:
                continue
            cs["legs"].append(lg["spec"])
            first = actions[hits[0][0]]
            later = [r for r in asserts if r.idx > first.idx]
            before = [r for r in asserts if r.idx < first.idx]
            cons = [c for c in (self._consequence(comp, r, own, before) for r in later) if c]
            real = [c for c in cons if not c["vacuous"] and not c["absence"] and not c["gate"]]
            writes = [r for r in actions if r.idx >= first.idx and self._write_signal(comp, cs, r)]
            mutating = any(ct["mutating"] for ct in comp["controls"])
            if real and (writes or not mutating):
                verdict = "driven"
            elif real:
                verdict = "acted, write never submitted"
            elif writes:
                verdict = "no consequence observed"
            else:
                verdict = "gate-only"
            cs["verdicts"].append((lg["spec"], verdict))
            rank = {"driven": 0, "acted, write never submitted": 1,
                    "no consequence observed": 2, "gate-only": 3}
            if rank[verdict] < rank.get(cs["verdict"], 9) or cs["verdict"] == "not driven":
                cs["verdict"] = verdict
        # Per control: the same question one button at a time.
        for ctrl in comp["controls"]:
            keys = {ctrl["key"]}
            def _hits(r):
                if keys & ({label_key(x) for x in r.lits} - {None}):
                    return True
                if keys & {x.split(":", 1)[1].lower() for x in r.roles if x.startswith("button:")}:
                    return True
                if keys & {label_key(x) for x in r.tokens}:
                    return True
                if ctrl.get("submit") and "submit" in r.text:
                    return True
                # A navigation link's label comes from `routes.ts`, not from the markup, so a
                # label match alone cannot say *which* nav was clicked: 12's Enter on a palette
                # entry labelled "Machines" would drive the sidebar's link. The click has to be
                # inside the component too.
                if ctrl.get("nav"):
                    return bool(set(r.tokens) & own)
                return False

            hits = [(i, r) for i, r in enumerate(actions) if _hits(r)]
            if not hits:
                continue
            i, last = hits[-1]
            ctrl["legs"].append(lg["spec"])
            ctrl["lines"].append((lg["spec"], last.line))
            submit = [
                r for r in actions
                if r.idx > last.idx and (set(r.tokens) & SUBMIT_TOKENS)
                and ("click" in r.text or "press" in r.text)
            ]
            anchor = submit[-1] if submit else last
            later = [r for r in asserts if r.idx > anchor.idx]
            before = [r for r in asserts if r.idx < anchor.idx]
            cons = [c for c in (self._consequence(comp, r, own, before) for r in later) if c]
            real = [c for c in cons if not c["vacuous"] and not c["absence"] and not c["gate"]]
            if real:
                ctrl["verdict"] = "driven"
            elif any(r.method in ("post", "put", "patch", "delete") for r in actions[i:]):
                ctrl["verdict"] = "no consequence observed"
            else:
                ctrl["verdict"] = "clicked, no consequence observed"

    def _absence_only(self, comp):
        """How many assertions name this component, when every one of them is an absence.

        An assertion counts as naming the component when it targets one of the component's
        own (non-utility) class tokens, literals or role names. It counts as an absence when
        it is negated, asserts `toBeHidden`, or counts zero — the shape 08's
        `.toasts[role="status"]` and 13's `.toasts .toast-msg` take.
        """
        own = (comp["tokens"] | comp["lits"]) - self.utility
        hits = []
        for lg in self.legs:
            if comp["file"] not in lg["mounted"]:
                continue
            for r in lg["recs"]:
                if r.matcher is None or not self._targets(r, own, comp["lits"]):
                    continue
                absence = r.negated or r.matcher == "toBeHidden" or (
                    r.matcher == "toHaveCount" and r.expected.strip() in ("0", "0 ", "")
                )
                hits.append(absence)
        if hits and not any(hits):
            return 0
        return len(hits) if hits and all(hits) else 0

    def _grade_gaps(self):
        for comp in self.components:
            key = (comp["file"], comp["name"])
            mutating = comp["kind"] in ("both", "interactive")
            rel = comp["file"].relative_to(ROOT)
            driven = [cs for cs in comp["sites"] if cs["verdict"] == "driven"]
            gate = [cs for cs in comp["sites"] if cs["verdict"] == "gate-only"]
            nocons = [cs for cs in comp["sites"] if cs["verdict"] in ("no consequence observed", "acted, write never submitted")]
            nodrive = [cs for cs in comp["sites"] if cs["verdict"] == "not driven"]
            if not mutating:
                continue
            for cs in gate:
                where = cs["file"].relative_to(ROOT)
                self.gap(
                    "interaction",
                    f"`{comp['name']}`'s call site at `{where}:{cs['line']}` is gate-only — the guard "
                    "is exercised, the write is never submitted",
                    f"{where}:{cs['line']}",
                    "legs: " + (", ".join(sorted(set(cs["legs"]))) or "none"),
                )
            for cs in nocons:
                where = cs["file"].relative_to(ROOT)
                self.gap(
                    "interaction",
                    f"`{comp['name']}`'s call site at `{where}:{cs['line']}` writes but no assertion "
                    "observes a consequence",
                    f"{where}:{cs['line']}",
                    "legs: " + (", ".join(sorted(set(cs["legs"]))) or "none"),
                )
            # Navigation: a shell that renders links no leg clicks is reached by URL alone.
            nav_links = len(re.findall(r"<(?:NavLink|Link)\b", comp["body"])) if "<nav" in comp["body"] else 0
            if nav_links:
                driven_navs = [c for c in comp["controls"] if c["nav"] and c["verdict"] == "driven"]
                if not driven_navs:
                    labels = sorted({
                        c["label"] for c in comp["controls"]
                        if c["nav"] and c["label"] and len(c["label"]) <= 24 and not any(ch in c["label"] for ch in "{}<>")
                    })
                    self.gap(
                        "interaction",
                        f"`{comp['name']}` renders {nav_links} navigation link(s)"
                        + (f" ({', '.join(labels)})" if labels else "")
                        + " and no leg clicks one",
                        f"{rel}:{comp['line']}",
                        "Every leg reaches these destinations by `open(page, '/…')`; the links themselves — "
                        "the `to=` the router is driven through — are never exercised.",
                    )
            # "Asserted only as absent": the component is named by a spec, and every
            # assertion about it says it is not there. `.toasts` is asserted with
            # `toHaveCount(0)` in 08 and 13 and with content nowhere.
            absent = self._absence_only(comp)
            if absent:
                self.gap(
                    "content",
                    f"`{comp['name']}` is asserted only as absent — {absent} assertion(s), all of them "
                    "counting zero or asserting hidden; nothing renders it",
                    f"{rel}:{comp['line']}",
                )
            # Per control. Only the mutating ones are reported: a component whose only
            # controls are view toggles has no write to leave untested.
            for ctrl in comp["controls"]:
                if not ctrl["mutating"]:
                    continue
                dedupe = (str(rel), ctrl["key"])
                if dedupe in self._control_gaps:
                    continue
                self._control_gaps.add(dedupe)
                where = ", ".join(f"{s}:{ln}" for s, ln in sorted(set(ctrl["lines"])))
                if ctrl["verdict"] == "not driven":
                    self.gap(
                        "interaction",
                        f"`{comp['name']}` renders the control “{ctrl['label']}” and no leg acts on it",
                        f"{rel}:{comp['line']}",
                    )
                elif ctrl["verdict"] != "driven":
                    self.gap(
                        "interaction",
                        f"`{comp['name']}`'s “{ctrl['label']}” is exercised but nothing observes a"
                        " consequence — every later assertion repeats one the leg made before it",
                        f"{rel}:{comp['line']}",
                        f"clicked in: {where}",
                    )

    # — axis 3 ——————————————————————————————————————————————————————————————
    def grade_content(self):
        spec_texts = [s["text"] for s in self.leg_specs] + [s["text"] for s in self.lib_specs]
        for comp in self.components:
            body = comp["body"]
            class_text = "\n".join(class_exprs(body))
            found = []
            for label, pat, kind in ENCODINGS:
                hits = re.findall(pat, class_text if kind == "class" else body)
                if not hits:
                    continue
                names = set()
                for h in hits:
                    if isinstance(h, tuple):
                        names.update(x for x in h if x)
                    else:
                        names.add(h)
                for name in sorted(names):
                    observed = encoding_observed(kind, name, spec_texts)
                    surrogate = None
                    if kind == "class":
                        surrogate = "title" if "title=" in body else (".txt" if '"txt"' in body or "txt" in comp["tokens"] else None)
                    found.append({"encoding": label, "name": name, "kind": kind,
                                  "observed": observed, "surrogate": surrogate})
            comp["encodings"] = found
            self.encodings.append((comp, found))
            for enc in found:
                if enc["observed"]:
                    continue
                note = ""
                if enc["kind"] == "class" and enc["surrogate"]:
                    note = (
                        f"The encoding is CSS-only (the glyph and the tint live in "
                        f"`.{enc['name']}-* {{ … }}`); the value is reachable through the accessible "
                        f"surrogate `{enc['surrogate']}`, which is what e2e asserts — the class itself "
                        "is never checked, so a tone that renders the wrong colour passes."
                    )
                elif enc["kind"] != "attribute":
                    note = "The element's presence is asserted; the value it encodes is not."
                self.gap(
                    "content",
                    f"`{comp['name']}` renders {enc['encoding']} `{enc['name']}` and no spec asserts its value",
                    f"web/src/{comp['file'].relative_to(SRC)}:{comp['line']}",
                    note,
                )

    # — branches ————————————————————————————————————————————————————————————
    def grade_branches(self):
        spec_texts = [s["text"] for s in self.leg_specs] + [s["text"] for s in self.lib_specs]
        joined = "\n".join(spec_texts)
        member_subjects = re.findall(r"\b(readOnly|member|manager)\b", joined)
        for comp in self.components:
            for kind, pred, span in branches(comp["body"]):
                lits = {s for s in _span_literals(span) if len(s) >= 4}
                tokens = class_tokens(span) - self.utility
                rel = comp["file"].relative_to(ROOT)
                if kind == "subject":
                    leg_subjects = set()
                    for lg in self.legs:
                        if comp["file"] not in lg["mounted"]:
                            continue
                        if re.search(r"\b(?:open|logIn|logInViaApi)\(page,[^)]*,\s*(?:readOnly|member|manager)", lg["text"]):
                            leg_subjects.add(lg["spec"])
                    if not leg_subjects:
                        self.gap(
                            "reachability",
                            f"`{comp['name']}`'s read-only arm (`{short_pred(pred)}`) is rendered by no leg",
                            f"{rel}:{comp['line']}",
                            "Only the privileged subject's arms are driven; the branch a member sees is not.",
                        )
                    continue
                rendered = any(
                    (lit and lit in joined) or (tok and re.search(r"\." + re.escape(tok) + r"(?![\w])", joined))
                    for lit in lits for tok in [None]
                ) or any(re.search(r"\." + re.escape(t) + r"(?![\w])", joined) for t in tokens)
                if kind == "collection":
                    if not lits and not tokens:
                        # A bare list arm carries no fingerprint of its own — its rows are
                        # the evidence, and the rows are asserted. Nothing to grade.
                        continue
                    gm = COLLECTION_GUARD_RE.search(pred)
                    cap = fixture_capacity(gm.group(1)) if gm else None
                    reachable = satisfies(gm.group(2), int(gm.group(3)), cap) if gm else True
                    if reachable and rendered:
                        continue  # the fixtures hold the collection and the arm's copy is asserted
                    note = ""
                    if not reachable and gm:
                        note = (
                            f"e2e/fixtures/kube.json cannot satisfy `{gm.group(1)}.length "
                            f"{gm.group(2)} {gm.group(3)}` (capacity {cap}) — the arm has never rendered"
                        )
                    elif not rendered:
                        note = "the arm's own copy is asserted nowhere in e2e/journeys or e2e/lib"
                    self.gap(
                        "collection-guard",
                        f"`{comp['name']}` renders an arm no leg reaches (`{short_pred(pred)}`)",
                        f"{rel}:{comp['line']}",
                        note,
                    )
                    continue
                if kind == "status":
                    # A status arm renders only when something *produces* the status. A leg
                    # can force one (route the read, fulfil an outage) or assert the copy the
                    # arm is the only source of; asserting a class the arm shares with the
                    # shell's markup proves nothing.
                    if not re.search(r"error|failed|fail\b|degraded|unavailable|offline", pred):
                        continue
                    # Normalised both sides: a template literal that wraps across two source
                    # lines is one string, and the spec that asserts it may break it too.
                    flat = " ".join(joined.split())
                    distinctive = [
                        lit for lit in lits
                        if len(lit) >= 12 and " ".join(lit.split()) in flat
                    ]
                    if not lits or not [lit for lit in lits if len(lit) >= 12]:
                        continue  # undecidable: the arm renders no copy of its own
                    forced = bool(distinctive) or any(
                        "page.route(" in s["text"] and re.search(r"\bme\b|/me", s["text"])
                        for s in self.leg_specs
                    )
                    shown = short_pred(pred)
                    if not forced and shown:
                        key = ("status", str(rel), shown)
                        if key in self._control_gaps:
                            continue
                        self._control_gaps.add(key)
                        self.gap(
                            "reachability",
                            f"`{comp['name']}`'s failure arm (`{short_pred(pred)}`) is never forced by a leg",
                            f"{rel}:{comp['line']}",
                            "No leg routes the read that produces the failure and no spec names the copy "
                            "the arm is the only source of, so the branch has never rendered.",
                        )

    def build(self):
        self.inventory()
        self.harness()
        self.specs()
        self.grade_reachability()
        self.grade_interaction()
        self.grade_content()
        self.grade_branches()
        # Deterministic gap order: axis, then evidence path, then title.
        self.gaps.sort(key=lambda g: (g["axis"], g["evidence"], g["title"]))
        return self

# ── entry ────────────────────────────────────────────────────────────────────

# ── rendering ────────────────────────────────────────────────────────────────

VERDICT_ORDER = ("driven", "acted, write never submitted", "no consequence observed", "gate-only", "not driven")

def worst(verdicts):
    seen = [v for _, v in verdicts]
    if not seen:
        return "not driven"
    for v in VERDICT_ORDER:
        if v in seen:
            return v
    return "not driven"

def render(g):
    lines = []
    w = lines.append
    rows = sorted(g.components, key=lambda c: (str(c["file"]), c["line"]))
    w("# COVERAGE — what e2e *drives*, per component, per call site, per profile")
    w("")
    w("<!-- Generated by `e2e/lib/coverage.py`. Do not edit: regenerate with")
    w("     `python3 e2e/lib/coverage.py` and check with `python3 e2e/lib/coverage.py --check`. -->")
    w("")
    w("The previous version of this file graded **selector presence** and reported 47 components")
    w("found, 47 asserted, 0 asserted by nothing on the tree that shipped F144's defect — an")
    w("anonymous browser got raw JSON at `/` and no line of this file said so. What it grades")
    w("now, and what each axis can still miss, is below.")
    w("")
    w("## Method")
    w("")
    w("**Axis 1 — reachability.** Each spec is resolved to the harness profile(s) it runs against:")
    w("`e2e/playwright.config.ts`'s projects (`testMatch`/`testIgnore`/`baseURL`) claim a file, the")
    w("file's own absolute operands (`OFF_BASE_URL`, `OIDC_BASE_URL`) add a profile, and a")
    w("*relative* navigation resolves against the claiming project's `baseURL` — a file that only")
    w("ever navigates absolutely is not credited with the project's profile. A component is")
    w("reachable in a profile when a leg targeting it mounts the component and the leg is not")
    w("skip-gated. What this axis cannot answer is whether the login surface *renders* on a")
    w("profile: that is an observation, not an inference, and")
    w("`e2e/journeys/00-reachability-probe.spec.ts` makes it — per started profile it records the")
    w("navigation's status, content type and the `.login-card`/`aside.sidebar` counts, and")
    w("`python3 e2e/lib/coverage.py --reach` prints the matrix. Reverting F144's `isShellRow`")
    w("turns that leg red on the profile that regressed.")
    w("")
    w("**Axis 2 — interaction, per call site.** Specs parse into ordered action and assertion")
    w("records; a locator built in one statement and clicked in the next is resolved through a")
    w("variable table, and a module-scope helper's body is spliced where it is called. A component")
    w("is **driven** when an action targets its body (or a call site's own props, or the region")
    w("that wraps the call site) **and a later assertion observes a consequence** — a locator in")
    w("the body, the URL, `.toasts`, or a request it makes. An assertion repeating a")
    w("(locator, matcher, expected) triple the leg already made *before* the action is not a")
    w("consequence. Controls are graded one at a time, because a page rendering four mutating")
    w("buttons through one dialog is not four tests.")
    w("")
    w("**Axis 3 — content.** A visual component's encoded attribute — `aria-valuenow`, a")
    w("`dot-*`/`lv-*`/`chip-*` tone class, a path `d`, an inline width — is looked for and graded")
    w("against the assertions that exist (`toHaveAttribute`, `getAttribute`, `toHaveClass`,")
    w("`toHaveCSS`). Where the encoding is CSS-only the row names the accessible attribute e2e")
    w("can reach instead and says the class itself is unchecked.")
    w("")
    w("**Two mechanical fixes**, both of which hid evidence: quoted-string selectors (`aside.sidebar`,")
    w("`table.table`, `button.btn`, `svg.spark`) are now read as selectors — WP90's guard read")
    w("them as member access — and `e2e/lib/*.ts` is scanned, so `session.ts`'s")
    w("`expect(page.locator('aside.sidebar')).toBeVisible()` counts as the shell evidence it always")
    w("was. Skip-blindness is gone: a `test.skip`ped leg is a reported gap.")
    w("")
    n = len(rows)
    sites = [cs for c in rows for cs in c["sites"]]
    controls = [(c, ct) for c in rows for ct in c["controls"] if ct["mutating"]]
    encs = [(c, e) for c, found in g.encodings for e in found]
    legs = g.legs
    w("## Headline")
    w("")
    w("| Measure | Count |")
    w("|---|---|")
    w(f"| components found | {n} |")
    w(f"| interactive (incl. both) | {sum(1 for c in rows if c['kind'] in ('both', 'interactive'))} |")
    w(f"| legs parsed | {len(legs)} ({sum(1 for l in legs if l['skip_gated'])} skip-gated) |")
    w(f"| harness profiles started | {len(g.started)} of {len(g.accepted)} ({', '.join(g.started)}) |")
    w(f"| call sites graded | {len(sites)} |")
    w(f"|   … driven to a consequence | {sum(1 for cs in sites if cs['verdict'] == 'driven')} |")
    w(f"|   … gate-only | {sum(1 for cs in sites if cs['verdict'] == 'gate-only')} |")
    w(f"|   … written, no consequence | {sum(1 for cs in sites if 'consequence' in cs['verdict'])} |")
    w(f"| mutating controls | {len(controls)} |")
    w(f"|   … driven | {sum(1 for _, ct in controls if ct['verdict'] == 'driven')} |")
    w(f"|   … never clicked | {sum(1 for _, ct in controls if ct['verdict'] == 'not driven')} |")
    w(f"|   … clicked, no consequence | {sum(1 for _, ct in controls if 'consequence' in ct['verdict'])} |")
    w(f"| content encodings | {len(encs)} ({sum(1 for _, e in encs if e['observed'])} asserted) |")
    w(f"| **gaps reported** | **{len(g.gaps)}** |")
    w("")
    w("## The matrix")
    w("")
    w("| Component | File | Kind | Reachable in | Sites | Controls | Content | Vitest |")
    w("|---|---|---|---|---|---|---|---|")
    for c in rows:
        rel = c["file"].relative_to(ROOT)
        profiles = sorted({
            prof for spec in g.leg_specs
            if not all(l["skip_gated"] for l in spec["legs"])
            for prof in spec["profiles"]
            if c["file"] in g.mounted(spec, spec["routes"])
        })
        prof = ", ".join(profiles) if profiles else "—"
        site_v = worst([(None, cs["verdict"]) for cs in c["sites"]]) if c["sites"] else "—"
        mut = [ct for ct in c["controls"] if ct["mutating"]]
        ctrl_v = worst([(None, ct["verdict"]) for ct in mut]) if mut else "—"
        enc = c.get("encodings") or []
        content = "—" if not enc else (
            "asserted" if all(e["observed"] for e in enc) else
            "unasserted" if not any(e["observed"] for e in enc) else "partial")
        w(f"| {c['name']} | `{rel}` | {c['kind']} | {prof} | {site_v} | {ctrl_v} | {content} | "
          f"{'yes' if c.get('vitest') else 'no'} |")
    w("")
    w("## Axis 2 — call sites")
    w("")
    w("Per call site, not per component: the four `TypeToConfirm` call sites and the two")
    w("`ConfirmDialog` ones do not get the same treatment, and the difference is the finding.")
    w("")
    w("| Component | Call site | Verdict | Legs |")
    w("|---|---|---|---|")
    for c in rows:
        for cs in sorted(c["sites"], key=lambda x: (str(x["file"]), x["line"])):
            where = f"`{cs['file'].relative_to(ROOT)}:{cs['line']}`"
            legs_s = ", ".join(sorted({sp for sp, _ in cs["verdicts"]})) or "—"
            w(f"| {c['name']} | {where} | {cs['verdict']} | {legs_s} |")
    w("")
    w("## Axis 2 — controls")
    w("")
    w("The mutating and navigational controls a component renders, and whether a leg drives one to")
    w("a consequence.")
    w("")
    w("| Component | Control | Kind | Verdict | Clicked in |")
    w("|---|---|---|---|---|")
    for c in rows:
        for ct in c["controls"]:
            if not ct["mutating"] and not ct["nav"]:
                continue
            where = ", ".join(f"`{sp}:{ln}`" for sp, ln in sorted(set(ct["lines"]))) or "—"
            kind = "nav" if ct["nav"] else ("yes" if ct["mutating"] else "no")
            w(f"| {c['name']} | “{ct['label']}” | {kind} | {ct['verdict']} | {where} |")
    w("")
    w("## Axis 3 — content encodings")
    w("")
    w("| Component | Encoding | Value | Asserted | Note |")
    w("|---|---|---|---|---|")
    for c, e in encs:
        note = e["surrogate"] or ("CSS-only; no accessible attribute stands in for it"
                                  if e["kind"] == "class" else "")
        w(f"| {c['name']} | {e['encoding']} | `{e['name']}` | {'yes' if e['observed'] else 'NO'} | {note} |")
    w("")
    w("## Axis 1 — profiles")
    w("")
    w(f"`e2e/server.sh` accepts {', '.join(sorted(g.accepted))}; `playwright.config.ts` starts")
    w(f"{len(g.started)}: {', '.join(g.started)}. Unstarted: {', '.join(g.unstarted) or 'none'}.")
    w("")
    w("| Profile | Pages a non-skip-gated leg mounts |")
    w("|---|---|")
    for prof in sorted(g.profile_pages):
        mounted = sorted(g.profile_pages[prof])
        w(f"| `{prof}` | {len(mounted)} of {len(g.pages)}"
          + (f": {', '.join(mounted)}" if mounted else "") + " |")
    w("")
    w("Observed per-profile reachability (status, content type, `.login-card`, `aside.sidebar`) is")
    w("not in this file: it is per-run state. `python3 e2e/lib/coverage.py --reach` prints it.")
    w("")
    w("## Gaps")
    w("")
    w(f"{len(g.gaps)} open. Each names its evidence; none is a prediction.")
    w("")
    for i, gap in enumerate(g.gaps, 1):
        w(f"**G{i} — [{gap['axis']}] {gap['title']}**")
        w("")
        w(f"  Evidence: `{gap['evidence']}`")
        if gap["note"]:
            w(f"  {gap['note']}")
        w("")
    return "\n".join(lines) + "\n"

def main():
    args = sys.argv[1:]
    g = Grader().build()
    if "--reach" in args:
        return reach_report(g)
    if "--gaps" in args:
        for i, gap in enumerate(g.gaps, 1):
            print(f"G{i} [{gap['axis']}] {gap['title']}")
            print(f"     evidence: {gap['evidence']}")
            if gap["note"]:
                print(f"     note: {gap['note']}")
        print(f"\n{len(g.gaps)} gaps.")
        return 0
    text = render(g)
    if "--check" in args:
        if OUT.exists() and OUT.read_text(encoding="utf-8") == text:
            print(f"coverage-check: e2e/COVERAGE.md is current ({len(g.components)} components, "
                  f"{len(g.gaps)} gaps).")
            return 0
        print("coverage-check: e2e/COVERAGE.md is STALE — regenerate with\n"
              "    python3 e2e/lib/coverage.py")
        return 1
    OUT.write_text(text, encoding="utf-8")
    print(f"coverage: wrote {OUT.relative_to(ROOT)} — {len(g.components)} components, {len(g.gaps)} gaps.")
    return 0

def reach_report(g):
    """The observed reachability matrix — `e2e/journeys/00-reachability-probe.spec.ts`'s record."""
    print("# REACH — observed, per profile (e2e/test-results/reachability.json)")
    print()
    print(f"harness starts {len(g.started)} of the {len(g.accepted)} profiles e2e/server.sh accepts: "
          f"{', '.join(g.started)}; unstarted: {', '.join(g.unstarted) or 'none'}")
    print()
    if not PROBE_ARTIFACT.exists():
        print("probe not run — `make e2e` (or `npx playwright test journeys/00-reachability-probe.spec.ts`) "
              "writes the observation this mode prints. Nothing here is inferred from source.")
        return 0
    data = json.loads(PROBE_ARTIFACT.read_text(encoding="utf-8"))
    rows = data.get("rows", [])
    print("| profile | nav status | content type | .login-card | aside.sidebar | /me |")
    print("|---|---|---|---|---|---|")
    bad = []
    for r in rows:
        print(f"| `{r['profile']}` | {r['nav_status']} | `{r['nav_content_type']}` | {r['login_card']} | "
              f"{r['sidebar']} | {r['me_status']} |")
        if not r["html"] or r["login_card"] != 1:
            bad.append(r["profile"])
    missing = sorted(set(g.started) - {r["profile"] for r in rows})
    if missing:
        print(f"\nstarted but unprobed: {', '.join(missing)}")
    if bad:
        print("\nFAIL: the login surface is unreachable on " + ", ".join(f"`{p}`" for p in bad)
              + " — an anonymous navigation does not get the document (F144's shape).")
        return 1
    print("\nOK: every started profile hands an anonymous browser the login card, and the XHR half "
          "still answers 401.")
    return 0

if __name__ == "__main__":
    sys.exit(main())