#!/usr/bin/env python3
"""Render deploy/templates/*.yaml.tmpl into deploy/plain-yaml/*.yaml.

The templates carry four placeholders (deployment.md §6.4 / §11.1 runbook):

    __VERSION__        the release version            (CMXW_VERSION)
    __IMAGE__          image reference                 (CMXW_IMAGE)
    __IMAGE_DIGEST__   64-hex digest                   (CMXW_IMAGE_DIGEST, optional)
    __LB_IP__          the MetalLB Service IP          (CMXW_LB_IP)

Image reference rules:

  - CMXW_IMAGE may be a repo (`10.10.111.134:5000/ade-sandbox/cmux-manager-web`) or a
    full ref with tag. When CMXW_IMAGE_DIGEST is given and CMXW_IMAGE carries no
    `@`, the digest is appended (`repo@sha256:...`) — the roll-runbook form, where
    the Deployment is pinned by the digest `make push-local` just printed.
  - CMXW_IMAGE_DIGEST accepts 64-hex with or without the `sha256:` prefix.
  - CMXW_LB_IP defaults to the pool address documented in §6.5; from the roll runbook
    it is the live Service's IP.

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

import os
import re
import sys

REPO_ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
TMPL_DIR = os.path.join(REPO_ROOT, "deploy", "templates")
OUT_DIR = os.path.join(REPO_ROOT, "deploy", "plain-yaml")

DEFAULT_LB_IP = "10.10.111.139"  # §6.5's documented pool address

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


def main():
    version = os.environ.get("CMXW_VERSION", "").strip()
    image = os.environ.get("CMXW_IMAGE", "").strip()
    digest = os.environ.get("CMXW_IMAGE_DIGEST", "").strip()
    lb_ip = os.environ.get("CMXW_LB_IP", "").strip() or DEFAULT_LB_IP

    if not version:
        fail("CMXW_VERSION is empty — `make render` sets it from VERSION (git describe)")
    if not image:
        fail("CMXW_IMAGE is empty — `make render` sets it from IMAGE_REPO")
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
    }

    wrote = 0
    for name in templates:
        src = os.path.join(TMPL_DIR, name)
        dst = os.path.join(OUT_DIR, name[: -len(".tmpl")])
        text = open(src, encoding="utf-8").read()
        for k, v in subs.items():
            text = text.replace(k, v)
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