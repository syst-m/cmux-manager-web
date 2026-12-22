# WP76 — F53: `e2e/**` is the one artefact the gate does not grade, and widening it costs four edits

**Owner:** deep-coder · **Wave:** 26 · **Base:** `main` @ `<set at dispatch>`
**Register:** closes **F53**. You may also create **F57** for anything you find.
**Sibling packages this wave:** WP74 (`internal/api`, `internal/kube`) and WP75 (`internal/auth`).
Neither touches `web/`, the `Makefile`, or `e2e/` — you own all three exclusively this wave.

## What this is

`web/tsconfig.json:20` is the repository's only tsconfig — `"include": ["src", "vite.config.ts"]` —
and `Makefile:258`'s `typecheck` target runs nothing else (`cd web && npm run typecheck`, which is
itself `tsc --noEmit`, `web/package.json:14`). CI calls that target at `.github/workflows/ci.yml:159`.
So **20 `.ts` files under `e2e/` are never type-checked by anything**: Playwright transpiles the
journeys and discards their types, and a type error in a spec surfaces only if a runtime assertion
happens to reach it.

F53's own evidence is from last wave: WP72 shipped `stream: row.getAttribute('data-stream')` — a
`Promise<string>` assigned to a field declared `string | null` — which passed `make typecheck`, passed
the commit, and appeared as `Expected: "" / Received: Promise {}` in the first `make e2e` run after it.
The register records the finding as a *class*: the repo's other self-auditing targets (`sha-check`,
`dist-check`, `doc-copies-check`) each grade an artefact, and the type of `e2e/**` is the artefact none
of them grades.

## The measurement, so you do not have to discover it

The risk F53 carries is "widening the gate ships a pile of pre-existing errors", and that risk is
**measured, not guessed**. Running `tsc --noEmit` over `e2e/**` at `a6d24a5` with `types: []` (i.e.
before `@types/node` exists) yields **46 errors in 8 of the 20 files**, and they split cleanly:

| count | code | what it is | goes away with `@types/node`? |
|---|---|---|---|
| 28 | TS2591 | `Cannot find name 'process' / 'Buffer' / '__dirname'` | yes |
| 8 | TS2307 | `Cannot find module 'node:crypto' / 'node:fs' / 'node:os' / 'node:path'` | yes |
| 6 | TS2304 | `Cannot find name 'process' / '__dirname'` (non-import sites) | yes |
| 3 | TS6133 | declared but never read | **no** |
| 1 | TS6196 | declared but never used (a type alias) | **no** |

42 of the 46 are the missing `@types/node` and are answered by installing it. **Four are real, and
they are the entire pre-existing surface the new gate will newly grade:**

```
e2e/journeys/01-login.spec.ts(21,44):        TS6133 'logIn' is declared but its value is never read
e2e/journeys/04-machine-detail.spec.ts(118,11): TS6133 'detail' is declared but its value is never read
e2e/journeys/08-secrets.spec.ts(23,10):      TS6133 'fingerprintLabel' is declared but its value is never read
e2e/journeys/10-settings.spec.ts(25,11):     TS6196 'QueryBody' is declared but never used
```

That is the whole cost of closing F53, and it is four deletions. Put the table in your report as the
evidence that the package's blast radius is what the brief claimed; if your run disagrees with it, say
so loudly, because a disagreement means the brief's measurement was wrong and the merge-base is the
first thing to check.

**The residual risk the measurement cannot remove:** the 42 node-typed errors are counted with the types
*absent*. Once `@types/node` is installed, `node:fs` calls get real signatures and a wrong arity or a
wrong argument type becomes visible for the first time. Expect some; fix them in `e2e/**` (you own it),
and do not weaken `strict` or sprinkle `// @ts-expect-error` to get to zero — each suppression you add
needs a docblock saying why, in the same voice the register uses for its own suppressions.

## The design decision: a second tsconfig, not a wider `include`

Two shapes and the brief takes a side:

1. **Widen `web/tsconfig.json`** — `"include": ["src", "vite.config.ts", "../e2e"]`. One invocation
   covers both trees, but it applies `jsx: react-jsx` and `lib: ["ES2022","DOM","DOM.Iterable"]` to
   Playwright specs that render nothing, and it makes a script named `web:typecheck` describe a
   directory that is not `web/`. It also means `web/tsconfig.json` — a file the web-app package owns —
   becomes the file that decides how the test suite is checked.
2. **Add `e2e/tsconfig.json`** with its own `compilerOptions` and have `Makefile`'s `typecheck` target
   run both. Two configs, each honest about the tree it describes, and the Makefile — which is the
   thing that already enumerates what the gate grades — is where the second one gets wired.

The brief recommends **2**, and requires that `e2e/tsconfig.json` **not** silently grade to a softer
standard than `web/tsconfig.json`: `strict`, `noUnusedLocals`, `noUnusedParameters`,
`noFallthroughCasesInSwitch`, `isolatedModules` and `verbatimModuleSyntax` should match `web`'s,
because the four real errors above are `noUnusedLocals` errors and an `e2e` config that sets
`noUnusedLocals: false` closes F53 by deleting the question. `module`/`moduleResolution`/`target`/`lib`
should be whatever the specs actually need (`lib: ["ES2022"]`, no `DOM` — a Playwright spec has no
DOM lib need, and adding it is how a spec starts compiling `window` in a file that runs in node).
`types` should name `["node"]` explicitly rather than leave it empty, so the resolution is stated in the
file instead of implied by a directory layout.

