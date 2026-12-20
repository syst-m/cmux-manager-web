// palette-search.mjs — find a CVD-safe categorical ordering for cmux-manager-web.
//
// The dataviz method says the categorical *ordering* is the CVD-safety mechanism,
// and that candidate orderings must be enumerated and only passing ones chosen.
// This enumerates every ordering of a palette's 8 hues with slot 1 pinned to the
// brand accent, scores each against the validator in both modes on that palette's
// own surfaces, and reports the best.
//
// Usage: node scripts/palette-search.mjs [path-to-validate_palette.js]
//          [--limit N] [--palette NAME] [--validator PATH] [--help]
//
//   positional / --validator  the validator module to import. Default:
//                             validate_palette.js next to this script.
//   --limit N                 orderings (and triples) to print. Default 8.
//   --palette NAME            which palette from docs/mockups/palettes.json to
//                             search. Default: current. `current` searches the
//                             shipped eight hues — the run that produced
//                             design.md §2.4; `ledger` searches that direction's
//                             eight hues, and so on.
//   --help                    this text.
//
// Two fixes WP24 made here, both in the brief's scope ("use the palette tooling
// and fix it if it cannot validate the alternatives"):
//
//   * The documented invocation is a *relative* path, and the old code did
//     `new URL(\`file://${scriptPath}\`)`, which reads a relative path's first
//     segment as the URL host — so `node scripts/palette-search.mjs
//     scripts/validate_palette.js` died with ERR_INVALID_FILE_URL_HOST and only
//     an absolute path worked. Paths now go through path.resolve + pathToFileURL.
//   * `--limit N` was documented and never implemented, and `--help` was consumed
//     as the validator path (so `--help` exited 1). Both are implemented now, and
//     the validator path is optional, so `--help` works with no arguments at all.

import { fileURLToPath, pathToFileURL } from 'node:url';
import { dirname, resolve, join } from 'node:path';
import { existsSync, readFileSync } from 'node:fs';

const SELF = dirname(fileURLToPath(import.meta.url));
const DEFAULT_VALIDATOR = join(SELF, 'validate_palette.js');
const DEFAULT_MANIFEST = join(SELF, '..', 'docs', 'mockups', 'palettes.json');

function usage() {
  console.log(`usage: node scripts/palette-search.mjs [path-to-validate_palette.js]
           [--limit N] [--palette NAME] [--validator PATH] [--help]

  path-to-validate_palette.js  the validator module to import
                               (default: validate_palette.js next to this script)
  --limit N                    orderings and triples to print (default 8)
  --palette NAME               palette from docs/mockups/palettes.json to search
                               (default: current)
  --validator PATH             same as the positional argument, for when you want
                               it spelled out
  --help                       this text

Searches every ordering of the palette's hues with slot 1 pinned to the brand
accent, scores each in both modes on the palette's own surfaces, and prints the
best passing ones plus the all-pairs triples that clear the same floors.`);
}

const opts = { validator: DEFAULT_VALIDATOR, limit: 8, palette: 'current' };
const argv = process.argv.slice(2);
for (let i = 0; i < argv.length; i++) {
  let a = argv[i];
  let val;
  const eq = a.indexOf('=');
  if (a.startsWith('--') && eq > 0) { val = a.slice(eq + 1); a = a.slice(0, eq); }
  switch (a) {
    case '-h': case '--help':
      usage();
      process.exit(0);
      break;
    case '--limit':
      val ??= argv[++i];
      if (!/^\d+$/.test(String(val ?? '')) || Number(val) < 1) {
        console.error(`--limit needs a positive integer (got ${JSON.stringify(val)})`);
        process.exit(2);
      }
      opts.limit = Number(val);
      break;
    case '--palette':
      val ??= argv[++i];
      if (!val) { console.error('--palette needs a value'); process.exit(2); }
      opts.palette = val;
      break;
    case '--validator':
      val ??= argv[++i];
      if (!val) { console.error('--validator needs a value'); process.exit(2); }
      opts.validator = val;
      break;
    default:
      if (a.startsWith('-')) { console.error(`unknown flag: ${a}`); usage(); process.exit(2); }
      if (opts.validator !== DEFAULT_VALIDATOR) {
        console.error(`unexpected extra positional: ${a}`);
        process.exit(2);
      }
      opts.validator = a;
  }
}

if (!existsSync(opts.validator)) {
  console.error(`validator not found: ${opts.validator}`);
  process.exit(1);
}
const { validate } = await import(pathToFileURL(resolve(opts.validator)).href);

// -- the hues to search --------------------------------------------------------
// From the manifest when there is one (so any palette declared there is
// searchable, not just the shipped set), else the inline table the script shipped
// with. The manifest stores the ramp in slot order alongside the slot names, so
// zipping order[i] with light.ramp[i]/dark.ramp[i] rebuilds the hues.
const INLINE = {
  order: ['violet', 'blue', 'orange', 'aqua', 'yellow', 'magenta', 'green', 'red'],
  light: ['#6250d6', '#2a78d6', '#eb6834', '#1baf7a', '#eda100', '#e87ba4', '#008300', '#e34948'],
  dark: ['#9085e9', '#3987e5', '#d95926', '#199e70', '#c98500', '#d55181', '#0ca30c', '#e66767'],
  surface: { light: '#fbfbf9', dark: '#16181a' },
  label: 'Vellum (inline table)',
};

