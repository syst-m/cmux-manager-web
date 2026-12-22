# WP78 — the e2e suite has never exercised OIDC login, which is how F58 shipped green

**Owner:** deep-coder · **Wave:** 27 · **Base:** `main` @ `1d29fdd`
**Register:** you may create **F61** for anything you find. Do not edit `docs/FOLLOW-UPS.md` —
orchestrator-owned; put your register text in your report.
**Sibling package this wave:** WP77 (`internal/auth/jwks.go`, `internal/auth/jwks_test.go`). It is
fixing the bug this package's absence allowed; you two share no files — read its brief
([wave27-es256-signature.md](wave27-es256-signature.md)) before starting so you know what is being
changed under you, and do not read its worktree as a source of truth about `internal/auth`.

## What this is

`e2e/server.sh:69-70` makes the auth mode a knob — `E2E_AUTH`, default `local`, with `off` added by
WP50 as the second profile — and `e2e/playwright.config.ts` starts one server per profile, on
`E2E_PORT` and `E2E_PORT + 1`. **There is no `oidc` profile.** Every one of the 53 tests across the 15
legs runs against an app group whose users come from a fixture file or from no auth at all, so the
entire OIDC path — `/login`, the state parameter, the redirect to the issuer, `/login/callback`, the
`/token` exchange, the session minted from the id_token — is exercised by Go unit tests and by nothing
that renders a page.

That is the whole reason F58 shipped: `internal/auth/jwks.go` could not verify a single real ES256
token, `go test ./...` was green, `make e2e` was green, and the deployed app could not log in a user.
A green suite that never reaches the code path a user reaches is the failure mode the standing directive
("UI/UX testing … in the way of a day-in-the-life of an average user") is aimed at, and this package
closes the largest remaining hole in it.

## The shape, and the one decision the brief forces

Add a **third profile**, `E2E_AUTH=oidc`, that runs the app against a real issuer and drives the
browser through the real login. The pieces:

1. **`e2e/server.sh`** — accept `oidc` as an `E2E_AUTH` value. The config block at `:252` already
   parameterises `auth.mode` from `$E2E_AUTH`; what an `oidc` profile additionally needs is the issuer
   block (`oidc.issuer`, `oidc.client_id`, `oidc.client_secret_file`, `oidc.redirect_base`) and the
   issuer's CA. `deploy/freeidp-ca.pem` is in the repo — use it, do not invent a `--insecure` path.
2. **`e2e/playwright.config.ts`** — a third project on its own port. The port rule is `E2E_PORT + n`
   and the preflight probes every port a run will claim, so adding a profile means the allocation
   changes; this wave's allocation is **8110 (local) / 8111 (off) / 8112 (oidc)** — check the README's
   port table and the preflight code before assuming the rule is still `+1`, because wave 16's table was
   written before the pairing rule existed and the README says so.
3. **A new journey** — `e2e/journeys/11-oidc-login.spec.ts` (confirm the numbering against the existing
   set before claiming it) that does what a user does: open `/`, get bounced to `/login`, follow the
   redirect to the issuer's sign-in form, fill it, submit, land back in the app, and then assert the
   session is real — the SPA renders the authenticated shell, and an authenticated API call
   (`GET /api/v1/sessions` or the me/whoami route the SPA actually calls) returns the identity the
   fixture user has. Assert the *rendered* identity, not just a 200: the point of this leg is the
   user-visible half of the flow, and a 200 with the wrong subject is the class of bug F58's siblings
   produce.
4. **Credentials.** The test user's password lives outside the repo at
   `/home/cmux/.secrets-cmux-manager-web-e2e-freeidp-password` (mode 0600, `password=` and `hash=`
   lines; **never commit it, never echo its value into a log or a report**). Read it through an env var
   — `E2E_OIDC_PASSWORD_FILE`, defaulting to that path — so the file location is configuration, not a
   string in a spec. The username is `cmxweb-e2e`.

**The decision the brief forces: what happens when the issuer is unreachable.** `make e2e` is a gate,
and a gate that goes red because a cluster 15 minutes away is restarting is a gate people start
ignoring. Two answers and the brief wants you to pick one and write it down:

