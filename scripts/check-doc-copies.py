#!/usr/bin/env python3
"""Grade docs/deployment.md's embedded YAML blocks against the rendered manifests.

WP68's gate (wave 23, F32). `make render-check` grades templates→manifests; this grades
manifests→docs — the unchecked half of the triangle, and the half that had drifted (the
§6.3 block still carried `redirect_base: https://cmux-manager-web.ade-sandbox.svc` on the
day the gate was written, while the template and the rendered manifest both carried
`https://10.10.111.144`). Wave 24 (WP69, F44/F45) gave it the two directions WP68 filed
rather than built: snippet `expect=` assertions, and a coverage check that every rendered
manifest is embedded in the doc at least once.

What is compared. Every ```yaml fenced block in docs/deployment.md is parsed and compared,
**as parsed YAML**, against the rendered manifest it belongs to. Comparison is by value, so
indentation, key order, quoting style and comments are not drift — the §6.1 label-set block
and the prose blocks are hand-annotated and always were — while any value difference is.
The only drift class the gate tolerates is comments and whitespace.

The attribution rule. A block is only checkable if it can be attributed to a manifest, and
the rule is: **the multiset of (kind, metadata.name) pairs of the block's documents must be
a subset of exactly one manifest in deploy/plain-yaml/**. A block is a *manifest block* iff
at least one of its documents is a mapping carrying both `apiVersion` and `kind`.

  - `metadata.name` alone is not the rule: `cmux-manager-web` is the name of six objects
    across four manifests (SA, Role, RoleBinding, Deployment, Service, ServiceMonitor, plus
    the PrometheusRule), so a name-only match is a guess. Pairing it with `kind` pins every
    object, and the four §6.2–§6.5 blocks attribute uniquely under it.
  - The heading rule ("the file's own heading names the manifest") needs no marker but is a
    guess about prose, and §6.5's heading ("Services and the Certificate") names neither
    file. Rejected.
  - A per-block `<!-- cmxweb:source … -->` marker is unambiguous but costs a doc edit on
    every block and re-checks nothing the (kind, name) rule does not already pin. Rejected
    as the primary rule — the marker survives in this script for the one thing the tuple
    rule cannot express: the exemption below.

Anchors. No anchor resolver is built here. A YAML loader resolves anchors and aliases
natively *within a document*, so an anchor that never crosses a `---` or a fence boundary
is free. The pre-WP68 blocks did cross both (`&labels` defined in §6.2's first document,
`*labels` aliased in three later blocks) — that is precisely the abridged-copy shape the
true-copy rewrite removed: the §6.2–§6.5 blocks are now byte copies of the rendered
manifests, in which the label set is expanded inline. If a block ever grows an anchor the
loader cannot resolve, PyYAML raises and the block is reported as a parse failure by name —
reported, not resolved and not skipped.

Snippets. A yaml block in which no document carries `apiVersion`+`kind` is a prose snippet
(§5.2's CI job, §6.1's label set), not a copy of anything. A snippet is **exempt only with
an explicit `<!-- cmxweb:snippet -->` marker on the line directly above its fence**; every
exempt block is still *reported* in the output. Unmarked, a snippet-class block is a
failure: a manifest block that loses its `apiVersion` line must not slide past the gate as
prose. Unattributable manifest blocks (renamed or missing `metadata.name`, or tuples no
manifest carries) are failures, never skips — the failure mode this whole gate exists for
is a check that silently watches half the document.

Snippet expectations (WP69, F44). The exemption can carry an assertion:
`<!-- cmxweb:snippet expect="KEY=VALUE" -->`. KEY and VALUE are each parsed as YAML — so
`expect="app.kubernetes.io/version=v0.1.3"` states a value, not a spelling — and **every
occurrence** of KEY in the snippet's parsed documents must hold VALUE. §6.1's label set uses
it to pin the one version string in the doc that no `make render` output reaches; the next
bump that misses it fails the gate. A malformed expectation (no `=`, or a KEY or VALUE that
does not parse) is a finding naming the block. An expectation the snippet fails is a finding
naming the key, the expected value and what the snippet carries. One `expect=` attribute per
snippet; the marker grammar allows no others.

Coverage (WP69, F45). The gate is otherwise one-directional — every embedded block must be a
true copy — and one-directional is exactly what lets a manifest go undocumented: F45 found
`40-monitoring.yaml` embedded nowhere while the gate ran green. The mirror direction: the set
of `(kind, metadata.name)` pairs across every rendered manifest must be covered by the pairs
embedded across the doc's checkable blocks, and an uncovered pair is a finding naming the
manifest and the pair. **The exemption rule:** `DOC_EXEMPT` below lists, by repo-relative
path, manifests that are intentionally not embedded; pairs belonging to a listed manifest are
reported as coverage-exempt instead of missing. The list ships **empty** — WP69 gave
`40-monitoring.yaml` its §6.6 section rather than exempting it, because a real section beside
an empty list is a stronger claim than a populated one. Populate it only for a manifest that
genuinely needs no doc home.

Duplicate keys are caught: the loader is a StrictLoader subclass, because PyYAML silently
keeps the last of a duplicated key and the same line in both a block and the manifest would
compare equal while one of them was wrong. Same defect class as openapi-check's.

Requires PyYAML. The comparison is defined on the parsed document, and the line scan a
PyYAML-less fallback would need cannot tell a comment from a value — which is the whole
tolerance this gate grants. An absent import is a loud failure, not a degraded mode.

Usage: check-doc-copies.py
Exit 0 when clean, 1 on any finding. Wired into `make lint` via `doc-copies-check`.
"""

