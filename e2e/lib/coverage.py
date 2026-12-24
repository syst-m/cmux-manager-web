#!/usr/bin/env python3
"""WP90 — the e2e coverage matrix generator.

Reads every non-test ``.tsx`` under ``web/src``, extracts its top-level React
components (exported or not — ``Sidebar``/``Topbar``/``Tabbar`` in ``App.tsx``
are components like any other), classifies each one, cross-references
``e2e/journeys/*.spec.ts`` for assertions that touch it, and writes
``e2e/COVERAGE.md``. Deterministic: the same tree always produces the same
bytes. Run with ``--check`` to fail when the committed ``COVERAGE.md`` is stale.

Method
------
There is no ``data-testid`` anywhere in ``web/src`` — the specs select through
CSS class names and accessible names — so the cross-reference runs on three
evidence kinds per component:

1. **class tokens** taken from ``className`` attributes in the component's
   body (template-literal holes collapse to their prefix: ``dot-${ui}``
   contributes ``dot``), matched in a spec as ``.token`` selectors;
2. **attribute literals** — ``aria-label`` / ``placeholder`` / ``title``
   values — matched against the string literals a spec passes to
   ``getByLabel``/``getByRole``/``getByPlaceholder`` and friends;
3. **JSX text nodes** of four or more characters, matched against spec string
   literals (``toContainText``/``getByText`` style).

A match is attributed only to components that the spec's journey could render:
the mounted set of a spec is the page(s) its ``open(page, '/…')``/``goto``
calls name, plus the shell (App.tsx and the components it imports, which every
journey mounts). Within a mounted file, an evidence hit marks the component
whose top-level body contains that occurrence — so ``.error-panel`` asserted
on the login screen marks ``Login``, and the same token asserted on the logs
page marks ``ErrorPanel``.

Kind classification is mechanical: a component is *interactive* if its body
carries an event handler, a form control or a link; *data-presenting* if its
body interpolates values, reads a store or the API, or holds imperative
session state (the xterm surface). Both axes can hold at once.

Vitest cross-reference: a component is covered by Vitest when a sibling
``*.test.tsx`` exists beside its file and names it (or one of its file's
evidence tokens). A component with no e2e match and a sibling test is
*asserted by Vitest only*; without the sibling it is asserted by nothing.
"""

import html
import os
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SRC = ROOT / "web" / "src"
JOURNEYS = ROOT / "e2e" / "journeys"
OUT = ROOT / "e2e" / "COVERAGE.md"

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

# ── spec side ────────────────────────────────────────────────────────────────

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
#
# This is the third copy of the set (internal/api/sessions.go's `reservedSegments`
# answers 422 for the same names, web/src/pages/CreateMachine.tsx's
# `RESERVED_SEGMENTS` catches them before the round trip). It has to be restated
# here because coverage.py reads no other language — but all three hold the same
# one value today, and a second reserved segment must be added in all three places.
#
# **Why the check is not optional:** without it `/machines/new` falls through to
# the MachineDetail fallback below, so the wizard never reports as journey-covered
# however much e2e work lands on it, *and* MachineDetail is credited for a leg it
# never hosted. Both errors are silent — coverage-check stays green — so the
# mapping is pinned by e2e/lib/test_coverage.py, not by the --check diff.
MACHINE_RESERVED_PAGES = {"new": "CreateMachine"}

def page_for_path(path):
    path = "/" + path.strip("/")
    segs = path.split("/")
    if segs[1] == "machines" and len(segs) > 2:
        # Deeper routes first, then the reserved-segment check, then the detail
        # fallback — the ranking web/src/App.tsx's router applies (`/machines/new`
        # is registered before `/machines/:name`, and `/machines/:name/logs` still
        # wins over the reserved id because it is the deeper match).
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
        # Keep interpolation holes as segments: `/machines/${id}` is a detail
        # page, but stripping the hole first would collapse it to `/machines`.
        # A leading hole (`${OIDC_BASE_URL}/login`) drops away with the base.
        segs = [s for s in raw.split("/") if s]
        while segs and segs[0].startswith("$"):
            segs = segs[1:]
        if segs[0] == "machines":
            rest = [s for s in segs[1:] if not s.startswith("$")]
            if not segs[1:]:
                pages.add("Machines")
            elif "logs" in rest:
                pages.add("Logs")
            elif "terminal" in rest:
                pages.add("TerminalPage")
            elif rest and rest[0] in MACHINE_RESERVED_PAGES:
                # F113: the same ranking page_for_path applies. `rest` is the
                # {id}-position-and-below with interpolation holes dropped, so
                # `rest[0]` is the reserved-or-machine-name slot — and an empty
                # `rest` (`/machines/${id}`) stays MachineDetail.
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

CLASS_SEL_RE_CACHE = {}

