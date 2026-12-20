"""Sanitized, fully simulated Kubernetes fixtures for the README demo.

Three fictional clusters served from loopback only. Names, images and numbers
are invented; nothing is taken from a real environment.
"""

from datetime import datetime, timedelta, timezone

T0 = "2026-12-01T08:00:00Z"


def _now(offset=0):
    return (datetime.now(timezone.utc) - timedelta(seconds=offset)).strftime("%Y-%m-%dT%H:%M:%SZ")
_uid = [0]


def uid():
    _uid[0] += 1
    return f"00000000-0000-4000-8000-{_uid[0]:012d}"


def meta(name, namespace=None, labels=None, owner=None, **extra):
    m = {"name": name, "uid": uid(), "resourceVersion": "100", "creationTimestamp": T0}
    if namespace:
        m["namespace"] = namespace
    if labels:
        m["labels"] = labels
    if owner:
        kind, oname, ouid = owner
        m["ownerReferences"] = [{"apiVersion": "apps/v1" if kind in ("ReplicaSet", "Deployment") else "kubevirt.io/v1",
                                 "kind": kind, "name": oname, "uid": ouid, "controller": True}]
    m.update(extra)
    return m


def node(name, cpu="16", mem="64Gi", ready="True", gpus=0, role="worker", unschedulable=False):
    cap = {"cpu": cpu, "memory": mem, "pods": "110"}
    if gpus:
        cap["nvidia.com/gpu"] = str(gpus)
    labels = {"kubernetes.io/hostname": name, "kubernetes.io/os": "linux", "kubernetes.io/arch": "amd64",
              f"node-role.kubernetes.io/{role}": ""}
    if gpus:
        labels["nvidia.com/gpu.present"] = "true"
        labels["nvidia.com/gpu.product"] = "NVIDIA-L40S"
    n = {"apiVersion": "v1", "kind": "Node", "metadata": meta(name, labels=labels),
         "spec": {"unschedulable": True} if unschedulable else {},
         "status": {"capacity": cap, "allocatable": dict(cap),
                    "conditions": [{"type": "Ready", "status": ready,
                                    "reason": "KubeletReady" if ready == "True" else "NodeStatusUnknown",
                                    "lastTransitionTime": T0}],
                    "nodeInfo": {"kubeletVersion": "v1.34.2", "osImage": "Ubuntu 24.04 LTS",
                                 "architecture": "amd64", "containerRuntimeVersion": "containerd://2.1.4"}}}
    return n


