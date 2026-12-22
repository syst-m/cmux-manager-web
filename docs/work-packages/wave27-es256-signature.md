# WP77 — F58: ES256 signatures are verified in the encoding RFC 7518 forbids, so no real token has ever verified

**Owner:** deep-coder · **Wave:** 27 · **Base:** `main` @ `1466d20`
**Register:** closes **F58**. You may also create **F60** for anything you find.
**Sibling packages this wave:** none in Go. `docs/deployment.md` and `docs/FOLLOW-UPS.md` are
orchestrator-owned and already carry the F58/F59 entries — do not edit either; put your register text
in your report.

Read the register entry first (`docs/FOLLOW-UPS.md`, section 2 · Auth, "F58"). This brief restates the
finding; the entry carries the measurement it was filed on, and your fix has to remain consistent with
that measurement.

## What this is

`internal/auth/jwks.go:399` verifies an ES256 id_token with `ecdsa.VerifyASN1(ecKey, sum[:], sig)` where
`sig` is the base64url-decoded third JWS segment. `VerifyASN1` parses DER. RFC 7518 §4.1.4 requires a
JWS ES256 signature to be base64url of the fixed-length `R||S` concatenation (32 bytes each for P-256,
64 total) and explicitly not DER — the docblock above the `switch` cites **§3.4**, which is the
RSASSA-PKCS1-v1_5 section, for a rule that lives in §4.1.4.

The measurement, taken from a live freeidp id_token on 2026-12-22 through the real authorization-code
flow (not a fixture), key `aCRH0cdcyk3fK5oV`:

```
signature segment: 86 base64url chars -> 64 bytes            <- the raw R||S form
re-marshalled to SEQUENCE{r,s}: 71 bytes -> would encode to 95 chars
VerifyASN1(raw 64-byte sig)  -> false   <- what the app does today
VerifyASN1(DER from R||S)    -> true    <- same key, same signing input, same library
```

The app's own fixtures hide it. `jwks_test.go:142`'s `ecSigner` mints fixture signatures with
`ecdsa.SignASN1` and `jwsSigned` base64url-encodes the DER bytes directly, so the fixture and the
verifier share the wrong encoding and agree. `TestOIDCRPVerifySignature`'s `"ES256, signed by the
published key"` row (`:686`) passes on code that cannot log in a single real user.

## The decision this package has to make, and it is not the shape

The shape is fixed by the RFC. The decision is **what the code accepts**, and the brief will not hand it
to you:

1. **Strict.** Require exactly `2 × keySize` bytes for the key's curve (64 for P-256) and verify that.
   Anything else — including a DER signature — is rejected with its own error string. This is what the
   RFC implies and what the fixture fix forces you to be honest about.
2. **Tolerant.** Try the raw form, and if the segment does not parse as `2 × keySize` bytes, fall back to
   DER. Costs one extra branch and an argument about what you are actually being generous to: freeidp
   emits the raw form, and every other conformant issuer does too.

The brief's position is **1**, and the reasoning to write down is that a tolerant verifier cannot tell a
conformant peer from a broken one, which is how this bug survived: the app's only ES256 peer was itself.
If you choose 2, say what you gain, because "some other IdP might send DER" is a hypothesis about a peer
this deployment does not have. Either way the error strings must be distinct per case — a
wrong-length-segment failure and a does-not-verify failure cannot share a message, because the register
entry's whole evidence base is that the two are currently indistinguishable.

Also required, whichever you pick: **fix `ecSigner` to emit the raw form.** A fixture suite that mints
DER-signed ES256 tokens is the defect's other half, and closing F58 while leaving the helper alone leaves
the tests asserting the encoding the code just rejected. Keep a DER-signed row in the table (whatever
your chosen policy does with it, pinned) so the suite covers both encodings.

And fix the docblock citation: §3.4 → §4.1.4, with the sentence saying what §3.4 actually is. The
RS256 branch needs no change — `rsa.VerifyPKCS1v15` consumes exactly what `SignPKCS1v15` emits — but say
so in the report rather than leaving a reader to infer it.

## What you must not break