Say which you chose and why in the report even if you choose the brief's recommendation — the file is
the contract, the reasoning is the reason it is shaped that way.

## The `node_modules` hazard, which is the part most likely to cost you a day

`e2e/node_modules` is a **tracked symlink** whose target is `../web/node_modules`. `web/node_modules`
is gitignored, so it does **not** appear in a fresh worktree. The established fix, and the rule:

```
ln -s /home/cmux/workspace/git/cmux-manager-web/web/node_modules <your-worktree>/web/node_modules
```

**Never run `npm ci` in a worktree.** It resolves through that symlink and wipes the *main checkout's*
`node_modules` — a hazard that used to break the orchestrator's own gate runs and is now patched in the
Makefile's `web:` and `dist-check:` targets (both skip `npm ci` when `web/node_modules` is a symlink),
but the patch protects the Makefile path, not a bare `npm ci` you type yourself.

That leaves the actual install of `@types/node`, and the brief prescribes the two-step so that the
*committed* change and the *local* verification do not contaminate each other:

1. **The committed change:** add `@types/node` to `web/package.json`'s `devDependencies` and update
   `web/package-lock.json` **without touching any `node_modules`** — `npm install --package-lock-only`
   does exactly that. Pin it the way the file pins everything else (an exact or `~` range, matching the
   style of the `"typescript": "~5.9.3"` line next to it), and check what `web/package.json`'s existing
   `@types/*` entries use before choosing.
2. **The local verification:** create the symlink above, then install the one package into the shared
   tree with `npm install --no-save @types/node@<the pin you chose>` run from the main checkout's `web`
   directory — additive, and it is what CI's own `npm ci` (`.github/workflows/ci.yml:156`) will produce
   from your lockfile change anyway. Do not run it from your worktree's `web` directory without the
   `--no-save` flag: npm will rewrite `web/package.json` through the symlink and your diff will contain
   an install artefact instead of your edit.

If `--package-lock-only` produces a lockfile diff that is much larger than adding one entry, stop and
report it — a lockfile rewrite that reorders 400 entries is a diff the next merge cannot read, and it is
the kind of thing that should be its own commit or its own finding, not a rider on F53.

## Gates

```
cd <worktree> && make typecheck        # the target you are changing — must be green for BOTH configs
cd <worktree> && make lint
cd <worktree> && make e2e E2E_PORT=<from the README port table>
```

`make typecheck` is the deliverable: it must exit 0 with the new target in place, and it must be the
target that would have caught WP72's `Promise` bug. Prove that in the report — the cheapest proof is to
re-introduce the bug in a scratch copy of one spec (`await` removed), run `make typecheck`, quote the
error, and revert. That is the mutation for this package and it is the one the brief requires, because
the whole claim of F53 is "this gate would have caught it", and a claim about a gate is only worth its
worst caught case.

`make e2e` matters because you are editing five spec files. The four `noUnusedLocals` deletions must
not change what the suite asserts — the baseline is **53 tests across 15 legs** and it must still be
53. If a deletion changes the count, you deleted something the suite was using through a path the
compiler could not see, and that is a finding, not a fix.

`make lint` should be a no-op for this package except through `Makefile` changes; if `sha-check` or
`doc-copies-check` moves, check whether you edited something outside your ownership.

## You own

- `e2e/tsconfig.json` (new) — if you go with option 1 instead, then `web/tsconfig.json`
- `web/package.json`, `web/package-lock.json`
- `Makefile`
- `e2e/**` (all 20 `.ts` files, plus `e2e/README.md` if the target list there needs the new target)

## You do not touch

- `web/src/**` and `web/dist/**` — the bundle is a seam and no `web/src` change is in flight this wave,
  so there is nothing for you to rebuild. If your type work needs a `web/src` edit, that is a signal you
  have drifted out of scope.
- `internal/**` — WP74 and WP75 own every Go file this wave.
- `.github/workflows/ci.yml` — it already calls `make typecheck` (`:159`), so your Makefile change
  reaches CI automatically. Adding a second CI step for `e2e/tsconfig.json` is a decision the
  orchestrator makes, not a package.
- `docs/FOLLOW-UPS.md` — orchestrator-owned; put your register text in your report.

## Report must contain

1. Which tsconfig shape you chose and the paragraph defending it.
2. The `@types/node` pin and the size of the lockfile diff (lines added/removed), plus the command you
   used to install it locally.
3. The `make typecheck` output for both configs, and the re-introduced-`await` mutation with its error
   text and the clean `git status` after reverting.
4. `make e2e` result — passed count and leg count, against the 53/15 baseline.
5. Every spec file you edited beyond the four `noUnusedLocals` fixes, and why each edit was needed.
6. Register text for closing F53 and, if you found anything, the F57 entry.
