#!/usr/bin/env bash
#
# palette-check — validate a chart palette against docs/design.md.
# (design.md §7; `make palette-check`; the CI web job runs it.)
#
# Six checks, both modes:
#
#   1. Hue order        — the ramp reads in the order the palette declares.
#                          The order is the CVD-safety mechanism (design.md
#                          §2.4); a permuted file is a re-rolled palette.
#   2. Lightness band   ┐
#   3. Chroma floor      │ computed by scripts/validate_palette.js (the
#   4. CVD separation   │ dataviz validator) against this palette's own
#      + 4b normal-vision ┘ surfaces — light and dark, never an inversion.
#   5. Contrast vs surface ┘
#   6. Documented values — every extracted token equals the hex the palette
#      documents, and --surface still matches. Catches a re-stepped colour
#      committed without the documentation being updated.
#
# Checks 1 and 6 are table comparisons and run natively here; checks 2–5 are the
# validator's five computed checks. Exit 0 only when all six pass in both modes —
# the validator exits 1 on any hard FAIL (its WARN bands still exit 0, so the
# light mode's documented contrast relief does not fail the gate).
#
# ─── what it can validate, and what changed ──────────────────────────────────
#
# The script used to carry one palette in three variables and could therefore
# answer exactly one question: "does web/src/styles/tokens.css still match
# design.md §2.4?" An alternative direction's palette failed check 6 by
# definition — the gate could reject a proposal without being able to grade it,
# which is the thing WP24 needs it to do. The expected values now come from
# docs/mockups/palettes.json, the palette manifest, and the script takes:
#
#   palette-check.sh                                    # tokens.css vs `current`
#   palette-check.sh <file.css>                         # any stylesheet vs `current`
#   palette-check.sh --palette ledger                   # a proposed palette, as
#                                                       # declared in the manifest
#   palette-check.sh docs/mockups/mockups-ledger.css \
#                    --palette ledger                   # that direction's own CSS
#                                                       # against its own entry
#   palette-check.sh --palette all                      # every entry, one report
#
# `--palette NAME` with no file validates the manifest entry on its own (checks
# 1/6 are then the manifest's own declaration — the line says so rather than
# pretending a file was read); with a file it compares that file's hexes against
# the entry, which is the real check. `current` keeps a hardcoded fallback so a
# missing manifest cannot take the CI gate down; any other name without a
# manifest fails loudly.
#
# Input format for a stylesheet: plain `--name: #rrggbb;` declarations (WP5's
# format contract). The ramp regex is `--s1`..`--s8`; the spacing scale
# (`--s-1`..`--s-16`) and the status/meter palettes are excluded by the name
# shape. Sections switch on the `data-theme` attribute exactly as mockups.css
# does it; a `:root` selector (with or without a light value) reads as the light
# block. An absent file is a loud FAIL naming the web-app package —
# web/src/styles/tokens.css is owned by WP5, and a gate that passes over an
# absent input proves only that nothing checked it.

set -u

HERE="$(cd "$(dirname "$0")" && pwd)"
VALIDATOR="$HERE/validate_palette.js"
MANIFEST="${PALETTE_MANIFEST:-$HERE/../docs/mockups/palettes.json}"
# Normalise it so the `source:` lines in the report read as one clean path
# instead of `…/scripts/../docs/mockups/palettes.json`.
if [ -f "$MANIFEST" ]; then
  MANIFEST="$(cd "$(dirname "$MANIFEST")" && pwd)/$(basename "$MANIFEST")"
fi

# The shipped palette, kept inline as the fallback for `current` when the
# manifest is absent — design.md §2.4, the validator's own output.
FALLBACK_LIGHT="6250d6 eb6834 1baf7a eda100 e87ba4 008300 2a78d6 e34948"
FALLBACK_DARK="9085e9 d95926 199e70 c98500 d55181 0ca30c 3987e5 e66767"
FALLBACK_SURFACE_LIGHT="fbfbf9"
FALLBACK_SURFACE_DARK="16181a"

usage() {
  cat <<'USAGE'
usage: palette-check.sh [STYLESHEET] [--palette NAME|all]
       palette-check.sh --help

  STYLESHEET          a CSS file to read the ramp from. Default:
                      web/src/styles/tokens.css (the shipped tokens).
  --palette NAME      which palette from docs/mockups/palettes.json the values are
                      checked against. Default: current. `all` validates every
                      entry in the manifest, one report per palette.
  --help              this text.

Exit 0 only when all six checks pass in both modes.
USAGE
}

