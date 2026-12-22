# WP62 — the SPA has no sign-out control: `POST /api/v1/logout` exists server-side and nothing calls it

**Owner:** deep-coder · **Wave:** 22 · **Base:** `main` @ `35d5b7f`

## What this is

WP61 shipped the endpoint and deliberately left the caller behind. Its package file says so in the
one place the SPA is named:

> **`web/**` and `web/dist/**`** — the SPA sign-out control is **wave 22's**, deliberately. […]
> Ship the endpoint; the button comes next wave.

So the state at `35d5b7f` is: `POST /api/v1/logout` is row 40 of `docs/api.md`, is declared in
`api/openapi.yaml`, is in `auth.Routes` under `GroupApp`, has a handler that revokes and clears, and
has **zero non-test callers**. Verified before this package was cut:

| Check | Result at `35d5b7f` |
|---|---|
| `grep -n 'logout\|signOut\|sign-out' web/src --include='*.ts*'` | **two hits at `35d5b7f`**, both the English phrase in a comment and a test name (`App.test.tsx:7`, `:103`) — never an implementation. The row said "zero hits"; the command never produced zero. Corrected by F27. |
| `grep -n 'export ' web/src/api/client.ts` | `newIdempotencyKey:116`, `requestRaw:140`, `request:177`, `requestText:182`, `errorName:486`. **No `logout()`.** |
| `ls e2e/journeys/` | 14 legs, `01-login` … `14-login-form`. **No logout leg.** |
| `grep -n 'export function' web/src/App.tsx` | **one line: `App:51`.** The four names after it (`loadOrWait`, `Sidebar`, `Topbar`, `Tabbar`) are module-private — `export function` does not match them. Corrected by F27; the component inventory itself was right to the line. |

A user who logs in has no way to log out from the UI. `SessionStore.Logout` exists (WP61) and does
both halves correctly; the browser never asks for it.

## The decision this package is not free to re-open

**Add a `logout()` to `web/src/api/client.ts` and a sign-out control to `Topbar`, and add
`e2e/journeys/15-logout.spec.ts` as the leg that proves it.** Reasoning, so it can be argued with:

- **`Topbar`, not `Sidebar`.** `App.tsx:215` `Topbar` already owns the right-hand status cluster
  (`:231` `topbar-right`) — the live-connection indicator. Account actions belong beside session
  state, not in the navigation rail, which `Sidebar:178` renders as a pure route list with a
  `brand` block. A sign-out in the nav rail reads as a destination.
- **`client.ts` gets a named export, not an inline `fetch`.** Every other call in the SPA goes
  through `request`/`requestRaw` (`client.ts:140`, `:177`) — that is where the `X-Cmxweb-Request-Id`,
  the envelope unwrap, and the 401→`ErrUnauthenticated` conversion live. A component that calls
  `fetch` directly would be the one place in the app that bypasses its own client, and WP38's whole
  existence is the argument against that.
- **The leg is `15-logout`, appended.** Legs are numbered and `playwright.config.ts:101` sets
  `testDir: journeys`, so a new file is picked up by discovery — no config edit. Renumbering to
  insert would break every citation that names a leg by number, the same rule §2.7 records for
  api.md rows.

If you disagree with any of the three, **say so in the report and argue it** rather than
implementing the opposite silently.

## The trap

**`web/dist` is a committed artefact and `make e2e` serves it, not `web/src`.** The repo rule this
exists to enforce is that the Dockerfile and CI need no Node toolchain, so the bundle is checked in.
Consequences, all of which have bitten this repo:

- **You must run `make web` and commit the rebuilt bundle**, or `make dist-check` fails with
  "web/dist drifted after a rebuild". `make dist-check` grades `git status`, not just the build — an
  uncommitted rebuild is reported as drift. Commit it, then re-run to confirm exit 0.
- **Never run `npm ci` in a worktree.** `e2e/node_modules` is a *tracked symlink* to
  `../web/node_modules`, and `web/node_modules` is gitignored so it does not exist in a fresh
  worktree. The Makefile already handles this (`Makefile:230-241` skips `npm ci` when
  `web/node_modules` is a symlink), but if you call `npm ci` yourself you will empty the primary
  checkout's install through the symlink. If `web/node_modules` is missing in your worktree, fix it
  with `ln -s /home/cmux/workspace/git/cmux-manager-web/web/node_modules <your worktree>/web/node_modules`.
- **The bundle size gate is real.** `Makefile:95-97` records 796,949 raw / 286,488 gzipped bytes as
  the measured baseline with a 300 KB ceiling. A button plus a client function will not breach it;
  say what the new numbers are anyway.

## You own