from __future__ import annotations

import os
import re
import sys
from collections import Counter

try:
    import yaml
except ImportError:  # loud, not a degraded scan — see the docstring
    sys.stderr.write(
        "check-doc-copies: FAIL: PyYAML is required (the comparison is on parsed YAML)\n"
    )
    sys.exit(1)

REPO_ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
DOC_PATH = os.path.join(REPO_ROOT, "docs", "deployment.md")
MANIFEST_DIR = os.path.join(REPO_ROOT, "deploy", "plain-yaml")

SNIPPET_MARKER = "<!-- cmxweb:snippet -->"
# The marker may carry a single expect="KEY=VALUE" assertion (WP69, F44); the whole
# line must match, so a marker with a stray attribute is a non-matching line.
SNIPPET_MARKER_RE = re.compile(
    r'<!--\s*cmxweb:snippet(?:\s+expect="(?P<expect>[^"]*)")?\s*-->'
)
FENCE = re.compile(r"^(?P<indent>[ \t]{0,3})(?P<ticks>`{3,}|~{3,})\s*(?P<info>\S*)")

# Coverage exemption (WP69, F45): repo-relative paths under deploy/plain-yaml/ that are
# intentionally not embedded in the doc. See the docstring; empty in wave 24.
DOC_EXEMPT = {
}

MAX_VALUE_CHARS = 160


class DuplicateKeyError(Exception):
    """A mapping key appeared twice — legal YAML, silently lossy under PyYAML."""


def _strict_mapping(loader, node):
    loader.flatten_mapping(node)
    out = {}
    for key_node, value_node in node.value:
        key = loader.construct_object(key_node, deep=True)
        if key in out:
            raise DuplicateKeyError(
                "duplicate key {!r} in the mapping starting at line {}".format(
                    key, node.start_mark.line + 1
                )
            )
        out[key] = loader.construct_object(value_node, deep=True)
    return out


class StrictLoader(yaml.SafeLoader):
    pass


StrictLoader.add_constructor(
    yaml.resolver.BaseResolver.DEFAULT_MAPPING_TAG, _strict_mapping
)


def shift_lines(message, offset):
    """Rewrite every "line N" in a PyYAML error to the *document's* line numbers.

    PyYAML counts marks from the text it was handed; the text here is one block sliced
    out of docs/deployment.md, so its marks must be shifted by the block's first line.
    """

    def repl(match):
        return "line {}".format(int(match.group(1)) + offset)

    return re.sub(r"line (\d+)", repl, message)


def parse_yaml(text, line_offset=0):
    """Load a possibly multi-document YAML text; returns (docs, error_message)."""
    try:
        return list(yaml.load_all(text, Loader=StrictLoader)), None
    except DuplicateKeyError as exc:
        return None, shift_lines(str(exc), line_offset)
    except yaml.YAMLError as exc:
        return None, shift_lines(str(exc), line_offset)


def scan_blocks(lines):
    """Return [(start, end, info)] 1-based inclusive fence lines for each fenced block."""
    blocks = []
    open_at = None
    open_ticks = None
    open_info = ""
    for index, line in enumerate(lines):
        match = FENCE.match(line)
        if open_at is None:
            if match:
                open_at = index + 1
                open_ticks = match.group("ticks")[0]
                open_info = match.group("info")
            continue
        if (
            match
            and match.group("ticks")[0] == open_ticks
            and len(match.group("ticks")) >= len(open_ticks)
            and not match.group("info")
        ):
            blocks.append((open_at, index + 1, open_info))
            open_at = None
    return blocks


