#!/usr/bin/env bash
# Usage: check-scan.sh <text report> [csv]
# Checks a FilmCheck text report: every planted problem found, no false alarms.
set -uo pipefail
R="$1"; fail=0
want() { if grep -qF -- "$1" "$R"; then echo "  found:     $1"; else echo "  MISSING:   $1"; fail=1; fi; }
clean() { if grep -E '^\[(PROBLEM|CHECK)\]' "$R" | grep -qF -- "$1"; then echo "  FALSE ALARM: $1"; grep -A4 -F -- "$1" "$R"; fail=1; else echo "  left alone: $1"; fi; }
echo "Planted problems:"
want "Wrong language: audio is French"
want "Probably wrong language: the file name says French"
want "Cut off: the film stops"
want "Broken ending: the picture freezes"
want "Ending may be missing: the last"
want "part 2 is missing"
want "Folder has no film in it"
want "Poor source: file name says it's a camcorder"
want "Very low bitrate for SD"
want "No sound"
want "Damaged"
want "Unfinished download"
grep -A3 "Black End" "$R" | grep -q "^\[CHECK\]\|Ending may be missing" || { echo "  Black End should be a CHECK"; fail=1; }
if grep "^\[PROBLEM\]" "$R" | grep -q "Black End"; then echo "  Black End must not be a PROBLEM"; fail=1; fi
echo "Look-alikes:"
for f in "Good Film" "Harry Potter" "French Kiss" "Trailer Park" "US Tag" "Short Film" "Artwork" "Casablanca" "Subs"; do clean "$f"; done
if [ -n "${2:-}" ]; then
  echo "Scanned and OK in the spreadsheet:"
  for f in "Trailer Park Boys" "Short Film" "Harry Potter" "French Kiss" "Casablanca" "Good Film"; do
    if grep -qE "^(\xEF\xBB\xBF)?OK,$f" "$2"; then echo "  OK: $f"; else echo "  NOT OK/NOT SCANNED: $f"; fail=1; fi
  done
fi
exit $fail
