"""Verify fan-out completeness and report medians for comparable chat runs."""

import argparse
import csv
import json
import re
import sys
from collections import Counter, defaultdict
from pathlib import Path
from statistics import median


def check_compression(mode, digest):
    if mode not in ("before", "off", "zstd", "zstd-dict"):
        raise ValueError(f"Unknown mode {mode}")
    if (mode == "zstd-dict" and not re.fullmatch("[0-9a-f]{64}", digest)) or (mode != "zstd-dict" and digest):
        raise ValueError("The mode and hash do not match")


def verify(row):
    clients = row["Clients"]
    ops = row["Operations"]
    nodes = row["Nodes"]
    mode = row.get("Compression", "before")
    if clients < 1 or ops < 1 or nodes < 0:
        raise ValueError("Invalid test dimensions")
    check_compression(mode, row.get("DictionaryHash", ""))
    if "NodeCompression" in row or "NodeDictionaryHash" in row:
        check_compression(row["NodeCompression"], row["NodeDictionaryHash"])
    if row["Workload"] != "send" or row["Rows"] != ops or row["Deliveries"] != ops * clients:
        raise ValueError("Each publish must produce one stored message and reach every recipient")
    workers = row["Calls"]
    if (
        len(workers) != nodes
        or min(workers.values(), default=0) < 0
        or sum(workers.values()) != (ops if nodes else 0)
    ):
        raise ValueError("Some calls did not follow the expected route")
    if row.get("local_calls") != (0 if nodes else ops):
        raise ValueError("Inconsistent local call count")
    (gateway,) = [vm for vm in row["vm"] if vm["role"] == "gateway"]
    values = {
        "publications_s": row["OpsPerSec"],
        "deliveries_s": row["OpsPerSec"] * clients,
        "rpc_p95_ms": row["P95RPC"],
        "all_p95_ms": row["P95All"],
        "scheduled_all_p95_ms": row["P95ScheduledAll"],
        "all_p99_ms": row["P99All"],
        "gateway_cpu_pct": gateway["busy_pct"],
        "gateway_used_MiB": gateway["used_mib"],
        "gateway_tx_MB": gateway["tx_bytes"] / 1e6,
        "gateway_rx_MB": gateway["rx_bytes"] / 1e6,
        "nodes_used": sum(n > 0 for n in workers.values()),
    }
    if "stages" in row:
        stages = Counter()
        delivered = 0
        for step in row["stages"]:
            if step["Side"] == "server" and step["Flow"] == "outgoing":
                stages[step["Stage"]] += step["Count"]
                if step["Stage"] == "rpc":
                    delivered += step["Items"]
        if delivered != row["Deliveries"] or stages["encode"] + stages["broadcast.reuse"] != stages["rpc"]:
            raise ValueError("Call and delivery counts do not match")
        if mode != "before":
            if stages["broadcast.item"] != ops or stages["broadcast.header"] != stages["rpc"]:
                raise ValueError("Arguments or headers were not reused as expected")
            if (mode == "off" and stages["compress.off"] != stages["encode"]) or (
                mode != "off" and stages["compress.off"]
            ):
                raise ValueError("The compression mode does not match the measurements")
        if (
            sum(stages[key] for key in ("compress", "compress.fallback", "compress.pass", "compress.off"))
            != stages["encode"]
        ):
            raise ValueError("Each new body must have one processing result")
        values.update(
            {
                stage: stages[stage]
                for stage in (
                    "rpc",
                    "broadcast.item",
                    "encode",
                    "compress",
                    "compress.pass",
                    "compress.off",
                    "compress.fallback",
                    "broadcast.reuse",
                    "broadcast.header",
                )
            }
        )
    return values


def report(files):
    by_case = defaultdict(list)
    seen = set()
    split = False
    fields = (
        "Compression",
        "DictionaryHash",
        "Clients",
        "Operations",
        "Warmup",
        "Window",
        "Inflight",
        "Route",
        "Nodes",
        "Transport",
        "NodeTransport",
        "Rate",
        "db",
        "replicas",
        "delay_ms",
        "dev_sample",
        "profiling",
        "replay_paused",
    )
    node_fields = ("NodeCompression", "NodeDictionaryHash")
    for path in files:
        with path.open() as src:
            for number, line in enumerate(src, 1):
                try:
                    row = json.loads(line)
                    if row["Run"] in seen:
                        raise ValueError("Duplicate result for the same run")
                    seen.add(row["Run"])
                    values = verify(row)
                    row["profiling"] = "profiles" in row
                    # Older measurements used one mode for both channels.
                    split |= "NodeCompression" in row
                    row.setdefault("Compression", "before")
                    row.setdefault("NodeCompression", row["Compression"])
                    row.setdefault("NodeDictionaryHash", row.get("DictionaryHash", ""))
                    key = tuple(row.get(name, "") for name in fields + node_fields)
                    by_case[key].append(values)
                except (KeyError, ValueError) as exc:
                    raise ValueError(f"{path}:{number} {exc}") from exc
    if not seen:
        raise ValueError("No runs found")
    writer = csv.writer(sys.stdout, lineterminator="\n")
    columns = list(dict.fromkeys(name for group in by_case.values() for name in group[0]))
    if split:
        fields += node_fields
    writer.writerow([*fields, "repeats", "min_s", "max_s", *columns])
    for case, group in by_case.items():
        rates = [row["publications_s"] for row in group]
        metrics = [round(median(row[k] for row in group), 3) if k in group[0] else "" for k in columns]
        writer.writerow([*case[:len(fields)], len(group), round(min(rates), 3), round(max(rates), 3), *metrics])


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("files", type=Path, nargs="+")
    report(cli.parse_args().files)
