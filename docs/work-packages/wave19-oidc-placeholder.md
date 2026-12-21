# WP56 — `oidc.go`'s `!= ""` guard counts the `REPLACE-ME` placeholder as a configured client secret

**Owner:** deep-coder · **Wave:** 19 · **Base:** `main` @ `8805b83`

## What this is

`internal/auth/oidc.go`'s `Exchange` chooses its client-authentication shape from one condition,
applied at two sites:

```go
// :341 — inside Exchange
if rp.cfg.ClientSecret == "" {
    form.Set("client_id", rp.cfg.ClientID)
}
// :352 — same function, same condition, opposite branch
if rp.cfg.ClientSecret != "" {
    req.SetBasicAuth(rp.cfg.ClientID, rp.cfg.ClientSecret)
}
```

The docblock at `:329-334` states the design in its own words: with a secret, the RFC 6749 §2.3.1
`client_secret_basic` header and **no** `client_id` in the body, *"because the header already names
the client and sending it twice is how a body/header disagreement becomes a silent
`invalid_client`"*; without one, the public-client form — body, no header.

The defect is that the condition cannot tell a configured secret from an unrotated placeholder.
`docs/deployment.md:601` ships `oidc-client-secret: "REPLACE-ME"` and the deployed secret at
`ade-sandbox` decodes to exactly that string, so today the app sends
`Authorization: Basic cmux-manager-web:REPLACE-ME` — it authenticates with a value that is
definitionally not a credential. The freeidp session confirmed the decode independently and confirmed
their `endpoints.go:2591` rejects it, which is the reason their client row cannot be `public` +
`none` while this code ships.

The repo has already decided the shape. `docs/work-packages/README.md:600`'s decision-log row says:
*"The fix that shortens it permanently is to send the secret **iff one is configured**, which makes
the app correct in both row states instead of correct-today; that is the shape we are building, and
it is why the change is not a one-line `SetBasicAuth`."* This package implements that sentence.

## The decision this package is not free to re-open

**A placeholder counts as unconfigured, and the RP logs a warning at construction — it does not
refuse to start.** The reasoning, so it can be argued with rather than guessed at:

- Refusing to start is the stricter reading and it is wrong here. The live deployment at
  `https://10.10.111.144/` still carries the placeholder, and the user's stated goal is to dogfood
  that deployment. A startup refusal turns a login defect into a dead pod.
- The decision-log row above already chose "correct in both row states" over "correct-today", which
  is the same choice: the app should behave as the public client it actually is when it has no
  credential, not as a confidential client holding a fake one.
- The warning is what keeps the degradation honest. Silently switching auth modes is how a
  misconfigured deploy ends up working against a `none` client and failing confusingly against a
  `confidential` one, with nothing in the logs explaining why.

If you disagree, **say so in the report and argue it** — do not implement the opposite silently and
do not implement it and also mention it in one sentence. This is the package's central judgement.

## The trap, and the test that proves the fix

The two sites at `:341` and `:352` must move together. Fixing only `:352` — skipping `SetBasicAuth`
for a placeholder while leaving `:341`'s `== ""` test on the raw string — produces a token request
with **no body `client_id` and no Authorization header**: no client authentication at all, which is
strictly worse than the bug. That is precisely the body/header disagreement `:332-333` names.

So the fix is **one predicate** — something like
`func (c OIDCConfig) hasClientSecret() bool` returning false for `""` and for the placeholder — and
**both** sites call it. Then:

- `oidc_test.go:637` (`cfg.ClientSecret = tc.secret`) sits in an existing table test. Add a case for
  the placeholder asserting the **public-client shape together**: `client_id` present in the body **and**
  no `Authorization` header. An assertion that checks only one of the two is the mutation trap above
  left in place.
- The test must fail with a message that names the disagreement, not just "expected header to be
  absent". Word the assertion so a future reader learns which invariant broke.

**Your own mutation test, and make it different from the fix's author's.** After the change passes,
break it three ways in a scratch copy and confirm each failure names the right thing:
1. revert `:352` to the raw `!= ""` while keeping the predicate at `:341` → must fail;
2. revert `:341` while keeping the predicate at `:352` → must fail;
3. make the predicate return `true` unconditionally → must fail.
Confirm each mutation actually applied (grep for it) before believing the result — a patch that
silently fails to match leaves the code untouched and the suite green, which this session has already
been burned by twice.

## You own

- `internal/auth/oidc.go`
- `internal/auth/oidc_test.go`
- `docs/FOLLOW-UPS.md` — **entry F22 only.** The register currently runs F1–F21; F22 is allocated to
  this package. Do not renumber, re-word or re-verify the existing entries — they are WP54's and their
  content is not this package's to churn.

## You do not touch

- **`cmd/cmxweb/config.go`** — it is where `OIDCConfig.ClientSecret` gets populated (the
  `client_secret_file` read), and it has its own history of placeholder handling. If the right home
  for the placeholder constant is there rather than in `internal/auth`, **say so in your report and
  leave the constant in `internal/auth`** rather than editing a file you do not own.
- **`e2e/**`** — WP55 owns it right now, all of it, including `e2e/fixtures/`.
- **`web/**`, `api/**`, `deploy/**`, `docs/**` other than `docs/FOLLOW-UPS.md`.**
- **`internal/auth/`'s other files** — `routes.go`, `login.go`, `jwks.go` and their tests are not in
  scope even though `login.go` cites FOLLOW-UPS.

## Rules that bind this package

- **`make lint` green and `go test ./internal/auth/... -count=1` green**, both reported with real
  exit codes. `make lint` is broader than `go vet` — it runs golangci-lint (now **v2.16.0**, the pin
  moved in `b678b3f`; do not pin it back), `scripts/check-openapi.py` and `scripts/gen-licenses.py
  --check`. A Go-only change can fail golangci-lint, so run it rather than assuming.
- **No `npm ci`, no `make web`, no `make dist-check`, no `make e2e`.** Nothing here touches `web/` or
  `e2e/`, and `npm ci` in a worktree has previously wiped the main checkout's `node_modules` through
  the tracked symlink. Say so rather than rebuilding defensively.
- **Do not weaken an existing assertion to make the table pass.** If a case in the `:637` table
  conflicts with the new predicate, that is a finding about the table, and the report has to name it.
- **The secret never reaches a log line.** Project rule 6 says secrets are never returned raw; a
  warning about a placeholder must name the field and the file, not echo a value — and a test that
  asserts the warning's text must not embed a real secret either.

## Definition of done

One predicate decides client-auth shape, both `:341` and `:352` call it, the placeholder produces the
public-client form (body `client_id`, no header) with a warning at construction, a table case asserts
both halves together, three mutations each fail with a message naming the disagreement, `make lint`
and `go test ./internal/auth/...` are green with their exit codes reported, F22 is added to
`docs/FOLLOW-UPS.md` citing `oidc.go:341` and `:352`, and nothing outside the three owned files
changed.
