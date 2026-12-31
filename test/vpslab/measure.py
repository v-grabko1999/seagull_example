"""Time only the workload. Connection setup, warm-up and SQL checks are outside."""

import base64
import json
import os
import select
import subprocess as sp
import time
from pathlib import Path

from farm import cpu_list
import traffic
import vm


def sample(guests):
    for m in guests:
        m.send("stats")
    return {m.name: list(map(int, m.wait("SG_STATS").split()[1:])) for m in guests}


def cpu_pct(start, end):
    total = sum(end[:4]) - sum(start[:4])
    if total <= 0:
        raise ValueError("Too few CPU ticks to measure utilization. Increase --ops")
    return round((end[0] - start[0]) * 100 / total, 2)


def metrics(guest, start, end):
    delta = [b-a for a, b in zip(start, end, strict=True)]
    busy, idle, wait, steal, _, rx, tx, sectors, app, irq = delta
    total = busy+idle+wait+steal
    return {**guest.info, "busy_pct": cpu_pct(start, end), "ticks": total,
            "iowait_pct": round(100*wait/total, 2), "steal_pct": round(100*steal/total, 2),
            "app_ticks": app, "irq_ticks": irq,
            "used_mib": round((guest.info["mem_kib"]-end[4])/1024, 1),
            "rx_bytes": rx, "tx_bytes": tx, "written_bytes": sectors*512}


def ticks(pid):
    # Fields 14 and 15 of /proc/<pid>/stat.
    return sum(map(int, Path(f"/proc/{pid}/stat").read_text().rsplit(")", 1)[1].split()[11:13]))


def pg_ticks():
    result = {}
    for path in Path("/proc").glob("[0-9]*/comm"):
        try:
            if path.read_text().strip() == "postgres":
                result[path.parent.name] = ticks(path.parent.name)
        except FileNotFoundError:
            pass
    return result


def receive(proc, expected, timeout):
    if not select.select([proc.stdout], [], [], timeout)[0]:
        raise TimeoutError(f"load: {expected}")
    line = proc.stdout.readline().strip()
    if not line or (expected and line != expected):
        raise RuntimeError(f"load: expected {expected}, got {line!r}")
    return line


def proceed(proc):
    proc.stdin.write("GO\n")
    proc.stdin.flush()


def profiles(guests, command):
    ports = {m.name:m.channel for m in guests if m.channel}
    if not ports:
        raise RuntimeError("The diagnostics channel is unavailable")
    for port in ports.values():
        port.write((json.dumps(command)+"\n").encode())
        port.flush()
    replies={k:json.loads(port.readline()) for k,port in ports.items()}
    if command=="start" and not all(x=="ready" for x in replies.values()):
        raise RuntimeError("Profiling did not start")
    return replies


def save_profiles(profiles, directory, result):
    for name, data in profiles.items():
        prefix=f'{name}-{result["Run"]}'
        for key in ("CPU","BaseAlloc","Alloc"):
            with (directory/f"{prefix}-{key}.pprof").open("xb") as file:
                file.write(base64.b64decode(data.pop(key),validate=True))
    result["profiles"]=profiles


