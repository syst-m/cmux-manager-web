# Wave 0 — ground truth (verified 2026-12-18)

Step 0 of the execution loop: re-derive the current state by running the plan's own verification
commands rather than trusting its status section. Everything below was queried live from the
cluster on 2026-12-18 as `system:serviceaccount:ade-sandbox:cmux-dev`, not read out of a doc.

## Confirmed — `plan.md` §1.2's evidence table holds up

| Claim in `plan.md` §1.2 | Queried 2026-12-18 | Verdict |
|---|---|---|
| Build identity is `system:serviceaccount:ade-sandbox:cmux-dev` | `kubectl auth whoami` → same, UID `20d1ae84-…` | ✅ exact |
| `cmux-dev` live requests/limits `4 CPU / 16Gi` | `4` / `16Gi` | ✅ exact |
| `orca-dev` live `1 CPU / 2Gi` → `4 / 8Gi` | requests `1`/`2Gi`, limits `4`/`8Gi` | ✅ exact |
| freeidp at `10.10.111.140:443` | `svc/freeidp` LoadBalancer, EXTERNAL-IP `10.10.111.140`, 443 | ✅ exact |
| Registry `10.10.111.134:5000`, plain HTTP | `svc/local-registry-lb` EXTERNAL-IP `10.10.111.134`, 5000 | ✅ exact |
| `ade-sandbox` holds exactly `cmux-dev-0` + `orca-dev-0`, both Running | both `1/1 Running` | ✅ |
| PVCs 68d old, 120Gi | `workspace-cmux-dev-0` + `workspace-orca-dev-0`, 120Gi, iscsi-ext4, **69d** | ✅ (age +1d, stale by a day) |

The two drift rows — the argument for the whole product — are exactly right, so success criterion 5
("flags the `4 CPU/16Gi` vs `500m/2Gi` drift as a diff") rests on real numbers.

## Finding 1 — the Secret/ConfigMap inventory is wrong, and four objects are new

`plan.md` §1.2 says **5 Secrets + 5 ConfigMaps**. Actual, excluding `kube-root-ca.crt`:

- **Secrets: 3**, not 5 — `ade-agent-keys` (4 keys), `cmux-ssh-host-key`, `cmux-ssh-key`.
  The doc's own list names only three unique names, so the count was never derived from the list.
- **ConfigMaps: 6**, not 5. The doc knows `ade-agent-env` and `ade-agent-files`. Four exist that
  the docs never mention:

| ConfigMap | Age | Why it matters |
|---|---|---|
| `claude-user-config` | 3d | not in the v1 config-viewer inventory (plan 1.8) |
| `claude-agents` | 3d | not in the inventory |
| `claude-skills` | 2d | not in the inventory |
| `sandbox-sessionctl` | **19h** | appeared with the 19h-old pods — the sandbox was restructured after the docs were written |

The pods are 19h old while their PVCs are 69d old, so the StatefulSet pods were recreated ~19h ago
and `sandbox-sessionctl` came with that. **The v1 config viewer's inventory (plan 1.8 lists exactly
`ade-agent-env` / `ade-agent-files` / `ade-agent-keys`) is now incomplete** — it should enumerate
what's actually mounted, not a hardcoded trio. Worth a v1 scope note rather than a redesign.

## Finding 2 — `kubectl get svc -A` is Forbidden for the build identity

`plan.md` §1.2 cites `kubectl get svc -A` as the source for the cluster-inventory row. That command
now returns `Error from server (Forbidden): services is forbidden: … cannot list resource
"services" in API group "" at the cluster scope`. The *facts* in that row are correct — every
namespace it lists exists (`freeidp`, `registry-ns`, `metallb-system`, `monitoring`, `cnpg-system`,
`cert-manager` all confirmed via `kubectl get ns`) — but the cited command cannot have produced them
from this identity. Services are listable only within `ade-sandbox`, which is exactly the
namespaced-only RBAC the doc describes elsewhere.

This **confirms plan.md §7 risk row 1 from the opposite side**: the manager must not borrow
`cmux-dev`'s identity, and `deployment.md` §6.2's own ServiceAccount is not a nicety. It also means
the app cannot answer "what Services exist" cluster-wide with cmux-dev's RBAC — it needs its own
Role scoped to what it actually renders.

## Finding 3 — the Connect panel's address is wrong, and the port assumption is too narrow

The live Services in `ade-sandbox`:

| Service | Type | Address |
|---|---|---|
| `cmux-dev-lb` | LoadBalancer | **`10.10.111.139:2222`** |
| `orca-dev-lb` | LoadBalancer | **`10.10.111.138:6768`** |
| `cmux-dev`, `orca-dev` | ClusterIP (headless, STS-governing) | — |

Two problems in the spec:

1. `ux.md`'s machine-detail wireframe and `plan.md` 1.7 both show `cmux@10.10.111.141:2222`. The
   live cmux LB is **`10.10.111.139`**. `.141` appears in no service. Success criterion 4 is
   "the Connect panel's cmux command, pasted on a Mac, connects" — a wrong IP fails it outright.
2. `plan.md` 1.7 generalises the connect string as `cmux ssh -p 2222 cmux@<ip>`, one port. Orca is
   on **6768**, not 2222. The Connect panel must derive the port per runtime rather than assume 2222.

This is a fix to `ux.md` / `plan.md` and to the mockups that copy them — see the mockups package.

## Finding 4 — MetalLB pool not queryable as written

`kubectl get ippools.metallb.io -A` → `the server doesn't have a resource type "ippools" in group
"metallb.io"`. The docs specify pool `serv-net` (architecture.md §8) and MetalLB is confirmed
present via `kubectl get ns`. Either the CRD is on the older `networking.k8s.io` /
`IPAddressPool` API or the CRDs aren't visible to this identity. **Unverified**: whether the
`serv-net` pool has a free address for the manager's own LoadBalancer — the app needs exactly one
IP (README, "one LoadBalancer IP"), and pool exhaustion is the kind of thing that surfaces on first
deploy, not at review.

## Repo state at wave 0

- `main` had **zero commits** before this wave; the entire tree was untracked. Committed as
  `ece5703` (docs set + scripts) and `411d775` (work packages).
- No git remote configured; no git `user.name`/`user.email` in this repo. Set locally to
  `Frank Ellis <frank.r.ellis@gmail.com>`, matching `freeidp` and `pgsql-insights`.
- Branch topology swept: `main` only, no remotes, so no dormant unmerged work to recover.
- Toolchain present: `go 1.26.8`, `node v24.21.0`, `npm 11.19.0`, `vite 8.4.4`. **No `docker`**
  in this pod (the docs say so; `ade-sandbox-deploy` builds from the laptop, `kaniko-builds` from
  inside the pod).
- `docs/README.md` lists 8 mockups; 4 existed. The 4 missing ones are wave 1's mockups package.
- `design.md` §7 names `scripts/palette-check.sh` and `scripts/validate_palette.js`; neither
  existed. Folded into the scaffold-root package.
