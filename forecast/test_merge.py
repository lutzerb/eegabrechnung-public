from features import merge_readings_weather


def test_merge_matches_different_time_formats():
    readings = [
        {"hour": "2026-09-20 00:00:00", "consumption_kwh": 0.4, "generation_kwh": 0.0},
        {"hour": "2026-09-20 12:00:00", "consumption_kwh": 0.5, "generation_kwh": 1.2},
    ]
    weather = [
        {"ts": "2026-09-20T00:00", "temperature_2m": 10.0, "shortwave_radiation": 0.0, "cloud_cover": 50.0},
        {"ts": "2026-09-20T12:00", "temperature_2m": 18.0, "shortwave_radiation": 600.0, "cloud_cover": 10.0},
    ]
    df = merge_readings_weather(readings, weather)
    assert df["shortwave_radiation"].tolist() == [0.0, 600.0]
    assert df["temperature_2m"].notna().all()


def test_merge_warns_when_weather_missing(caplog):
    readings = [{"hour": "2026-09-20 00:00:00", "consumption_kwh": 0.4, "generation_kwh": 0.0}]
    weather = [{"ts": "2026-01-01T00:00", "temperature_2m": 1.0, "shortwave_radiation": 0.0, "cloud_cover": 0.0}]
    with caplog.at_level("WARNING"):
        merge_readings_weather(readings, weather)
    assert "matched weather" in caplog.text
