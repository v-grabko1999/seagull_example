"""Application and database pools for the disposable lab network."""

import contextlib
import json
import os
import secrets
import ssl
import time
import urllib.error
import urllib.request
from pathlib import Path

import traffic
import vm


def cpu_list(cpus):
    return ",".join(map(str, cpus))


def physical_cores():
    # Never place a client and a guest on siblings of the same physical core.
    unique = {}
    for num in sorted(os.sched_getaffinity(0)):
        topo = Path(f"/sys/devices/system/cpu/cpu{num}/topology")
        key = tuple((topo/x).read_text().strip() for x in ("physical_package_id", "core_id"))
        unique.setdefault(key, num)
    return list(unique.values())


@contextlib.contextmanager
def host_db(base, images, cores):
    # Return to the host user's numeric UID, retaining only the lab network.
    # Even this PostgreSQL server cannot listen on a host interface.
    uid = Path("/proc/self/uid_map").read_text().split()[1]
    gid = Path("/proc/self/gid_map").read_text().split()[1]
    if uid == "0":
        raise RuntimeError("Run as a regular user")
    vm.run("ip", "addr", "add", vm.DB+"/24", "dev", "sgbr")
    data = base/"host-pg"
    data.mkdir(mode=0o700)
    pg, = (images.tools/"usr/lib/postgresql").glob("[0-9]*")
    prefix = ["taskset", "-c", cpu_list(cores), "unshare", "--user",
              "--map-user="+uid, "--map-group="+gid, "--"]
    env = {"PATH": os.defpath, "HOME": str(data), "PGBASE": str(data), "PGSOCKET": str(data),
               "PGBIN": str(pg/"bin"), "PGSECRET": str(base/"db-token"),
               "PGREPLICA": str(base/"replica-token"), "PGSCHEMA": str(vm.HERE/"internal/postgres/schema.sql")}
    try:
        vm.run(*prefix, "/bin/sh", vm.HERE/"guest/pg-start", env=env, cwd=data)
        print("SG_READY PostgreSQL host", vm.DB, "CPU", cpu_list(cores), flush=True)
        yield
    finally:
        if (data/"database/postmaster.pid").exists():
            vm.run(*prefix, pg/"bin/pg_ctl", "-D", data/"database", "-m", "fast", "-w", "stop",
                   env=env, cwd=data)


