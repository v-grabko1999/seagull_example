"""Run inside a fresh user, PID and network namespace. See run.sh."""

import argparse
import json
import os
import shutil
import signal
import tempfile
from pathlib import Path

import vm
from farm import Farm
from measure import measure


def numbers(s):
    return [int(x) for x in s.split(",")]


def parse():
    parser = argparse.ArgumentParser()
    parser.add_argument("--db", choices=("host", "vm", "local"), default="host")
    parser.add_argument("--replicas", type=int, default=0)
    parser.add_argument("--nodes", type=numbers, default=[0, 1, 2])
    parser.add_argument("--clients", type=int, default=100)
    parser.add_argument("--workload", choices=("send","history"), default="send")
    parser.add_argument("--ops", type=int, default=1000)
    parser.add_argument("--warmup", type=int, default=100)
    parser.add_argument("--window", type=int, default=128)
    parser.add_argument("--inflight", type=numbers, default=[8])
    parser.add_argument("--rate", type=numbers, default=[0])
    parser.add_argument("--delay", type=numbers, default=[0])
    parser.add_argument("--repeat", type=int, default=1)
    parser.add_argument("--route", choices=("local", "room", "user"), default="user")
    parser.add_argument("--transport", nargs="+", choices=("ws", "webrtc", "quic"), default=["ws"])
    parser.add_argument("--node-transport", choices=("ws", "webrtc", "quic"), default="quic")
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--reboot-worker", action="store_true", help="Test node VM disconnection and recovery")
    parser.add_argument("--pause-replay", action="store_true", help="Pause WAL replay on replicas during measurement")
    modes = ("off", "zstd", "zstd-dict")
    parser.add_argument("--compression", choices=modes, default="zstd", help="Client compression (default: zstd)")
    parser.add_argument("--node-compression", choices=modes, default="off", help="Node compression (default: off)")
    parser.add_argument("--dictionary", type=Path, help="Zstd dictionary for zstd-dict mode")
    parser.add_argument("--dev-sample", type=float, help="Seagull gateway diagnostics: 0 records stages only, 1 records all traces")
    parser.add_argument("--profile-dir", type=Path, help="Directory for gateway CPU profiles")
    parser.add_argument("--timeout", type=int, default=180)
    opts = parser.parse_args()
    if "zstd-dict" in (opts.compression, opts.node_compression):
        if opts.dictionary is None:
            opts.dictionary = vm.HERE.parents[1]/"seagull/config/chat.dict"
        if not opts.dictionary.is_file() or not 0 < opts.dictionary.stat().st_size <= 1 << 20:
            parser.error("A Zstd dictionary file up to 1 MiB is required")
    elif opts.dictionary:
        parser.error("--dictionary requires zstd-dict for clients or nodes")
    if opts.dev_sample is not None and not 0 <= opts.dev_sample <= 1:
        parser.error("--dev-sample must be between 0 and 1")
    opts.max_nodes = max(opts.nodes)
    if not (0 <= min(opts.nodes) <= opts.max_nodes <= 8 and 0 <= opts.replicas <= 4 and
            1 <= opts.clients <= 500 and 1 <= min(opts.inflight) <= max(opts.inflight) <= opts.clients and
            1 <= opts.ops <= 200000 and 0 <= opts.window <= 256 and 0 <= opts.warmup <= 10000 and min(opts.rate) >= 0 and
            0 <= min(opts.delay) <= max(opts.delay) <= 200 and opts.repeat >= 1 and opts.timeout > 0):
        parser.error("Invalid workload or cluster parameters")
    if opts.max_nodes and opts.route == "local":
        parser.error("--route local requires --nodes 0")
    if opts.reboot_worker and min(opts.nodes)==0:
        parser.error("--reboot-worker requires at least one node")
    if opts.pause_replay and (opts.db!="vm" or not opts.replicas or opts.workload!="send"):
        parser.error("--pause-replay requires --db vm, at least one replica and --workload send")
    return opts


def cases(opts):
    for i in range(opts.repeat):
        # Reverse the order on alternate passes to limit warm-cache bias.
        for delay in opts.delay:
            for transport in opts.transport:
                for rate in opts.rate:
                    for inflight in opts.inflight:
                        for count in opts.nodes[::1 if i % 2 == 0 else -1]:
                            yield count, opts.route, rate, inflight, transport, delay


def trials(farm, params):
    yield measure(farm, *params)
    if farm.opts.reboot_worker:
        lost = farm.lose_worker()
        yield {**measure(farm, farm.active, *params[1:]), "loss_detected_sec": round(lost, 3)}
        restored = farm.restore_worker()
        yield {**measure(farm, *params), "rejoined_sec": round(restored, 3)}


def interrupted(*_):
    raise KeyboardInterrupt


def main():
    opts = parse()
    if os.getpid() != 1:
        raise RuntimeError("Use run.sh")
    signal.signal(signal.SIGTERM, interrupted)
    signal.signal(signal.SIGINT, interrupted)
    directory = vm.CACHE.resolve()
    guests = 1 + (opts.db == "vm") + opts.max_nodes + opts.replicas
    available = int(Path("/proc/meminfo").read_text().split("MemAvailable:")[1].split()[0])
    if available < 1024**2*(guests*2+3) or shutil.disk_usage(directory).free < (4+guests)*1024**3:
        raise RuntimeError("Insufficient free memory or space for sparse disks")
    if opts.profile_dir:
        opts.profile_dir.mkdir(exist_ok=True, parents=True)
    with (
        opts.output.open("x", encoding="utf8") as out,
        tempfile.TemporaryDirectory(dir=directory, prefix="session-") as d,
        Farm(Path(d), Path(os.environ["VPSLAB_BINARY"]), opts) as farm,
    ):
        for params in cases(opts):
            for result in trials(farm, params):
                print(json.dumps(result, ensure_ascii=False, separators=(",", ":")), file=out, flush=True)


if __name__ == "__main__":
    main()