- **`TestOIDCRPVerifySignature` (`jwks_test.go:686`)** is the contract. Its rows and their asserted
  error strings were pinned deliberately; the RS256 rows must pass unmodified. The ES256 rows may need
  new rows, not reworded ones.
- **`internal/auth/oidc.go`'s `Verify`** (`:618`+) calls `verifySignature` and then checks `iss`/`aud`/
  `exp`/`sub`. Its error-wrapping shape and the `AuthError` classification (`auth.go:205`) are not
  yours. A signature failure stays a plain `fmt.Errorf` unless the existing code already wraps it as an
  `AuthError` — check, do not assume.
- **`jwks.go`'s JWKS parsing** (`jwk`, `keyFor`, the curve/coordinate checks at `:309-313`) is the
  precedent your length check should read like, not a file to redesign.
- Do not touch `internal/api/**`, `web/**`, `Makefile`, `e2e/**`. `docs/FOLLOW-UPS.md` and
  `docs/deployment.md` are orchestrator-owned this wave.

## Tests to write, and the mutations to run yourself

The suite must distinguish the three input shapes and pin each: a **raw 64-byte** signature (verifies), a
**DER** signature (your chosen policy's answer, asserted explicitly), and a **wrong-length** segment
neither 64 bytes nor valid DER (its own error). Then:

1. **Mutation A (the author's own):** revert the fix to `VerifyASN1(ecKey, sum[:], sigRaw)` → the
   raw-form row must fail with the does-not-verify message. This is the mutation the fix exists to
   answer, so run it and quote the failure.
2. **Mutation B (different from A):** keep the DER re-marshal but corrupt the split — take `r` from the
   first 31 bytes and `s` from the last 33, or swap `r` and `s`. The raw-form row must fail. A fix that
   only passes when the split is exactly right is a fix; one that passes with a swapped pair is a
   `Verify` call that is not reading what you think it reads.
3. Confirm each mutation applied (grep the file) before believing the result, and end with a clean
   `git status`.

## Gates

From your worktree, absolute paths in every command:

```
cd /home/cmux/workspace/git/wp77-es256-raw-signature && go build ./... && go vet ./... && go test ./... -count=1
cd /home/cmux/workspace/git/wp77-es256-raw-signature && make -s lint
```

`make -s lint` includes `openapi-check`, `sha-check`, `licenses-check`, `doc-copies-check`; this package
changes no manifest and no doc copy, so all four must be no-ops. If `sha-check` moves, your diff contains
something outside the two files you own. `make e2e` is not required for this package (the suite runs the
`local`/`off` auth profiles and never reaches this code path — which is the reason the bug shipped and is
recorded in F53's area, not something you are asked to fix here).

**The end-to-end proof, and the one the brief insists on:** the fix must be demonstrated against a real
token, not only against fixtures. The register entry's measurement came from a live freeidp id_token;
reproduce it in your report by verifying that same token shape with the fixed code path — the cheapest
form is a test fixture built from a captured real token (header, payload, and the 86-character signature
segment copied verbatim) rather than a signature this repo minted itself. If you cannot capture one, say
so and say why; do not substitute a minted fixture and call it a real token.

## You own

- `internal/auth/jwks.go`
- `internal/auth/jwks_test.go`

## You do not touch

- `internal/auth/oidc.go`, `internal/auth/auth.go`, `internal/auth/local.go` (and every other
  `internal/**` file)
- `docs/FOLLOW-UPS.md`, `docs/deployment.md`, `docs/work-packages/**` — orchestrator-owned
- `web/**`, `Makefile`, `e2e/**`, `deploy/**`, `api/**`

## Report must contain

1. The SHA on the first line — the merge will use it.
2. Which policy you chose (strict or tolerant) and the paragraph defending it, quoted from the docblock.
3. The corrected docblock, and the §3.4 → §4.1.4 citation fix.
4. The fixture change (`ecSigner` → raw form) and the new table rows, with what each asserts.
5. Both mutations, their failure text, the grep proving each applied, and the clean `git status` after.
6. `go build`/`go vet`/`go test ./... -count=1` and `make -s lint` results, read in full — not exit
   codes alone.
7. The real-token proof, or the reason you could not get one.
8. Register text for closing F58, and the F60 entry if you found anything.
