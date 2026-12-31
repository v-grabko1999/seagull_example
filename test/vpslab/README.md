# Chat benchmarks in an isolated cluster

The December 30, 2026 fan-out report includes a baseline comparison, raw measurements, Seagull counters, CPU profiles, and tests of three transports. The node compression report compares the default `off` setting with `zstd` for short publications and history responses containing 100 messages. Client sessions used `zstd` in both cases. [Fan-out optimization results](results/2026-12-30/README.md) · [Node compression results](results/2026-12-30-node-defaults/README.md)

## What the lab measures

One `Chat.Send` call publishes one message. Every connected client, including the author, must receive `Inbox.Receive`. The lab verifies operation IDs, authors, message text, identical messages across recipients, the database row count, and the route. Any missing or duplicate delivery during measurement fails the run. A run with 500 clients and 1,200 publications expects 600,000 deliveries.

Go clients begin with WebSocket over TLS. With `--transport webrtc` or `--transport quic`, the lab waits for the server-initiated switch to finish. `--node-transport` sets the transport between the gateway and nodes. Before and after each series, the lab checks sessions, active transports, switches, compression modes, and the SHA-256 hash of the active dictionary. Throughput measurement starts after connections, dictionary downloads, and warmup. It includes the wait for the final delivery and ends before final SQL verification.

## Running the lab

Work from this directory on Linux x86-64 with KVM, user namespaces, and access to `/dev/kvm`, `/dev/vhost-net`, and `/dev/net/tun`. Install Go, Python 3, BusyBox, iproute2, cpio, zstd, mke2fs, util-linux, and OpenSSL. The preparation script assumes Ubuntu with kernel, QEMU, and PostgreSQL packages available. On the first run, `prepare.sh` downloads packages and extracts them into `$VPSLAB_CACHE`, which defaults to `~/.cache/seagull-vpslab`.

Each VM receives one vCPU, 2 GiB of memory, and a 20 GiB sparse NVMe disk. The load generator and database use separate physical cores. The lab uses an isolated network and a temporary database with disposable chat data. Supply a fresh `--output` file for each new run.

```bash
./run.sh --help
out=$(mktemp -d)
base=(--db host --clients 500 --inflight 8 --window 128 --ops 1200 --warmup 200)
./run.sh "${base[@]}" --nodes 0 --route local --rate 0,80 --repeat 3 \
  --output "$out/monolith.jsonl"
for mode in off zstd zstd-dict; do
  ./run.sh "${base[@]}" --route user --nodes 0,2,4 --rate 0,80 --repeat 3 \
    --compression "$mode" --output "$out/$mode.jsonl"
done
python3 fanout_report.py "$out"/*.jsonl > "$out/summary.csv"
```

- `--route local --nodes 0` executes the method in the regular local registry.
- `--route user` distributes work by author. With zero nodes, the routed method runs locally. With `--route room`, all calls for one room go to the same node.
- `--db host` runs PostgreSQL outside the VMs. Use `--db vm --replicas 2` for a separate database pool. Compare runs with matching database modes.
- `--rate 0` runs at maximum throughput. `--rate 80` schedules 80 publications per second. `--inflight` limits concurrent RPCs. `--window` limits publications with at least one outstanding delivery. At `--window 0`, each sender waits for all recipients.
- `--compression` controls client compression and defaults to `zstd`. `--node-compression` controls node compression and defaults to `off`. Both accept `off`, `zstd`, and `zstd-dict`. To repeat the series where the two connections used the same mode, add `--node-compression "$mode"` to the loop. The report groups measurements by each connection's compression mode and dictionary hash. [Shared-mode series](results/2026-12-30/README.md)
- `off` disables Zstd. `zstd` uses the standard codec. `zstd-dict` uses the supplied synthetic dictionary. To provide another file, use `--dictionary`. To train on the built-in synthetic dataset, run `go run ./cmd/chatdict "$out/chat.dict"`. Distribute only dictionaries trained on data available to all clients. [Synthetic dictionary](../../seagull/config/chat.dict)

## Transport comparison and diagnostics

```bash
./run.sh --clients 100 --inflight 8 --ops 1000 --warmup 150 --nodes 2 \
  --transport ws webrtc quic --node-transport quic --repeat 3 \
  --compression zstd --output "$out/transports.jsonl"
./run.sh "${base[@]}" --nodes 0,2 --dev-sample 0 \
  --compression zstd --output "$out/stages.jsonl"
./run.sh "${base[@]}" --nodes 0,2 --profile-dir "$out/profiles" \
  --compression zstd --output "$out/cpu.jsonl"
python3 fanout_report.py "$out/stages.jsonl" > "$out/stages.csv"
python3 profile_report.py "$out/profiles" "$out/cpu.jsonl" > "$out/groups.jsonl"
```

`--dev-sample 0` collects stage counters without detailed traces. Profile separately from the throughput control run. `profile_report.py` classifies each CPU sample by the first matching stack group and subtracts the initial allocation profile from the final profile of the same process. To inspect one CPU profile, use `go tool pprof -top path/to/cpu.pprof`.

## Reading the results

| CSV field | Meaning |
|---|---|
| `publications_s`, `deliveries_s` | Publications per second and application-confirmed deliveries per second |
| `rpc_p95_ms` | 95th percentile from starting the call to the response to the author |
| `all_p95_ms` | 95th percentile from actual call start to final recipient |
| `scheduled_all_p95_ms` | 95th percentile from scheduled call start to final recipient, including any delay before the call starts |
| `gateway_used_MiB` | Used memory for the entire gateway VM at the end of measurement, calculated as `MemTotal − MemAvailable` |
| `gateway_tx_MB` | All outbound bytes on the gateway interface during measurement, in decimal MB |
| `nodes_used` | Number of nodes that executed the method |
| `broadcast.item`, `encode`, `broadcast.reuse` | Serialized event arguments, encoded bodies, and reuse of an already prepared body |

`fanout_report.py` handles the `send` workload. It checks completeness and groups repetitions with the same workload profile. Each metric is the median of individual measurements. `min_s` and `max_s` show the throughput range in publications per second. Profiles and diagnostics appear on separate rows. In saved measurements using the old format, `before` denotes the pre-optimization version with standard Zstd.
