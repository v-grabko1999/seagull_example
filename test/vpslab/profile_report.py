"""Attribute Go pprof samples to disjoint groups, including callees such as syscalls."""

import argparse
import json
import re
import subprocess
from collections import Counter
from pathlib import Path


# First matching subsystem owns a sample. For example a syscall under
# lib/pq belongs to SQL, and a DTLS call under SCTP belongs to DTLS.
GROUPS = [
    ("probe", ("runtime/pprof.", "main.profiling.", "main.allocProfile", "main.(*meter)",
               "main.meterProvider.", "main.meterTelemetry.", "main.(*meterSpan).")),
    ("sql", ("database/sql.", "github.com/lib/pq", "test/vpslab/internal/postgres.")),
    ("compression", ("/internal/compress.", "/klauspost/compress/")),
    ("msgpack", ("/serialization.MessagePack.", "/vmihailenco/msgpack/")),
    ("secureframe", ("/internal/seagull/secureframe.",)),
    ("ice", ("/pion/ice/", "/pion/stun/", "/quic.(*icePacketConn)")),
    ("dtls", ("/pion/dtls/",)),
    ("sctp", ("/pion/sctp",)),
    ("webrtc", ("/pion/", "/transport/webrtc.")),
    ("quic", ("github.com/quic-go/", "/transport/quic.")),
    ("wss", ("/gorilla/websocket.", "/transport/ws.", "crypto/tls.")),
    ("stream", ("seagull-rpc/channel/seagull/transport.(*streamFrame)",)),
    ("cluster", ("seagull-rpc/cluster.", "seagull-rpc/rpc.Request.WithOrigin")),
    ("rpc", ("seagull-rpc/", "seagull_example/internal/", "go.opentelemetry.io/")),
    ("gc", ("runtime.gc", "runtime.bgsweep", "runtime.bgscavenge", "runtime.scanobject")),
    ("runtime", ("runtime.", "internal/runtime/", "runtime/")),
]


def group(stack):
    for name, keys in GROUPS:
        if any(key in stack for key in keys):
            return name
    return "other"


def samples(path, base=None):
    # Let the Go tool handle symbolisation, inlining and subtraction of the
    # cumulative allocations observed at the start of this exact process.
    args = ["go", "tool", "pprof", "-traces"]
    if base:
        args += ["-sample_index=alloc_space", "-unit=bytes", "-base", str(base)]
    else:
        args.append("-unit=ns")
    report = subprocess.check_output([*args, str(path)], text=True)
    totals = Counter()
    pattern = re.compile(r"^\s*(-?\d+)(?:ns|B)\s+", re.M)
    for section in re.split(r"^-+\+-+\s*$", report, flags=re.M)[1:]:
        amount = pattern.search(section)
        if amount:
            totals[group(section)] += int(amount.group(1))
        elif section.strip():
            raise ValueError(f"Unrecognised pprof output in {path}: {section[:70]}")
    if not totals and not base:
        raise ValueError(f"No CPU samples in {path}. Increase --ops")
    return dict(totals.most_common())


def summarize(result, directory):
    for machine, stats in result["profiles"].items():
        name = f"{machine}-{result['Run']}"
        cpu = samples(directory/(name+"-CPU.pprof"))
        alloc = samples(directory/(name+"-Alloc.pprof"), directory/(name+"-BaseAlloc.pprof"))
        method = "Chat.Send" if result["Workload"]=="send" else "Chat.History"
        calls = stats["Methods"].get(method,{}).get("Calls",0)
        yield dict(run=result["Run"],machine=machine,method=method,transport=result["NodeTransport"],
                   calls=calls,cpu_ns=cpu,sampled_alloc_bytes=alloc,
                   alloc_bytes=stats["AllocBytes"],mallocs=stats["Mallocs"])


def main():
    cli=argparse.ArgumentParser()
    cli.add_argument("directory",type=Path)
    cli.add_argument("results",nargs="+",type=Path)
    args=cli.parse_args()
    for path in args.results:
        for line in path.read_text().splitlines():
            for row in summarize(json.loads(line),args.directory):
                print(json.dumps(row, separators=(",", ":")))


if __name__=="__main__":
    main()
