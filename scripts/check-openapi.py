#!/usr/bin/env python3
"""Validate api/openapi.yaml: duplicate keys, dangling $refs, missing operationIds.

WP4's document is hand-authored against docs/api.md this wave (there is no
generator until wave 2 — see `make openapi`), and `make openapi-check` is the
gate the CI lint job runs. Three checks, and between them the failure classes a
hand-authored document actually produces:

  1. Duplicate keys anywhere in the document. Legal YAML, silently lossy —
     PyYAML keeps the last value — and fatal for a contract: one of the two
     definitions is dead. Caught by a StrictLoader subclass of SafeLoader and,
     on the stdlib path, by the indent walk in scan().
  2. Dangling `$ref`s. Every local ref (`#/components/schemas/Foo`,
     `#/paths/~1api~1v1~1sessions/...`) must resolve to a declared child. A ref
     into `components/schemas/Missing` is a code path the client can never type.
  3. Missing `operationId`s — and duplicate ones. docs/api.md names every
     endpoint by operationId; the typed client (wave 2) and the audit trail both
     key off it.

Two layers, because the runner's Python is not guaranteed to have PyYAML:

  * the line scan (stdlib, always runs) — duplicate keys at any level, every
    `paths:` entry declaring at least one HTTP method, every `$ref` target
    resolved against the declared components children and path keys;
  * the parse (PyYAML, when importable) — the real load, which catches what the
    scan cannot: a mapping written where a scalar belongs, a tab inside a nested
    block, plus the deep operationId and $ref checks over the loaded document.

When PyYAML is absent the parse layer reports itself skipped and the scan still
gates — a degraded subset, never a no-op.

api/openapi.yaml is owned by the apicontract package (WP4) this wave; an absent
document is a loud FAIL naming the owner, not an exit 0.

Usage: check-openapi.py [FILE]      (default: api/openapi.yaml)
Exit 0 when clean, 1 on any finding.
"""

from __future__ import annotations

import re
import sys

try:  # the parse layer; the scan layer never needs it
    import yaml
except ImportError:  # pragma: no cover - depends on the interpreter, not the repo
    yaml = None

METHODS = ("get", "put", "post", "delete", "options", "head", "patch", "trace")
COMPONENT_FAMILIES = (
    "schemas", "responses", "parameters", "examples", "requestBodies",
    "headers", "securitySchemes", "links", "callbacks",
)

# A block-mapping key line: `key:` optionally quoted, possibly path-shaped.
KEY_LINE = re.compile(r"""^("(?:[^"\\]|\\.)*"?)|('[^']*')|([A-Za-z0-9_.{}~/-]+|/[^\s:]*):(\s|$)""")
REF_RE = re.compile(r"\$ref:\s*['\"]?([^'\"\s]+)['\"]?\s*$")


class DuplicateKey(Exception):
    """A mapping key that appears twice — legal YAML, silently lossy, fatal here."""


def _strict_mapping(loader, node):
    """SafeLoader mapping constructor that refuses duplicate keys.

    PyYAML's default keeps the *last* value and says nothing, so a document that
    defines a key twice validates cleanly while one definition is dead. The
    OpenAPI spec forbids duplicate keys in one object for exactly that reason.
    """
    loader.flatten_mapping(node)
    seen: dict = {}
    for key, value in loader.construct_pairs(node):
        if key in seen:
            raise DuplicateKey(f"duplicate key {key!r} at line {node.start_mark.line + 1}")
        seen[key] = value
    return seen


def parse(text: str):
    """Load the document with the strict loader. Returns (doc, error)."""
    if yaml is None:
        return None, None
    loader = type("Strict", (yaml.SafeLoader,), {})
    loader.add_constructor(yaml.resolver.BaseResolver.DEFAULT_MAPPING_TAG, _strict_mapping)
    try:
        return yaml.load(text, loader), None
    except yaml.YAMLError as exc:
        return None, str(exc).replace("\n", " ").strip()
    except DuplicateKey as exc:
        return None, str(exc)


# ---------------------------------------------------------------------------
# Line scan (stdlib)
# ---------------------------------------------------------------------------


def scan(text: str) -> tuple[list[str], dict]:
    """Indent walk of the raw text. Returns (findings, facts).

    `facts` carries the declared components children and path keys (so refs can
    be resolved without a parser), the paths entries with their methods, and
    every `$ref` target. Duplicate-key detection walks a stack of mapping
    levels: a key whose level reopens at the same indent was seen before.
    """
    findings: list[str] = []
    facts: dict = {"paths": {}, "components_children": {}, "refs": []}
    stack: list[list] = []  # entries: [indent, set-of-keys-seen-at-this-level]
    in_paths = False
    current_path: "str | None" = None
    current_family: "str | None" = None

    for no, raw in enumerate(text.split("\n"), start=1):
        stripped = raw.strip()
        if not stripped or stripped.startswith("#"):
            continue
        indent = len(raw) - len(raw.lstrip(" "))
        if "\t" in raw[:indent]:
            findings.append(f"{no}: tab in the indentation (YAML forbids tabs)")

        key: "str | None" = None
        if stripped.endswith(":") and not stripped.startswith("-"):
            m = KEY_LINE.match(stripped)
            if m:
                raw_key = m.group(1) or m.group(2) or m.group(3)
                key = raw_key.strip("\"'")
            else:
                findings.append(f"{no}: malformed mapping key {stripped!r}")

        if key is not None:
            while stack and stack[-1][0] > indent:
                stack.pop()
            if not stack or stack[-1][0] < indent:
                stack.append([indent, set()])
            level = stack[-1]
            if key in level[1]:
                findings.append(f"{no}: duplicate key {key!r} at indent {indent}")
            level[1].add(key)

        # ---- structural tracking -----------------------------------------
        if key is not None and indent == 0:
            in_paths = key == "paths"
            current_path = None
            if key == "components":
                current_family = None
        elif key is not None and indent == 2:
            if in_paths and key.startswith("/"):
                current_path, current_family = key, None
                facts["paths"].setdefault(current_path, {"methods": [], "line": no})
            else:
                current_path = None
                if key in COMPONENT_FAMILIES:
                    current_family = key
                    facts["components_children"].setdefault(key, set())
                else:
                    current_family = None
        if key is not None and indent == 4:
            if current_path is not None and key in METHODS:
                facts["paths"][current_path]["methods"].append(key)
            if current_family is not None:
                facts["components_children"].setdefault(current_family, set()).add(key)

        m = REF_RE.search(stripped)
        if m:
            facts["refs"].append((m.group(1), no))

    for path, entry in facts["paths"].items():
        if not entry["methods"]:
            findings.append(
                f'{path} (line {entry["line"]}): path item declares no HTTP method'
            )
    return findings, facts