class Farm:
    def __init__(self, base, binary, opts):
        self.base, self.binary, self.opts = base, binary, opts
        self.stack = contextlib.ExitStack()
        self.guest_db = opts.db == "vm"
        vm_count = 1 + int(self.guest_db) + opts.max_nodes + opts.replicas
        cores = physical_cores()
        host_db_count = min(6, max(2, len(cores)-vm_count-6)) if opts.db == "host" else 0
        if len(cores) < vm_count + host_db_count + 2:
            raise RuntimeError(f"Insufficient physical cores ({len(cores)}) for {vm_count} VMs, the database and clients")
        # Reserve the same VM core numbers regardless of how many workers are active.
        start = min(2, len(cores)-vm_count-host_db_count-2)
        self.cores = cores[start:start+vm_count]
        rest = cores[start+vm_count:]
        load_count = min(8, len(rest)-host_db_count)
        self.loadcores = rest[-load_count:]
        self.dbcores = rest[-load_count-host_db_count:-load_count]
        self.route = None
        self.active = 0
        self.workers = []
        self.databases = []

    def command(self, *args, **kwargs):
        return vm.run(self.binary, *args, **kwargs)

    def boot(self, role, ip, cpu, credential=None):
        guest = vm.Machine(self.images, role, ip, cpu, credential)
        self.stack.callback(guest.close)
        guest.start()
        return guest

    def start(self):
        vm.bridge()
        if self.opts.profile_dir:
            traffic.install()
        secret = secrets.token_hex(24)
        for name, value in (("db-token", secret), ("login-token", secrets.token_hex(16)),
                            ("replica-token", secrets.token_hex(24))):
            path = self.base/name
            path.write_text(value)
            path.chmod(0o600)
        cert = self.base/"lab.crt"
        vm.run("openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256",
               "-noenc", "-days", "2", "-subj", "/CN=lab", "-addext", f"subjectAltName=IP:{vm.GATE}",
               "-keyout", self.base/"lab.key", "-out", cert)
        # Only processes in this namespace trust the ephemeral gateway.
        os.environ["SSL_CERT_FILE"] = str(cert)
        context = ssl.create_default_context(cafile=str(cert))
        self.http = urllib.request.build_opener(urllib.request.ProxyHandler({}), urllib.request.HTTPSHandler(context=context))
        replicas = [vm.PREFIX+str(30+i) for i in range(self.opts.replicas)]
        (self.base/"replicas").write_text("\n".join(replicas))
        self.command("issue", self.base, str(self.opts.max_nodes))
        self.images = vm.Images(self.base, self.binary, secret, colocate=self.opts.db == "local")
        self.images.profile = bool(self.opts.profile_dir)
        policies = {"compression": {"mode": self.opts.compression}, "node_compression": {"mode": self.opts.node_compression}}
        for policy in policies.values():
            if policy["mode"] == "zstd-dict":
                policy["dictionary"] = "rpc.dict"
        (self.base/"compression.json").write_text(json.dumps(policies))
        if self.opts.dictionary:
            (self.base/"rpc.dict").write_bytes(self.opts.dictionary.read_bytes())
        if self.opts.dev_sample is not None:
            (self.base/"dev-sample").write_text(str(self.opts.dev_sample))
        if self.opts.db == "host":
            self.stack.enter_context(host_db(self.base, self.images, self.dbcores))
        if self.guest_db:
            self.databases.append(self.boot("db", 2, self.cores[1]))
        self.gateway = self.boot("gateway", 3, self.cores[0], self.base/"authority")
        self.gateway.ready()
        if self.guest_db:
            self.databases[0].ready()
        self.command("seed", self.base, str(self.opts.clients), timeout=60)
        for i in range(self.opts.replicas):
            self.databases.append(self.boot("replica", 30+i, self.cores[-1-i]))
        for replica in self.databases[int(self.guest_db):]:
            replica.ready()

    def wait_state(self, count, timeout=45):
        deadline = time.monotonic()+timeout
        state = {}
        while time.monotonic() < deadline:
            try:
                with self.http.open(f"https://{vm.GATE}:8787/lab/state", timeout=2) as f:
                    state = json.load(f)
                nodes = state["Nodes"]
                if (state["Routing"] == self.route and len(nodes) == count
                        and all(n["Channel"] == self.opts.node_transport for n in nodes.values())):
                    return
            except (OSError, urllib.error.URLError):
                pass
            time.sleep(.1)
        raise RuntimeError(f"Expected {count} nodes on {self.opts.node_transport}, "
                           f"got {list(state.get('Nodes', {}))}")

    def configure(self, n, route):
        if n and route == "local":
            raise ValueError("RegisterLocal cannot route calls to nodes")
        keep = min(n, self.active) if route == self.route else 0
        for m in self.workers[keep:self.active]:
            m.command("stop", "SG_STOPPED")
        self.active = keep
        if self.route != route:
            if self.route:
                self.gateway.command("stop", "SG_STOPPED")
            self.gateway.command("start "+route+" ws", "SG_STARTED")
            self.route = route
            self.wait_state(0)
        old = len(self.workers)
        for i in range(old, n):
            self.workers.append(self.boot("worker", 10+i, self.cores[1+int(self.guest_db)+i],
                                          self.base/f"chat-{i+1:02d}.json"))
        for m in self.workers[old:]:
            m.ready()
        for m in self.workers[keep:n]:
            m.command("start chat "+self.opts.node_transport, "SG_STARTED")
        self.wait_state(n)
        self.active = n

    def lose_worker(self):
        # Deliberately cut power to one of this run's worker VMs. Keep its
        # disk, TAP and credential for a new boot with the same identity.
        m = self.workers[self.active-1]
        start = time.monotonic()
        m.proc.kill()
        m.proc.wait(5)
        m.close()
        self.active -= 1
        self.wait_state(self.active)
        return time.monotonic() - start

    def restore_worker(self):
        m = self.workers[self.active]
        start = time.monotonic()
        m.start()
        m.ready()
        self.configure(self.active+1, self.route)
        return time.monotonic() - start

    def machines(self):
        return [self.gateway] + self.databases + self.workers[:self.active]

    def __enter__(self):
        try:
            self.start()
        except BaseException:
            self.stack.close()
            raise
        return self

    def __exit__(self, kind, exc, traceback):
        if exc:
            for m in [getattr(self, "gateway", None)] + self.databases + self.workers:
                if m and m.out.exists():
                    if m.role in ("gateway", "worker") and m.proc and m.proc.poll() is None:
                        with contextlib.suppress(OSError, RuntimeError):
                            m.command("logs", "SG_LOGS")
                    print(m.name, m.out.read_text()[-650:], flush=True)
        self.stack.close()