TOKENS=""
PALETTE="current"
while [ $# -gt 0 ]; do
  case "$1" in
    -h|--help) usage; exit 0 ;;
    --palette) [ $# -ge 2 ] || { printf 'FAIL: --palette needs a value\n' >&2; exit 2; }; PALETTE="$2"; shift 2 ;;
    --palette=*) PALETTE="${1#--palette=}"; shift ;;
    -*) printf 'FAIL: unknown flag %s\n' "$1" >&2; usage >&2; exit 2 ;;
    *) [ -n "$TOKENS" ] && { printf 'FAIL: more than one stylesheet given (%s, %s)\n' "$TOKENS" "$1" >&2; exit 2; }
       TOKENS="$1"; shift ;;
  esac
done
# No stylesheet given: `current` keeps its historical default (the shipped token
# file, so `make palette-check` and CI are unchanged), and any other palette
# takes the stylesheet its manifest entry names — asking about ledger and then
# reading tokens.css would grade the wrong file.
if [ -z "$TOKENS" ] && [ "$PALETTE" = "current" ]; then
  TOKENS="web/src/styles/tokens.css"
fi

FAILURES=0
fail() { printf 'FAIL: %s\n' "$*"; FAILURES=$((FAILURES + 1)); }
ok()   { printf 'ok:   %s\n' "$*"; }

if [ ! -f "$VALIDATOR" ]; then
  printf 'FAIL: %s is missing — cannot run checks 2–5\n' "$VALIDATOR" >&2
  exit 1
fi

