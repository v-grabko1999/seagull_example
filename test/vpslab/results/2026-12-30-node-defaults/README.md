# Separate compression settings for clients and nodes

The gateway negotiates `zstd` without a dictionary with clients and `off` with nodes by default. To compare the two node modes, we changed only `node_compression.mode` to `zstd`. Client sessions used standard Zstd in both series.

## Test conditions

- Isolated local KVM lab. The gateway and both nodes each have a VM with 1 vCPU, 2 GiB of RAM, and a 20 GiB NVMe disk. PostgreSQL and the load generator run on dedicated host cores. The network has no added latency.
- 500 Go clients use WSS. Nodes migrate from WebSocket to QUIC. One room uses author-based routing with up to eight active requests. The input rate is unlimited.
- Before and after measurement, the lab checks active transports, transport generations, sessions, compression modes, and dictionary hashes. History retrieval during connection and warmup are outside the measured period.
- Three independent runs per mode, each with fresh VMs and a fresh database. The tables show medians. Each reported p95 is the median of three run percentiles. Profiling was disabled during these runs.

## Short publications

Each run used 200 warmup publications and 1,200 measured `Chat.Send` calls. They all use the text `parallel benchmark`, with different authors and unique operation IDs. The outstanding-delivery window allows up to 128 publications waiting for the last acknowledgment.

| Node mode | Publications/s | Min–max | Deliveries/s | Author response p95, ms | All-recipient delivery p95, ms | Gateway CPU |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `off` | 158.80 | 157.85–166.80 | 79,400 | 97.84 | 197.31 | 99.87% |
| `zstd` | 156.37 | 154.55–163.12 | 78,185 | 97.06 | 204.27 | 99.87% |

The lab verified 7,200 publications in the database and 3,600,000 deliveries with zero misses or duplicates. Both nodes processed requests, and there were zero local `Chat.Send` calls. Median throughput was 1.6% higher with `off`. The ranges overlap, so the evidence is inconclusive for short messages. [Publication measurements](main.jsonl) · [Summary](main.csv) · [Earlier fan-out results](../2026-12-30/README.md)

## Reading the history

Each run used 1,000 warmup requests and 8,000 measured `Chat.History` calls. Each response contains 100 entries with repeating text. The test checks the count, order, author, and body of every message. Across six runs it verified 4,800,000 entries in 48,000 responses, and both nodes handled requests in every run.

| Node mode | Requests/s | Min–max | Response p95, ms | Gateway CPU |
| --- | ---: | ---: | ---: | ---: |
| `off` | 1,394.51 | 1,391.70–1,403.89 | 13.54 | 97.91% |
| `zstd` | 1,543.21 | 1,532.23–1,554.85 | 12.33 | 97.70% |

For this repetitive data, Zstd increased throughput by **10.7%**. Results depend on message content and network conditions. If your nodes mainly return long responses, test `"node_compression": {"mode": "zstd"}` on your data. [History measurements](history.jsonl)

### Traffic and CPU

We ran a separate trial for each mode with profiling and bridge counters, measuring 8,000 `Chat.History` calls per mode. Traffic is measured in decimal MB and counts all packets between the named participants during the measurement, including control traffic.

| Node mode | Nodes → gateway | Gateway → nodes | Gateway → clients |
| --- | ---: | ---: | ---: |
| `off` | 86.943 | 3.794 | 5.536 |
| `zstd` | 5.560 | 3.568 | 5.536 |

Zstd reduced traffic from the nodes to the gateway by a factor of **15.6**. Compression on the client connection stayed the same. The node profile with `off` recorded zero CPU samples in the Zstd codec. The `compression` group also includes packing an uncompressed frame with `plainFrame`, which accounted for three samples on one node.

In the gateway profile with Zstd on the nodes, the compression group took 470 ms of CPU time, compared with 350 ms with `off`. QUIC took 250 ms versus 490 ms, and protected-frame processing took 60 ms versus 220 ms. These are CPU sample estimates for the full run. The p95 in the previous table measures individual call latency. [Network counters and process statistics](traffic.jsonl) · [CPU and allocation groups](groups.jsonl) · [Profile classification](../../profile_report.py)

## Checking modes and transports

Each row was tested with clients on WebSocket, WebRTC, and QUIC. A run used eight clients and one node, with 8 warmup publications and 48 measured publications. All 3,456 deliveries across nine runs were confirmed. These short runs verify mode and dictionary negotiation.

| Clients | Node | Node transport |
| --- | --- | --- |
| `zstd` | `off` | QUIC |
| `off` | `zstd-dict` | WebSocket |
| `zstd-dict` | `off` | WebRTC |

