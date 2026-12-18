#!/usr/bin/env python3
"""Generate internal/api/dto/dto.go from api/openapi.yaml's components.schemas.

WP6 (go-skeleton) owns this generator. docs/architecture.md §3 specifies the dto package as
"request/response types — the wire contract, generated from api/", so the generation path is
committed rather than hand-maintained: the spec is the source of truth (docs/api.md §1.1) and a
hand-copied struct is a second place for the contract to drift.

Usage:  python3 internal/api/dto/generate.py [--check]
  no flag  write dto.go
  --check  write to a temp file and fail if the committed dto.go differs (the CI gate shape)

Coverage of the OpenAPI shapes used by this spec:
  type: string | integer | number | boolean   -> string | int64 | float64 | bool
  type: [T, "null"]                           -> *T (JSON null is a real value here: ssh is
                                                 null for orca sessions, ws for cmux ones)
  $ref                                        -> the named type
  type: array, items: <schema>                -> []T (inline item schemas get a named type)
  type: object + properties                   -> struct (inline objects get a named type)
  type: object, no properties                 -> map[string]any (probes, details, env, before)
  {} (empty schema)                           -> any (DriftField.committed/live: any JSON)
  allOf: [$ref]                               -> type alias (LeaseWithToken)
  allOf: [$ref, {...}]                        -> struct embedding the ref plus extra fields
  type: string + enum                         -> named string type with const values (Role)
"""

from __future__ import annotations

import os
import re
import subprocess
import sys

try:
    import yaml
except ImportError as exc:  # pragma: no cover - PyYAML is a build tool in this repo already
    raise SystemExit("generate.py needs PyYAML (the same dependency as scripts/gen-licenses.py): %s" % exc)

HERE = os.path.dirname(os.path.abspath(__file__))
SPEC = os.path.normpath(os.path.join(HERE, "..", "..", "..", "api", "openapi.yaml"))
OUT = os.path.join(HERE, "dto.go")

# Initialisms, applied to the camel-case parts of a property name so the Go field matches
# house style (id -> ID, podIP -> PodIP, sshPort -> SSHPort).
INITIALISMS = {
    "id": "ID", "ip": "IP", "url": "URL", "uri": "URI", "api": "API", "cpu": "CPU",
    "ssh": "SSH", "ws": "WS", "tls": "TLS", "pvc": "PVC", "ttl": "TTL", "etag": "ETag",
    "http": "HTTP", "https": "HTTPS", "uid": "UID", "os": "OS", "k8s": "K8s",
    "json": "JSON", "yaml": "YAML", "oidc": "OIDC", "rbac": "RBAC", "csi": "CSI",
    "ns": "NS", "qos": "QoS", "ipv4": "IPv4", "ipv6": "IPv6", "dns": "DNS",
}

SCALARS = {"string": "string", "integer": "int64", "number": "float64", "boolean": "bool"}

# JSON-Schema keywords that can never be a property name, even when their value is a mapping.
# (`type`, `format`, `enum` etc. *are* legitimate property names in this spec — WsFrame.type,
# SessionCondition.type — so the list stays short and the real rule is the type check in struct().)
ALWAYS_KEYWORDS = {"additionalProperties", "nullable", "deprecated", "readOnly", "writeOnly",
                   "x-go-name", "x-internal"}

# JSON-Schema keywords that appear as keys. A `properties` map holding one of these with a
# non-schema value (api/openapi.yaml's Error.error does this with `additionalProperties: true`)
# is a keyword written where a property belongs — skip it rather than invent a field.


def go_name(key: str) -> str:
    """`sessionId` -> `SessionID`, `podIP` -> `PodIP`, `sshPort` -> `SSHPort`."""
    parts = re.findall(r"[A-Z]+(?![a-z])|[A-Z][a-z]*|[a-z]+|[0-9]+", key)
    if not parts:
        return re.sub(r"[^A-Za-z0-9]", "", key).title() or "Value"
    out = []
    for i, part in enumerate(parts):
        low = part.lower()
        if low in INITIALISMS:
            out.append(INITIALISMS[low])
        elif i == 0:
            out.append(part[:1].upper() + part[1:])
        else:
            out.append(part[:1].upper() + part[1:])
    name = "".join(out)
    return name if name[0].isalpha() or name[0] == "_" else "V" + name


