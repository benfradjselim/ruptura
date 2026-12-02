"""Converter: raw files of the Phase 0.5 P test -> one experiment per workload.

Inputs in RAW (the run directory, /var/tmp/p05 on the lab, copied internally):
    kills.tsv        epoch workload pod reason started finished   (run.sh)
    run.log          "<iso> rate N started" lines                 (run.sh)
    usage.txt        promtool range dump of
                     container_memory_working_set_bytes{namespace="fab-p",container="app"}
    limits.txt       promtool range dump of
                     kube_pod_container_resource_limits{namespace="fab-p",resource="memory",container="app"}
usage.txt and limits.txt are fetched after the run with `promtool query range
--step=30s` over the run's period (see fetch-p05.sh).

Usage: python3 -m ruptura_bench.converters.p05 RAW OUT
"""
import re
import sys
from datetime import datetime, timezone
from pathlib import Path

from ruptura_bench.experiment import write_experiment

CONVERTER = "p05/1"
NS = "fab-p"
POSITIVE = ("young-oom-3", "young-oom-5", "young-oom-8")
DECOYS = ("warmup-plateau", "high-plateau")
NEGATIVES = ("sawtooth-batch", "steady")
ROLE = "memory.usage"


def iso(s):
    return datetime.strptime(s, "%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=timezone.utc).timestamp()


def workload_of_pod(pod):
    """The Deployment of a pod name, or of an incarnation object pod#container."""
    return f"{NS}/Deployment/" + re.sub(r"-[a-z0-9]+-[a-z0-9]+$", "", pod.split("#")[0])


def promtool_rows(path):
    """(t, object, workload, value) from a promtool range dump, one series per
    container incarnation as Prometheus has it: a restarted container keeps its
    pod name but gets a new container id, so the object is pod#container-id
    when the dump has an id label, the pod otherwise (limits)."""
    rows, obj = [], None
    for line in open(path):
        m = re.search(r'pod="([^"]+)"', line)
        if m:
            cid = re.search(r"crio-([0-9a-f]{12})", line)
            obj = f"{NS}/{m.group(1)}" + (f"#{cid.group(1)}" if cid else "")
        for v, t in re.findall(r"([0-9.e+-]+) @\[([0-9.]+)\]", line):
            if obj:
                rows.append((float(t), obj, workload_of_pod(obj.split("/", 1)[1]), float(v)))
    return sorted(rows)


def incarnation_of(kill_pod, started, series_starts):
    """The incarnation object of a killed container: the series of that pod whose
    first sample is the closest to the container's start time."""
    candidates = [(abs(first - started), obj) for obj, first in series_starts.items() if obj.split("#")[0] == kill_pod]
    return min(candidates)[1] if candidates else kill_pod


def kills(path):
    """(workload, pod object, start, kill) of each OOM kill."""
    seen = set()
    for line in open(path):
        parts = line.split()
        if len(parts) >= 6 and parts[3] == "OOMKilled":
            seen.add((parts[1], f"{NS}/{parts[2]}", iso(parts[4]), iso(parts[5])))
    return sorted(seen, key=lambda k: k[3])


def run_period(path):
    """Start and end of the scored run: from \"controls started\" to \"run end\"."""
    start = end = None
    for line in open(path):
        if line.rstrip().endswith("controls started"):
            start = iso(line.split()[0])
        if line.rstrip().endswith("run end"):
            end = iso(line.split()[0])
    return start, end


def injections(path):
    out = {}
    for line in open(path):
        m = re.match(r"(\S+) rate (\d+) started", line)
        if m:
            out[f"{NS}/Deployment/young-oom-{m.group(2)}"] = iso(m.group(1))
    return out


def label_of(name):
    if name in POSITIVE:
        return "positive"
    return "decoy" if name in DECOYS else "negative"


def convert(raw, out):
    raw, out = Path(raw), Path(out)
    usage, limits = promtool_rows(raw / "usage.txt"), promtool_rows(raw / "limits.txt")
    kill_rows, starts = kills(raw / "kills.tsv"), injections(raw / "run.log")
    start, end = run_period(raw / "run.log")
    written = []
    for name in POSITIVE + DECOYS + NEGATIVES:
        w = f"{NS}/Deployment/{name}"
        series = [(t, obj, ROLE, v) for t, obj, wl, v in usage if wl == w]
        if not series:
            continue
        firsts = {}
        for t, obj, _, _ in series:
            firsts.setdefault(obj, t)
        failures = [{"type": "oom_killed", "level": "container", "object": incarnation_of(pod, s, firsts), "workload": w, "start": k,
                     "groundTruth": {"start": s, "consequence": k, "consequenceKind": "restart"}, "source": "kubernetes lastState"}
                    for wl, pod, s, k in kill_rows if wl == w]
        # Limits are per pod: give each incarnation its pod's limit.
        pod_limits = [(t, pod, v) for t, pod, wl, v in limits if wl == w]
        limit_rows = [(t, obj, ROLE, v) for obj in firsts for t, pod, v in pod_limits if pod == obj.split("#")[0]]
        inj = [{"fault": name, "object": w, "start": starts[w], "seed": 0}] if w in starts else []
        manifest = {
            "id": f"p05-{name}", "source": "lab", "licence": "LicenseRef-ruptura-internal", "converter": CONVERTER,
            "object": {"kind": "Deployment", "namespace": NS, "name": name},
            "clusterProfile": {"distribution": "openshift", "version": "4.22", "nodes": 1, "cni": "ovn-kubernetes",
                               "runtime": "cri-o", "cpuPerNode": "unknown", "memPerNode": "unknown"},
            "injection": {"tool": "script", "spec": "scripts/prereg05/run.sh", "seed": 0} if inj else {"tool": "none"},
            "depth": "standard",
            "windows": [{"resolution": "30s", "families": ["metrics"]}],
            "period": {"start": start, "end": end},
            "label": label_of(name),
        }
        labels = {"failures": failures, "injections": inj, "controls": [] if name in POSITIVE else [w]}
        write_experiment(out / manifest["id"], manifest, labels, series, limit_rows)
        written.append(manifest["id"])
    return written


if __name__ == "__main__":
    print("\n".join(convert(sys.argv[1], sys.argv[2])))