- **Skip cleanly.** The `oidc` project checks issuer reachability at startup and marks itself skipped
  (not failed) when the issuer does not answer, printing one line saying so. The gate stays green for
  the right reason and the leg runs whenever the issuer is up.
- **Fail.** The leg is mandatory; an unreachable issuer is a red run. Honest, and it makes every
  offline `make e2e` red.

The brief's position is **skip with a printed reason**, and the reasoning to write down is that the
other two profiles already grade the app's own behaviour hermetically — this leg's job is to catch what
only a real issuer can catch, and a skip says "not exercised" in a way a silent absence does not. If you
choose fail, say what you do about the developer who runs `make e2e` on a laptop.

## What you must not break

- **The 53-test / 15-leg baseline for the existing two profiles.** Adding a profile must not change what
  the `local` and `off` legs assert or how many tests they contain. If their counts move, you changed
  something they share — the config, the fixtures, the server script's shared block — and that is a
  finding, not a fix.
- **`e2e/server.sh`'s reaping rules.** `:129-131` documents why the `off` profile runs with
  `E2E_KILL_LEAKED=0`: a check run while a sibling server is live by design would otherwise reap it.
  A third instance changes what "leaked" means. Read that block before adding a profile and say in the
  report what the third instance does to the reaper.
- **`e2e/tsconfig.json`** exists now (WP76) and `make typecheck` grades `e2e/**`. Your new spec must
  typecheck under it at the same strictness — no `// @ts-expect-error` without a docblock saying why.
- Do not touch `internal/**`, `web/**`, `docs/FOLLOW-UPS.md`, `docs/deployment.md`.

## Gates

```
cd /home/cmux/workspace/git/wp78-e2e-oidc-leg && make typecheck
cd /home/cmux/workspace/git/wp78-e2e-oidc-leg && make -s lint
cd /home/cmux/workspace/git/wp78-e2e-oidc-leg && make e2e E2E_PORT=8110
```

`make e2e` must report the existing 53 plus whatever the new leg adds, and the report must give the
per-project breakdown — a total alone cannot show that the two existing profiles are untouched. The
live issuer is `https://10.10.111.140` (freeidp; `deploy/freeidp-ca.pem` is its CA). A previous session
already proved the chain works with curl end to end, so a failure to reach it is either your harness or
a real outage — say which, with the curl you ran.

**Prove the leg would have caught F58.** The claim of this package is "this leg catches OIDC breakage
the other 53 cannot". Your branch is based on `1d29fdd`, which still carries the broken ES256 verifier —
so on your branch the new leg **must fail**, and its failure text naming the signature is the proof. Do
not "fix" it by weakening the leg, and do not edit `internal/auth` to make it pass: WP77 owns that fix
and it merges first. The corollary the orchestrator accepts in advance: **your branch's `make e2e` is
red on the new leg until WP77 merges**, and that is the correct state to report — green on
`make typecheck` and `make -s lint`, the two existing profiles still at 53, and the new leg failing with
the F58 message quoted. If WP77 has merged by the time you run, the leg should pass instead, and then
the proof is the temporary revert described above.

## You own

- `e2e/**` (all of it: `server.sh`, `playwright.config.ts`, `journeys/**`, `lib/**`, `README.md`,
  `tsconfig.json`)
- `Makefile`

## You do not touch

- `internal/**` — WP77 owns `internal/auth` this wave; everything else in Go is unowned but out of
  scope for a package about the test suite.
- `web/**`, `deploy/**`, `api/**`, `docs/**`

## Report must contain

1. The SHA on the first line.
2. The profile design: how `E2E_AUTH=oidc` differs from `local` in `server.sh`, and the port allocation
   you ended up with versus the one this brief gave you.
3. The unreachable-issuer decision and the paragraph defending it.
4. The new spec's assertions, and the per-project test counts versus the 53/15 baseline.
5. The F58 proof — the leg failing against the broken verifier, with the failure text, and the clean
   `git status` after reverting.
6. `make typecheck`, `make -s lint`, `make e2e` outputs, read in full.
7. Anything the leg found — as the register's voice, in an F61 entry, or in your report if you would
   rather the orchestrator write it.