- `web/src/api/client.ts`, `web/src/api/client.test.ts` — the `logout()` export and its test
- `web/src/api/client.test-d.ts`, `web/src/test/harness.tsx` — **added at F26's closure**, 2026-12-22.
  Neither was on the original list and both are forced: `client.test-d.ts:149`
  (`Methods = Expect<Equals<keyof Declared, keyof typeof api>>`) is a compile error the moment `api`
  gains a member, so `Declared` must gain `logout`; and `harness.tsx:78` is the stub route row
  `'POST /api/v1/logout'` that `client.test.ts`'s `CALLS` loop needs the moment the method exists.
  One line each, neither discretionary. The original list graded itself on files it owned while being
  checked by files it did not — see [F26](../FOLLOW-UPS.md).
- `web/src/App.tsx`, `web/src/App.test.tsx` — the `Topbar` control and its test
- `web/src/styles/components.css` — only if the control needs a class the existing token set does
  not cover; prefer reusing what `Topbar` already renders with
- `web/dist/**` — the rebuilt bundle, committed
- `e2e/journeys/15-logout.spec.ts` — the new leg
- `docs/FOLLOW-UPS.md` — **this wave's register owner.** See the numbering allocation below.

## You do not touch

- **`docs/api.md`, `api/openapi.yaml`** — WP64 owns both this wave.
- **`deploy/**`, `Makefile`, `cmd/**`, `internal/**`** — WP63 and WP64 own the Go and deploy side.
- **`e2e/journeys/01…14-*.spec.ts`** — you add leg 15; you do not edit the existing fourteen. If one
  of them has to change, that is a finding, not an edit: report it.
- **`e2e/lib/**`, `e2e/playwright.config.ts`** — `testDir` discovery means neither needs a change.

## Finding-number allocation (pre-allocated, do not improvise)

Wave 21 had a numbering collision — WP59 proposed a finding as F22 while F22 was already taken, and
WP61 had to renumber it to F23. File ownership was disjoint; the *numbers* were not. So for this
wave, allocated up front:

| Package | Findings it may create |
|---|---|
| **WP62** (this package) | **F25, F26, F27** |
| WP63 (`internal/kube`) | F28, F29, F30 |
| WP64 (`deploy/**`, `docs/**`) | **F24** (it closes F1, F2, F8) and F31+ for anything it discovers |

Use only your own range. If you find something that needs a number outside it, say so in the report
and let the merge assign it — do not take a neighbour's number.

## Rules that bind this package

- **The full gate, with real exit codes**: `cd web && npm run build`, `make dist-check`,
  `make lint`, `go test ./... -count=1`, and `make e2e`. **You are allocated `E2E_PORT=8180`**, which
  since WP50 also claims 8181 (`Makefile:311` derives the off-profile server's port as
  `E2E_PORT + 1`). Probe both with `curl -s -o /dev/null --max-time 1 http://127.0.0.1:<port>/`; a
  non-zero exit means free. `ss`/`lsof`/`fuser` do not exist on this box and `pgrep -f` self-matches
  the invoking shell's argv.
- **Run `make e2e` twice, not once**, and capture to files and read them — `make e2e | tail` reports
  success on a failed run. Baseline at `35d5b7f` is **51 tests across 14 legs**; your leg should make
  it 52+ and the count is the thing to report, not just the pass.
- **Write the leg so it fails before the component exists.** The WP43 precedent: restore the pre-fix
  state and show the failure, don't just assert the fix. Concretely — the leg must fail with a
  message naming the missing sign-out control if you revert the `Topbar` change while keeping the
  leg.
- **Mutation-test your own fix and confirm each mutation applied** (grep afterwards). At minimum:
  make `logout()` call the endpoint but not clear the client-side session state, and make the control
  render without being wired to `logout()`. Each must fail a named test.
- **If a premise here is wrong, say so rather than implementing it.** Every location above was opened
  against `35d5b7f`.

## Definition of done

`web/src/api/client.ts` exports a `logout()` that calls `POST /api/v1/logout` through the existing
request helper; `Topbar` renders a sign-out control wired to it; the client-side session state is
cleared on success (say in the report exactly what that state is and where it lives — `state/app.ts`,
`state/store.ts` and `state/live.ts` all hold state a logout should invalidate, and which of them the
control clears is your call to name and justify); `web/dist` is rebuilt and committed with
`make dist-check` at exit 0; `e2e/journeys/15-logout.spec.ts` exists, was observed failing before
the component, and passes after; `make e2e` is green twice on `E2E_PORT=8180` with the new test count
reported against the 51 baseline; `make lint` and `go test ./...` report exit 0; two mutations
confirmed applied and confirmed failing; nothing outside the owned files changed.
