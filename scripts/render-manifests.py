#!/usr/bin/env python3
"""Render deploy/templates/*.yaml.tmpl into deploy/plain-yaml/*.yaml.

The templates carry five placeholders (deployment.md §6.4 / §11.1 runbook):

    __VERSION__        the release version            (CMXW_VERSION)
    __IMAGE__          image reference                 (CMXW_IMAGE)
    __IMAGE_DIGEST__   64-hex digest                   (CMXW_IMAGE_DIGEST, optional)
    __LB_IP__          the MetalLB Service IP          (CMXW_LB_IP)
    __FREEIDP_CA_PEM__ the freeidp CA, base64 body    (CMXW_FREEIDP_CA_FILE)

Image reference rules:

  - CMXW_IMAGE may be a repo (`10.10.111.134:5000/ade-sandbox/cmux-manager-web`) or a
    full ref with tag. When CMXW_IMAGE_DIGEST is given and CMXW_IMAGE carries no
    `@`, the digest is appended (`repo@sha256:...`) — the roll-runbook form, where
    the Deployment is pinned by the digest `make push-local` just printed.
  - CMXW_IMAGE_DIGEST accepts 64-hex with or without the `sha256:` prefix.
  - CMXW_LB_IP defaults to the pool address documented in §6.5; from the roll runbook
    it is the live Service's IP.

CA rules:

  - CMXW_FREEIDP_CA_FILE is a path to the PEM (public material, committed at
    deploy/freeidp-ca.pem; §11.2 lists the seeding path as undecided and this is one
    answer to it). The template supplies the `-----BEGIN/END CERTIFICATE-----` lines
    itself and puts the placeholder between them, so the value substituted here is the
    base64 body only — the armor is read off the file and dropped. The committed
    10-config.yaml previously shipped a doubled BEGIN line, i.e. an already-armored PEM
    pasted into a slot that was armored, and `openssl x509` could not load the result;
    deriving the body rather than accepting a pasted value is what keeps that shape from
    coming back. The body is base64-validated before it is written.

Output files drop the `.tmpl` suffix: 00-rbac.yaml.tmpl -> 00-rbac.yaml. The rendered
tree is committed; `make render-check` re-renders and fails on any diff, so the output
must be byte-deterministic: templates are substituted in place and no timestamps are
written.

Fails loudly when the input tree is missing: deploy/** is owned by the deploy work
package this wave, so an absent deploy/templates/ means "not there yet" and must say
so, not exit 0 over zero templates.

Stdlib only, deliberately: this runs on the cluster-adjacent laptops and in CI where
PyYAML is not promised.
"""

import base64
import os
import re
import sys

REPO_ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
TMPL_DIR = os.path.join(REPO_ROOT, "deploy", "templates")
OUT_DIR = os.path.join(REPO_ROOT, "deploy", "plain-yaml")

# §6.5's documented address for *this* app's LoadBalancer (pool serv-net). Not
# 10.10.111.139 — that is cmux-dev's Service, a different workload sharing the pool.
DEFAULT_LB_IP = "10.10.111.143"

HEXD64 = re.compile(r"^[0-9a-fA-F]{64}$")
LEFTOVER = re.compile(r"__[A-Z0-9_]+__")


def fail(msg):
    print("render-manifests: FAIL: " + msg, file=sys.stderr)
    sys.exit(1)


def normalize_digest(raw):
    d = raw.strip()
    if d.startswith("sha256:"):
        d = d[len("sha256:"):]
    if not HEXD64.match(d):
        fail("CMXW_IMAGE_DIGEST {!r} is not 64 hex characters".format(raw))
    return d


def load_ca_body(path):
    """Return the base64 body of the PEM at `path`, without its armor lines.

    The template supplies the armor and puts __FREEIDP_CA_PEM__ between the two lines,
    so the value is the body only. Handing that slot a whole armored PEM is what doubled
    the BEGIN line in the committed 10-config.yaml and left a certificate no TLS client
    could load; deriving the body from the file makes that shape impossible to reproduce,
    and the base64 check fails the next bad paste instead of shipping it.
    """
    try:
        with open(path, encoding="utf-8") as fh:
            raw = fh.read()
    except OSError as exc:
        fail("CMXW_FREEIDP_CA_FILE {!r} cannot be read: {}".format(path, exc))

    lines = [ln.strip() for ln in raw.replace("\r", "").split("\n")]
    body = [ln for ln in lines if ln and not ln.startswith("-----")]
    if not body:
        fail("CMXW_FREEIDP_CA_FILE {!r} has no base64 body between armor lines".format(path))
    try:
        base64.b64decode("".join(body), validate=True)
    except Exception as exc:
        fail("CMXW_FREEIDP_CA_FILE {!r} is not valid base64: {}".format(path, exc))
    return "\n".join(body)


