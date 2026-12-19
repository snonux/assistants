#!/usr/bin/env python3
"""Render a Kubernetes Localhost seccomp profile for the browser pod.

Base: the container runtimes' default profile (containers-common
seccomp.json, the same lineage as containerd's RuntimeDefault) rendered for
a container WITHOUT capabilities. Added: what Chromium's namespace sandbox
needs and the default refuses without CAP_SYS_ADMIN / CAP_SYS_CHROOT.
usage: mkseccomp.py base.json extra,syscalls > profile.json
"""
import json, sys
base = json.load(open(sys.argv[1]))
extra = [s for s in sys.argv[2].split(",") if s]
out = {"defaultAction": base["defaultAction"], "defaultErrnoRet": base.get("defaultErrnoRet", 1),
       "architectures": ["SCMP_ARCH_X86_64", "SCMP_ARCH_X86", "SCMP_ARCH_X32"], "syscalls": []}
for rule in base["syscalls"]:
    inc, exc = rule.get("includes", {}), rule.get("excludes", {})
    if inc.get("caps"):            # needs a capability: the pod has none
        continue
    if inc.get("arches") and "amd64" not in inc["arches"]:
        continue
    names = [n for n in rule["names"] if n not in extra]
    if not names:
        continue
    r = {"names": names, "action": rule["action"]}
    if rule.get("args"): r["args"] = rule["args"]
    if "errnoRet" in rule: r["errnoRet"] = rule["errnoRet"]
    out["syscalls"].append(r)
if extra:
    out["syscalls"].append({"names": extra, "action": "SCMP_ACT_ALLOW"})
json.dump(out, sys.stdout, indent=1)