def is_yaml_block(info):
    return info_tokens(info) in ("yaml", "yml")


def info_tokens(info):
    # Markdown allows trailing attributes (```yaml title=x); the language is the first token.
    return info.split()[0] if info.split() else ""


def manifest_docs(text, source):
    """Load a manifest; returns [(tuple, doc)] or (None, error) like parse_yaml."""
    docs, error = parse_yaml(text)
    if error is not None:
        return None, error
    keyed = [d for d in docs if is_manifest_doc(d)]
    if not keyed:
        return None, "{}: no document carries apiVersion + kind".format(source)
    return [(tuples_of(d), d) for d in keyed], None


def is_manifest_doc(doc):
    return isinstance(doc, dict) and "apiVersion" in doc and "kind" in doc


def tuples_of(doc):
    meta = doc.get("metadata")
    name = meta.get("name") if isinstance(meta, dict) else None
    return (doc.get("kind"), name)


def fmt_value(value):
    if isinstance(value, str):
        text = value
        if len(text) > MAX_VALUE_CHARS:
            text = text[:MAX_VALUE_CHARS] + "…"
        return "{!r}".format(text)
    if isinstance(value, dict):
        text = "{" + ", ".join("{}: {}".format(k, fmt_value(v)) for k, v in value.items()) + "}"
    elif isinstance(value, list):
        text = "[" + ", ".join(fmt_value(v) for v in value) + "]"
    else:
        text = repr(value)
    if len(text) > MAX_VALUE_CHARS:
        text = text[:MAX_VALUE_CHARS] + "…"
    return text


def scalars_equal(a, b):
    """Value equality that refuses `true` == 1 type slop, while int 1 == float 1.0 holds."""
    if isinstance(a, bool) != isinstance(b, bool):
        return False
    if type(a) is not type(b):
        if isinstance(a, (int, float)) and isinstance(b, (int, float)):
            return float(a) == float(b)
        return False
    return a == b


def path_of(base, *parts):
    out = base
    for part in parts:
        if isinstance(part, int):
            out += "[{}]".format(part)
        else:
            out += ".{}".format(part)
    return out


def diff_strings(doc_text, manifest_text, path):
    """First differing line of two multi-line string values."""
    doc_lines = doc_text.split("\n")
    man_lines = manifest_text.split("\n")
    for index in range(max(len(doc_lines), len(man_lines))):
        left = doc_lines[index] if index < len(doc_lines) else "<absent>"
        right = man_lines[index] if index < len(man_lines) else "<absent>"
        if left != right:
            return "{} line {}: doc has {!r} but the manifest has {!r}".format(
                path, index + 1, left, right
            )
    return "{}: strings differ but no line does (trailing newline?)".format(path)


def compare(doc, manifest, path, findings):
    """Walk two parsed values, appending findings for every value difference."""
    if isinstance(doc, dict) and isinstance(manifest, dict):
        for key in sorted(set(doc) | set(manifest), key=str):
            child = path_of(path, key)
            if key not in manifest:
                findings.append(
                    "{}: {} — in the doc but not in the manifest".format(
                        child, fmt_value(doc[key])
                    )
                )
            elif key not in doc:
                findings.append(
                    "{}: {} — in the manifest but not in the doc".format(
                        child, fmt_value(manifest[key])
                    )
                )
            else:
                compare(doc[key], manifest[key], child, findings)
    elif isinstance(doc, list) and isinstance(manifest, list):
        if len(doc) != len(manifest):
            findings.append(
                "{}: doc has {} entries, the manifest has {}".format(
                    path, len(doc), len(manifest)
                )
            )
        for index in range(min(len(doc), len(manifest))):
            compare(doc[index], manifest[index], path_of(path, index), findings)
    elif isinstance(doc, str) and isinstance(manifest, str):
        if doc != manifest:
            findings.append(diff_strings(doc, manifest, path))
    else:
        if not scalars_equal(doc, manifest):
            findings.append(
                "{}: doc has {} but the manifest has {}".format(
                    path, fmt_value(doc), fmt_value(manifest)
                )
            )


def equal_values(a, b):
    """Value equality via the gate's own comparison — no second equality semantics."""
    scratch = []
    compare(a, b, "expect", scratch)
    return not scratch


