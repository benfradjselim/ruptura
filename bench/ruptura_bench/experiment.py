"""Experiment format: one continuous run on one workload, described with the
fields of the signature schema, so the registry and the bench share one format.

    manifest.yaml   signature fields, windows with measured sampleInterval,
                    converter version, sha256 of each data file
    series.parquet  t, object, role, value
    limits.parquet  t, object, role, limit
    events.parquet  t, object, type, reason, count
    labels.yaml     failures, injections, controls, label per object
"""
import hashlib
import statistics
from dataclasses import dataclass
from pathlib import Path

import pyarrow as pa
import pyarrow.parquet as pq
import yaml

SIGNATURE_VERSION = 1
FEATURES_SCHEMA_VERSION = 1
DATA_FILES = ("series.parquet", "limits.parquet", "events.parquet")
SCHEMAS = {
    "series.parquet": pa.schema([("t", pa.float64()), ("object", pa.string()), ("role", pa.string()), ("value", pa.float64())]),
    "limits.parquet": pa.schema([("t", pa.float64()), ("object", pa.string()), ("role", pa.string()), ("limit", pa.float64())]),
    "events.parquet": pa.schema([("t", pa.float64()), ("object", pa.string()), ("type", pa.string()), ("reason", pa.string()), ("count", pa.int64())]),
}
# Licences an experiment may carry when its output is tagged shippable.
SHIPPABLE_SOURCES = ("lab", "public")
RESEARCH_ONLY = "research-only"


class ExperimentError(ValueError):
    """An experiment that cannot be read or does not meet the format."""


@dataclass(frozen=True)
class Experiment:
    path: Path
    manifest: dict
    labels: dict
    series: list  # rows (t, object, role, value), time ordered
    limits: list
    events: list

    @property
    def shippable(self) -> bool:
        return self.manifest.get("licence") != RESEARCH_ONLY and str(self.manifest.get("source", "")).split(":")[0] in SHIPPABLE_SOURCES


def sample_interval(times):
    """Measured interval between samples of one series: median and max seconds."""
    ts = sorted(set(times))
    gaps = [b - a for a, b in zip(ts, ts[1:])]
    if not gaps:
        return None
    return {"median": round(statistics.median(gaps), 3), "max": round(max(gaps), 3)}


def measured_interval(series_rows):
    """Median of the per-series median intervals, and the max over series."""
    by_key = {}
    for t, obj, role, _ in series_rows:
        by_key.setdefault((obj, role), []).append(t)
    per = [sample_interval(ts) for ts in by_key.values()]
    per = [p for p in per if p]
    if not per:
        return None
    return {"median": statistics.median(p["median"] for p in per), "max": max(p["max"] for p in per)}


def _sha256(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 16), b""):
            h.update(chunk)
    return h.hexdigest()


def write_experiment(path, manifest, labels, series, limits=(), events=()):
    """Writes an experiment. The manifest's windows get the sampleInterval measured
    on series, and the file hashes are recorded. Returns the manifest written."""
    path = Path(path)
    path.mkdir(parents=True, exist_ok=True)
    rows = {"series.parquet": sorted(series), "limits.parquet": sorted(limits), "events.parquet": sorted(events)}
    for name, data in rows.items():
        schema = SCHEMAS[name]
        cols = {f.name: [r[i] for r in data] for i, f in enumerate(schema)}
        pq.write_table(pa.table(cols, schema=schema), path / name)
    manifest = dict(manifest)
    manifest.setdefault("signatureVersion", SIGNATURE_VERSION)
    manifest.setdefault("features", {"schemaVersion": FEATURES_SCHEMA_VERSION})
    interval = measured_interval(rows["series.parquet"])
    manifest["windows"] = [dict(w, sampleInterval=interval) for w in manifest.get("windows", [])]
    manifest["sha256"] = {name: _sha256(path / name) for name in DATA_FILES}
    for key in ("id", "source", "licence", "clusterProfile", "object", "converter"):
        if key not in manifest:
            raise ExperimentError(f"manifest misses {key}")
    (path / "manifest.yaml").write_text(yaml.safe_dump(manifest, sort_keys=True))
    (path / "labels.yaml").write_text(yaml.safe_dump(labels, sort_keys=True))
    return manifest


def read_experiment(path):
    """Reads and verifies an experiment: hashes must match the manifest."""
    path = Path(path)
    manifest = yaml.safe_load((path / "manifest.yaml").read_text())
    labels = yaml.safe_load((path / "labels.yaml").read_text())
    for name in DATA_FILES:
        if manifest.get("sha256", {}).get(name) != _sha256(path / name):
            raise ExperimentError(f"{path}: {name} does not match its manifest hash")
    tables = {name: pq.read_table(path / name).to_pylist() for name in DATA_FILES}
    series = [(r["t"], r["object"], r["role"], r["value"]) for r in tables["series.parquet"]]
    limits = [(r["t"], r["object"], r["role"], r["limit"]) for r in tables["limits.parquet"]]
    events = [(r["t"], r["object"], r["type"], r["reason"], r["count"]) for r in tables["events.parquet"]]
    return Experiment(path, manifest, labels, sorted(series), sorted(limits), sorted(events))