class Cluster:
    def __init__(self, name):
        self.name = name
        self.store = {}

    def add(self, collection, obj):
        self.store.setdefault(collection, []).append(obj)
        return obj

    def deployment(self, ns, name, replicas, image, node_names, failing=0, gpus=0, cpu="250m", mem="256Mi",
                   pending=0):
        labels = {"app": name}
        d = self.add("/apis/apps/v1/deployments", {
            "apiVersion": "apps/v1", "kind": "Deployment", "metadata": meta(name, ns, labels, generation=3),
            "spec": {"replicas": replicas, "selector": {"matchLabels": labels},
                     "template": {"metadata": {"labels": labels}}},
            "status": {"observedGeneration": 3, "replicas": replicas, "updatedReplicas": replicas,
                       "readyReplicas": replicas - failing - pending, "availableReplicas": replicas - failing - pending,
                       **({"unavailableReplicas": failing + pending} if failing + pending else {})}})
        rs_name = f"{name}-7d9f8c6b5"
        rs = self.add("/apis/apps/v1/replicasets", {
            "apiVersion": "apps/v1", "kind": "ReplicaSet",
            "metadata": meta(rs_name, ns, {**labels, "pod-template-hash": "7d9f8c6b5"},
                             ("Deployment", name, d["metadata"]["uid"])),
            "spec": {"replicas": replicas, "selector": {"matchLabels": labels}},
            "status": {"replicas": replicas, "readyReplicas": replicas - failing - pending,
                       "availableReplicas": replicas - failing - pending}})
        suffixes = ["x7k2p", "m4q9w", "b8n3t", "r2d6v", "h5j1c", "z9w4f"]
        pods = []
        for i in range(replicas):
            bad = i >= replicas - failing - pending
            is_pending = bad and i >= replicas - pending
            res = {"requests": {"cpu": cpu, "memory": mem}, "limits": {"memory": mem}}
            if gpus:
                res["requests"]["nvidia.com/gpu"] = str(gpus)
                res["limits"]["nvidia.com/gpu"] = str(gpus)
            if is_pending:
                state, ready, restarts, phase = {"waiting": {"reason": "ContainerCreating"}}, False, 0, "Pending"
            elif bad:
                state = {"waiting": {"reason": "CrashLoopBackOff",
                                     "message": "back-off 5m0s restarting failed container"}}
                ready, restarts, phase = False, 14, "Running"
            else:
                state, ready, restarts, phase = {"running": {"startedAt": T0}}, True, 0, "Running"
            spec = {"containers": [{"name": name, "image": image, "resources": res}]}
            if not is_pending:
                spec["nodeName"] = node_names[i % len(node_names)]
            status = {"phase": phase, "startTime": T0,
                      "conditions": [{"type": "Ready", "status": "True" if ready else "False"}] +
                      ([{"type": "PodScheduled", "status": "False", "reason": "Unschedulable",
                         "message": "0/3 nodes are available: 3 Insufficient nvidia.com/gpu."}] if is_pending else []),
                      "containerStatuses": [] if is_pending else [
                          {"name": name, "image": image, "ready": ready, "restartCount": restarts, "state": state}]}
            if is_pending:
                status["conditions"] = [c for c in status["conditions"] if c["type"] != "Ready"]
            p = self.add("/api/v1/pods", {
                "apiVersion": "v1", "kind": "Pod",
                "metadata": meta(f"{rs_name}-{suffixes[i]}", ns, {**labels, "pod-template-hash": "7d9f8c6b5"},
                                 ("ReplicaSet", rs_name, rs["metadata"]["uid"])),
                "spec": spec, "status": status})
            pods.append(p)
        return pods

    def service(self, ns, name, selector, pods):
        self.add("/api/v1/services", {
            "apiVersion": "v1", "kind": "Service", "metadata": meta(name, ns),
            "spec": {"type": "ClusterIP", "selector": selector, "ports": [{"port": 80, "targetPort": 8080, "protocol": "TCP"}]}})
        ready = [p for p in pods if p["status"].get("containerStatuses") and p["status"]["containerStatuses"][0]["ready"]]
        self.add("/apis/discovery.k8s.io/v1/endpointslices", {
            "apiVersion": "discovery.k8s.io/v1", "kind": "EndpointSlice", "addressType": "IPv4",
            "metadata": meta(f"{name}-abcde", ns, {"kubernetes.io/service-name": name}),
            "endpoints": [{"addresses": [f"10.244.{i // 200}.{i % 200 + 10}"], "conditions": {"ready": True},
                           "targetRef": {"kind": "Pod", "name": p["metadata"]["name"], "namespace": ns,
                                         "uid": p["metadata"]["uid"]}}
                          for i, p in enumerate(ready)],
            "ports": [{"port": 8080, "protocol": "TCP"}]})

    def namespaces(self, *names):
        for n in names:
            self.add("/api/v1/namespaces", {"apiVersion": "v1", "kind": "Namespace", "metadata": meta(n),
                                            "status": {"phase": "Active"}})

    def node_metrics(self, usage):
        for name, (cpu, mem) in usage.items():
            self.add("/apis/metrics.k8s.io/v1beta1/nodes", {
                "apiVersion": "metrics.k8s.io/v1beta1", "kind": "NodeMetrics",
                "metadata": {"name": name}, "timestamp": _now(5), "window": "20s",
                "usage": {"cpu": cpu, "memory": mem}})


