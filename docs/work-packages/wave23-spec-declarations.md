# WP65 — three spec-declaration gaps, and four register entries whose status is stale

**Owner:** deep-coder · **Wave:** 23 · **Base:** `main` @ `2c45525`

## What this is

Three findings that are all the same kind of work — the spec describes something in prose and does not
declare it in the schema — plus four register entries the orchestrator has already re-derived and is
handing over as corrections rather than as open work.

### F25 — the spec describes CSRF in prose and declares no parameter for it

`api/openapi.yaml`'s `/api/v1/logout` description says *"Cookie-authenticated callers send `X-Cmxweb: 1`
(§2.5's CSRF rule)"* — and the operation has **no `parameters:` block at all**. `POST /api/v1/login/local`
carries the same omission. So the CSRF requirement is described for every write in §2.5 and declared as a
parameter on none of them, which is why `web/src/api/client.test.ts`'s EXPECT table has to carry a
`noCsrf` flag at all: the flag exists to mark the writes the prose requires and the schema does not
declare.

The fix is to **declare the parameter** on the writes that require it, not to keep amending prose.
Scope it as: add the `X-Cmxweb` header parameter to every operation the spec's §2.5 marks as
CSRF-gated, in the shape `api/openapi.yaml` already uses for header parameters elsewhere in the file
(find one before writing a new one — the file's existing header-parameter shape is the contract).

**The consequence you must handle, and the file you may not edit to do it.**
`web/src/api/client.test.ts` grades every write against `api/openapi.yaml` through `hasParam`
(`client.test.ts:95`), and its `noCsrf` flag (`:130`) asserts the *absence* of a declared `X-Cmxweb`.
The moment you declare the parameter, the rows that currently say `noCsrf: true` stop being satisfiable
as written, and `client.test-d.ts` pins `api`'s shape separately. **Both files are `web/src/**` and this
package does not own them** — `web/dist` is a committed artefact and `web/src` is a one-owner-per-wave
seam, so a package that needs a `web/src` change reports it rather than making it. Report the exact diff
you would make to `client.test.ts` (and `client.test-d.ts` if it needs one) and let the merge apply it.
If you would rather scope F25 to *only* the two routes whose prose already names the header
(`logout`, `login/local`) so the blast radius is two rows, say so and argue it — that is a smaller,
defensible first step and the register entry does not forbid it.

### F14 — a Secret's `addedAt` / `addedBy` are fields with no field

`docs/api.md` §6.1's example (`:556`) shows `"addedAt": "2026-11-03T09:14:52Z", "addedBy": "alice"`
inside the key object, and the code reads them from the annotations `cmux.io/added-at` and
`cmux.io/added-by` (`internal/api/sessions.go:1391` defines `secretAddedByAnnotation`). The doc shows
the fields and never says where they come from, so a reader cannot tell whether they are stored on the
key, derived from the Secret's `metadata.creationTimestamp`, or annotations. **Fix: name the source in
§6.1** — one sentence, naming both annotation keys and stating that a Secret without them returns the
fields empty (which is the honest answer for manifest-created material, per the finding). Do not change
the JSON example; it is already right.

### F17 — keystrokes arrive as text frames and the spec puts them on binary

§13.3's table puts keystrokes on **binary** frames; `web/src/components/Terminal.tsx:107` sends them as
**text**; `internal/api/ws.go:524` accepts both (`if control.messageType == websocket.TextMessage`).
The register's entry is explicit that *"which side should change"* is **not stated anywhere in the tree**
and it declines to invent the answer. **This package is where it gets answered, and the answer is the
spec.** The server already accepts both, the SPA already sends text, and changing the SPA to binary
buys nothing that a server accepting both does not already provide — so §13.3's table should describe
what the two implementations actually agree on (both frame types accepted) rather than a rule one of the
two implementations does not follow. Change the spec, and say in the report why the alternative — making
the SPA send binary — was rejected.

This is the spec half only. `internal/api/ws.go` is **WP66's** file this wave; do not edit it. If F17's
resolution needs a code change you believe WP66 has not made, report it rather than making it.

### Four register corrections the orchestrator has already verified

These are not open work — they are entries whose recorded status is wrong, and the wording is below
for you to apply. Each was re-derived against `2c45525` by the orchestrator, not carried forward.

- **F15 — `not_implemented` has no row in api.md §1.3's code table.** **Already fixed.** `docs/api.md:66`
  now carries the row (`| \`not_implemented\` | 501 | Declared route with no handler body yet (the M2
  scaffold marker) |`) and `:68` records that `invalid_request` and `not_implemented` were missing until
  WP31. The entry still reads **Open**. Flip it to Closed, credited to WP31, and cite `docs/api.md:66`.
- **F33 — `internal/auth/local.go:23` now cites an api.md that has been corrected.** **Already fixed.**
  The wording WP64 reported was applied in `6aa0feb` (the commit is literally
  `docs(kube,auth): the two comment wordings WP64 reported for files it does not own`), and the entry
  still reads **Open**. Flip it to Closed, credited to `6aa0feb`, and cite
  `internal/auth/local.go:21-23`.
- **F4 — `QueryNamed` validates the template.** **The named function no longer exists.**
  `grep -n 'func QueryNamed' internal/collector/*.go` returns nothing; WP46 restructured the named path
  and `internal/collector/allowlist.go:196` now has `ValidateNamed(q RenderedQuery)`, which checks
  membership **by name** (`a.byName[q.Name]`) and then `validateExpr(q.Expr)` — which is the fix the
  finding asked for. `internal/collector/prometheus.go:188` and `:221` use it on the rendered path while
  `:178` and `:213` keep `Validate(query)` on the raw-string path, which is the correct split. The
  residual is `internal/api/sessions_test.go:389-397`: its `sessionAllowlist()` helper still builds a
  hand-substituted allowlist and its comment still says the fix *"belongs in the collector"*, which it
  now does. **Correct the entry to say the fix landed in WP46 and name the remaining test-side
  workaround.** Do not edit `internal/api/sessions_test.go` — it is not yours; report the wording.
- **F20 — the informer generation half of an ETag.** Its status is already terminal
  (**"Recorded, not defective. … no fix is owed by anyone"**). Listed here only so you do not treat it as
  open work. No edit needed.

## You own

- `api/openapi.yaml` — the F25 parameter declarations
- `docs/api.md` — F14's source sentence, F17's §13.3 table row, and the F15 row is already there
- `docs/FOLLOW-UPS.md` — **this wave's register owner.** The three status changes above plus your own
  new findings, from the allocated range below.

## You do not touch

- **`web/src/**` and `web/dist/**`** — see F25's section. Report the diff, do not make it.
- **`internal/**` and `cmd/**`** — WP66 owns `internal/api/ws.go`, WP67 owns `internal/kube/`. Nothing
  here needs a Go change; if you think one does, that is a finding to report, not an edit to make.
- **`deploy/**`, `Makefile`, `scripts/**`, `e2e/**`** — WP68 owns `Makefile` and `scripts/**` this wave.

## Finding-number allocation (pre-allocated — numbers *and* section numbers)

**You may create F34, F35, F36.** Wave 22 pre-allocated finding numbers and forgot section numbers, so
WP62 and WP64 both created a section 6 and the merge had to settle it. Yours is pre-allocated too:
**if you need a new section, it is section 8.** Do not create a second section 6 or 7.

## Rules that bind this package

- **`make lint` green, real exit code** — `scripts/check-openapi.py` validates the schema you are
  editing, and it is the gate that catches a malformed parameter block.
- **`go test ./... -count=1` green, real exit code.**
- **`cd web && npm test`** — this is the gate F25 can break and the one that is *not* in the Makefile's
  lint target. `client.test.ts` grades every write against the openapi you are editing. Run it, report
  the real exit code and the pass count against the current baseline of **291 passed / 38 files**, and
  if it fails because of your openapi change, that is the report-only `web/src` diff F25's section asks
  for — report it, do not edit it.
- **No `make e2e`, no `make web`, no `make dist-check`, no `npm ci`.** Nothing here changes the bundle,
  and `npm ci` in a worktree has previously wiped the main checkout's `node_modules` through the tracked
  symlink. No `make e2e` means no port to allocate.
- **If a premise here is wrong, say so rather than implementing it.** Every location above was opened
  against `2c45525`.

## Definition of done

`api/openapi.yaml` declares the CSRF parameter on the writes F25 scopes (with the scoping choice stated
and argued); `docs/api.md` §6.1 names the annotation source for `addedAt`/`addedBy`; §13.3's table
describes what the two implementations agree on, with the rejected alternative named; the register
carries F15 → Closed (WP31), F33 → Closed (`6aa0feb`), and F4's entry corrected to name WP46's
`ValidateNamed` as the fix with the `sessions_test.go` workaround as the residual; the exact
`web/src/api/client.test.ts` diff F25 forces is in the report; `make lint` and `go test ./...` at exit
0 with real exit codes; `npm test` run with its real exit code and pass count reported.