def _unescape(token: str) -> str:
    return token.replace("~1", "/").replace("~0", "~")


def ref_ok(ref: str, facts: dict) -> tuple[bool, str]:
    """Resolve a local $ref against the declared components and paths."""
    if not ref.startswith("#"):
        return False, f"external ref {ref!r} (no $id mapping in this document)"
    parts = [_unescape(p) for p in ref[1:].split("/") if p]
    if not parts:
        return False, "empty local ref '#'"
    head, rest = parts[0], parts[1:]
    if head == "components":
        if len(rest) >= 2:
            return (
                rest[1] in facts["components_children"].get(rest[0], ()),
                f"components/{rest[0]}/{rest[1]}",
            )
        return rest[0] in ("schemas", "responses", "parameters"), f"components/{rest[0]}"
    if head == "paths" and rest:
        return rest[0] in facts["paths"], f"paths/{rest[0]}"
    return False, f"ref {ref!r} points outside components/ and paths/"


def check_scan(facts: dict) -> list[str]:
    findings: list[str] = []
    for ref, no in facts["refs"]:
        ok, what = ref_ok(ref, facts)
        if not ok:
            findings.append(f"{no}: dangling $ref {ref!r} — nothing named {what}")
    return findings


# ---------------------------------------------------------------------------
# Parse layer (PyYAML)
# ---------------------------------------------------------------------------


def walk_refs(node) -> list[str]:
    """Every $ref string anywhere in the loaded document."""
    out: list[str] = []
    if isinstance(node, dict):
        for k, v in node.items():
            if k == "$ref" and isinstance(v, str):
                out.append(v)
            else:
                out.extend(walk_refs(v))
    elif isinstance(node, list):
        for item in node:
            out.extend(walk_refs(item))
    return out


def check_document(doc, facts: dict) -> list[str]:
    findings: list[str] = []

    # --- operationIds: present once per operation, unique document-wide ---
    seen: dict[str, str] = {}
    for path, item in (doc.get("paths") or {}).items():
        if not isinstance(item, dict):
            findings.append(f"{path}: path item is not a mapping")
            continue
        for method in METHODS:
            op = item.get(method)
            if op is None:
                continue
            if not isinstance(op, dict):
                findings.append(f"{path} {method}: operation is not a mapping")
                continue
            opid = op.get("operationId")
            if not isinstance(opid, str) or not opid:
                findings.append(f"{path} {method}: missing operationId")
                continue
            if opid in seen:
                findings.append(
                    f"duplicate operationId {opid!r} at {path} {method} (first: {seen[opid]})"
                )
            else:
                seen[opid] = f"{path} {method}"

    # --- dangling $refs -----------------------------------------------------
    for ref in walk_refs(doc):
        ok, what = ref_ok(ref, facts)
        if not ok:
            findings.append(f"dangling $ref {ref!r} — nothing named {what}")

    return findings


def check_file(path: str) -> tuple[list[str], bool]:
    """Returns (findings, parse_skipped)."""
    try:
        with open(path, encoding="utf-8") as fh:
            text = fh.read()
    except FileNotFoundError:
        return (
            [
                f"{path} not found — the apicontract package (WP4) owns api/** this "
                f"wave; check-openapi cannot check a document that isn't in the tree yet"
            ],
            False,
        )
    except OSError as exc:
        return ([f"{path}: {exc}"], False)

    findings, facts = scan(text)
    if yaml is None:
        # The scan's own ref walk is the only ref check on this path; with the
        # parse layer below, walk_refs over the loaded document subsumes it and
        # is run instead — once, not twice.
        return findings + check_scan(facts) + ["# parse layer SKIPPED (PyYAML absent) — scan only"], True

    doc, err = parse(text)
    if err is not None:
        return findings + [f"parse: YAML load failed: {err}"], False
    if doc is None:
        return findings + ["parse: document is empty"], False
    return findings + ["parse: " + f for f in check_document(doc, facts)], False


def main() -> int:
    target = sys.argv[1] if len(sys.argv) > 1 else "api/openapi.yaml"
    findings, skipped = check_file(target)
    bad = [f for f in findings if not f.startswith("#")]
    for f in findings:
        print(f)
    if bad:
        print(f"\nFAIL: {len(bad)} finding(s) in {target}")
        return 1
    print(f"\nok: {target} is clean (scan + {'parse' if not skipped else 'scan only'})")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())