let hueSet = INLINE;
let manifestNote = 'no manifest — using the inline hue table';
const manifestPath = existsSync(DEFAULT_MANIFEST) ? DEFAULT_MANIFEST : null;
if (manifestPath) {
  const m = JSON.parse(readFileSync(manifestPath, 'utf8'));
  const p = m.palettes?.[opts.palette];
  if (!p) {
    console.error(`palettes.json has no palette named ${JSON.stringify(opts.palette)} — known: ${Object.keys(m.palettes || {}).join(', ')}`);
    process.exit(1);
  }
  hueSet = {
    order: p.order,
    light: p.light.ramp,
    dark: p.dark.ramp,
    surface: { light: p.light.surface, dark: p.dark.surface },
    label: p.label ?? opts.palette,
  };
  manifestNote = manifestPath;
} else if (opts.palette !== 'current') {
  console.error(`no manifest at ${DEFAULT_MANIFEST}: only \`current\` has an inline hue table`);
  process.exit(1);
}
if (hueSet.order.length !== 8) {
  console.error(`${opts.palette}: expected 8 hues, got ${hueSet.order.length}`);
  process.exit(1);
}

const HUES = hueSet.order.map((name, i) => ({ name, light: hueSet.light[i], dark: hueSet.dark[i] }));
const SURFACES = hueSet.surface;

function* permutations(arr) {
  if (arr.length <= 1) { yield arr; return; }
  for (let i = 0; i < arr.length; i++) {
    const rest = [...arr.slice(0, i), ...arr.slice(i + 1)];
    for (const p of permutations(rest)) yield [arr[i], ...p];
  }
}

// Score a palette in one mode: the validator's own numbers, worst-first.
// Report rows are [label, status, detail]; statuses are pass|fail|warn|relief.
function row(report, label) {
  return report.find((r) => r[0] === label) ?? [];
}
function num(detail) {
  // Only the numbers after ΔE — the detail string also contains hex colours.
  const m = String(detail ?? '').match(/ΔE\s*([\d.]+)/g) ?? [];
  const vals = m.map((s) => Number(s.replace(/[^\d.]/g, '')));
  return vals.length ? Math.min(...vals) : null;
}
function score(order, mode) {
  const palette = order.map((h) => h[mode]);
  const { report } = validate(palette, { mode, surface: SURFACES[mode] });
  const cvd = row(report, 'CVD separation');
  const normal = row(report, 'Normal-vision floor');
  const contrast = row(report, 'Contrast vs surface');
  return {
    cvd: num(cvd[2]),
    cvdStatus: cvd[1],
    normal: num(normal[2]),
    normalStatus: normal[1],
    contrastStatus: contrast[1],
    pass: cvd[1] === 'pass' && normal[1] === 'pass',
  };
}

const head = HUES[0];
const rest = HUES.slice(1);
const results = [];

for (const tail of permutations(rest)) {
  const order = [head, ...tail];
  const l = score(order, 'light');
  const d = score(order, 'dark');
  results.push({
    order: order.map((h) => h.name),
    light: l,
    dark: d,
    both: l.pass && d.pass,
    min: Math.min(l.cvd ?? 0, d.cvd ?? 0),
  });
}

const passing = results.filter((r) => r.both).sort((a, b) => b.min - a.min);
console.log(`palette: ${opts.palette} (${hueSet.label})  ·  hues from ${manifestNote}`);
console.log(`surfaces: light ${SURFACES.light}  dark ${SURFACES.dark}`);
console.log(`slot 1 pinned to ${head.name} (the brand accent) — 7! = ${results.length} orderings`);
console.log(`passing both modes (adjacent pairlist): ${passing.length}\n`);

for (const r of passing.slice(0, opts.limit)) {
  console.log(
    `worst-cvd ${r.min.toFixed(1)}  ` +
      `light: cvd ${r.light.cvd.toFixed(1)} normal ${r.light.normal.toFixed(1)} contrast:${r.light.contrastStatus}  ` +
      `dark: cvd ${r.dark.cvd.toFixed(1)} normal ${r.dark.normal.toFixed(1)} contrast:${r.dark.contrastStatus}`,
  );
  console.log(`  ${r.order.join(' > ')}`);
}
if (passing.length === 0) {
  console.log('  (none — this hue set has no ordering that clears both hard gates in both modes)');
}

// All-pairs forms (scatter / bubble / small multiples) are capped at three
// slots: no ordering of the full eight can clear the all-pairs floors, and the
// documented-palette rule forbids re-stepping the hues. So find the triples
// that do, and name that subset explicitly.
function* triples(arr) {
  for (let a = 0; a < arr.length; a++)
    for (let b = a + 1; b < arr.length; b++)
      for (let c = b + 1; c < arr.length; c++) yield [arr[a], arr[b], arr[c]];
}

const passingTriples = [];
let tested = 0;
for (const t of triples(HUES)) {
  tested++;
  const ok = ['light', 'dark'].every((mode) => {
    const { report } = validate(t.map((h) => h[mode]), {
      mode,
      surface: SURFACES[mode],
      pairs: 'all',
    });
    return (
      row(report, 'CVD separation')[1] === 'pass' &&
      row(report, 'Normal-vision floor')[1] === 'pass'
    );
  });
  if (ok) passingTriples.push(t);
}
console.log(`\ntriples tested: ${tested}  passing all-pairs in both modes: ${passingTriples.length}`);
for (const t of passingTriples.slice(0, opts.limit)) {
  console.log(`  ${t.map((h) => `${h.name} ${h.light}/${h.dark}`).join('  ')}`);
}
