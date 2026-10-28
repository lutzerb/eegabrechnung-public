#!/usr/bin/env bash
# Prüft die Migrationen in api/internal/db/migrations.
#
# Hintergrund: golang-migrate merkt sich nur die HÖCHSTE ausgeführte Versionsnummer; alles
# darunter gilt als erledigt und wird still übersprungen. Deshalb:
#   1. keine doppelten Versionsnummern
#   2. neue Migrationen (gegenüber BASE_REF) haben up + down, heißen YYYYMMDDHHMMSS_name
#      (14-stelliger Zeitstempel) und sind größer als die höchste Version auf BASE_REF
# Ohne BASE_REF (lokaler Aufruf) wird nur Punkt 1 geprüft. Altbestand (001–005 ohne down)
# bleibt unbeanstandet.
set -euo pipefail

DIR=api/internal/db/migrations
BASE_REF="${BASE_REF:-}"
fail=0

dups=$(ls "$DIR" | grep '\.up\.sql$' | sed -E 's/^([0-9]+)_.*/\1/' | sort | uniq -d)
[ -z "$dups" ] || { echo "FEHLER: doppelte Versionsnummern: $dups"; fail=1; }

if [ -n "$BASE_REF" ]; then
  base_max=$(git ls-tree --name-only "$BASE_REF" "$DIR/" | sed -E 's#.*/([0-9]+)_.*#\1#' | sort -n | tail -1)
  new_files=$(git diff --name-only --diff-filter=A "$BASE_REF"...HEAD -- "$DIR" | grep '\.up\.sql$' || true)
  for f in $new_files; do
    name=$(basename "$f"); v=${name%%_*}
    [ -f "${f%.up.sql}.down.sql" ] || { echo "FEHLER: $name hat keine .down.sql"; fail=1; }
    if ! [[ "$v" =~ ^[0-9]{14}$ ]]; then
      echo "FEHLER: $name – neue Migrationen brauchen einen Zeitstempel (YYYYMMDDHHMMSS_name), z. B. $(date -u +%Y%m%d%H%M%S)_name.up.sql"; fail=1
    elif [ "$v" -le "$base_max" ]; then
      echo "FEHLER: $name ist nicht größer als die höchste Version auf $BASE_REF ($base_max) – umbenennen (sonst wird sie auf bestehenden Datenbanken still übersprungen)"; fail=1
    fi
  done
fi

[ "$fail" = 0 ] && echo "Migrationen OK" || exit 1