def substitute(text, subs):
    """Replace every placeholder in `subs`, re-indenting multi-line values.

    A YAML block scalar's content all sits at one column, so a multi-line value going
    into an indented slot needs its continuation lines indented to that slot's column.
    Plain str.replace puts them at column 0 and breaks the scalar, which is why the CA
    needs more than a replace. Single-line values — version, image, digest, LB IP — come
    back byte-identical to what str.replace would produce.
    """
    for key, value in subs.items():
        pattern = re.compile(r"(?P<ind>[ \t]*)?" + re.escape(key))

        def repl(match, key=key, value=value):
            # The match swallows the line's leading whitespace, so it has to be put back
            # in front of the value's first line — otherwise a placeholder alone on a
            # line (the CA slot) loses its indentation and the block scalar breaks. For a
            # placeholder that sits after `key: ` the group is empty, so nothing changes.
            indent = match.group("ind") or ""
            lines = value.split("\n")
            out = [indent + lines[0]]
            for line in lines[1:]:
                out.append(indent + line if line.strip() else "")
            return "\n".join(out)

        text = pattern.sub(repl, text)
    return text


def main():
    version = os.environ.get("CMXW_VERSION", "").strip()
    image = os.environ.get("CMXW_IMAGE", "").strip()
    digest = os.environ.get("CMXW_IMAGE_DIGEST", "").strip()
    lb_ip = os.environ.get("CMXW_LB_IP", "").strip() or DEFAULT_LB_IP
    ca_file = os.environ.get("CMXW_FREEIDP_CA_FILE", "").strip()

    if not version:
        fail("CMXW_VERSION is empty — `make render` sets it from VERSION (git describe)")
    if not image:
        fail("CMXW_IMAGE is empty — `make render` sets it from IMAGE_REPO")
    if not ca_file:
        fail(
            "CMXW_FREEIDP_CA_FILE is empty — `make render` defaults it to "
            "deploy/freeidp-ca.pem; 10-config.yaml.tmpl needs it and an unset value "
            "cannot be substituted"
        )
    if "@" in image and digest:
        fail("CMXW_IMAGE already carries an '@' digest and CMXW_IMAGE_DIGEST was also given")

    if digest:
        image = "{}@sha256:{}".format(image, normalize_digest(digest))

    rel_tmpl = os.path.relpath(TMPL_DIR, REPO_ROOT)
    if not os.path.isdir(TMPL_DIR):
        fail(
            "{} is missing — the deploy package (WP3) owns it this wave; "
            "nothing was rendered".format(rel_tmpl)
        )

    templates = sorted(f for f in os.listdir(TMPL_DIR) if f.endswith(".yaml.tmpl"))
    if not templates:
        fail(
            "{} contains no *.yaml.tmpl — the deploy package (WP3) owns it this wave; "
            "nothing was rendered".format(rel_tmpl)
        )

    os.makedirs(OUT_DIR, exist_ok=True)
    subs = {
        "__VERSION__": version,
        "__IMAGE__": image,
        "__IMAGE_DIGEST__": digest,
        "__LB_IP__": lb_ip,
        "__FREEIDP_CA_PEM__": load_ca_body(ca_file),
    }

    wrote = 0
    for name in templates:
        src = os.path.join(TMPL_DIR, name)
        dst = os.path.join(OUT_DIR, name[: -len(".tmpl")])
        text = open(src, encoding="utf-8").read()
        text = substitute(text, subs)
        leftover = LEFTOVER.search(text)
        if leftover:
            line = text[: leftover.start()].count("\n") + 1
            fail(
                "{}:{}: unknown placeholder {} left after substitution".format(
                    os.path.relpath(src, REPO_ROOT), line, leftover.group(0)
                )
            )
        with open(dst, "w", encoding="utf-8") as fh:
            fh.write(text)
        wrote += 1
        print("rendered " + os.path.relpath(dst, REPO_ROOT))

    print(
        "{} manifest(s); version={} lb_ip={} image={}".format(
            wrote, version, lb_ip, image
        )
    )


if __name__ == "__main__":
    main()