def check_snippet_expectation(docs, expect, where):
    """Check a snippet's `expect="KEY=VALUE"` against its parsed documents.

    KEY and VALUE are each parsed as YAML; every occurrence of KEY in the snippet must
    hold VALUE. Returns an error message, or None when the snippet satisfies it.
    """
    if "=" not in expect:
        return (
            "{}: the expect attribute {!r} is not key=value — the marker grammar is "
            'expect="KEY=VALUE"'.format(where, expect)
        )
    key_text, value_text = expect.split("=", 1)
    try:
        expected_key = yaml.safe_load(key_text)
    except yaml.YAMLError as exc:
        return "{}: the expect attribute's KEY ({!r}) does not parse as YAML: {}".format(
            where, key_text, exc
        )
    try:
        expected_value = yaml.safe_load(value_text)
    except yaml.YAMLError as exc:
        return "{}: the expect attribute's VALUE ({!r}) does not parse as YAML: {}".format(
            where, value_text, exc
        )

    found = []

    def walk(node):
        if isinstance(node, dict):
            for key, value in node.items():
                if key == expected_key:
                    found.append(value)
                walk(value)
        elif isinstance(node, list):
            for item in node:
                walk(item)

    for doc in docs:
        walk(doc)
    if not found:
        return "{}: the expectation names the key {!r}, but the snippet carries no such " \
            "key".format(where, key_text)
    bad = [value for value in found if not equal_values(expected_value, value)]
    if bad:
        return "{}: the expectation says {}={}, but the snippet carries {} — the value a " \
            "bump must move has been left behind".format(
                where, key_text, fmt_value(expected_value),
                ", ".join(fmt_value(value) for value in bad),
            )
    return None


def read(path):
    with open(path, encoding="utf-8") as fh:
        return fh.read()


