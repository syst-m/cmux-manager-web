#!/usr/bin/env python3
"""Validate api/openapi.yaml: duplicate keys, dangling $refs, missing operationIds,
missing `required` lists on the paginated envelopes.

WP4's document is hand-authored against docs/api.md this wave (there is no
generator until wave 2 — see `make openapi`), and `make openapi-check` is the
gate the CI lint job runs. Four checks, and between them the failure classes a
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
  4. Missing `required` on a paginated envelope. Every object schema that carries
     a `nextCursor` must declare a `required` list naming its own array property,
     `nextCursor` and `totalCount` — the shape `SessionList` and `EventList` set
     and docs/api.md §1.4 states flatly ("responses carry `nextCursor` (null when
     exhausted) and `totalCount`"). The check exists because five envelopes declared
     no list at all and the gate stayed green: `internal/api/dto/generate.py` gives
     every non-required field `,omitempty`, so those five dropped `totalCount` from
     the body whenever the list was empty (0 is the zero value) and `nextCursor`
     whenever the page was exhausted (nil pointer) — the two fields a client needs
     in order to know *why* the list is empty. See check_pagination's docstring.

Two layers, because the runner's Python is not guaranteed to have PyYAML:

  * the parse (PyYAML, when importable) — the real load, and the authoritative
    layer: duplicate keys from a StrictLoader, every `$ref` resolved against the
    loaded tree, every `paths:` entry's methods and operationIds read from the
    parsed mappings, plus what the scan structurally cannot see (a mapping written
    where a scalar belongs, a tab inside a nested block);
  * the line scan (stdlib) — the same checks by indent walk, for the case
    where PyYAML is not importable.

The scan runs always, but its findings only *gate* when the parse layer is absent.
When the document loads, the parse layer's findings are the verdict and the scan's
are dropped: every check it makes has an exact version in check_document, and
adding an approximation to an exact answer manufactures failures the document does
not have. The scan's own bug history is the argument — see KEY_LINE's comment and
check_file's. When PyYAML is absent the parse layer reports itself skipped and the
scan gates alone — a degraded subset, never a no-op.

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

# A mapping-key line, with the key and its inline value both captured.
#
# The rule is YAML's own: a plain (unquoted) scalar key ends at the first colon that
# is followed by a space or by end-of-line. Every other colon belongs to the scalar.
# That one clause covers every shape in api/openapi.yaml —
#
#   openapi: 3.1.0                        → key `openapi`,   value ` 3.1.0`
#   /api/v1/sessions:                     → key `/api/v1/sessions`, no value
#   /api/v1/leases/{leaseId}:revoke:      → key `/api/v1/leases/{leaseId}:revoke`
#   MetricsStep: {name: step, in: query}  → key `MetricsStep`, value ` {…}`
#   "x-index-row": 16                     → key `x-index-row` (quotes stripped)
#
# Two earlier forms got this wrong in opposite directions. A character-class key with
# a `(?=\s|$)` lookahead refused the `:revoke` paths outright — four real path keys
# reported "malformed", their `post:` children then compared against the previous
# path's `post` and reported as duplicate keys — and the fix before this one, which
# allowed colons in the key, truncated `/api/v1/leases/{leaseId}:revoke` to
# `/api/v1/leases/{leaseId}` and so reported a real duplicate between the `:revoke`
# and `:rotate` siblings. A missed key is not cosmetic: it never enters
# facts["paths"], so every $ref into it reads as dangling.
KEY_LINE = re.compile(r"""^(?P<key>.+?):(?P<value>\s.*|)$""")
# A key whose value is a block scalar (`description: >-`, `script: |`, `x: |2`).
# Everything indented deeper than that key is literal text — no keys, no $refs, no
# tab rule. Missing it costs two false "malformed mapping key" findings on this
# repo's own spec, both of them prose lines that happen to end in a colon.
BLOCK_SCALAR = re.compile(r"^[|>][-+]?[0-9]*$")
REF_RE = re.compile(r"\$ref:\s*['\"]?([^'\"\s]+)['\"]?\s*$")
# Property names inside a flow mapping written on one line (`properties: {name: step, in: query}`),
# for the schema-shape bookkeeping in scan(). The parse layer reads the real tree and needs none of
# this; this exists so the stdlib-only path can answer "does this envelope name its array property"
# at all. It over-collects (a nested `{type: array}` contributes `type`), which is harmless here —
# the only name the check looks for is `nextCursor`, and a schema that spells that anywhere in its
# properties block is a cursor-shaped one.
FLOW_KEYS = re.compile(r"([A-Za-z_][A-Za-z0-9_.-]*):")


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


def flow_delta(stripped: str, inside_flow: bool) -> int:
    """Bracket-balance change from one line: `{`/`[` open, `}`/`]` close.

    Counted only where brackets are syntax. Inside an open flow collection every
    bracket counts; outside one, only a value that *opens* a flow (`Foo: {`,
    `Foo: {a: 1}`, `- {a: 1}`) contributes — a brace inside a plain scalar value is
    text, and counting it would open a flow that never closes.

    This is what lets the scan tell a flow collection's members apart from the
    parent mapping's keys. `in: query,` on its own line belongs to the `{` opened
    above it, not to the enclosing mapping, so counting it as a sibling of the
    previous mapping's `in` invents a duplicate that isn't there.
    """
    if inside_flow:
        body = stripped
    elif stripped.startswith("- "):
        body = stripped[2:]
    else:
        m = KEY_LINE.match(stripped)
        if m is None:
            return 0
        body = (m.group("value") or "").strip()
        if not body.startswith(("{", "[")):
            return 0
    return body.count("{") + body.count("[") - body.count("}") - body.count("]")


def scan(text: str) -> tuple[list[str], dict]:
    """Indent walk of the raw text. Returns (findings, facts).

    `facts` carries what check_scan needs to work without a parser: the declared
    components children and path keys (so `$ref`s resolve), each path's methods with
    their operationIds, every `$ref` target, and the shape of each schema (its property
    names and whether it declares `required`) for the pagination check. The findings are
    the line-accurate structural ones — duplicate keys, unparseable keys, tabs in
    indentation, paths with no method, missing and duplicate operationIds.

    Three contexts have to be told apart, and this function is mostly the code that
    tells them apart: a *block scalar's* content (prose — no keys), a *flow
    collection's* members (`{a: 1}` — keys, but not the enclosing mapping's), and a
    plain *block mapping* (keys at this level). Getting any of the three wrong is how
    a line-based YAML checker earns a reputation for false positives; KEY_LINE,
    BLOCK_SCALAR and flow_delta each exist because a real document in this repo
    tripped it, and check_file explains what happens when the scan is consulted
    anyway.
    """
    findings: list[str] = []
    facts: dict = {
        "paths": {}, "components_children": {}, "refs": [], "operation_ids": {},
        "schema_shapes": {},
    }
    stack: list[list] = []  # entries: [indent, set-of-keys-seen-at-this-level]
    in_paths = False
    current_path: "str | None" = None
    current_family: "str | None" = None
    current_method: "str | None" = None
    # The schema whose keys are being read, and the shape recorded for it. `properties_block`
    # holds the schemas whose `properties:` key opened a block (so their property names arrive at
    # one indent deeper) rather than inline on the same line.
    current_schema: "str | None" = None
    properties_block: set = set()
    block_at: "int | None" = None  # indent of the key whose block scalar is still open
    flow_depth = 0                 # nesting depth of open `{`/`[` collections

    for no, raw in enumerate(text.split("\n"), start=1):
        stripped = raw.strip()
        if not stripped or stripped.startswith("#"):
            continue
        # Both space and tab count as indentation, so a tab is *found* rather than
        # skipped past: `lstrip(" ")` alone leaves ` \tversion: x` looking like a
        # one-space indent with no tab in it, which is how a tab the spec forbids
        # passed the scan unflagged.
        indent = len(raw) - len(raw.lstrip(" \t"))

        # Inside a block scalar every deeper line is literal text: no keys, no $refs,
        # and no tab rule (a tab is legal inside a scalar's content). Without this the
        # scan reads a folded `description:` paragraph as a stack of mapping keys and
        # reports the ones ending in a colon as malformed.
        if block_at is not None:
            if indent > block_at:
                continue
            block_at = None

        inside_flow = flow_depth > 0
        if not inside_flow and "\t" in raw[:indent]:
            findings.append(f"{no}: tab in the indentation (YAML forbids tabs)")

        # The key's own column, which for a sequence item is *not* the line's indent:
        # on `        - name: resume` the indent is 8 and `name` sits at column 10.
        # Every structural question below — "which mapping does this key belong to?",
        # "is this a `parameters:` child or a path?" — is asked in terms of the key's
        # column, so using the line's indent answers them one level off for every
        # line inside a sequence, which is most of a document like this one.
        is_item = stripped.startswith("-")
        body = stripped[1:].lstrip(" ") if is_item else stripped
        body_col = len(raw) - len(body)
        m = KEY_LINE.match(body) if body else None
        key: "str | None" = None if m is None else m.group("key").strip("\"'")
        value = "" if m is None else (m.group("value") or "").strip()

        if key is None and not is_item and stripped.endswith(":"):
            # Ends with a colon but is not a parseable key: a plain-scalar continuation
            # the block-scalar tracking above could not attribute to a parent. Legal
            # YAML, and the scan's only remaining false-positive class — which is why
            # check_file drops scan findings whenever the parse layer is available.
            findings.append(f"{no}: malformed mapping key {stripped!r}")

        if key is not None and not inside_flow:
            if is_item:
                # A sequence item opens a NEW mapping, so the previous item's key set
                # at this column has to be discarded first. Without this, two sibling
                # `- name: resume` / `- name: since` items read as one mapping with
                # `name` defined twice — the single biggest false-positive class in an
                # indent-walking YAML checker, and 20-some findings on this document.
                while stack and stack[-1][0] >= body_col:
                    stack.pop()
            while stack and stack[-1][0] > body_col:
                stack.pop()
            if not stack or stack[-1][0] < body_col:
                stack.append([body_col, set()])
            level = stack[-1]
            if key in level[1]:
                findings.append(f"{no}: duplicate key {key!r} at indent {body_col}")
            level[1].add(key)
            if BLOCK_SCALAR.match(value):
                block_at = indent

        # ---- structural tracking -----------------------------------------
        if key is None:
            pass
        elif body_col == 0:
            in_paths = key == "paths"
            current_path, current_family, current_method = None, None, None
            current_schema = None
        elif body_col == 2 and in_paths and key.startswith("/"):
            current_path, current_family, current_method = key, None, None
            current_schema = None
            facts["paths"].setdefault(current_path, {"methods": [], "line": no})
        elif body_col == 2:
            current_path, current_method = None, None
            current_family = key if key in COMPONENT_FAMILIES else None
            current_schema = None
            if current_family:
                facts["components_children"].setdefault(current_family, set())
        elif body_col == 4 and current_path is not None and key in METHODS:
            current_method = key
            facts["paths"][current_path]["methods"].append(
                {"method": key, "line": no, "operationId": None}
            )
        elif body_col == 4 and current_family is not None:
            facts["components_children"].setdefault(current_family, set()).add(key)
            if current_family == "schemas":
                current_schema = key
                facts["schema_shapes"].setdefault(
                    key, {"line": no, "properties": set(), "required": False}
                )

        # ---- schema shape (the pagination check's stdlib-only source) -----
        #
        # Two facts per schema feed check_scan: does it have a `nextCursor` property, and does it
        # declare a `required` list. Both are readable off the indent — a schema is the key at
        # column 4 under `schemas:`, its `required:` and `properties:` keys sit at column 6, and
        # the property names sit at column 8, or inside the flow text when `properties:` is written
        # inline (`properties: {a: 1}`). The parse layer reads the real tree and is exact; this is
        # what the degraded path can honestly claim without one.
        if key is not None and not inside_flow and current_schema is not None and body_col > 4:
            shape = facts["schema_shapes"][current_schema]
            if body_col == 6:
                if key == "required":
                    shape["required"] = True
                elif key == "properties":
                    if value.startswith("{"):
                        shape["properties"].update(FLOW_KEYS.findall(value))
                    else:
                        properties_block.add(current_schema)
            elif body_col == 8 and current_schema in properties_block:
                shape["properties"].add(key)

        if (
            current_path is not None and current_method is not None
            and body_col == 6 and key == "operationId" and value
        ):
            if value in facts["operation_ids"]:
                findings.append(
                    f"{no}: duplicate operationId {value!r} "
                    f"(first at {facts['operation_ids'][value]})"
                )
            else:
                facts["operation_ids"][value] = f"{current_path} {current_method}"
            for meth in facts["paths"][current_path]["methods"]:
                if meth["method"] == current_method:
                    meth["operationId"] = value

        ref = REF_RE.search(stripped)
        if ref:
            facts["refs"].append((ref.group(1), no))

        new_depth = max(0, flow_depth + flow_delta(stripped, inside_flow))
        flow_depth = new_depth

    for path, entry in facts["paths"].items():
        if not entry["methods"]:
            findings.append(
                f'{path} (line {entry["line"]}): path item declares no HTTP method'
            )
        for meth in entry["methods"]:
            if meth["operationId"] is None:
                findings.append(
                    f"{meth['line']}: {path} {meth['method']}: missing operationId"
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

    # The pagination check, scan edition. The parse layer (check_pagination) also verifies *which*
    # names the list carries; the scan records only whether the key exists, because a `required:`
    # written as a block sequence (`required:\n  - items`) has no value on the key's own line to
    # read. Presence is the half of the rule that regressed, and it is the half available here.
    for name, shape in (facts.get("schema_shapes") or {}).items():
        if "nextCursor" not in shape["properties"] or shape["required"]:
            continue
        findings.append(
            f'{shape["line"]}: schema {name!r} declares nextCursor but no `required` list — '
            f"a paginated envelope must name its array property, nextCursor and totalCount"
        )
    return findings


def ref_ok_doc(ref: str, doc: dict) -> tuple[bool, str]:
    """Resolve a local $ref against the loaded document.

    Same contract as ref_ok, but the answer comes from the parsed tree instead of
    the scan's regex-derived component list. That matters because the scan can only
    recognise a component child on a line that *looks* like a block key at indent 4;
    a parameter written inline (`MetricsStep: {name: step, in: query, …}`) is a real
    schema the scan never saw, and every $ref into it read as dangling. The parse
    layer is exact here, so check_document uses this and leaves ref_ok to the
    stdlib-only path.
    """
    if not ref.startswith("#"):
        return False, f"external ref {ref!r} (no $id mapping in this document)"
    parts = [_unescape(p) for p in ref[1:].split("/") if p]
    if not parts:
        return False, "empty local ref '#'"
    node = doc
    for p in parts:
        if isinstance(node, dict) and p in node:
            node = node[p]
        else:
            return False, "/".join(parts)
    return True, "/".join(parts)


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


def check_pagination(doc) -> list[str]:
    """Every paginated envelope must declare which of its fields are always on the wire.

    The rule the two correct envelopes (`SessionList`, `EventList`) set, and the one
    docs/api.md §1.4 states flatly — "responses carry `nextCursor` (null when exhausted) and
    `totalCount`", with no per-endpoint exception — is that a list response names all three of
    its fields in `required`. Five envelopes declared no list at all while `make lint` stayed
    green, and the cost is exactly what `generate.py` then does with a non-required field: it
    tags it `,omitempty`, so `totalCount` disappears from the body whenever the list is empty
    (0 is the zero value) and `nextCursor` disappears whenever the page is exhausted (nil
    pointer). A client reading an audit list that answers `{}` cannot tell "no entries" from
    "the server forgot the field" — which is the difference the two fields exist to encode.

    The check: for every object schema with a `nextCursor` property, `required` must exist and
    must name the schema's *own* array property plus `nextCursor` plus `totalCount`. The array
    property is named per resource on purpose — `items`, `tokens`, `users`, `revisions` — so the
    check reads each schema's property set rather than assuming `items`.
    """
    findings: list[str] = []
    for name, schema in ((doc.get("components") or {}).get("schemas") or {}).items():
        if not isinstance(schema, dict):
            continue
        props = schema.get("properties")
        if not isinstance(props, dict) or "nextCursor" not in props:
            continue  # not a paginated envelope — allOf shapes included
        must = {k for k, v in props.items() if isinstance(v, dict) and v.get("type") == "array"}
        must.add("nextCursor")
        if "totalCount" in props:
            must.add("totalCount")
        required = schema.get("required")
        if required is None:
            findings.append(
                f"schema {name!r}: paginated (declares nextCursor) but no `required` list — "
                f"expected [{', '.join(sorted(must))}]"
            )
            continue
        if not isinstance(required, list):
            findings.append(f"schema {name!r}: `required` is {type(required).__name__}, want a list")
            continue
        missing = sorted(must - {str(r) for r in required})
        if missing:
            findings.append(
                f"schema {name!r}: `required` omits {', '.join(missing)} — a paginated envelope "
                f"names its array property, nextCursor and totalCount"
            )
    return findings


def check_document(doc) -> list[str]:
    """Every check that needs the loaded document, run once over it.

    Takes no `facts`: the scan's regex-derived view of the document is an
    approximation of exactly this tree, and where the two disagree this one is
    right. That is why check_file drops the scan's findings when the parse layer
    succeeds instead of adding the two verdicts together.
    """
    findings: list[str] = []

    # --- operationIds: present once per operation, unique document-wide ---
    seen: dict[str, str] = {}
    for path, item in (doc.get("paths") or {}).items():
        if not isinstance(item, dict):
            findings.append(f"{path}: path item is not a mapping")
            continue
        # The scan's "declares no HTTP method" check, moved here so it survives the
        # scan's findings being dropped. A path the spec advertises but that answers
        # 405 on every verb is a route-table entry with no handler behind it, and
        # the typed client will still generate a call for it.
        if not any(m in item for m in METHODS):
            findings.append(f"{path}: path item declares no HTTP method")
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
        ok, what = ref_ok_doc(ref, doc)
        if not ok:
            findings.append(f"dangling $ref {ref!r} — nothing named {what}")

    # --- paginated envelopes: the `required` list (§1.4) --------------------
    findings.extend(check_pagination(doc))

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
        # Degraded path: the scan is the only layer running, so its findings gate as
        # best it can and the skip is announced rather than silently widening the gate.
        return findings + check_scan(facts) + ["# parse layer SKIPPED (PyYAML absent) — scan only"], True

    doc, err = parse(text)
    if err is not None:
        # The document will not load, so the parse layer has no tree to check. Keep
        # the scan's line-level findings — they are the only structural evidence
        # available when there is no document — alongside the load error.
        return findings + [f"parse: YAML load failed: {err}"], False
    if doc is None:
        return findings + ["parse: document is empty"], False

    # The parse succeeded, so the scan's findings are dropped rather than added.
    # Every check the scan makes has an exact version here: duplicate keys come from
    # the strict loader instead of an indent walk, $refs resolve against the real
    # tree via ref_ok_doc instead of a regex's idea of which components exist, and
    # the path/method inventory comes from the parsed mappings. Summing both layers
    # makes the gate fail on the *approximation*'s mistakes — which is how a document
    # two independent validators accept produced 50 findings, 48 of them artifacts of
    # the scanner (flow-style components it never registered, prose lines that happen
    # to end in a colon).
    return ["parse: " + f for f in check_document(doc)], False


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