[Transport checks](smoke.jsonl) · [Modes and dictionary hashes](smoke.csv)

## Reproducing the results

Run the commands in Bash from the lab directory. Each measured run in the tables started with fresh VMs. The order of node modes was `off zstd zstd off off zstd` for short publications and `zstd off off zstd zstd off` for history. [Lab directory](../../README.md)

```bash
set -euo pipefail
out=$(mktemp -d)
base=(--db host --nodes 2 --clients 500 --transport ws --node-transport quic --inflight 8 --window 128 --rate 0 --route user)
for workload in send history; do
  if [[ $workload == send ]]; then
    size=(--ops 1200 --warmup 200)
    modes=(off zstd zstd off off zstd)
  else
    size=(--ops 8000 --warmup 1000)
    modes=(zstd off off zstd zstd off)
  fi
  for i in "${!modes[@]}"; do
    opts=()
    if [[ ${modes[i]} == zstd ]]; then opts=(--node-compression zstd); fi
    ./run.sh "${base[@]}" "${size[@]}" --workload "$workload" "${opts[@]}" \
      --output "$out/$workload-$i.jsonl"
  done
done
for mode in off zstd; do
  ./run.sh "${base[@]}" --ops 8000 --warmup 1000 --workload history \
    --profile-dir "$out/profiles" --node-compression "$mode" --output "$out/trace-$mode.jsonl"
done
python3 -B profile_report.py "$out/profiles" "$out"/trace-*.jsonl > "$out/groups.jsonl"
python3 -B fanout_report.py "$out"/send-*.jsonl > "$out/main.csv"
small=(--clients 8 --ops 48 --warmup 8 --nodes 1 --inflight 4 --transport ws webrtc quic --db host)
./run.sh "${small[@]}" --output "$out/smoke-default.jsonl"
./run.sh "${small[@]}" --compression off --node-compression zstd-dict --node-transport ws \
  --output "$out/smoke-nodedict.jsonl"
./run.sh "${small[@]}" --compression zstd-dict --node-transport webrtc \
  --output "$out/smoke-clientdict.jsonl"
python3 -B fanout_report.py "$out"/smoke-*.jsonl > "$out/smoke.csv"
```

## Verifying saved results

From this report's directory, verify checksums and regenerate the summaries. The history script prints median, minimum, and maximum requests per second, p95 in milliseconds, gateway CPU utilization as a percentage, and the three traffic directions in MB in the same order as the tables.

```bash
set -euo pipefail
sha256sum -c SHA256SUMS
for dataset in main smoke; do
  python3 -B ../../fanout_report.py "$dataset.jsonl" | diff -u "$dataset.csv" -
done
python3 -B - <<'PY'
import json
from pathlib import Path
from statistics import median

def rows(name):
    return list(map(json.loads, Path(name + ".jsonl").read_text().splitlines()))

history, traffic = rows("history"), rows("traffic")
assert len(history) == 6 and len(traffic) == 2
assert len({r["Run"] for r in history + traffic}) == 8
for r in history + traffic:
    assert r["Workload"] == "history" and r["Compression"] == "zstd"
    assert r["Clients"] == 500 and r["Nodes"] == len(r["Calls"]) == 2
    assert r["Operations"] == sum(r["Calls"].values()) == 8000
    assert r["HistoryRecords"] == 800000 and r["Rows"] == r["local_calls"] == 0
    assert r["NodeTransport"] == "quic" and r["Transport"] == "ws"
    assert r["NodeCompression"] in ("off", "zstd")
    assert not r["DictionaryHash"] and not r["NodeDictionaryHash"]
    assert sum(d["Reads"] for d in r["Databases"].values()) >= 8000
for mode in ("off", "zstd"):
    trials = [r for r in history if r["NodeCompression"] == mode]
    assert len(trials) == 3 and not any("profiles" in r for r in trials)
    rates = [r["OpsPerSec"] for r in trials]
    p95 = median(r["P95RPC"] for r in trials)
    cpu = median(next(vm["busy_pct"] for vm in r["vm"] if vm["role"] == "gateway") for r in trials)
    run, = [r for r in traffic if r["NodeCompression"] == mode]
    mb = [run["traffic"][k]["bytes"]/1e6 for k in ("worker_to_gateway", "gateway_to_worker", "gateway_to_load")]
    print(mode, *(round(x, 3) for x in [median(rates), min(rates), max(rates), p95, cpu, *mb]))
PY
```
