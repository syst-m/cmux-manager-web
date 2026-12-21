# WP50 — `e2e/server.sh` + `e2e/playwright.config.ts` + `Makefile`: the second auth profile that makes the login form testable (G4)

**Owner:** deep-coder · **Wave:** 16 · **Base:** `main` @ `28c8e22`

## What this is

G4, and it is the one open gap the matrix says is **not** blocked on M3: *"The login **form** is
unreachable in a browser in every auth mode except `off`: `internal/auth` serves the OIDC redirect
for a logged-out browser, so Playwright cannot fill the form. Leg 01 tests the endpoint contract
(`POST /api/v1/login/local`, the cookie's attributes, the 401 envelope, the `/login` redirect) and
the component test covers the form itself."*

The named fix is a harness change, not a spec change: *"`e2e/server.sh` currently generates one
config with `auth.mode: local`; adding a second profile is a harness change, not a spec change."*
The form renders only when there is no auth to redirect through, so until a server exists in
`auth.mode: off`, no browser test can ever type into it — and the login form is the first screen
every user of this app sees.

## You own

- `e2e/server.sh` — the harness script
- `e2e/playwright.config.ts` — the config (one chromium project, `workers: 1`, `retries: 0`; its
  header carries why each is a decision)
- `Makefile` — the `e2e:` target's bring-up lines only, do not restructure the file
- `e2e/lib/reap.sh` — only if the second profile needs a second scratch dir or pid record

## You do not touch

**Contested — other live packages own these right now:** `e2e/journeys/**` (WP49), `web/src/**` and
`web/dist/**` (WP51), `docs/**` (WP48).
**Deferred — nobody:** `e2e/fixtures/kube.json`.

## Counters you may claim

No shared sequence.

## Scope

1. **Make `server.sh` able to bring up an `auth.mode: off` server**, selected by an env var, and
   make it obvious to a spec which server it is talking to. `server.sh` already derives
   `REAP_MODE` from `E2E_CHECK_ONLY` / `E2E_KILL_LEAKED`, so the env-var-driven-mode pattern exists
   — follow it rather than inventing a second convention.
2. **Answer the topology question in your report, don't guess at it in code.** Does the off-mode
   server run on a **second port** so both servers are up at once, or is it a **mode switch** so a
   given run is either/or? The config has one `webServer` entry, so "both at once" means a second
   `webServer` entry or a `dependencies`-style project split, and each of those has a cost you should
   name. The single-port history is real: `3f54d53` made the Makefile *refuse* a busy port rather
   than grade a server it did not build, and `E2E_PORT` moves `baseURL` with it because "the config
   derives both from one value" — a second port breaks that single-source property, so say how.
3. **WP47's reaper still has to find it.** `e2e/lib/reap.sh` matches on argv *fields*: `$2 ==
   root"/bin/cmxweb" && $3 == "serve"`, plus the fake-API node process, and it classifies a scratch
   dir by the pid recorded in it. A second `cmxweb serve` from the same checkout is matched by the
   existing pattern; a second **scratch dir** needs the `server.pid` convention that WP47 added at
   `e2e/server.sh:166-171` to hold for the second server too. Verify it does and say what you found —
   a second server whose pid is never recorded is a permanent leak with a green test suite over it.
4. **Do not add the login-form journey itself.** That is the next wave's work, once the profile
   exists. Land the harness; say in your report what the leg would look like.

## Rules that bind this package

- **The `Makefile` uses `$$$$` for a shell `$` in a recipe.** `self=$$` in a recipe expands to
  something other than the shell's PID, which is a bug this file has already paid for once.
- **Never run `npm ci` in a worktree** — `web/node_modules` is a symlink and `npm ci` follows it
  (`3f54d53`).
- **Run on `E2E_PORT=8133`.** WP49 has 8131 and WP51 has 8132 this wave.
- **`make e2e` resolves Playwright from `web/`** — `cd web && npx playwright test --config
  ../e2e/playwright.config.ts`.

## Tests

`make e2e` green in your worktree with the built-binary line naming your tree, `make lint` green,
`go test ./... -count=1` green. If you change `playwright.config.ts`, the existing 11 legs have to
still pass — a harness change that breaks a leg is a harness change you have to explain, not one you
can describe as additive.

## Definition of done

An `auth.mode: off` server is startable from the harness, the topology decision is written down with
its costs, the reaper's behaviour toward the second server is verified rather than assumed, and the
existing legs still pass.