def spec_class_tokens(text):
    """Class tokens a spec names as `.token` selectors (word-char guard on the
    dot keeps `page.items` from counting). Prefix tokens match `.token-…` too."""
    found = set()
    # `body.error?.code` must not read as a `.code` selector: `?` and `!`
    # precede the dot in optional-chaining / non-null expressions.
    for m in re.finditer(r"(?<![\w$.?!])\.([a-z][a-z0-9-]*)", text):
        tok = m.group(1)
        found.add(tok)
        # `.dot-ok` also evidences the prefix token `dot` (if the generator
        # ever splits it) — handled below against the vocabulary.
    return found

# ── assembly ─────────────────────────────────────────────────────────────────

def build():
    files = src_files()
    texts = {p: p.read_text(encoding="utf-8") for p in files}

    components = []  # dicts: name, file, line, body, tokens, lits, datas, kind
    by_file = {}
    for p in files:
        text = texts[p]
        for name, line, body in split_components(text):
            tokens = class_tokens(body)
            lits = attr_literals(body) | {n for n in text_nodes(body)}
            comp = {
                "name": name, "file": p, "line": line, "body": body,
                "tokens": tokens, "lits": lits, "datas": data_k(body),
                "kind": classify(body),
            }
            components.append(comp)
            by_file.setdefault(p, []).append(comp)

    # Utility filter: `.hint`, `.btn`, `.table` — shared chrome whose class
    # appears in the bodies of many files carries no component-specific
    # evidence. A token or literal appearing in bodies across more than
    # UTILITY_MAX files is dropped from the evidence vocabulary.
    file_count = {}
    for c in components:
        for t in c["tokens"] | c["lits"] | c["datas"]:
            file_count.setdefault(t, set()).add(str(c["file"]))
    utility = {t for t, fs in file_count.items() if len(fs) > UTILITY_MAX}

    # Import graph: which .tsx files a file imports, restricted to the tree.
    tsx_set = set(files)
    imports = {p: {t for t in imports_of(t, p) if t in tsx_set} for p, t in texts.items()}

    def closure(start):
        """A page plus every component file it renders, transitively."""
        seen, stack = {start}, [start]
        while stack:
            for dep in imports[stack.pop()]:
                if dep not in seen:
                    seen.add(dep)
                    stack.append(dep)
        return seen

    # The shell is every journey's mounted set (App renders on all routes), but
    # App imports every page — so the shell walk must not *enter* page files
    # (it starts at App; App's page imports are followed only when a spec
    # names the route). Walking through them would pull Drawer et al. in via
    # Audit.tsx and swamp the scoping.
    shell_files, stack = {SRC / "App.tsx"}, [SRC / "App.tsx"]
    while stack:
        for dep in imports[stack.pop()]:
            if dep not in shell_files and dep.parent != SRC / "pages":
                shell_files.add(dep)
                stack.append(dep)
    all_tokens = {t for c in components for t in c["tokens"]} - utility

    evidence = {}  # (file, name) → list of (spec_file, title, kind, str)

    for spec in sorted(JOURNEYS.glob("*.spec.ts")):
        raw = texts[spec] if spec in texts else spec.read_text(encoding="utf-8")
        # The spec side reads comment-stripped code: comments mention
        # selectors and contain apostrophes; only code is evidence.
        text = strip_noise(raw)
        titles = spec_titles(text)
        lits = spec_literals(text)
        sel_toks = spec_class_tokens(text)

        pages = spec_routes(text)
        mounted = set()
        for stem in pages:
            mounted |= closure(SRC / "pages" / f"{stem}.tsx")
        mounted |= shell_files

        def add(comp, kind, what, line_no):
            title = "(module scope)"
            for tline, t in titles:
                if tline <= line_no:
                    title = t
            evidence.setdefault((comp["file"], comp["name"]), []).append(
                (spec.name, title, kind, what)
            )

        # class-selector evidence: for each spec-named selector that is (or
        # starts with) a vocabulary token, mark mounted components whose body
        # contains the token.
        for sel in sel_toks:
            cands = set()
            for tok in all_tokens:
                if sel == tok or sel.startswith(tok + "-"):
                    cands.add(tok)
            if not cands:
                continue
            for line_no, line in enumerate(text.split("\n"), 1):
                for tok in cands:
                    if re.search(r"(?<![\w$.])\." + re.escape(tok) + r"(?![\w])", line):
                        for f in mounted:
                            for comp in by_file[f]:
                                if tok in comp["tokens"]:
                                    add(comp, "class", "." + tok, line_no)

        # attribute-literal / text-node evidence via the spec's string literals
        for c in components:
            if c["file"] not in mounted:
                continue
            own = (c["lits"] | c["datas"]) - utility
            for lit in own:
                for s in lits:
                    if (s == lit) or (len(lit) >= 4 and lit in s) or (len(s) >= 4 and s in lit):
                        line_no = first_line_of_literal(text, s)
                        add(c, "text", f'“{lit}”', line_no)

    # vitest: sibling test naming the component
    vitest = {}
    for c in components:
        sib_path = c["file"].parent / (c["file"].stem + ".test.tsx")
        if sib_path.exists():
            t = sib_path.read_text(encoding="utf-8")
            if c["name"] in t or any(tok in t for tok in c["tokens"]):
                vitest[(c["file"], c["name"])] = sib_path.name

    # Set iteration order varies per process (hash randomization); pin it so
    # the file is byte-identical between runs on an unchanged tree.
    for key in evidence:
        evidence[key].sort()

    return components, evidence, vitest, texts, by_file, shell_files

