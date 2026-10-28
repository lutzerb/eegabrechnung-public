import asyncpg
import os

DATABASE_URL = os.getenv("DATABASE_URL", "")

_pool = None


async def get_pool():
    global _pool
    if _pool is None:
        _pool = await asyncpg.create_pool(DATABASE_URL, min_size=1, max_size=5)
    return _pool


async def get_eeg_info(eeg_id: str) -> dict | None:
    p = await get_pool()
    row = await p.fetchrow(
        "SELECT id::text, name, plz, ort FROM eegs WHERE id = $1::uuid",
        eeg_id,
    )
    return dict(row) if row else None


# Wiener Wanduhrzeit eines Messwerts - herkunftsabhaengig, siehe get_hourly_readings.
LOCAL_TS = """CASE WHEN r.source = 'xlsx'
                   THEN r.ts AT TIME ZONE 'UTC'
                   ELSE r.ts AT TIME ZONE 'Europe/Vienna'
              END"""


async def get_hourly_readings(eeg_id: str, days_back: int = 365) -> list[dict]:
    """Hourly aggregated energy readings for an EEG, last N days.

    Returns consumption_kwh (sum of CONSUMPTION ZPs wh_total) and
    generation_kwh (sum of GENERATION ZPs wh_total), both in kWh.
    Quality L3 (faulty) readings are excluded.

    ZEITBASIS: Die Stunde muss Wiener Wanduhrzeit sein, weil das Wetter bei
    Open-Meteo mit timezone=Europe/Vienna geholt und ueber 'ts' dagegen
    gejoint wird. Ein Versatz verschiebt Erzeugung gegen Globalstrahlung und
    zerstoert genau den Zusammenhang, den das Modell lernen soll.

    Zeilen mit source='xlsx' kommen aus dem Netzbetreiber-Export. Dessen
    Importer parst die Ortszeit ohne Location und legt sie damit als UTC ab
    (api/internal/importer/energiedaten.go). 'AT TIME ZONE UTC' holt die
    Wanduhrzeit exakt zurueck - DST-sicher, anders als ein fester Abzug von
    zwei Stunden.

    Zeilen mit source='eda' sind korrekt: crmsg_parser.go parst RFC3339 samt
    Offset. Fuer sie ist 'AT TIME ZONE Europe/Vienna' der richtige Weg.

    ACHTUNG: Diese Fallunterscheidung ist eine Kompensation des Importer-Bugs
    und muss entfernt werden, sobald der Importer korrigiert UND der Bestand
    zurueckgerechnet ist - sonst verschiebt sie die Daten erneut. Bei einer
    Stichtagsloesung ohne Backfill braucht es zusaetzlich eine Datumsgrenze.
    Siehe ANALYSE-Importer-Zeitzonenfix-Folgen.md.
    """
    p = await get_pool()
    rows = await p.fetch(
        f"""
        SELECT
            date_trunc('hour', {LOCAL_TS})::text AS hour,
            SUM(CASE WHEN mp.energierichtung = 'CONSUMPTION' THEN r.wh_total ELSE 0 END)
                AS consumption_kwh,
            SUM(CASE WHEN mp.energierichtung = 'GENERATION' THEN r.wh_total ELSE 0 END)
                AS generation_kwh
        FROM energy_readings r
        JOIN meter_points mp ON mp.id = r.meter_point_id
        JOIN members m ON m.id = mp.member_id
        WHERE m.eeg_id = $1::uuid
          AND r.ts >= NOW() - ($2 * INTERVAL '1 day')
          AND r.quality <> 'L3'
        GROUP BY date_trunc('hour', {LOCAL_TS})
        ORDER BY 1
        """,
        eeg_id,
        days_back,
    )
    return [
        {
            "hour": r["hour"],
            "consumption_kwh": float(r["consumption_kwh"]),
            "generation_kwh": float(r["generation_kwh"]),
        }
        for r in rows
    ]
