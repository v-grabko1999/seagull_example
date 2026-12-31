"""Per-link accounting only. Runs in the empty network namespace created by run.sh."""

import json

import vm


def install():
    # Non-filtering rules. All addresses and interfaces belong to this run.
    hosts = {"gateway": vm.GATE, "worker": "192.0.2.10-192.0.2.17",
             "load": vm.HOST, "primary": vm.DB, "replica": "192.0.2.30-192.0.2.33"}
    links = [("load","gateway"),("gateway","worker"),("gateway","primary"),
             ("worker","primary"),("gateway","replica"),("worker","replica"),("primary","replica")]
    names, rules = [], []
    for left,right in links:
        for a,b in [(left,right),(right,left)]:
            key = a+"_to_"+b
            names.append(f"counter {key} {{ }}")
            rules.append(f"ip saddr {hosts[a]} ip daddr {hosts[b]} counter name {key}")
    hooks = ["chain sg_"+hook+" { type filter hook "+hook+" priority 0; policy accept; jump observe; }"
             for hook in ("input","output","forward")]
    config = ["table bridge lab_stats {", *names, "chain observe {", *rules, "}", *hooks, "}"]
    vm.run("nft","-f","-", text=True, input="\n".join(config)+"\n")


def counters():
    entries=json.loads(vm.capture("nft","-j","list","counters","bridge"))["nftables"]
    return {c["name"]:[c["packets"],c["bytes"]] for x in entries
            if (c:=x.get("counter")) and c["table"]=="lab_stats"}


def delta(before,after):
    return {k:{"packets":v[0]-before[k][0],"bytes":v[1]-before[k][1]}
            for k,v in after.items() if v!=before[k]}