def main():
    if not os.path.isfile(DOC_PATH):
        sys.stderr.write(
            "check-doc-copies: FAIL: {} is missing — the doc-copy package (WP68) owns it "
            "this wave; nothing was checked\n".format(os.path.relpath(DOC_PATH, REPO_ROOT))
        )
        return 1
    if not os.path.isdir(MANIFEST_DIR):
        sys.stderr.write(
            "check-doc-copies: FAIL: {} is missing — there is nothing to compare the "
            "doc's blocks against\n".format(os.path.relpath(MANIFEST_DIR, REPO_ROOT))
        )
        return 1

    lines = read(DOC_PATH).split("\n")

    manifests = {}  # relpath -> [(tuple, doc)]
    for name in sorted(os.listdir(MANIFEST_DIR)):
        if not name.endswith(".yaml"):
            continue
        source = os.path.relpath(os.path.join(MANIFEST_DIR, name), REPO_ROOT)
        loaded, error = manifest_docs(read(os.path.join(MANIFEST_DIR, name)), source)
        if loaded is None:
            sys.stderr.write("check-doc-copies: FAIL: {} does not parse: {}\n".format(source, error))
            return 1
        manifests[source] = loaded

    findings = []
    snippets = []
    expectations = []  # [(where, expect)] — snippet blocks graded by their expect=
    covered = set()  # (kind, metadata.name) pairs embedded in checkable blocks
    checked = 0
    block_number = 0

    for start, end, info in scan_blocks(lines):
        if not is_yaml_block(info):
            continue
        block_number += 1
        body = "\n".join(lines[start:end - 1])
        # start/end are the fence lines (1-based); the body is start+1..end-1.
        where = "docs/deployment.md:{}-{}".format(start + 1, end - 1)

        docs, error = parse_yaml(body, start)
        if error is not None:
            findings.append(
                "{} (block {}): the block does not parse as YAML: {}".format(
                    where, block_number, error
                )
            )
            continue

        docs = [d for d in docs if d is not None]
        manifest_docs_only = [d for d in docs if is_manifest_doc(d)]
        if not manifest_docs_only:
            marker = lines[start - 2].strip() if start >= 2 else ""
            match = SNIPPET_MARKER_RE.fullmatch(marker)
            if match is None:
                findings.append(
                    "{} (block {}): no document carries apiVersion + kind, so the block is "
                    "not a copy of any manifest — and the line above the fence is not the "
                    "snippet exemption marker `{}`, with or without an expect= attribute"
                    .format(where, block_number, SNIPPET_MARKER)
                )
            elif match.groupdict().get("expect") is None:
                snippets.append(where)
            else:
                expect = match.groupdict()["expect"]
                error = check_snippet_expectation(docs, expect, where)
                if error is None:
                    expectations.append((where, expect))
                else:
                    findings.append(
                        "{} (block {}): the snippet is exempt but its expectation fails — "
                        "{}".format(where, block_number, error)
                    )
            continue

        block_counter = Counter(tuples_of(d) for d in manifest_docs_only)
        for other in docs:
            if not is_manifest_doc(other):
                findings.append(
                    "{} (block {}): the block mixes a manifest with a non-manifest document "
                    "(a {} at top level) — snippets are exempt whole-block, not per document".format(
                        where, block_number, type(other).__name__.lower()
                    )
                )

        candidates = [
            source
            for source, entries in manifests.items()
            if all(
                Counter(t for t, _ in entries)[tuple_] >= count
                for tuple_, count in block_counter.items()
            )
        ]
        if len(candidates) != 1:
            pairs_str = ", ".join("{}/{}".format(*t) for t in block_counter)
            if candidates:
                detail = "more than one manifest under deploy/plain-yaml/ carries them: " + ", ".join(candidates)
            else:
                detail = "no manifest under deploy/plain-yaml/ carries them"
            findings.append(
                "{} (block {}): unattributable — the block's (kind, metadata.name) pairs "
                "({}) — {}".format(where, block_number, pairs_str, detail)
            )
            continue

        source = candidates[0]
        entries = [[t, d, False] for t, d in manifests[source]]
        for doc in manifest_docs_only:
            pair = tuples_of(doc)
            match = next(
                (e for e in entries if not e[2] and e[0] == pair), None
            )
            if match is None:
                findings.append(
                    "{} (block {}): the block carries {}/{} which {} does not carry — an "
                    "extra document".format(
                        where, block_number, pair[0], pair[1], source
                    )
                )
                continue
            match[2] = True
            # The path leads with the block's doc range so every finding names the
            # file, the block, the manifest, and the value — the three the gate owes.
            compare(
                doc,
                match[1],
                "{} lines {}-{}: {}/{}".format(
                    os.path.relpath(DOC_PATH, REPO_ROOT), start + 1, end - 1, pair[0], pair[1]
                ),
                findings,
            )
        for entry in entries:
            if not entry[2]:
                findings.append(
                    "{} (block {}): {} carries {}/{} which the block omits — a missing "
                    "document".format(
                        where, block_number, source, entry[0][0], entry[0][1]
                    )
                )
        covered.update(block_counter)
        checked += 1

    # Coverage — the manifest→doc direction (WP69, F45). Every rendered (kind, name) pair
    # must appear in the doc at least once; manifests named in DOC_EXEMPT are exempt.
    missing = []
    exempt_pairs = []
    doc_rel = os.path.relpath(DOC_PATH, REPO_ROOT)
    for source in sorted(manifests):
        for pair in sorted({t for t, _ in manifests[source]}, key=lambda t: (str(t[0]), str(t[1]))):
            if source in DOC_EXEMPT:
                exempt_pairs.append((source, pair))
            elif pair not in covered:
                missing.append((source, pair))
                findings.append(
                    "coverage: {} carries {}/{} and no checkable block embeds it — every "
                    "rendered pair must appear in {} at least once. Embed it, or name {} "
                    "in check-doc-copies.py's DOC_EXEMPT".format(
                        source, pair[0], pair[1], doc_rel, source
                    )
                )

    for finding in findings:
        print("FAIL: " + finding)
    for snippet in snippets:
        print("snippet: {} — exempt via `{}`".format(snippet, SNIPPET_MARKER))
    for where, expect in expectations:
        print("expectation: {} — `{}`".format(where, expect))
    for source, pair in exempt_pairs:
        print(
            "coverage-exempt: {} — {}/{} is named in DOC_EXEMPT (intentionally not embedded)"
            .format(source, pair[0], pair[1])
        )
    summary = "doc-copies-check: {} block(s) compared against the rendered manifests".format(checked)
    if snippets:
        summary += "; {} snippet block(s) exempted by marker".format(len(snippets))
    if expectations:
        summary += "; {} snippet block(s) graded by expectation".format(len(expectations))
    summary += "; coverage: {} pair(s) embedded, {} exempt via DOC_EXEMPT, {} missing".format(
        len(covered), len(exempt_pairs), len(missing)
    )
    print(summary)
    if findings:
        print(
            "doc-copies-check: FAIL: {} finding(s) — fix {} and re-run".format(
                len(findings), doc_rel
            )
        )
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())