"""Single-use KVM guests on an isolated L2 segment. No libvirt or root on the host."""

import contextlib
import json
import os
import queue
import re
import shutil
import socket
import subprocess as sp
import threading
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
CACHE = Path(os.environ.get("VPSLAB_CACHE", Path(os.environ.get("XDG_CACHE_HOME", Path.home()/".cache"))/"seagull-vpslab"))
PREFIX = "192.0.2."
HOST, DB, GATE = (PREFIX + str(i) for i in (1, 2, 3))
RAM_MIB = 2048
DISK_BYTES = 20 * 1024**3


def run(*cmd, **kwargs):
    return sp.run(cmd, check=True, **kwargs)


def capture(*cmd):
    return sp.check_output(cmd, text=True).strip()


class Images:
    def __init__(self, directory, binary, token, tools=CACHE/"tools", colocate=False):
        self.colocate = colocate
        self.profile = False
        self.base, self.binary, self.token = directory, binary, token
        self.tools = tools.resolve()
        self.qemu = self.tools/"usr/bin/qemu-system-x86_64"
        self.share = self.tools/"usr/share"
        self.kernel, = (self.tools/"boot").glob("vmlinuz-*")
        self.kver = self.kernel.name.removeprefix("vmlinuz-")
        self.env = {"PATH": os.defpath, "LC_ALL": "C", "LD_LIBRARY_PATH": str(self.tools/"usr/lib/x86_64-linux-gnu")}
        self.archives = {}

    def basic(self, dest):
        for name in ("dev", "sys", "proc", "modules", "data", "tmp", "bin", "etc", "run"):
            (dest/name).mkdir(parents=True)
        (dest/"tmp").chmod(0o1777)
        shutil.copy2(shutil.which("busybox"), dest/"bin/busybox")
        shutil.copy2(HERE/"guest/init", dest/"init")
        (dest/"init").chmod(0o755)
        modules = self.tools/"usr/lib/modules"/self.kver
        for name in ("hkdf", "nvme-keyring", "nvme-auth", "nvme-core", "nvme"):
            files = list(modules.rglob(name+".ko*"))
            if not files:
                continue
            module, = files
            target = dest/"modules"/(name+".ko")
            if module.suffix == ".ko":
                shutil.copyfile(module, target)
            else:
                with target.open("wb") as out:
                    run("zstd", "-dcq", module, stdout=out)
        (dest/"etc/passwd").write_text("root:x:0:0:root:/data:/bin/sh\npostgres:x:101:101:Postgres:/data:/bin/sh\n")
        (dest/"etc/group").write_text("root:x:0:\npostgres:x:101:\n")
        (dest/"etc/hosts").write_text("127.0.0.1 localhost\n")
        (dest/"etc/nsswitch.conf").write_text("hosts: files\npasswd: files\ngroup: files\n")
        for name in ["compression.json", "rpc.dict"]:
            if (self.base/name).exists():
                shutil.copyfile(self.base/name, dest/name)
        if (self.base/"dev-sample").exists():
            shutil.copyfile(self.base/"dev-sample", dest/"dev-sample")
        (dest/"db-token").write_text(self.token+"\n")
        (dest/"db-token").chmod(0o644)  # private guest RAM, readable by postgres
        (dest/"etc").chmod(0o755)

    def postgres(self, dest):
        pg, = (self.tools/"usr/lib/postgresql").glob("[0-9]*")
        prefix = dest/pg.relative_to(self.tools)
        (dest/"pg").symlink_to("/"+str(pg.relative_to(self.tools)))
        (prefix/"bin").mkdir(parents=True)
        shutil.copytree("/usr/share/zoneinfo", dest/"usr/share/zoneinfo", symlinks=True)
        libs = set()
        for name in ("postgres", "psql", "pg_ctl", "initdb", "pg_basebackup"):
            tool = pg/"bin"/name
            shutil.copy2(tool, prefix/"bin")
            deps = capture("ldd", tool)
            if "not found" in deps:
                raise RuntimeError(deps)
            libs.update(re.findall(r"(/[^ \n]+) \(0x", deps))
        shutil.copy2("/usr/bin/locale", dest/"bin/locale")
        if Path("/usr/lib/locale/C.utf8").exists():
            shutil.copytree("/usr/lib/locale/C.utf8", dest/"usr/lib/locale/C.utf8")
        for lib in libs:
            target = dest/lib.lstrip("/")
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(lib, target)
        shutil.copytree(pg/"lib", prefix/"lib")
        shutil.copytree(self.share/"postgresql"/pg.name, dest/"usr/share/postgresql"/pg.name)
        shutil.copy2(HERE/"guest/pg-start", dest/"pg-start")
        shutil.copyfile(self.base/"replica-token", dest/"replica-token")
        (dest/"replica-token").chmod(0o644)
        shutil.copy2(HERE/"internal/postgres/schema.sql", dest/"schema.sql")
        (dest/"pg-start").chmod(0o755)
        # The enclosing staging directory stays private. Files inside the
        # initramfs must be traversable by the guest's unprivileged database.
        for parent, _, _ in os.walk(dest):
            if Path(parent) != dest/"tmp":
                Path(parent).chmod(0o755)

    def archive(self, dest, path):
        files = sorted("./"+str(p.relative_to(dest)) for p in dest.rglob("*"))
        with path.open("wb") as out:
            run("cpio", "--null", "--quiet", "-o", "-H", "newc", "--owner=0:0",
                cwd=dest, input=("\0".join(files)+"\0").encode(), stdout=out)

    def image(self, role, ip, name, credential=None):
        # Reuse one immutable archive for all workers. The second cpio archive
        # contains only this instance's address and private node credential.
        kind = "db" if role in ("db", "replica") else "app"
        if self.colocate and role == "gateway":
            kind = "combined"
        if kind not in self.archives:
            dest = self.base/("root-"+kind)
            self.basic(dest)
            if kind in ("db", "combined"):
                self.postgres(dest)
            if kind != "db":
                shutil.copy2(self.binary, dest/"lab")
                shutil.copy2(self.base/"lab.crt", dest/"lab.crt")
                shutil.copy2(self.base/"replicas", dest/"replicas")
            archive = self.base/(kind+".cpio")
            self.archive(dest, archive)
            self.archives[kind] = archive
        cfg = self.base/("config-"+name)
        cfg.mkdir()
        (cfg/"machine").write_text(f"{role} {ip} {name}\n")
        if role == "gateway":
            shutil.copytree(credential, cfg/"authority")
            shutil.copy2(self.base/"lab.key", cfg/"lab.key")
        if role == "worker":
            shutil.copyfile(credential, cfg/"node.json")
            (cfg/"node.json").chmod(0o600)
        tail = cfg.with_suffix(".cpio")
        self.archive(cfg, tail)
        target = self.base/(name+".initrd")
        with target.open("wb") as out:
            for part in (self.archives[kind], tail):
                with part.open("rb") as source:
                    shutil.copyfileobj(source, out)
        return target