def measure(farm, nodes, route, rate, inflight, transport, delay):
    opts = farm.opts
    farm.configure(nodes, route)
    guests = farm.machines()
    for m in guests:
        m.delay(delay)
    env = dict(os.environ, GOMAXPROCS=str(len(farm.loadcores)))
    args = ["taskset", "-c", cpu_list(farm.loadcores), farm.binary, "load", "-dir", farm.base,
            "-nodes", str(nodes), "-route", route, "-clients", str(opts.clients), "-ops", str(opts.ops), "-workload", opts.workload,
            "-window", str(opts.window), "-inflight", str(inflight), "-rate", str(rate), "-warmup", str(opts.warmup),
            "-transport", transport, "-node-transport", opts.node_transport]
    print(f"Starting {opts.workload} {route} N={nodes} {transport}→{opts.node_transport} C={opts.clients} "
          f"inflight={inflight} rate={rate} delay={delay} ms", flush=True)
    with sp.Popen(args, stdin=sp.PIPE, stdout=sp.PIPE, text=True, env=env) as proc:
        try:
            receive(proc, "READY", opts.timeout)
            if opts.pause_replay:
                for replica in farm.databases[1:]:
                    replica.command("pause", "SG_REPLAY")
            if opts.dev_sample is not None:
                with farm.http.open(f"https://{vm.GATE}:8787/lab/reset", data=b"", timeout=4) as reset:
                    if reset.status != 204:
                        raise RuntimeError("Could not start collecting diagnostics")
            if opts.profile_dir:
                profiles(guests,"start")
                net0=traffic.counters()
            pg0, load0 = pg_ticks(), ticks(proc.pid)
            first = sample(guests)
            proceed(proc)
            then = time.monotonic()
            due = then+opts.timeout
            cpu = []
            last = first[farm.gateway.name]
            while not select.select([proc.stdout], [], [], 1.0)[0]:
                if time.monotonic() > due:
                    raise TimeoutError("load: DONE")
                current = sample([farm.gateway])[farm.gateway.name]
                cpu.append(cpu_pct(last, current))
                last = current
            receive(proc, "DONE", 2)
            end = sample(guests)
            wall = time.monotonic()-then
            pg1, load1 = pg_ticks(), ticks(proc.pid)
            if opts.profile_dir:
                net1=traffic.counters()
            profile = profiles(guests,"stop") if opts.profile_dir else None
            if opts.pause_replay:
                for replica in farm.databases[1:]:
                    replica.command("resume", "SG_REPLAY")
            proceed(proc)
            result = json.loads(receive(proc, None, 45))
            if opts.dev_sample is not None:
                with farm.http.open(f"https://{vm.GATE}:8787/lab/stages", timeout=5) as data:
                    result["stages"] = json.load(data)
                result["dev_sample"] = opts.dev_sample
                if not result["stages"]:
                    raise RuntimeError("Gateway diagnostics are empty")
            if proc.wait(45) != 0:
                raise RuntimeError("Results failed verification")
        finally:
            if proc.poll() is None:
                proc.kill()
    if profile:
        save_profiles(profile, opts.profile_dir, result)
        result["traffic"]=traffic.delta(net0,net1)
    posts = opts.ops if opts.workload=="send" else 0
    if result["Deliveries"] != posts*opts.clients or result["Rows"] != posts:
        raise RuntimeError("Incomplete result")
    if not posts and (result["HistoryRecords"] != 100*opts.ops or
                      sum(v["Reads"] for v in result["Databases"].values()) < opts.ops):
        raise RuntimeError("Incomplete history verification")
    hz = os.sysconf("SC_CLK_TCK")
    postgres = sum(v-pg0.get(k, 0) for k, v in pg1.items())
    result.update(db=opts.db, replicas=opts.replicas, delay_ms=delay, replay_paused=opts.pause_replay,
                  vm=[metrics(m, first[m.name], end[m.name]) for m in guests],
                  local_calls=opts.ops-sum(result["Calls"].values()),
                  host_load_cores=farm.loadcores, host_pg_cores=farm.dbcores,
                  host_load_cpu=round((load1-load0)/wall/hz, 3),
                  host_pg_cpu=round(postgres/wall/hz, 3), sample_sec=round(wall, 4),
                  gateway_cpu_1s=cpu)
    print(f'{result["OpsPerSec"]:.1f} ops/s, p95 {result["P95All"]:.1f} ms, '
          f'from schedule {result["P95ScheduledAll"]:.1f} ms, CPU {result["vm"][0]["busy_pct"]}%, '
          f'node calls {sum(result["Calls"].values())} of {opts.ops}', flush=True)
    return result
