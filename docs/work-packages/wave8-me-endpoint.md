# WP8 — the `/api/v1/me` seam: giving the SPA's identity read a spec entry

Wave 3. Single owner, on purpose: this is a **seam**, not a feature. One endpoint's existence is
recorded in five places that currently disagree, and all five are owned by different merged
packages (WP4's `api/` + `docs/`, WP6's `internal/`, WP7's `web/`). An agent that edits three of
the five leaves a fourth disagreement behind, which is the failure mode this whole repo is
structured to avoid.

## Goal

Close **B1** properly. WP7 closed the *client* half of B1 in `5fb3e4c` — `loadSession()` no longer
treats every failure as "logged out" — but the root cause is still open and WP7 said so
explicitly in the code they shipped (`web/src/api/client.ts:275-283`):

> B1: the spec's 45 paths contain no whoami endpoint — `POST /api/v1/login/local` answers
> `LoginResult` and the OIDC callback answers a 302. The SPA needs the identity (avatar, role
> gating, Settings), so this is the URL M3 must add to api/openapi.yaml; see the WP7 report's
> FOLLOW-UPS.

The spec has no `GET /api/v1/me`, `docs/api.md` has no row for it, and `internal/api` has no route
for it. The client calls it anyway. So a deployed v1 binary answers **404** to the one request the
SPA makes before rendering anything, and every logged-in user sees the error arm WP7 built.

This package adds the endpoint to all five places in one commit, so the contract is coherent again.

## You own

- `api/openapi.yaml` — add the 46th path.
- `docs/api.md` — the index row, and the §2 body section for it if the doc's structure has one.
- `internal/auth/routes.go` — the route-table row.
- `internal/api/router.go` and the resource-group file that should own the handler — the handler.
- `internal/api/dto/` — the response type (see the schema rule below).
- `internal/api/router_test.go` — the path-count assertion (see the tripwires section).
- `web/src/api/client.ts` — the B1 comment block at lines 275-283, and the method if its URL changes.
- `web/src/api/client.test.ts` — the B1 tripwire (see the tripwires section).
- `web/dist/**` — only if the `web/src` change alters build output; run `make dist-check` and
  commit the rebuild in the same commit if it does.

## You do not touch

- `go.mod`, `go.sum`, `docs/licenses/**` — no dependency changes here. If you think you need one,
  that is a FOLLOW-UPS item, not an edit.
- `web/src/api/types.ts` — WP7's, merged, and its `User` interface is already correct. Import it.
- `deploy/**`, root files (`Makefile`, `Dockerfile`, `.golangci.yml`, `.github/**`, `scripts/**`).
- Everything else under `web/src/` — the pages already consume `api.me()`; they need no change.

## The one contract you must not bend

`docs/api.md` is the source and `api/openapi.yaml` is its machine-readable form. **Do not invent a
response shape.** The spec already has the schema you need:

- `api/openapi.yaml` `components.schemas.User` exists (it is what `UserListResponse` `$ref`s at
  line 2312, and `web/src/api/types.ts:500` already mirrors it).
- So `GET /api/v1/me` answers `{$ref: "#/components/schemas/User"}`. Not a new `MeResponse`
  schema, not a subset, not a superset. If you believe `User` is the wrong shape for a whoami
  response, say so in FOLLOW-UPS rather than forking a second user type — two user schemas in one
  spec is the seam M3 inherits.

## The numbering decision, already made for you

`docs/api.md`'s index has exactly **38 rows** and `api/openapi.yaml` has **45 paths / 47
operations** with **48 `x-index-row:` values** — rows cover more than one path (row 1 is
`/healthz` *and* `/api/v1/healthz`, row 34 is `/api/v1/query` *and* `/api/v1/query_range`), which
is why the three counts differ. That is pre-existing and not yours to reconcile.

**Add `/api/v1/me` as row 39, at the end of the index. Do not renumber rows 1–38.**

Reason, so you can defend it: inserting it in section order (it belongs with the auth rows, after
row 4) means renumbering 34 index rows *and* 48 `x-index-row:` back-pointers in the spec, an ~82-line
mechanical diff whose only effect is ordering — and every prose reference to "row N" elsewhere in
`docs/` goes stale with it. `x-index-row` is a back-pointer, not an ordering constraint. Put the
number in the new path's extension block and accept that the table's last row is an identity
endpoint. If the docs want section ordering, that is a separate, purely-mechanical package.

## The two tripwires that must change, and how

These exist to make exactly this change loud. Read them before editing; both fail *on purpose*.

1. **`internal/api/router_test.go:152-155`** —
   ```go
   if len(paths) != 45 {
       t.Errorf("embedded spec declares %d paths, the contract says 45", len(paths))
   }
   ```
   Adding a 46th path fails this. Update the count to 46 **and** the message's literal, so the two
   agree. This is the only line of that test your change should touch — the spec↔table comparison
   itself must keep passing on its own merits, not be weakened.

2. **`web/src/api/client.test.ts:260`** — the B1 exception:
   ```ts
   if (e.specPath === '/api/v1/me') {
     expect(spec.paths['/api/v1/me'], `${e.method}: the spec gained /api/v1/me — update this row`).toBeUndefined();
     continue;
   }
   ```
   This asserts the spec has *no* `/api/v1/me`, and its own message tells you what to do when the
   spec gains one. **Delete the whole `if` block.** The method then gets checked by the same code
   path as the other 44 methods — which is the point of B1's fix. Do not replace it with a
   different special case.

   Then check `web/src/api/client.test-d.ts`: it has 45 `Declared` entries and a
   `Methods = Expect<Equals<keyof Declared, keyof typeof api>>` assertion at line 145. If you
   change the client's method set, that assertion is what catches it. Adding the spec path should
   **not** change `keyof typeof api` (the method already exists), so `client.test-d.ts` should need
   no edit — verify that rather than assuming it.

## Verification — run all of it, report the real output

```sh
cd <worktree>
go build ./... && go vet ./... && gofmt -s -l cmd internal   # build/vet clean, gofmt silent
go test ./... -count=1                                        # internal/api must pass incl. the 46
golangci-lint run ./...                                       # v1.64.8; currently 0 findings — keep it 0
python3 scripts/check-openapi.py                              # must stay green on the edited spec
npm --prefix web ci --no-audit --no-fund
npm --prefix web run typecheck
npm --prefix web test -- --run                                # 58 tests now incl. the un-skipped row
make dist-check                                               # rebuild; commit web/dist if it moved
make first-paint-check                                        # budget 300 KB gz
make licenses-check                                           # must stay green with no dep change
```

Then prove the endpoint actually answers, which no unit test above does:

```sh
make build && ./bin/cmxweb serve --config <a config> --auth-metrics=none &
curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:<port>/api/v1/me   # must NOT be 404
```

A 200, 401, or the stub's own body is success. **A 404 means the route was not registered** and the
package is not done, whatever the tests say.

## Hand forward to M3

The exact `dto` type name for the whoami response, the handler's signature, and whether the stub
returns a real `User` or a placeholder — M3 fills bodies against that, and `web/src/api/types.ts`'s
`User` is what the SPA will keep deserialising regardless of what the stub returns.