def bridge():
    # Refuse to touch the host network, even when invoked directly.
    if os.getuid() != 0 or Path("/proc/self/uid_map").read_text().split()[2] != "1":
        raise RuntimeError("Use unshare --user --map-root-user --net")
    if {i["ifname"] for i in json.loads(capture("ip", "-j", "link", "show"))} != {"lo"}:
        raise RuntimeError("An empty network namespace is required")
    run("ip", "link", "set", "lo", "up")
    # Keep the host address stable when worker TAPs join after clients.
    run("ip", "link", "add", "sgbr", "address", "02:51:67:00:00:01", "type", "bridge")
    run("ip", "addr", "add", HOST+"/24", "dev", "sgbr")
    run("ip", "link", "set", "sgbr", "up")


def tap(name):
    run("ip", "tuntap", "add", "dev", name, "mode", "tap")
    run("ip", "link", "set", name, "master", "sgbr", "up")
    run("tc", "qdisc", "add", "dev", name, "ingress")
    run("tc", "filter", "add", "dev", name, "parent", "ffff:", "protocol", "all",
        "matchall", "action", "police", "rate", "10gbit", "burst", "4m", "conform-exceed", "drop")


class Machine:
    def __init__(self, images, role, index, core, credential=None, cpus=1):
        self.im = images
        self.role, self.core, self.cpus = role, core, cpus
        self.name, self.ip = role+str(index), PREFIX+str(index)
        self.tap = "sg"+str(index)
        self.disk = images.base/(self.name+".nvme")
        self.boot = images.image(role, self.ip, self.name, credential)
        self.mac = f"52:54:00:51:31:{index:02x}"
        self.proc = None
        self.out = images.base/(self.name+".log")
        with self.disk.open("xb") as disk:
            disk.truncate(DISK_BYTES)
        run("mke2fs", "-q", "-t", "ext4", "-m0", "-E", "lazy_itable_init=1,lazy_journal_init=1", self.disk)
        tap(self.tap)
        self.delay(0)

    def delay(self, ms):
        options = ["delay", f"{ms}ms"] if ms else []
        run("tc", "qdisc", "replace", "dev", self.tap, "root", "netem", "limit", "10000",
            *options, "rate", "10gbit")

    def _receive(self, stream):
        with self.out.open("a") as out:
            for raw in stream:
                line = raw.strip()
                print(line, file=out, flush=True)
                if line.startswith("SG_"):
                    self.events.put(line)
        self.events.put(None)

    def start(self):
        self.events = queue.Queue()
        extra = []
        self.port = None
        self.channel = None
        self.endpoint = self.im.base/(self.name+".sock")
        if self.im.profile and self.role in ("gateway", "worker"):
            extra = ["-device", "virtio-serial-pci", "-chardev",
                     f"socket,id=prof,path={self.endpoint},server=on,wait=off",
                     "-device", "virtserialport,chardev=prof,name=sg.profile"]
        self.proc = sp.Popen([
            self.im.qemu, "-L", self.im.share/"qemu", "-bios", self.im.share/"seabios/bios-256k.bin",
            "-name", self.name+",debug-threads=on", "-accel", "kvm", "-cpu", "host", "-smp", str(self.cpus),
            "-m", str(RAM_MIB), "-nodefaults", "-display", "none", "-no-reboot", "-serial", "stdio",
            *extra, "-kernel", self.im.kernel, "-initrd", self.boot,
            "-append", "console=ttyS0 quiet panic=-1",
            "-netdev", f"tap,id=n,ifname={self.tap},script=no,downscript=no,vhost=on",
            "-device", f"virtio-net-pci,netdev=n,romfile=,mac={self.mac}",
            "-drive", f"file={self.disk},if=none,id=ssd,format=raw,cache=none",
            "-device", f"nvme,drive=ssd,serial=lab-{self.name}",
        ], stdin=sp.PIPE, stdout=sp.PIPE, stderr=sp.STDOUT, env=self.im.env, text=True, errors="replace")
        self.reader = threading.Thread(target=self._receive, args=(self.proc.stdout,), daemon=True)
        self.reader.start()

    def ready(self):
        fields = self.wait("SG_READY", 70).split()
        role, name, ip, cpus, mem, disk, kernel = fields[1:]
        if ((role, name, ip, kernel) != (self.role, "sg-"+self.name, self.ip, self.im.kver)
                or int(cpus) != self.cpus or int(disk)*512 != DISK_BYTES
                or not 1800*1024 < int(mem) <= RAM_MIB*1024):
            raise RuntimeError(fields)
        if self.im.profile and self.role in ("gateway","worker"):
            self.port = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
            self.port.settimeout(30)
            self.port.connect(str(self.endpoint))
            self.channel = self.port.makefile("rwb")
        tasks = Path(f"/proc/{self.proc.pid}/task")
        threads = [task for task in tasks.iterdir() if "/KVM" in (task/"comm").read_text()]
        if len(threads) != self.cpus:
            raise RuntimeError(f"{self.name}: vCPU {len(threads)} {[p.read_text().strip() for p in tasks.glob('*/comm')]}")
        if self.core is not None:
            for thread in threads:
                os.sched_setaffinity(int(thread.name), {self.core})
        self.info = {"name": self.name, "role": role, "ip": ip, "cpu": int(cpus), "core": self.core,
                         "ram_mib": RAM_MIB, "mem_kib": int(mem), "disk_bytes": int(disk)*512, "kernel": kernel}
        print(" ".join(fields), flush=True)

    def wait(self, tag, seconds=10):
        end = time.monotonic()+seconds
        while True:
            try:
                line = self.events.get(timeout=max(.01, end-time.monotonic()))
            except queue.Empty:
                line = None
            if line is None:
                raise RuntimeError(f"{self.name}: missing {tag}. " + self.out.read_text()[-1100:])
            if line.split(" ")[0] == tag:
                return line

    def send(self, command):
        self.proc.stdin.write(command+"\n")
        self.proc.stdin.flush()

    def command(self, command, tag):
        self.send(command)
        return self.wait(tag)

    def close(self):
        if not self.proc:
            return
        if self.proc.poll() is None:
            try:
                self.send("down")
                self.wait("SG_DOWN", 14)
                self.proc.wait(5)
            except (OSError, RuntimeError, sp.TimeoutExpired) as exc:
                self.proc.kill()
                self.proc.wait()
                print("Emergency stop", self.name, str(exc)[-200:], flush=True)
        self.reader.join(2)
        with contextlib.suppress(BrokenPipeError):
            self.proc.stdin.close()
        if self.channel:
            self.channel.close()
        if self.port:
            self.port.close()
        self.proc.stdout.close()
        self.proc = None