def first_line_of_literal(text, lit):
    for i, line in enumerate(text.split("\n"), 1):
        if lit in line:
            return i
    return 0

# ── rendering ────────────────────────────────────────────────────────────────

def render(components, evidence, vitest):
    rows = sorted(components, key=lambda c: (str(c["file"]), c["line"]))
    lines = []
    w = lines.append
    w("# COVERAGE — which e2e spec asserts which `web/src` component")
    w("")
    w("<!-- Generated by `e2e/lib/coverage.py`. Do not edit: regenerate with")
    w("     `python3 e2e/lib/coverage.py` and check with `python3 e2e/lib/coverage.py --check`. -->")
    w("")
    w("## Method")
    w("")
    w(
        "A component is a top-level JSX-bearing declaration in any non-test `.tsx`"
        " (exported or not). It is *interactive* if its body carries an event"
        " handler, a form control or a link; *data-presenting* if it interpolates"
        " values, reads a store/API, or holds imperative session state. A spec"
        " asserts a component when one of three evidence kinds hits inside the"
        " component's body: a `.class-token` selector (template literals count by"
        " prefix — `.dot-*` evidences `dot`), an `aria-label`/`placeholder`/`title`"
        " literal, or a JSX text node, matched against the spec's string literals."
        " Hits are scoped to the components the spec's journey mounts: the pages"
        " its `open`/`goto` routes name, plus the shell (`App.tsx` and the"
        " components it imports)."
    )
    w("")
    w(
        "Vitest coverage means a sibling `*.test.tsx` names the component. Status:"
        " **e2e** — at least one spec asserts it; **e2e+vitest** — both;"
        " **vitest-only** — the sibling test is the only assertion that exists."
    )
    w("")
    n = len(rows)
    n_i = sum(1 for c in rows if c["kind"] in ("both", "interactive"))
    n_d = sum(1 for c in rows if c["kind"] in ("both", "data-presenting"))
    n_e = sum(1 for c in rows if (c["file"], c["name"]) in evidence)
    n_v = sum(1 for c in rows if (c["file"], c["name"]) in vitest)
    n_vo = sum(1 for c in rows if (c["file"], c["name"]) not in evidence and (c["file"], c["name"]) in vitest)
    n_none = sum(1 for c in rows if (c["file"], c["name"]) not in evidence and (c["file"], c["name"]) not in vitest)
    w("## Headline")
    w("")
    w("| Measure | Count |")
    w("|---|---|")
    w(f"| components found | {n} |")
    w(f"| interactive (incl. both) | {n_i} |")
    w(f"| data-presenting (incl. both) | {n_d} |")
    w(f"| asserted by e2e | {n_e} |")
    w(f"| asserted by vitest only | {n_vo} |")
    w(f"| asserted by nothing | {n_none} |")
    w("")
    w("## The matrix")
    w("")
    w("| Component | File | Kind | Status | Asserted by |")
    w("|---|---|---|---|---|")
    for c in rows:
        key = (c["file"], c["name"])
        ev = evidence.get(key)
        vt = vitest.get(key)
        if ev:
            status = "e2e+vitest" if vt else "e2e"
        else:
            status = "vitest-only" if vt else "nothing"
        rel = c["file"].relative_to(ROOT)
        if ev:
            seen, parts = set(), []
            for spec_name, title, kind, what in ev:
                if spec_name in seen:
                    continue
                seen.add(spec_name)
                parts.append(f"`{spec_name}` — {what}")
            asserted = "; ".join(parts)
        elif vt:
            asserted = f"Vitest only (`{vt}`)"
        else:
            asserted = "—"
        asserted = asserted.replace("|", "\\|")
        w(f"| {c['name']} | `{rel}` | {c['kind']} | {status} | {asserted} |")
    w("")
    return "\n".join(lines)

# ── entry ────────────────────────────────────────────────────────────────────

def main():
    check = "--check" in sys.argv[1:]
    components, evidence, vitest = build()[:3]
    text = render(components, evidence, vitest)
    if check:
        if OUT.exists() and OUT.read_text(encoding="utf-8") == text:
            print(f"coverage-check: e2e/COVERAGE.md is current ({len(components)} components).")
            return 0
        print(
            "coverage-check: e2e/COVERAGE.md is STALE — regenerate with\n"
            "    python3 e2e/lib/coverage.py"
        )
        return 1
    OUT.write_text(text, encoding="utf-8")
    print(f"coverage: wrote {OUT.relative_to(ROOT)} — {len(components)} components.")
    return 0

if __name__ == "__main__":
    sys.exit(main())