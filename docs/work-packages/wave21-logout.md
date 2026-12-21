# WP61 — the app has no logout: no spec row, no route, and `SessionStore.Clear` has zero non-test callers (F10)

**Owner:** deep-coder · **Wave:** 21 · **Base:** `main` @ `13c99a9`

## What this is

Cut from a finding, not from the register's wording. F10 says *"a Clear-only logout leaves the
session valid server-side"* and blames the missing combined method. The reality is one step worse, and
the difference changes the work — so verify all five of these before implementing anything:

| Check | Result at `13c99a9` |
|---|---|
| `grep -i logout docs/api.md` | one prose hit, in §2.7: *"a failed read that is not a 401 is an error state, not a logout"*. **No logout row in the 39-row endpoint index** — row 39 is `GET /api/v1/me`. |
| `grep -i logout api/openapi.yaml` | **zero hits.** 49 paths, none of them a logout. |
| `grep -n '/login' internal/auth/routes.go` | `/login`, `/login/callback`, `POST /api/v1/login/local` — all `GroupOpen`. **No logout entry.** |
| `grep -rn '\.Clear(' --include='*.go' internal/ cmd/ \| grep -v _test` | **zero hits.** `SessionStore.Clear` (`session.go:217`) is never called outside tests. |
| `grep -rn 'logout\|signOut' web/src --include='*.ts*'` | **zero hits** outside a test comment. The SPA renders no sign-out control. |

So the app cannot log out. A user who authenticates holds that session until it expires, and the one
function that would end it — `Clear`, which correctly does the browser half with `MaxAge -1` plus an
epoch expiry — is dead code that only tests exercise. `Revoke(id)` at `:209` exists and does the
server half; nothing pairs them.

## The decision this package is not free to re-open

**Add `POST /api/v1/logout` as row 40 of api.md's endpoint index, in the `app` group, implemented as
the combined logout F10 says the store lacks.** The reasoning, so it can be argued with:

- **This is a change to the M1-approved contract, and it is being made by the orchestrator, not
  inherited from a review.** M1 was approved on 2026-12-20 against the mockup set and this docs set;
  adding an endpoint to api.md's index edits that approved surface. If you think the right move is to
  ask the user first rather than build it, **say so in the report** — that is a legitimate answer and
  better than building an endpoint the owner of the contract did not ask for. Do not implement the
  opposite silently.
- **Row 40, appended — never inserted.** §2.7 records the convention for exactly this: *"appended at
  the end of the table rather than beside the auth rows above, so the insertion did not renumber it
  (WP8)."* Renumbering 1–39 to insert one row would invalidate every citation in the codebase that
  names a row by number.
- **Group `app`, not `open`.** Logging out has to know whose session to revoke. An open logout answers
  200 to an unauthenticated request while revoking nothing, which is a success that lies. The app
  group's gate is *"cookie session **or** Bearer token"* (`docs/api.md` §2.1), and a caller holding
  either can meaningfully end it.
- **Both halves, in one method.** `Revoke(sub.SessionID)` then `Clear(w)`. This is precisely the
  method F10 names as missing, and doing only the client half is the bug it describes.

## The trap

`internal/api/stubs_test.go` and the route table are both enumerated artefacts. Adding a route to
`auth.Routes` can break a test that counts routes or asserts the table's contents, and the summary of
this repo's state is that `stubs_test.go` currently carries exactly two rows (`GET /api/v1/query`,
`GET /api/v1/query_range`) whose 501 is the `deps.Collector == nil` branch — so a logout handler must
be **implemented**, not stubbed. Find every test that enumerates the route table or counts operations
in `api/openapi.yaml` **before** you change either, and report what you had to update. A merge that
silently changes a published count is the failure mode this repo has been burned by repeatedly.

## You own

- `docs/api.md` — the row-40 index entry and the §2.x subsection describing the endpoint
- `api/openapi.yaml` — the declared operation
- `internal/auth/routes.go` — the route-table entry
- `internal/auth/session.go`, `internal/auth/session_test.go` — the combined logout method
- `internal/api/` — the handler and its test (whichever file the other `/api/v1/*` auth-adjacent
  handlers live in; name the file you chose in the report)
- `docs/FOLLOW-UPS.md` — **this wave's register owner.** Mark F10 closed. Also apply the F11 closure
  wording WP60 reports and the F21 wording WP59 reports, in their existing entries — do not renumber
  or re-word anything else.

## You do not touch

- **`internal/auth/oidc.go`, `oidc_test.go`** — WP60 owns them this wave.
- **`internal/kube/**`** — WP59 owns it this wave.
- **`web/**` and `web/dist/**`** — the SPA sign-out control is **wave 22's**, deliberately. `web/dist`
  is a committed artefact and the only package per wave may touch `web/src`, because `make e2e` serves
  the committed bundle rather than `web/src`. Building a React control here would either force a
  bundle rebuild this package cannot own cleanly or leave a server endpoint with no caller — which is
  exactly the state `Clear` is in now. Ship the endpoint; the button comes next wave.
- **`deploy/**`, `Makefile`** — nothing here needs them.

## Rules that bind this package

- **The full gate, with real exit codes**: `go test ./internal/auth/... -count=1`,
  `go test ./internal/api/... -count=1`, `go test ./... -count=1`, `make lint`, and `make e2e`.
  **You are allocated `E2E_PORT=8180`**, which since WP50 also claims 8181 (`Makefile:311` derives the
  off-profile server's port as `E2E_PORT + 1`). Probe both with
  `curl -s -o /dev/null --max-time 1 http://127.0.0.1:<port>/`; a non-zero exit means free.
  `ss`/`lsof`/`fuser` do not exist on this box and `pgrep -f` self-matches the invoking shell.
- **No `npm ci`, no `make web`, no `make dist-check`** — nothing here touches `web/`, and `npm ci` in
  a worktree has previously wiped the main checkout's `node_modules` through the tracked symlink.
- **Run `make e2e` twice, not once.** You are changing the route table every request resolves against;
  one green run is weak evidence. Capture logs to files and read them — `make e2e | tail` reports
  success on a failed run.
- **Mutation-test your own fix and confirm each mutation applied** (grep afterwards). At minimum:
  implement the handler with only the client half (no `Revoke`) and confirm a test fails naming the
  still-valid session; then only the server half (no `Clear`) and confirm a test fails naming the
  cookie. Each must fail a named test.
- **If a premise here is wrong, say so rather than implementing it.** Every location above was opened
  against `13c99a9`, and this session's track record is that checked claims still go wrong about one
  time in five.

## Definition of done

`POST /api/v1/logout` exists as row 40 in api.md's index (appended, not inserted), is declared in
`api/openapi.yaml`, is in `auth.Routes` under `GroupApp`, and is implemented as a handler that revokes
the caller's session and clears the cookie; a `session_test.go` test proves both halves and was
observed failing before each half independently; every route-table and openapi count that moved is
reported with its old and new value; F10 is marked closed and F10/F11/F21 wording from the other two
packages is applied; `go test ./internal/auth/...`, `go test ./internal/api/...`, `go test ./...`,
`make lint` all report exit 0 and `make e2e` is green twice on `E2E_PORT=8180`; two mutations confirmed
applied and confirmed failing; nothing outside the owned files changed.