# -- manifest access ----------------------------------------------------------
# Emits "<mode>_surface <hex>", "<mode>_ramp <8 hexes>", "order <hue names>", and
# "css <path>" when the entry names a stylesheet.
manifest_dump() {  # $1 = palette name
  node -e '
    const fs = require("fs");
    const m = JSON.parse(fs.readFileSync(process.argv[1], "utf8"));
    const p = m.palettes && m.palettes[process.argv[2]];
    if (!p) { console.error(`palettes.json has no palette named ${process.argv[2]}`); process.exit(1); }
    for (const mode of ["light", "dark"]) {
      const ramp = (p[mode].ramp || []).map((h) => h.replace(/^#/, "").toLowerCase());
      if (ramp.length !== 8) { console.error(`${process.argv[2]}.${mode}.ramp must hold 8 hexes, got ${ramp.length}`); process.exit(1); }
      console.log(`${mode}_surface ${String(p[mode].surface || "").replace(/^#/, "").toLowerCase()}`);
      console.log(`${mode}_ramp ${ramp.join(" ")}`);
    }
    console.log(`order ${(p.order || []).join(">")}`);
    if (p.css) console.log(`css ${p.css}`);
  ' "$MANIFEST" "$1"
}

manifest_names() {
  node -e '
    const m = JSON.parse(require("fs").readFileSync(process.argv[1], "utf8"));
    console.log(Object.keys(m.palettes || {}).join(" "));
  ' "$MANIFEST"
}

# -- one palette, both modes ---------------------------------------------------
# $1 name  $2 mode  $3 ramp (8 hexes)  $4 surface  $5 expected ramp
# $6 expected surface  $7 hue-order string  $8 source ("file" | "manifest")
#
# The `current` palette prints in the pre-manifest format verbatim, so a CI log
# from before the manifest still diffs cleanly; a named alternative carries its
# name in the tag, because six identical lines from three palettes is not a
# report.
check_mode() {
  local name="$1" mode="$2" ramp="$3" surf="$4" exp="$5" exp_surf="$6" order="$7" src="$8"
  local tag="$mode" set=""
  [ "$name" = "current" ] || tag="$name/$mode"

  # check 1 — the ramp reads in the documented order. From a file this compares
  # the file's s1..s8 against the manifest's declared order; from the manifest
  # alone it is the declaration, and the line says so rather than implying a
  # stylesheet was read.
  if [ "$src" = "manifest" ]; then
    ok "check 1 ($tag): hue order $order (manifest declaration — no stylesheet for this palette)"
  elif [ "$ramp" = "$exp" ]; then
    ok "check 1 ($tag): hue order $order"
  else
    fail "check 1 ($tag): hue order — got $ramp, $name declares $exp"
  fi

  # check 6 — every value is one the palette documents (set membership, so a
  # permutation is caught by check 1 and a re-step by this one).
  if [ "$src" = "manifest" ]; then
    ok "check 6 ($tag): values are the manifest's own (no stylesheet for this palette)"
  else
    set="$(printf '%s' "$ramp" | tr ' ' '\n' | sort -u | tr '\n' ' ' | sed 's/ $//')"
    local want_set
    want_set="$(printf '%s' "$exp" | tr ' ' '\n' | sort -u | tr '\n' ' ' | sed 's/ $//')"
    if [ "$set" = "$want_set" ]; then
      ok "check 6 ($tag): values are from the documented palette"
    else
      fail "check 6 ($tag): values differ from $name's palette — got $set"
    fi
    if [ -z "$surf" ]; then
      fail "check 6 ($tag): --surface token not found"
    elif [ "$surf" = "$exp_surf" ]; then
      # `current` names the doc section the way the pre-manifest script did, so a
      # CI log from before the manifest still diffs cleanly; the alternatives are
      # documented in the manifest, not in design.md §2.1, so they say that.
      if [ "$name" = "current" ]; then
        ok "check 6 ($tag): --surface #$surf matches design.md §2.1"
      else
        ok "check 6 ($tag): --surface #$surf matches the documented surface"
      fi
    else
      fail "check 6 ($tag): --surface #$surf, $name documents #$exp_surf"
    fi
  fi

  # checks 2–5 — the computed half, against this palette's own surface.
  local csv out rc
  csv="$(printf '#%s,#%s,#%s,#%s,#%s,#%s,#%s,#%s' $ramp)"
  out="$(node "$VALIDATOR" "$csv" --mode "$mode" --surface "#$surf" 2>&1)"
  rc=$?
  printf '%s\n' "$out" | grep -E 'PASS|FAIL|WARN' | sed "s/^/    /"
  if [ "$rc" -eq 0 ]; then
    ok "checks 2–5 ($tag): validate_palette.js — band, chroma, CVD(+4b), contrast"
  else
    fail "checks 2–5 ($tag): validate_palette.js hard-FAIL (output above)"
  fi
}

# -- validate one named palette ------------------------------------------------
validate_palette() {  # $1 = palette name, $2 = stylesheet (may be "")
  local name="$1" file="$2" dump=""

  if [ -n "$MANIFEST" ] && [ -f "$MANIFEST" ]; then
    dump="$(manifest_dump "$name" 2>&1)" || { fail "palette '$name': $dump"; return; }
  elif [ "$name" = "current" ]; then
    # No manifest: fall back to the inline table so the CI gate survives it.
    dump="light_ramp $FALLBACK_LIGHT
dark_ramp $FALLBACK_DARK
light_surface $FALLBACK_SURFACE_LIGHT
dark_surface $FALLBACK_SURFACE_DARK
order violet>orange>aqua>yellow>magenta>green>blue>red"
    printf 'note: %s is missing — checking `current` against the inline fallback table\n' "$MANIFEST"
  else
    fail "palette '$name': $MANIFEST is missing, and only \`current\` has an inline fallback"
    return
  fi

  local exp_light exp_dark exp_surf_light exp_surf_dark order
  exp_light="$(printf '%s\n' "$dump" | awk '$1=="light_ramp"{sub(/^light_ramp /,"");print}')"
  exp_dark="$(printf '%s\n' "$dump" | awk '$1=="dark_ramp"{sub(/^dark_ramp /,"");print}')"
  exp_surf_light="$(printf '%s\n' "$dump" | awk '$1=="light_surface"{print $2}')"
  exp_surf_dark="$(printf '%s\n' "$dump" | awk '$1=="dark_surface"{print $2}')"
  order="$(printf '%s\n' "$dump" | awk '$1=="order"{sub(/^order /,"");print}')"

  # No stylesheet given? Use the one the entry names, resolved relative to the
  # manifest. That is what makes `--palette all` grade each direction's CSS
  # instead of only each entry's declaration.
  if [ -z "$file" ]; then
    local css_field="" css_path=""
    css_field="$(printf '%s\n' "$dump" | awk '$1=="css"{print $2}')"
    [ -n "$css_field" ] && css_path="$(dirname "$MANIFEST")/$css_field"
    [ -n "$css_path" ] && [ -f "$css_path" ] && file="$css_path"
  fi

  printf '\n── palette %s\n' "$name"

  if [ -n "$file" ]; then
    # Read the ramp out of a stylesheet and compare it to the entry.
    if [ ! -f "$file" ]; then
      fail "$file is missing — the package that owns it owns the palette; nothing was checked"
      return
    fi
    local parsed
    parsed="$(awk '
      {
        line = $0
        if (line ~ /data-theme[ \t]*=[ \t]*["\047]?dark/)        sec = "dark"
        else if (line ~ /data-theme[ \t]*=[ \t]*["\047]?light/)  sec = "light"
        else if (line ~ /^[ \t]*:root/)                           sec = "light"
        gsub(/\/\*[^*]*\*+([^\/\*][^*]*\*+)*\//, "", line)
        tmp = line
        while (match(tmp, /--[A-Za-z0-9-]+[ \t]*:[ \t]*#[0-9a-fA-F][0-9a-fA-F][0-9a-fA-F][0-9a-fA-F][0-9a-fA-F][0-9a-fA-F]/)) {
          decl = substr(tmp, RSTART, RLENGTH)
          tmp  = substr(tmp, RSTART + RLENGTH)
          name = decl; sub(/[ \t]*:.*$/, "", name)
          hex  = decl; sub(/^[^:]*:[ \t]*/, "", hex)
          hex  = tolower(substr(hex, 2))
          if (name ~ /^--s[1-8]$/) {
            slot = substr(name, 4)
            if (sec == "light") L[slot] = hex; else D[slot] = hex
          } else if (name == "--surface") {
            if (sec == "light") LS = hex; else DS = hex
          }
        }
      }
      END {
        for (i = 1; i <= 8; i++) {
          printf "light s%d %s\n", i, (L[i] == "" ? "MISSING" : L[i])
          printf "dark  s%d %s\n", i, (D[i] == "" ? "MISSING" : D[i])
        }
        printf "surface light %s\n", (LS == "" ? "MISSING" : LS)
        printf "surface dark  %s\n", (DS == "" ? "MISSING" : DS)
      }
    ' "$file")"

    local ramp_light ramp_dark surf_light surf_dark missing=""
    ramp_light="$(printf '%s\n' "$parsed" | awk '$1=="light"{print $3}' | tr '\n' ' ' | sed 's/ $//')"
    ramp_dark="$(printf '%s\n' "$parsed" | awk '$1=="dark"{print $3}' | tr '\n' ' ' | sed 's/ $//')"
    surf_light="$(printf '%s\n' "$parsed" | awk '$1=="surface" && $2=="light"{print $3}')"
    surf_dark="$(printf '%s\n' "$parsed" | awk '$1=="surface" && $2=="dark"{print $3}')"
    for v in $ramp_light $ramp_dark "$surf_light" "$surf_dark"; do
      [ "$v" = "MISSING" ] && missing="$missing $v"
    done
    if [ -n "$missing" ]; then
      fail "$file: ramp token(s) not found:$missing"
    fi
    printf '   source: %s\n' "$file"
    check_mode "$name" light "$ramp_light" "$surf_light" "$exp_light" "$exp_surf_light" "$order" file
    check_mode "$name" dark  "$ramp_dark"  "$surf_dark"  "$exp_dark"  "$exp_surf_dark"  "$order" file
  else
    # No stylesheet: validate the manifest entry on its own.
    printf '   source: %s (manifest only — no stylesheet for this palette yet)\n' "$MANIFEST"
    check_mode "$name" light "$exp_light" "$exp_surf_light" "$exp_light" "$exp_surf_light" "$order" manifest
    check_mode "$name" dark  "$exp_dark"  "$exp_surf_dark"  "$exp_dark"  "$exp_surf_dark"  "$order" manifest
  fi
}

# -- run -----------------------------------------------------------------------
if [ "$PALETTE" = "all" ]; then
  if [ ! -f "$MANIFEST" ]; then
    printf 'FAIL: --palette all needs %s\n' "$MANIFEST" >&2
    exit 1
  fi
  for name in $(manifest_names); do
    validate_palette "$name" ""
  done
else
  validate_palette "$PALETTE" "$TOKENS"
fi

echo
if [ "$FAILURES" -gt 0 ]; then
  printf 'palette-check: FAIL — %s failing check(s)\n' "$FAILURES" >&2
  exit 1
fi
if [ "$PALETTE" = "all" ]; then
  printf 'palette-check: ok — six checks, both modes, every palette in %s\n' "$MANIFEST"
else
  printf 'palette-check: ok — six checks, both modes, %s\n' "$TOKENS"
fi
