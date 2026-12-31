# Chat fan-out costs in Seagull RPC

December 30, 2026 · Linux amd64 · Xeon E5-2690 v4 · Go 1.27.5

**Keep `zstd` as the default client mode for this chat.** In the main series with 500 clients and two nodes, gateway throughput rose from 93.5 to 174.0 publications/s, an 86.1% gain to 87,000 deliveries/s. The p95 to the final client fell from 281 to 183 ms. Outbound traffic for the same work rose by 11.6%. On a bandwidth-limited link, test `zstd-dict` separately. [Lab instructions](../../README.md) · [Chat configuration](../../../../README.md#message-compression) · [Main series data](main.jsonl) · [Medians](main.csv) · [Checksums](SHA256SUMS)

The saved series verify **100,849,152 deliveries**. The 183 VM runs account for 91,800,000, the 36 separate-process runs for 9,000,000, and the 12 Chrome runs for 49,152. The total excludes warmup and the microbenchmark. Throughput comparisons are made within each series because the workloads differ.

## What changed

- The application submits each event once to `Sessions.BroadcastContext` or `Broadcast`. The server applies the active recipient filter. Treat the published value as immutable.
- MessagePack arguments are prepared once for each event. Up to eight available events in a queue can share one callback RPC. For example, `[A, B]` and `[B, C]` reuse the argument bytes for `B` and require separate packing.
- Identical event sequences share one body and one processing result per effective compression mode and dictionary SHA-256 hash. Another `Broadcast` call creates a new event. The shared bytes live only for the lifetime of that broadcast.
- Each recipient gets a separate identifier, remaining time budget, trace context, protected frame, and acknowledgment. The prepared body is copied into a recipient-specific buffer before encryption. The queue's sender independently performs the time-bounded write.
- Active connections using the same dictionary share Zstd working buffers. Message history stays within each session. Each connection retains its own negotiated settings.

## Main VM series

The gateway and each node ran in a separate QEMU/KVM VM with one vCPU, 2 GiB of memory, and a 20 GiB sparse NVMe disk. PostgreSQL 18.7 and the load generator ran on different physical host cores outside the VMs. The benchmarks used an isolated local network with no added latency and no external VPS.

The workload used 500 Go clients, one room, up to eight simultaneous `Chat.Send` calls, and an outstanding-delivery window of 128 publications. Each run included 200 warmup publications, 1,200 measured publications, and 600,000 verified deliveries. All messages used `parallel benchmark` as the text, with different operation IDs and changing authors. Clients used WSS, and nodes switched from the initial WebSocket to QUIC. The route key was the author.

The `before` data comes from the working trees before optimization and used Zstd without a dictionary. The initial `main` commits were `6c11884` for the framework, `35d37b0` for the SDK, and `106e9a2` for the chat. All three directories already had local changes. The baseline repetitions used a copy of those working trees. Reproducing that baseline requires more than the commit hashes.

The main series tables show medians of three repetitions of each scenario. Reported p95 figures are medians of the three per-run percentiles. Profiling and detailed diagnostics were disabled unless a series says otherwise.

### Maximum throughput

| Nodes | Before, publications/s | Zstd, publications/s | Zstd change | Zstd with dictionary | Compression off |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 0 | 85.7 | 110.6 | +29.0% | 104.8 | 103.1 |
| 2 | 93.5 | 174.0 | +86.1% | 167.8 | 153.7 |
| 4 | 94.8 | 171.2 | +80.5% | 153.1 | 135.3 |

The zero-node row executes the routed method locally. With two nodes, the new Zstd path delivered 57.4% more publications per second than the same mode with zero nodes. The gateway reached nearly 100% CPU in all three cases. Four nodes showed no consistent throughput gain over two.

### Latency, memory, and traffic with two nodes

| Mode | Author response p95, ms | All-recipient delivery p95, ms | Gateway VM memory used, MiB | Gateway outbound traffic, MB |
| --- | ---: | ---: | ---: | ---: |
| Before | 131.5 | 281.3 | 1,405.9 | 60.63 |
| Zstd | 91.0 | 183.1 | 291.5 | 67.69 |
| Zstd with dictionary | 87.8 | 193.0 | 310.9 | 61.72 |
| Compression off | 104.0 | 207.6 | 285.1 | 111.20 |

For equal publication counts, the dictionary reduced outbound traffic by 8.8% and throughput by 3.6% compared with the new standard Zstd path. The measurement includes all bytes at the gateway interface, including differences in batch size, individual headers, transport overhead, and control traffic. The dictionary downloaded before measurement. Used memory is `MemTotal − MemAvailable` across the entire VM at the end of the interval.

`zstd-dict` used an 8,192-byte dictionary trained on a separate synthetic dataset of 1,024 batches of eight events each. The training generator uses that synthetic data exclusively. Both ends verified the dictionary's SHA-256 hash. [Dictionary](../../../../seagull/config/chat.dict) · [Training generator](../../cmd/chatdict/main.go)

### Fixed rate of 80 publications per second

The table shows p95 in milliseconds from the scheduled start to the final delivery, including any delay in starting the send.

| Nodes | Before | Zstd | Zstd with dictionary | Compression off |
| ---: | ---: | ---: | ---: | ---: |
| 0 | 289.2 | 153.3 | 190.9 | 197.3 |
| 2 | 139.5 | 107.4 | 122.9 | 124.4 |
| 4 | 135.2 | 116.0 | 122.0 | 122.3 |

We measured the **monolith** with `--route local --nodes 0` separately. Peak throughput rose from 79.8 to 96.3 publications/s. With a scheduled rate of 80/s, actual throughput rose from 68.0 to 79.5/s. The old version fell behind schedule. All-recipient p95 fell from 224.4 to 175.4 ms measured from the actual start, and from 2,498.9 to 180.1 ms measured from the scheduled start. [Raw route data](routes.jsonl) · [Route medians](routes.csv)

### Scaling check

A separate paired series used the same maximum number of reserved VMs for every configuration. Each round compared the old and new Zstd paths with 0, 1, 2, 3, 4, and 8 nodes. The second round reversed both orders. Warmup, room size, database, and window match the main series. Each row contains three runs for each version. Parentheses show minimum and maximum throughput. [36 runs](sweep.jsonl) · [Medians](sweep.csv)

| Nodes, routed by author | Before, publications/s | After, publications/s | Change | Delivery p95, before → after, ms |
| ---: | ---: | ---: | ---: | ---: |
| 0 | 88.9 (87.3–90.5) | 107.2 (102.3–113.3) | +20.6% | 177.3 → 154.1 |
| 1 | 92.0 (90.4–95.1) | 172.4 (162.4–175.7) | +87.4% | 291.2 → 194.2 |
| 2 | 88.8 (87.8–91.9) | 169.1 (143.5–172.4) | +90.4% | 300.3 → 179.9 |
| 3 | 92.5 (88.4–93.5) | 172.6 (116.8–177.9) | +86.6% | 270.6 → 194.1 |
| 4 | 90.7 (81.4–92.4) | 153.4 (148.3–174.1) | +69.2% | 275.8 → 201.3 |
| 8 | 94.2 (91.2–95.0) | 162.8 (151.2–164.9) | +72.9% | 246.1 → 186.9 |

The first node accounted for most of the gain. The new version achieved about 169–173 publications/s with one, two, or three nodes. Median gateway CPU use exceeded 99% in every configuration. In every run with workers, all declared nodes handled calls. Eight nodes delivered less throughput than one.

One run with three nodes reached 116.8 publications/s, an all-recipient p99 of 602.1 ms, and 86% gateway CPU utilization. That run remains in the dataset. The three repetitions leave the cause of the spike undetermined. The observed variation also limits conclusions about configuration differences of a few percentage points.

An additional room-based routing check used two or four connected nodes. With a single room, all 1,200 calls went to one node in both cases, yielding 151.6 and 154.7 publications/s, respectively. Short additional series routed by author with one, three, and eight workers are reported separately from the paired rounds. [Route results](routes.csv)

To repeat the scaling series with the current version, run the following from `test/vpslab`.

```bash
./run.sh --db host --clients 500 --inflight 8 --window 128 --ops 1200 --warmup 200 \
  --route user --nodes 0,1,2,3,4,8 --rate 0 --repeat 3 --compression zstd --output sweep.jsonl
python3 -B fanout_report.py sweep.jsonl
```

## Encoding and compression counts

The separate diagnostics series used `--dev-sample 0` and one run per configuration with 500 clients and 1,200 publications. The table counts outbound callback RPCs at the gateway with two nodes. FIFO batch sizes vary by run. Event delivery totals match. [Diagnostics runs](stages.jsonl)

| Counter | Before | Zstd | Zstd with dictionary | Compression off |
| --- | ---: | ---: | ---: | ---: |
| Client deliveries | 600,000 | 600,000 | 600,000 | 600,000 |
| Callback RPCs, 1–8 events each | 101,922 | 98,971 | 100,559 | 99,539 |
| Argument serialization (`broadcast.item`) | — | 1,200 | 1,200 | 1,200 |
| Body encoding (`encode`) | 101,922 | 316 | 339 | 325 |
| Successful compression (`compress`) | 64,085 | 174 | 174 | 0 |
| At or below the 1,024-byte threshold | 37,837 | 142 | 165 | 0 |
| Processed under the `off` policy | 0 | 0 | 0 | 325 |
| Reused a prepared body | 0 | 98,655 | 100,220 | 99,214 |

The old version had no separate `broadcast.item` counter. With the new Zstd path, 98,971 outgoing frames used 316 newly encoded bodies. The other 99.68% reused a prepared representation. Of the 316 bodies, 174 exceeded the threshold and were compressed. `compress.fallback` was zero. All 364 bodies fit within the standard Zstd threshold in the zero-node diagnostics run. Body reuse also reduces serialization for short messages.

The counter checker compares deliveries with the total events in outbound RPCs, newly encoded and reused bodies, argument encodings, and compression mode. [Counter checker](../../fanout_report.py) · [Counter summary](stages.csv)

### Callback RPC stage times

These figures come from the same two-node diagnostics runs. Summed operation time can exceed run duration because sessions work in parallel. Some stages are nested, so their times overlap.

| Stage | Before, total ms | Zstd, total ms |
| --- | ---: | ---: |
| Call creation to write entry (`send.wait`) | 11,999.1 | 299.7 |
| Wait for write access (`writer.wait`) | 46.2 | 63.1 |
| MessagePack (`encode`) | 1,835.2 | 6.0 |
| Successful compression (`compress`) | 2,831.3 | 6.4 |
| Header construction (`broadcast.header`) | — | 24.7 |
| Frame protection (`seal`) | 419.1 | 330.2 |
| Frame handoff to transport (`frame.write`) | 2,176.4 | 1,719.3 |
| Socket write specifically (`socket.write`) | 1,714.2 | 1,387.6 |

Mean callback RPC time including acknowledgment fell from **54.37 to 34.43 ms**. Within that interval, `exchange` went from **53.87 to 34.20 ms** on average from write start to receipt of the response frame. It includes transport, time waiting for execution, the client handler, and the response path. The network component cannot be isolated from this measurement.

## Gateway CPU profile

The profiled two-node runs used the same amount of work and standard Zstd. The Go pprof classifier places each sample in one stack group. These estimates come from one run per version. The main throughput series and the diagnostics above ran separately. [Profiled runs](cpu.jsonl) · [Stack groups](../../profile_report.py)

| Group | Before, CPU ms | After, CPU ms |
| --- | ---: | ---: |
| WebSocket, TLS, and their system calls | 3,380 | 2,770 |
| General RPC handling, application code, and observability | 3,010 | 2,700 |
| Zstd and codec wrapper | 2,770 | 50 |
| MessagePack and RPC packing | 2,440 | 380 |
| Frame protection | 720 | 300 |

Gateway process counters show that allocation volume over the run fell from 1,160.14 to 392.06 MB and the allocation count fell from 6,808,560 to 4,178,094. They measure cumulative allocations during the interval. The main series reports a separate memory figure for the entire VM. The per-process summary also includes zero-node profiles and worker profiles. [Per-process summary](groups.jsonl)

After optimization, WSS and general RPC processing accounted for the most gateway CPU time. The gateway still handles the same client connections, protected writes, and responses when more workers are added.

## Transport comparison

### 100 Go clients and two worker VMs

Only the active client transport changed. The gateway and nodes communicated over QUIC. Each run used 1,000 measured publications, 150 warmup publications, and eight concurrent calls. Each configuration ran three times. Rates are in publications per second.

| Transport | Before | Zstd | Zstd with dictionary | Compression off | Zstd delivery p95, before → after, ms |
| --- | ---: | ---: | ---: | ---: | ---: |
| WebSocket | 408.2 | 402.1 | 409.8 | 406.7 | 36.9 → 39.1 |
| WebRTC | 272.2 | 312.6 | 323.5 | 299.3 | 70.4 → 71.9 |
| QUIC | 366.7 | 394.3 | 387.7 | 388.4 | 52.1 → 47.6 |

At 100 clients, median WebSocket throughput with standard Zstd fell by 1.5%, and the ranges overlap. For WebRTC, median throughput rose by 14.8% and all-recipient p95 rose slightly. QUIC throughput rose by 7.5%, and p95 fell. [Raw data](transports.jsonl) · [Medians and ranges](transports.csv)

### 500 Go clients and eight node processes

This repeats the standard transport scenario with local SQLite, isolated loopback, and `GOMAXPROCS=8`. Each run uses the same transport on both connections. Each of the six transport orders ran the old and new versions in turn, alternating which version started each round. All 36 runs published 500 messages, verified 250,000 deliveries per run, used all eight nodes, and recorded zero errors. In total they verified 9,000,000 deliveries. [Standard transport scenario](https://github.com/v-grabko1999/seagull-rpc/blob/main/docs/benchmarks-transports/2026-12-30/README.md#reproducing-the-results)

| Transport | Before, publications/s | After, publications/s | Change | Delivery p95, before → after, ms | RPC p95, before → after, ms |
| --- | ---: | ---: | ---: | ---: | ---: |
| WebSocket | 267.85 | 291.35 | +8.8% | 46.0 → 39.3 | 27.3 → 25.3 |
| WebRTC | 135.95 | 146.70 | +7.9% | 107.5 → 101.1 | 57.7 → 62.4 |
| QUIC | 188.70 | 205.45 | +8.9% | 76.4 → 69.2 | 35.6 → 36.3 |

Throughput rose and all-recipient delivery p95 fell on all three transports. Author response p95 rose for WebRTC and QUIC. CPU limits, the database, and client placement differ from the VM test. [Old version](processes/before/medians.csv) · [New version](processes/after/medians.csv) · [All benchmark rows](processes)

### Chrome

The browser test runs the generated TypeScript API and the client script in Chrome 159.0.8154.112. Each run uses eight sessions in one page, 32 warmup publications, 512 measured publications, and 4,096 deliveries. Each combination of version and transport ran three times. The server sends calls to one node over QUIC. Each author waits for the RPC response and all recipient deliveries. The measurement excludes Vue rendering. The TypeScript client uses WebSocket or WebRTC. [Browser test](../../../integration/browser_delivery_test.go) · [Client script](../../../bench-browser.mjs)

| Active transport | Publications/s, before → after | RPC p95, before → after, ms | Delivery p95, before → after, ms |
| --- | ---: | ---: | ---: |
| WebSocket | 1,198.5 → 1,244.8 | 5.6 → 5.1 | 9.2 → 8.7 |
| WebRTC | 1,675.4 → 1,777.2 | 4.8 → 4.5 | 7.2 → 6.6 |

Across the three repetitions, the old and new versions' ranges overlap for both transports. Run from the `seagull_example` root with Chrome and the SDK dependencies installed. [All 12 Chrome results](chrome.csv)

```bash
make build
SEAGULL_BROWSER_ROUNDS=3 go test -count=1 -v -timeout=15m ./test/integration -run '^TestBrowserChatDelivery$'
```

## Packing one broadcast without network or application logic

The framework microbenchmark measures preparation before frame protection for 500 recipients. Each iteration uses a new publication of 4 KiB of repetitive text. `individual` encodes a complete regular RPC for each client, and `shared` creates one event and prepares 500 headers. Both paths use the new version, the same warmed-up codec, and one CPU. Dictionary mode uses the protocol test dictionary. The raw Go output contains five repetitions. [Microbenchmark](https://github.com/v-grabko1999/seagull-rpc/blob/main/internal/packet/broadcast_benchmark_test.go) · [Raw Go results](encoding.txt)

| Mode | Individual, µs | Shared, µs | Bytes allocated, individual → shared |
| --- | ---: | ---: | ---: |
| Compression off | 2,608.7 | 36.6 | 7,584,379 → 27,449 |
| Zstd | 6,023.5 | 43.6 | 7,640,344 → 27,529 |
| Zstd with dictionary | 6,422.7 | 54.7 | 7,640,029 → 27,848 |

This comparison measures encoding only. Session filtering, queues, frame protection, transport, decoding, and acknowledgments are outside its scope. Run from the `seagull-rpc` root.

```bash
go test -count=5 -cpu=1 -run '^$' -bench '^BenchmarkBroadcastEncoding$' \
  -benchmem -benchtime=500ms ./internal/packet
```

## Verifying saved measurements

Run the following from this report's directory. `SHA256SUMS` covers the lab outputs and their summaries. The separate-process comparison also needs the neighboring `seagull-rpc` checkout.

```bash
set -euo pipefail
sha256sum -c SHA256SUMS
for dataset in main transports stages routes sweep cpu; do
  python3 -B ../../fanout_report.py "$dataset.jsonl" | diff -u "$dataset.csv" -
done
for v in before after; do
  python3 -B ../../../../../seagull-rpc/docs/benchmarks-transports/2026-12-30/summarize.py \
    "processes/$v" | diff -u "processes/$v/medians.csv" -
done
```

To check the profiles, extract the 24 files from `seagull-pprof-2026-12-30.tar.gz` into one directory and pass that directory as the first argument to `python3 -B ../../profile_report.py path/to/profiles cpu.jsonl`. Compare the output with `groups.jsonl` using `run` and `machine` as keys.

The load generator ran on the same physical machine. Messages were short and highly compressible. The network had no external internet hop, packet loss, or artificial delay. VMs used dedicated cores, though shared memory and CPU frequency can affect variation. Monero mining was already paused during the main series. It was temporarily paused during control runs, then restored to its prior state. To evaluate scaling for another application, use your own message sizes, room membership, and read-to-write mix.
