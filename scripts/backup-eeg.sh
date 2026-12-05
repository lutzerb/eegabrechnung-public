#!/bin/bash
set -euo pipefail

BORG_REPO="/mnt/HC_Volume_103451728/backups/borg-eeg"
PG_CONTAINER="eegabrechnung-eegabrechnung-postgres-1"
STAGING=$(mktemp -d)
# Cleanup via Docker weil Alpine-Container Dateien als root anlegt
trap "docker run --rm -v $STAGING:/staging alpine rm -rf /staging/invoices /staging/documents 2>/dev/null; rm -rf $STAGING" EXIT

# 1. pg_dump (custom format = intern komprimiert)
docker exec "$PG_CONTAINER" \
  pg_dump -U eegabrechnung -Fc eegabrechnung \
  > "$STAGING/db.dump"

# 2. Dateien aus Docker Volumes (mit aktuellem User, damit cleanup klappt)
docker run --rm \
  --user "$(id -u):$(id -g)" \
  -v eegabrechnung_eegabrechnung_invoice_data:/invoices:ro \
  -v eegabrechnung_eegabrechnung_document_data:/documents:ro \
  -v "$STAGING:/out" \
  alpine sh -c "cp -r /invoices /out/ && cp -r /documents /out/"

# 3. PONTON X/P (falls vorhanden): Messenger-DB + Volumes mit Partnern, Zertifikaten
#    und privaten Schlüsseln. Ein Fehler hier bricht das übrige Backup nicht ab,
#    das Skript endet dann aber mit Exit-Code 1.
PONTON_PG="eegabrechnung-ponton-postgres-1"
PONTON_FAILED=0
backup_ponton() {
  mkdir -p "$STAGING/ponton" &&
  docker exec "$PONTON_PG" pg_dump -U ponton -Fc ponton > "$STAGING/ponton/db.dump" || return 1
  # Als root in ein tar je Volume: Dateien gehören UID 10001, Eigentümer bleiben im Archiv erhalten
  for v in ponton_config ponton_data ponton_addons ponton_listener_config; do
    docker volume inspect "eegabrechnung_$v" >/dev/null &&
    docker run --rm -v "eegabrechnung_$v:/src:ro" -v "$STAGING/ponton:/out" alpine \
      sh -c "umask 077 && tar -cf /out/$v.tar -C /src . && chown $(id -u):$(id -g) /out/$v.tar" || return 1
  done
}
if docker inspect "$PONTON_PG" >/dev/null 2>&1; then
  backup_ponton || { PONTON_FAILED=1; echo "FEHLER: PONTON-Backup unvollständig" >&2; }
fi

# 4. Borg create (lz4 = schnell, gute Kompression)
borg create \
  --compression lz4 \
  --stats \
  "$BORG_REPO::eeg-{now:%Y-%m-%dT%H%M}" \
  "$STAGING" \
  2>&1

# 5. Retention: 7 Tage täglich
borg prune \
  --keep-daily=7 \
  --stats \
  "$BORG_REPO" \
  2>&1

# Seit Borg 1.2 gibt erst compact den Platz der entfernten Archive frei
borg compact "$BORG_REPO" 2>&1

echo "Backup abgeschlossen: $(date)"
exit "$PONTON_FAILED"
