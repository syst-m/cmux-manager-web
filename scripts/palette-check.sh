#!/usr/bin/env bash
#
# palette-check — validate the chart palettes in web/src/styles/tokens.css.
# (design.md §7; `make palette-check`; the CI web job runs it.)
#
# Six checks, both modes:
#
#   1. Hue order        — the ramp reads violet > orange > aqua > yellow >
#                          magenta > green > blue > red in slot order s1..s8.
#                          The order is the CVD-safety mechanism (design.md
#                          §2.4); a permuted file is a re-rolled palette.
#   2. Lightness band   ┐
#   3. Chroma floor      │ computed by scripts/validate_palette.js (the
#   4. CVD separation   │ dataviz validator) against this project's own
#      + 4b normal-vision ┘ surfaces — #fbfbf9 light, #16181a dark.
#   5. Contrast vs surface ┘
#   6. Documented values — every extracted token equals the hex the design
#      doc publishes, and --surface still equals the doc's surface. Catches a
#      re-stepped color committed without design.md §2.4 being updated.
#
# Checks 1 and 6 run natively here (they are table comparisons, not math);
# checks 2–5 are the validator's five computed checks. Exit 0 only when all
# six pass in both modes — the validator exits 1 on any hard FAIL (its WARN
# bands still exit 0, so the light mode's documented contrast relief does not
# fail the gate).
#
# Input: plain `--name: #rrggbb;` declarations (WP5's format contract). The
# ramp regex is `--s1`..`--s8`; the spacing scale (`--s-1`..`--s-16`) and the
# status/meter palettes are excluded by the name shape. Sections switch on the
# `data-theme` attribute exactly as mockups.css does it; a `:root` selector
# (with or without a light value) reads as the light block. An absent file is
# a loud FAIL naming the web-app package — web/src/styles/tokens.css is owned
# by WP5 this wave, and a gate that passes over an absent input proves only
# that nothing checked it.

set -u

TOKENS="${1:-web/src/styles/tokens.css}"
HERE="$(cd "$(dirname "$0")" && pwd)"
VALIDATOR="$HERE/validate_palette.js"

# The documented palettes — design.md §2.4, the validator's own output.
EXPECTED_LIGHT="6250d6 eb6834 1baf7a eda100 e87ba4 008300 2a78d6 e34948"
EXPECTED_DARK="9085e9 d95926 199e70 c98500 d55181 0ca30c 3987e5 e66767"
# The two surfaces design.md §7 names for the validator run.
EXPECTED_SURFACE_LIGHT="fbfbf9"
EXPECTED_SURFACE_DARK="16181a"

FAILURES=0
fail() { printf 'FAIL: %s\n' "$*"; FAILURES=$((FAILURES + 1)); }
ok()   { printf 'ok:   %s\n' "$*"; }

if [ ! -f "$TOKENS" ]; then
  printf 'FAIL: %s is missing — web/src/styles/tokens.css (the web-app package, WP5) owns it this wave; nothing was checked\n' "$TOKENS" >&2
  exit 1
fi
if [ ! -f "$VALIDATOR" ]; then
  printf 'FAIL: %s is missing — cannot run checks 2–5\n' "$VALIDATOR" >&2
  exit 1
fi

# -- extract ---------------------------------------------------------------
# Prints "light sN <hex>" / "dark sN <hex>" / "surface <mode> <hex>" per token.
PARSED="$(awk '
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
' "$TOKENS")"

declare -A L D
SURFACE_LIGHT="MISSING"
SURFACE_DARK="MISSING"
while read -r what slot val; do
  if [ "$what" = "surface" ]; then
    if [ "$slot" = "light" ]; then SURFACE_LIGHT="$val"; else SURFACE_DARK="$val"; fi
  else
    slot="${slot#s}"   # "s1" -> "1"; the slot number alone keys the array
    if [ "$what" = "light" ]; then L["$slot"]="$val"; else D["$slot"]="$val"; fi
  fi
done <<< "$PARSED"

# -- checks 2–5: the computed half ------------------------------------------
run_validator() {  # $1=mode $2=space-joined list $3=surface hex
  local mode="$1" list="$2" surf="$3"
  local csv out
  csv="$(printf '#%s,#%s,#%s,#%s,#%s,#%s,#%s,#%s' $list)"
  out="$(node "$VALIDATOR" "$csv" --mode "$mode" --surface "#$surf" 2>&1)"
  local rc=$?
  printf '%s\n' "$out" | grep -E 'PASS|FAIL|WARN' | sed "s/^/    /"
  if [ $rc -eq 0 ]; then
    ok "checks 2–5 ($mode): validate_palette.js — band, chroma, CVD(+4b), contrast"
  else
    fail "checks 2–5 ($mode): validate_palette.js hard-FAIL (output above)"
  fi
}

# -- checks 1 and 6, then the validator run, per mode -------------------------
for m in light dark; do
  if [ "$m" = "light" ]; then arr=L; exp="$EXPECTED_LIGHT"; surf="$SURFACE_LIGHT"
  else arr=D; exp="$EXPECTED_DARK"; surf="$SURFACE_DARK"; fi
  declare -n got="$arr"
  order=""; set=""
  for i in 1 2 3 4 5 6 7 8; do
    order="$order ${got[$i]}"
    set="$set $(printf '%s' "${got[$i]}" | grep -o '[0-9a-f]\{6\}' | sort -u | tr '\n' ' ')"
  done
  order="$(printf '%s' "$order" | sed 's/^ //')"
  set="$(printf '%s' "$set" | sed 's/  */ /g;s/^ //;s/ $//' | tr ' ' '\n' | grep -v '^MISSING$' | sort -u | tr '\n' ' ' | sed 's/ $//')"
  want_set="$(printf '%s' "$exp" | tr ' ' '\n' | sort -u | tr '\n' ' ' | sed 's/ $//')"

  missing=""
  for i in 1 2 3 4 5 6 7 8; do
    [ "${got[$i]}" = "MISSING" ] && missing="$missing --s$i"
  done
  if [ -n "$missing" ]; then
    fail "check 1/6 ($m): ramp token(s) not found in $TOKENS:$missing"
  fi

  if [ "$order" = "$exp" ]; then
    ok "check 1 ($m): hue order violet>orange>aqua>yellow>magenta>green>blue>red"
  else
    fail "check 1 ($m): hue order — got $order"
  fi

  if [ "$set" = "$want_set" ]; then
    ok "check 6 ($m): values are from the documented palette"
  else
    fail "check 6 ($m): values differ from design.md §2.4 — got $set"
  fi

  exp_surf="$EXPECTED_SURFACE_LIGHT"
  [ "$m" = "dark" ] && exp_surf="$EXPECTED_SURFACE_DARK"
  got_surf="$surf"
  if [ "$got_surf" = "$exp_surf" ]; then
    ok "check 6 ($m): --surface #$got_surf matches design.md §2.1"
  elif [ "$got_surf" = "MISSING" ]; then
    fail "check 6 ($m): --surface token not found"
  else
    fail "check 6 ($m): --surface #$got_surf, design.md §2.1 says #$exp_surf"
  fi

  run_validator "$m" "$order" "$got_surf"
done

echo
if [ "$FAILURES" -gt 0 ]; then
  printf 'palette-check: FAIL — %s failing check(s) in %s\n' "$FAILURES" "$TOKENS" >&2
  exit 1
fi
printf 'palette-check: ok — six checks, both modes, %s\n' "$TOKENS"