def build():
    clusters = {}

    # prod-eu — Kubernetes workloads with a failing rollout and a lost node.
    c = Cluster("prod-eu")
    workers = ["eu-worker-1", "eu-worker-2", "eu-worker-3"]
    c.add("/api/v1/nodes", node("eu-cp-1", cpu="8", mem="32Gi", role="control-plane"))
    for w in workers:
        c.add("/api/v1/nodes", node(w, ready="Unknown" if w == "eu-worker-3" else "True"))
    c.namespaces("default", "kube-system", "shop", "payments", "observability")
    web = c.deployment("shop", "storefront", 3, "registry.example/shop/storefront:4.2.0", workers[:2])
    c.service("shop", "storefront", {"app": "storefront"}, web)
    cat = c.deployment("shop", "catalog", 2, "registry.example/shop/catalog:2.8.1", workers[:2])
    c.service("shop", "catalog", {"app": "catalog"}, cat)
    pay = c.deployment("payments", "payments-api", 3, "registry.example/pay/api:1.19.0", workers[:2], failing=1)
    c.service("payments", "payments-api", {"app": "payments-api"}, pay)
    led = c.deployment("payments", "ledger", 2, "registry.example/pay/ledger:3.0.4", workers[:2], failing=2)
    c.service("payments", "ledger", {"app": "ledger"}, led)
    obs = c.deployment("observability", "collector", 2, "registry.example/obs/collector:0.112.0", workers[:2])
    c.node_metrics({"eu-cp-1": ("1400m", "9Gi"), "eu-worker-1": ("11200m", "41Gi"), "eu-worker-2": ("7300m", "35Gi")})
    clusters["prod-eu"] = c

    # virt-lab — KubeVirt virtual machines.
    v = Cluster("virt-lab")
    hosts = ["virt-host-1", "virt-host-2"]
    v.add("/api/v1/nodes", node("virt-cp-1", cpu="8", mem="32Gi", role="control-plane"))
    for h in hosts:
        v.add("/api/v1/nodes", node(h, cpu="64", mem="256Gi"))
    v.namespaces("default", "kube-system", "kubevirt", "vms")
    v.add("/apis/kubevirt.io/v1/kubevirts", {
        "apiVersion": "kubevirt.io/v1", "kind": "KubeVirt", "metadata": meta("kubevirt", "kubevirt"),
        "status": {"phase": "Deployed", "observedKubeVirtVersion": "v1.8.1"}})
    vms = [("db-primary", "virt-host-1", "Running", 8, "32Gi"), ("db-replica", "virt-host-2", "Running", 8, "32Gi"),
           ("ci-runner-1", "virt-host-1", "Running", 4, "16Gi"), ("ci-runner-2", "virt-host-2", "Running", 4, "16Gi"),
           ("win-build", "virt-host-2", "Running", 8, "24Gi"), ("legacy-erp", None, "Stopped", 4, "16Gi")]
    for name, host, status, cores, mem in vms:
        vm = v.add("/apis/kubevirt.io/v1/virtualmachines", {
            "apiVersion": "kubevirt.io/v1", "kind": "VirtualMachine", "metadata": meta(name, "vms", {"app": name}),
            "spec": {"runStrategy": "Always",
                     "template": {"spec": {"domain": {"cpu": {"cores": cores},
                                                      "resources": {"requests": {"memory": mem}}}}}},
            "status": {"printableStatus": status, "ready": status == "Running"}})
        if host:
            vmi = v.add("/apis/kubevirt.io/v1/virtualmachineinstances", {
                "apiVersion": "kubevirt.io/v1", "kind": "VirtualMachineInstance",
                "metadata": meta(name, "vms", {"kubevirt.io/nodeName": host},
                                 ("VirtualMachine", name, vm["metadata"]["uid"])),
                "spec": {"domain": {"cpu": {"cores": cores}, "resources": {"requests": {"memory": mem}}}},
                "status": {"phase": "Running", "nodeName": host,
                           "conditions": [{"type": "Ready", "status": "True"}],
                           "guestOSInfo": {"prettyName": "Windows Server 2022" if name == "win-build" else "Ubuntu 24.04 LTS"}}})
            v.add("/api/v1/pods", {
                "apiVersion": "v1", "kind": "Pod",
                "metadata": meta(f"virt-launcher-{name}-q8x2m", "vms",
                                 {"kubevirt.io": "virt-launcher", "vm.kubevirt.io/name": name},
                                 ("VirtualMachineInstance", name, vmi["metadata"]["uid"])),
                "spec": {"nodeName": host, "containers": [{"name": "compute", "image": "quay.io/kubevirt/virt-launcher:v1.8.1",
                                                           "resources": {"requests": {"cpu": f"{cores}", "memory": mem}}}]},
                "status": {"phase": "Running", "conditions": [{"type": "Ready", "status": "True"}],
                           "containerStatuses": [{"name": "compute", "ready": True, "restartCount": 0,
                                                  "state": {"running": {"startedAt": T0}}}]}})
    v.node_metrics({"virt-cp-1": ("900m", "7Gi"), "virt-host-1": ("21000m", "88Gi"), "virt-host-2": ("26500m", "109Gi")})
    clusters["virt-lab"] = v

    # gpu-lab — NVIDIA GPU nodes (experimental view).
    g = Cluster("gpu-lab")
    g.add("/api/v1/nodes", node("gpu-cp-1", cpu="8", mem="32Gi", role="control-plane"))
    g.add("/api/v1/nodes", node("gpu-node-1", cpu="48", mem="384Gi", gpus=4))
    g.add("/api/v1/nodes", node("gpu-node-2", cpu="48", mem="384Gi", gpus=2))
    g.namespaces("default", "kube-system", "ml-training", "inference")
    g.deployment("ml-training", "llm-finetune", 1, "registry.example/ml/finetune:0.9.3", ["gpu-node-1"], gpus=2,
                 cpu="8", mem="64Gi")
    g.deployment("inference", "chat-inference", 2, "registry.example/ml/serve:1.4.0", ["gpu-node-1"], gpus=1,
                 cpu="4", mem="24Gi")
    g.deployment("inference", "embeddings", 1, "registry.example/ml/embed:2.1.0", ["gpu-node-2"], gpus=1,
                 cpu="2", mem="16Gi")
    g.deployment("ml-training", "batch-eval", 1, "registry.example/ml/eval:0.4.0", ["gpu-node-2"], gpus=2,
                 cpu="4", mem="32Gi", pending=1)
    g.node_metrics({"gpu-cp-1": ("700m", "6Gi"), "gpu-node-1": ("22000m", "190Gi"), "gpu-node-2": ("6000m", "70Gi")})
    clusters["gpu-lab"] = g
    return clusters


if __name__ == "__main__":
    import json
    import sys
    with open(sys.argv[1], "w", encoding="utf-8") as out:
        json.dump({name: c.store for name, c in build().items()}, out)
