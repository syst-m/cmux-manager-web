# WP42 — `internal/collector`: the instant cache that can never be hit, and a label-value rule with no spec behind it

**Owner:** deep-coder · **Wave:** 14 · **Base:** `main` @ `7d34be4`

## What this is

Three items from WP37's queue, all inside one package's own files. Two are defects; the third is a
documentation fix that turned out to be bigger than WP37 recorded it (item 2 — read it before
deciding what "no leading-character check" means).

This is a pure leaf: `internal/collector/**` is imported by `internal/api` and imports nothing this
wave touches, so nothing you do here can collide with WP40, WP41 or WP43.

## You own

- `internal/collector/**` — every file and every test in the package.

## You do not touch

**Contested — another live package owns these right now:** `api/openapi.yaml`, `docs/api.md`,
`internal/api/dto/dto.go`, `internal/api/response.go` (WP40); `internal/api/sessions.go`,
`config.go`, `metrics.go`, `audit.go`, `router.go`, `cmd/cmxweb/**`, `internal/store/**` (WP41);
`e2e/**`, `web/src/pages/Logs.tsx`, `web/dist/**` (WP43).
**Deferred — nobody:** there is no deferred file here. The package is the whole boundary.

If item 2 needs a sentence in `docs/api.md` — and it does — **do not edit api.md.** Write the exact
sentence in your report's Hand forward; WP40 owns that file this wave and a second editor produces a
docs merge over a one-line change.

## Counters you may claim

No shared sequence — no migration, no `D-n`, no enum member. Confirmed against the tree.

## Scope

1. **The instant cache can never be hit.** `prometheus.go:194-199`:

   ```go
   func (c *Client) instantQuery(ctx context.Context, query string, at time.Time) (*Result, error) {
       if at.IsZero() { at = time.Now().UTC() }
       q := url.Values{"query": {query}, "time": {at.UTC().Format(time.RFC3339Nano)}}
       return c.do(ctx, "api/v1/query", q, query, c.cfg.InstantTTL)
   }
   ```

   and `do()` at `:216` keys the cache with `key := path + "?" + q.Encode()`. So for every call where
   the caller passes a zero `at` — which is the whole un-timestamped instant path, and `DefaultInstantTTL`
   is 15s at `:51` — the key embeds a nanosecond-resolution timestamp of *now* and is therefore unique
   per call. The entry is stored, never read, and two identical queries 1 ms apart produce two upstream
   requests. The TTL is dead code on that path.

   Fix the key, not the timestamp: the `time` parameter must still go upstream (Prometheus needs it),
   but the cache key must be the query, not the URL that includes a wall-clock stamp. Think about what
   the correct key is for a *range* query too (`:225-226` stamps `start` and `end` the same way, and
   those are caller-supplied so they are stable — say so in your report rather than assuming).

   Prove it with a test that **counts upstream requests**: two `instantQuery` calls with a zero `at`
   inside the TTL must produce one fetch. A test that asserts the cache map has one entry proves the
   map was written; the defect is that it was never read.

2. **`validLabelValue`'s rule has no spec behind it.** WP37's queue item says the function "has no
   leading-character check". Check the premise before you add one. `allowlist.go:267`'s comment cites
   **`api.md §1.4`** as the source of the shape — and `api.md §1.4` is **Pagination**. Nothing in
   `docs/` specifies a label-value shape at all (`grep -rn "label value" docs/` finds only
   `wiring-audit.md:153`, about alert labels). So the rule the code enforces — alphanumerics plus
   `- . _`, max 63 — is enforced against a spec that does not exist where the code says it is.

   Decide which side is wrong and say so: (a) the citation is simply wrong and the rule is right, in
   which case fix the citation to wherever the rule actually lives, or (b) the rule was invented and
   the spec needs it, in which case hand WP40 the sentence. Kubernetes' own label-value grammar allows
   any UTF-8 up to 63 chars with no leading-character rule, which is worth knowing before you add one:
   a leading-character rule here would reject values Kubernetes accepts, and the session ids in the
   fixtures (`cmux-dev-0`, `orca-dev-9`) don't exercise the case. **Refusing this item is a legitimate
   outcome** — if the right answer is "the queued finding is wrong, the citation is the real bug", say
   that and fix only the citation.

3. **`prometheus_test.go:63-67`'s comment should cross-reference `named_test.go`** (WP37's explicit
   hand-forward). The comment explains that `Validate` matches `Query`'s argument against the table
   exactly, which is what `named_test.go` grades from the other direction; the two files test the two
   halves of the same gate and neither names the other.

## Rules that bind this package

- **The allowlist is the only source of servable queries.** `internal/collector/queries.go` decides
  what the Go will accept; WP37's `ValidateNamed` is what grades a rendered query against it. Do not
  widen the allowlist to make a test pass.
- **`make lint` = `fmt vet lint-go openapi-check sha-check licenses-check`.** `golangci-lint` is
  what will complain about a `time.Now()` in a test helper, and it is right to.

## Tests

`go test ./internal/collector -count=1` green, then `go test ./... -count=1` and `make lint` green.

The load-bearing test is item 1's fetch-count test. The orchestrator's mutation will be to restore the
`RFC3339Nano` stamp into the cache key and confirm that test fails naming the defect — so write it so
that mutation is possible: the key construction has to be a thing you can change in one place.

## Definition of done

`internal/collector` green, full `go test ./...` green, `make lint` green, and item 2 resolved one
way or the other in the report — not left open. `docs/api.md` untouched unless WP40 has merged first
and you are told to take it.

## Hand forward

- The fetch-count test's name and what it pins, so the M3/M4 rows can cite it.
- The label-value answer: the corrected citation, or the exact sentence `docs/api.md` needs (WP40's to
  place), or the refusal with its reasoning.