def one_line(text: str) -> str:
    """Collapse a YAML description into a single safe Go comment line."""
    text = re.sub(r"\s+", " ", (text or "").strip()).replace("`", "'")
    return text.strip()


class Generator:
    def __init__(self, schemas: dict):
        self.schemas = schemas
        self.out: list[str] = []          # emitted type declarations, in spec order
        self.emitted: set[str] = set()    # names already declared (dedup)
        self.descriptions: dict[str, str] = {}

    # -- naming -----------------------------------------------------------------

    def unique(self, base: str) -> str:
        name, n = base, 2
        while name in self.emitted or name in self.schemas:
            name = f"{base}{n}"
            n += 1
        self.emitted.add(name)
        return name

    # -- type resolution --------------------------------------------------------

    def struct(self, name: str, props: dict, required: list, embeds: list, desc: str) -> str:
        """Declare `name` as a struct from a properties map; return the type name."""
        self.emitted.add(name)
        self.descriptions[name] = one_line(desc)
        lines = [f"type {name} struct {{"]
        for emb in embeds:
            lines.append(f"\t{emb}")
        for key, sub in props.items():
            # A property value is always a schema mapping. api/openapi.yaml writes
            # `additionalProperties: true` *inside* Error.error's `properties` block (it belongs
            # beside `type`), so a non-mapping value — or a keyword that can never be a property
            # name — is a keyword, not a field, and is skipped.
            if key in ALWAYS_KEYWORDS or not isinstance(sub, dict):
                continue
            ftype = self.type_of(sub, self.child_name(name, key))
            # `required` means the property is always present on the wire — totalCount at
            # zero, `ready: false`, a scale to 0 replicas. `,omitempty` would silently drop
            # it at its zero value, and the receiver cannot tell the difference. So a
            # required field takes the bare tag; only optional fields get `,omitempty`.
            tag = key if key in required else f"{key},omitempty"
            lines.append(f"\t{go_name(key)} {ftype} `json:\"{tag}\"`")
        lines.append("}")
        self.out.append("\n".join(lines))
        return name

    @staticmethod
    def child_name(parent: str, key: str) -> str:
        """Name for a type generated from a field: `<Parent><Field>`.

        `Error.error` is the one degenerate case — `ErrorError` reads as a typo, so the field
        that mirrors its parent's name gets `<Parent>Detail` (api.md §1.3's inner object)."""
        field = go_name(key)
        return f"{parent}Detail" if field == parent else f"{parent}{field}"

    def type_of(self, schema, ctx: str) -> str:
        """Go type expression for `schema`; declares extra named types as needed.

        `ctx` is the name a nested type would get if it needs one (<Parent><Field>)."""
        if schema is None or isinstance(schema, bool):
            return "any"
        if isinstance(schema, str):
            return "any"
        if "$ref" in schema:
            return os.path.basename(schema["$ref"])
        if "allOf" in schema:
            refs = [s for s in schema["allOf"] if isinstance(s, dict) and "$ref" in s]
            inline = [s for s in schema["allOf"] if isinstance(s, dict) and "$ref" not in s]
            if refs and not inline:
                return os.path.basename(refs[0]["$ref"])
            if refs and inline:
                props = {}
                for s in inline:
                    props.update(s.get("properties") or {})
                return self.struct(ctx, props, [], [os.path.basename(r["$ref"]) for r in refs],
                                   schema.get("description", ""))
            return "any"
        typ = schema.get("type")
        if isinstance(typ, list):
            nullable = "null" in typ
            base = [t for t in typ if t != "null"]
            inner = self.type_of({"type": base[0]} if len(base) == 1 and base[0] in SCALARS
                                 else (base[0] if isinstance(base[0], str) else schema), ctx)
            if base and base[0] == "object" and schema.get("properties"):
                inner = "*" + self.struct(ctx, schema["properties"], schema.get("required", []),
                                          [], schema.get("description", ""))
            return inner if not nullable else (inner if inner.startswith("*") else "*" + inner)
        if typ == "string":
            return "string"
        if typ == "integer":
            return "int64"
        if typ == "number":
            return "float64"
        if typ == "boolean":
            return "bool"
        if typ == "array":
            # The item type keeps the field's own name (`Series` -> `[]...Series`): English
            # depluralisation ("series" -> "serie") costs more than it buys for a generated name.
            return "[]" + self.type_of(schema.get("items"), ctx)
        if typ == "object":
            props = schema.get("properties")
            if props:
                return self.struct(ctx, props, schema.get("required", []), [],
                                   schema.get("description", ""))
            return "map[string]any"
        if schema.get("properties"):
            return self.struct(ctx, schema["properties"], schema.get("required", []), [],
                               schema.get("description", ""))
        return "any"

    # -- top-level schemas ------------------------------------------------------

    def emit(self, name: str, schema: dict) -> None:
        desc = one_line(schema.get("description", ""))
        enum = schema.get("enum")
        if schema.get("type") == "string" and enum:
            self.emitted.add(name)
            lines = [f"// {name} — {desc}" if desc else f"// {name}."]
            lines.append(f"type {name} string")
            lines.append("const (")
            for value in enum:
                const = f"{name}{go_name(str(value))}"
                lines.append(f'\t{const} {name} = "{value}"')
            lines.append(")")
            self.out.append("\n".join(lines))
            return
        if schema.get("type") in SCALARS and "properties" not in schema and "allOf" not in schema:
            self.emitted.add(name)
            base = SCALARS[schema["type"]]
            note = f" ({one_line(schema.get('format', ''))})" if schema.get("format") else ""
            self.out.append(f"// {name} — {desc or 'scalar alias'}{note}\ntype {name} = {base}")
            return
        if "allOf" in schema:
            refs = [s for s in schema["allOf"] if isinstance(s, dict) and "$ref" in s]
            inline = [s for s in schema["allOf"] if isinstance(s, dict) and "$ref" not in s]
            if refs and not inline:
                self.emitted.add(name)
                target = os.path.basename(refs[0]["$ref"])
                self.out.append(f"// {name} — {desc or f'alias of {target}'}\ntype {name} = {target}")
                return
            self.struct(name, self.merge_props(inline), [],
                        [os.path.basename(r["$ref"]) for r in refs], desc)
            return
        if schema.get("type") == "object" and not schema.get("properties"):
            self.emitted.add(name)
            self.out.append(f"// {name} — {desc or 'free-form object'}\ntype {name} = map[string]any")
            return
        self.struct(name, schema.get("properties") or {}, schema.get("required", []), [], desc)

    @staticmethod
    def merge_props(inline: list) -> dict:
        props: dict = {}
        for s in inline:
            props.update(s.get("properties") or {})
        return props

    def run(self) -> str:
        header = """// Code generated by internal/api/dto/generate.py from api/openapi.yaml. DO NOT EDIT.
//
// The wire contract as Go types (docs/api.md §1.1, docs/architecture.md §3: "request/response
// types — the wire contract, generated from api/"). api/openapi.yaml is the source of truth and
// this file is its transcription; regenerate instead of editing:
//
//\tpython3 internal/api/dto/generate.py
//
// Field nullability follows the spec: a `type: [T, "null"]` property becomes *T because JSON null
// is a real value here (ssh is null for orca sessions, ws for cmux ones — api.md §4.1).

package dto
"""
        for name, schema in self.schemas.items():
            if name in self.emitted:
                continue
            self.emit(name, schema if isinstance(schema, dict) else {})
        return header + "\n" + "\n\n".join(self.out) + "\n"


def gofmt(src: str) -> str:
    """Format through the real gofmt so the committed file satisfies `make fmt` as generated.

    Without this the generator emits unaligned struct fields and the committed file only passes
    gofmt after a manual second step — which is how a generated file drifts from its generator."""
    try:
        proc = subprocess.run(["gofmt"], input=src, capture_output=True, text=True, check=True)
    except (OSError, subprocess.CalledProcessError):
        return src  # no gofmt on PATH: emit as-is rather than failing the build
    return proc.stdout


def main(argv: list[str]) -> int:
    check = "--check" in argv
    with open(SPEC, encoding="utf-8") as fh:
        doc = yaml.safe_load(fh)
    src = gofmt(Generator(doc["components"]["schemas"]).run())
    if check:
        current = open(OUT, encoding="utf-8").read() if os.path.exists(OUT) else ""
        if current != src:
            print("FAIL: internal/api/dto/dto.go is stale — run python3 internal/api/dto/generate.py")
            return 1
        print("ok: internal/api/dto/dto.go matches api/openapi.yaml")
        return 0
    with open(OUT, "w", encoding="utf-8") as fh:
        fh.write(src)
    print(f"wrote {OUT} ({len(src.splitlines())} lines)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
