// palette-search.mjs — find a CVD-safe categorical ordering for cmux-manager-web.
//
// The dataviz method says the categorical *ordering* is the CVD-safety mechanism,
// and that candidate orderings must be enumerated and only passing ones chosen.
// This enumerates every ordering of the brand's 8 hues with violet pinned to
// slot 1 (the brand accent), scores each against the validator in both modes on
// this project's own surfaces, and reports the best.
//
// Usage: node scripts/palette-search.mjs <path-to-validate_palette.js>
//        [--limit N]

const [, , scriptPath] = process.argv;
if (!scriptPath) {
  console.error('usage: node scripts/palette-search.mjs <path-to-validate_palette.js>');
  process.exit(2);
}
const { validate } = await import(new URL(`file://${scriptPath}`));

const SURFACES = {
  light: '#fbfbf9', // --surface-card, light theme
  dark: '#16181a',  // --surface-card, dark theme
};

// The eight brand hues (light step / dark step). Derived from the dataviz
// reference instance, with violet promoted to the brand accent.
const HUES = [
  { name: 'violet', light: '#6250d6', dark: '#9085e9' },
  { name: 'blue', light: '#2a78d6', dark: '#3987e5' },
  { name: 'orange', light: '#eb6834', dark: '#d95926' },
  { name: 'aqua', light: '#1baf7a', dark: '#199e70' },
  { name: 'yellow', light: '#eda100', dark: '#c98500' },
  { name: 'magenta', light: '#e87ba4', dark: '#d55181' },
  { name: 'green', light: '#008300', dark: '#0ca30c' },
  { name: 'red', light: '#e34948', dark: '#e66767' },
];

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
console.log(`orderings tested: ${results.length}`);
console.log(`passing both modes (adjacent pairlist): ${passing.length}\n`);

for (const r of passing.slice(0, 8)) {
  console.log(
    `worst-cvd ${r.min.toFixed(1)}  ` +
      `light: cvd ${r.light.cvd.toFixed(1)} normal ${r.light.normal.toFixed(1)} contrast:${r.light.contrastStatus}  ` +
      `dark: cvd ${r.dark.cvd.toFixed(1)} normal ${r.dark.normal.toFixed(1)} contrast:${r.dark.contrastStatus}`,
  );
  console.log(`  ${r.order.join(' > ')}`);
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
for (const t of passingTriples) {
  console.log(`  ${t.map((h) => `${h.name} ${h.light}/${h.dark}`).join('  ')}`);
}
