#!/usr/bin/env python3
"""Exercise the built terminal UI against an isolated HTTPS fixture."""
import argparse
import errno
from datetime import datetime, timedelta, timezone
import fcntl
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import pty
import select
import signal
import socket
import ssl
import struct
from urllib.parse import parse_qs, urlparse
import subprocess
import tempfile
import termios
import threading
import time

from PIL import Image, ImageDraw, ImageFont
import pyte


class CaptureScreen(pyte.Screen):
    # The renderer uses these ECMA-48 sequences for compact screen diffs.
    def draw(self, data):
        if data:
            self.last_printed = data[-1]
        super().draw(data)

    def repeat(self, count=1):
        self.draw(getattr(self, "last_printed", " ") * (count or 1))

    def forward_tab(self, count=1):
        for _ in range(count or 1):
            self.tab()

    def backward_tab(self, count=1):
        for _ in range(count or 1):
            self.cursor.x = max((x for x in self.tabstops if x < self.cursor.x), default=0)

    def scroll_up(self, count=1):
        self.scroll_region(count, down=False)

    def scroll_down(self, count=1):
        self.scroll_region(count, down=True)

    def scroll_region(self, count, down):
        top, bottom = self.margins or (0, self.lines - 1)
        old_row = self.cursor.y
        self.cursor.y = top if down else bottom
        step = self.reverse_index if down else self.index
        for _ in range(min(count or 1, bottom - top + 1)):
            step()
        self.cursor.y = old_row


class CaptureStream(pyte.ByteStream):
    csi = {**pyte.ByteStream.csi, "b": "repeat", "I": "forward_tab", "Z": "backward_tab", "S": "scroll_up", "T": "scroll_down"}
    events = pyte.ByteStream.events | {"repeat", "forward_tab", "backward_tab", "scroll_up", "scroll_down"}


class Terminal:
    def __init__(self, binary, args, home, width, height, monochrome=False, light=False, kubeconfigs=()):
        self.light = light
        self.screen = CaptureScreen(width, height)
        self.stream = CaptureStream(self.screen)
        self.master, slave = pty.openpty()
        fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", height, width, 0, 0))
        env = {
            "PATH": os.defpath, "HOME": str(home), "TERM": "xterm-256color",
            "COLORTERM": "truecolor", "LANG": "en_US.UTF-8",
        }
        if monochrome:
            env["NO_COLOR"] = "1"
        if kubeconfigs:
            env["KUBECONFIG"] = os.pathsep.join(map(str, kubeconfigs))
        try:
            self.process = subprocess.Popen(
                [str(binary), *args], stdin=slave, stdout=slave, stderr=slave,
                env=env, cwd=home, start_new_session=True,
            )
        finally:
            os.close(slave)

    def send(self, keys):
        os.write(self.master, keys)

    def text(self):
        return "\n".join(line.rstrip() for line in self.screen.display)

    def receive(self, timeout):
        ready, _, _ = select.select([self.master], [], [], timeout)
        if not ready:
            return False
        try:
            data = os.read(self.master, 65536)
        except OSError as err:
            if err.errno != errno.EIO:
                raise
            data = b""
        if not data:
            return False
        if self.light and (b"\x1b]11;?\x1b\\" in data or b"\x1b]11;?\x07" in data):
            self.send(b"\x1b]11;rgb:ffff/ffff/ffff\x1b\\")
        self.stream.feed(data)
        return True

    def wait(self, *expected):
        deadline = time.monotonic() + 6
        while time.monotonic() < deadline:
            if all(word in self.text() for word in expected):
                return
            self.receive(0.1)
        raise AssertionError(f"Expected {expected!r} in the terminal:\n{self.text()}")

    def close(self):
        try:
            if self.process.poll() is None:
                self.send(b"q")
                self.process.wait(timeout=2)
        except (OSError, subprocess.TimeoutExpired):
            pass
        finally:
            try:
                os.killpg(self.process.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            self.process.wait(timeout=2)
            os.close(self.master)

    def capture(self, output, label, font_path):
        deadline = time.monotonic() + 0.4
        while time.monotonic() < deadline and self.receive(0.10):
            pass
        font = ImageFont.truetype(str(font_path), 16)
        cell_width, cell_height, inset = round(font.getlength("M")), 22, 18
        basic = {
            "black": "#101419", "red": "#fb7185", "green": "#5eead4", "brown": "#eab308",
            "yellow": "#fde047", "blue": "#8bb4ff", "magenta": "#d8b4fe", "cyan": "#5eead4",
            "white": "#e2e8f0", "brightblack": "#94a3b8", "brightwhite": "#f8fafc",
        }

        def color(value, default):
            if value == "default":
                return default
            if len(value) == 6 and all(char in "0123456789abcdefABCDEF" for char in value):
                return "#" + value
            return basic.get(value, default)

        background, foreground = ("#f8fafc", "#101419") if self.light else ("#0d1117", "#e2e8f0")
        image = Image.new("RGB", (2 * inset + cell_width * self.screen.columns,
                                  2 * inset + cell_height * self.screen.lines), background)
        draw = ImageDraw.Draw(image)
        for row in range(self.screen.lines):
            for col in range(self.screen.columns):
                char = self.screen.buffer[row][col]
                fg, bg = color(char.fg, foreground), color(char.bg, background)
                if char.reverse:
                    fg, bg = bg, fg
                x, y = inset + col * cell_width, inset + row * cell_height
                if bg != background:
                    draw.rectangle((x, y, x + cell_width - 1, y + cell_height - 1), fill=bg)
                if char.data.strip():
                    draw.text((x, y), char.data, font=font, fill=fg)
        image.save(output / (label + ".png"))
        (output / (label + ".txt")).write_text(self.text() + "\n", encoding="utf-8")


def crd():
    return {"metadata": {"uid": "crd-one", "name": "widgets.fleet.example.test"},
            "spec": {"group": "fleet.example.test", "scope": "Namespaced",
                     "names": {"kind": "Widget", "plural": "widgets"},
                     "versions": [{"name": "v1", "served": True}, {"name": "v2", "served": True}]}}


def widget():
    return {"metadata": {"uid": "widget-one", "name": "demo", "namespace": "ops"},
            "spec": {"private": "fixture-payload-omitted"}}


def listing(kind, items, version="v1"):
    return {"kind": kind + "List", "apiVersion": version, "items": items}


def pod_object(name, phase, request, limit, started, namespace="ops"):
    bounds = {"requests": {"cpu": request, "memory": "512Mi"}, "limits": {"memory": "1Gi"}}
    if limit is not None:
        bounds["limits"]["cpu"] = limit
    running = phase == "Running"
    state = {"running": {"startedAt": started}} if running else {"waiting": {"reason": "Fixture"}}
    return {"metadata": {"uid": "pod-" + name, "name": name, "namespace": namespace,
                         "creationTimestamp": started},
            "spec": {"nodeName": "node-one", "containers": [{"name": name, "resources": bounds}]},
            "status": {"phase": phase, "containerStatuses": [
                {"name": name, "ready": running, "restartCount": 2 if name == "worker" else 0,
                 "state": state}],
                "conditions": [{"type": "Ready", "status": "True" if running else "False"}]}}


def pod_metric(name, cpu, memory, sampled):
    return {"metadata": {"name": name, "namespace": "ops"}, "timestamp": sampled, "window": "15s",
            "containers": [{"name": name, "usage": {"cpu": cpu, "memory": memory}}]}


def deployment(namespace, name):
    return {"metadata": {"uid": f"deployment-{namespace}-{name}", "name": name,
                         "namespace": namespace, "generation": 2},
            "spec": {"replicas": 2}, "status": {"observedGeneration": 2, "availableReplicas": 2}}


class Version(BaseHTTPRequestHandler):
    def do_GET(self):
        target, _, route = self.path.lstrip("/").partition("/")
        account = self.headers.get("Authorization") == "Bearer fixture-" + target
        self.server.requests.append((self.command, self.path, account))
        if not account:
            self.send_error(401)
            return
        if target == "offline" and route == "version":
            self.close_connection = True
            self.connection.shutdown(socket.SHUT_RDWR)
            return
        if target == "slow" and route == "version":
            self.server.slow_started.set()
            time.sleep(5.15)
        started = self.server.started
        pod = pod_object("worker", "Running", "500m", "1", started)
        pod["spec"]["containers"][0]["ports"] = [{"name": "http", "containerPort": 8080, "protocol": "TCP"}]
        pod["status"]["containerStatuses"][0]["lastState"] = {
            "terminated": {"reason": "OOMKilled", "exitCode": 137, "finishedAt": started},
        }
        ops_pods = [pod, pod_object("redis", "Running", "100m", "500m", started),
                    pod_object("nginx", "Running", "100m", None, started),
                    pod_object("queue-indexer-long-running-canary-74c9f8c56d-9rdvt", "Running", "100m", "500m", started),
                    pod_object("stale-worker", "Running", "100m", "500m", started),
                    pod_object("bootstrap-pending", "Pending", "100m", "500m", started),
                    pod_object("cleanup-failed", "Failed", "100m", "500m", started)]
        system_pods = [pod_object("coredns-689b67fb74-2xsm7", "Running", "100m", "500m", started, "kube-system")]
        partial = pod_object("partial-api", "Running", "100m", "500m", started)
        sidecar = pod_object("mesh-sidecar", "Running", "100m", "500m", started)
        partial["spec"]["containers"].extend(sidecar["spec"]["containers"])
        partial["status"]["containerStatuses"].extend(sidecar["status"]["containerStatuses"])
        ops_pods.append(partial)
        node = {"metadata": {"uid": "node-one", "name": "node-one", "creationTimestamp": self.server.older,
                             "labels": {"node-role.kubernetes.io/compute": ""}},
                "status": {"conditions": [
                    {"type": "Ready", "status": "False" if target == "degraded" else "True", "reason": "KubeletReady"},
                    {"type": "MemoryPressure", "status": "False", "reason": "KubeletHasSufficientMemory"}],
                    "allocatable": {"cpu": "2", "memory": "8Gi", "pods": "110", "nvidia.com/gpu": "2"},
                    "capacity": {"cpu": "3", "memory": "10Gi", "pods": "120", "nvidia.com/gpu": "4"},
                    "nodeInfo": {"kubeletVersion": "v1.37.4+fixture"}}}
        service = {"metadata": {"uid": "dns-service", "name": "kube-dns", "namespace": "kube-system",
                                "creationTimestamp": self.server.older},
                   "spec": {"type": "ClusterIP", "clusterIP": "10.96.0.10", "externalIPs": ["198.51.100.10"],
                            "ports": [{"port": 53, "protocol": "UDP"}]}}
        if route == "version":
            data = {"gitVersion": "v1.37.4+fixture"}
        elif route == "api/v1/nodes?limit=250":
            data = listing("Node", [node])
        elif route == "api/v1/nodes/node-one":
            data = {"kind": "Node", "apiVersion": "v1", **node}
        elif route == "api/v1/namespaces?limit=250":
            if target == "restricted":
                self.send_error(403)
                return
            data = listing("Namespace", [{"metadata": {"uid": "ns-" + name, "name": name},
                                          "status": {"phase": "Active"}}
                                         for name in (("empty-home", "cert-manager") if target == "scope"
                                                      else ("ops", "kube-system", "analytics"))])
        elif route == "api/v1/namespaces/empty-home/pods?limit=250":
            data = listing("Pod", [])
        elif route == "api/v1/namespaces/cert-manager":
            data = {"kind": "Namespace", "apiVersion": "v1",
                    "metadata": {"uid": "ns-cert-manager", "name": "cert-manager"},
                    "status": {"phase": "Active"}}
        elif route == "api/v1/namespaces/cert-manager/pods?limit=250":
            data = listing("Pod", [pod_object("cert-manager-controller", "Running", "100m", "500m", started,
                                            "cert-manager")])
        elif route == "apis/apps/v1/deployments?limit=250":
            if target == "partial":
                self.send_error(403)
                return
            ns = "cert-manager" if target == "scope" else "ops"
            names = ("cert-manager", "cainjector", "webhook") if target == "scope" else ("worker",)
            data = listing("Deployment", [deployment(ns, name) for name in names], "apps/v1")
        elif route in ("apis/apps/v1/namespaces/ops/deployments?limit=250",
                       "apis/apps/v1/namespaces/kube-system/deployments?limit=250",
                       "apis/apps/v1/namespaces/empty-home/deployments?limit=250",
                       "apis/apps/v1/namespaces/cert-manager/deployments?limit=250"):
            ns = route.split("/")[4]
            names = {
                "ops": ("worker",),
                "kube-system": ("coredns",),
                "empty-home": (),
                "cert-manager": ("cert-manager", "cainjector", "webhook"),
            }[ns]
            data = listing("Deployment", [deployment(ns, name) for name in names], "apps/v1")
        elif route == "api/v1/namespaces/ops/pods?limit=250":
            data = listing("Pod", ops_pods)
        elif route == "api/v1/namespaces/kube-system/pods?limit=250":
            data = listing("Pod", system_pods)
        elif route == "api/v1/namespaces/kube-system/services?limit=250":
            data = listing("Service", [service])
        elif route == "api/v1/namespaces/kube-system/services/kube-dns":
            data = {"kind": "Service", "apiVersion": "v1", **service}
        elif route == "apis/discovery.k8s.io/v1/namespaces/kube-system/endpointslices?limit=250":
            def endpoint_slice(name, endpoints):
                return {"metadata": {"uid": "slice-" + name, "name": name, "namespace": "kube-system",
                                     "labels": {"kubernetes.io/service-name": "kube-dns"},
                                     "ownerReferences": [{"kind": "Service", "uid": "dns-service"}]},
                        "addressType": "IPv4", "endpoints": endpoints}

            backend = {"targetRef": {"uid": "dns-1"}, "addresses": ["192.0.2.1"]}
            data = listing("EndpointSlice", [
                endpoint_slice("dns-v4", [backend, {"targetRef": {"uid": "dns-2"}, "addresses": ["192.0.2.2"],
                                                    "conditions": {"ready": False}}]),
                endpoint_slice("dns-dupe", [backend]),
            ], "discovery.k8s.io/v1")
        elif route == "api/v1/pods?fieldSelector=spec.nodeName%3Dnode-one&limit=250":
            data = listing("Pod", ops_pods + system_pods)
        elif route == "api/v1/namespaces/kube-system/pods?fieldSelector=spec.nodeName%3Dnode-one&limit=250":
            data = listing("Pod", system_pods)
        elif route.startswith("apis/networking.k8s.io/v1/namespaces/kube-system/ingresses"):
            ingress = {"metadata": {"uid": "ingress-one", "name": "internal-console", "namespace": "kube-system"},
                       "spec": {"ingressClassName": "internal", "rules": [{"host": "console.fixture.invalid"}]}}
            if route.endswith("?limit=250"):
                data = listing("Ingress", [ingress], "networking.k8s.io/v1")
            elif route.endswith("/internal-console"):
                data = {"kind": "Ingress", "apiVersion": "networking.k8s.io/v1", **ingress}
            else:
                self.send_error(404)
                return
        elif route.startswith("api/v1/namespaces/ops/pods/worker/log?"):
            if self.headers.get("Accept") != "application/json, */*":
                self.send_error(406)
                return
            options = parse_qs(urlparse(self.path).query)
            if options.get("container") != ["worker"] or options.get("tailLines") != ["42"]:
                self.send_error(400)
                return
            prior = options.get("previous") == ["true"]
            stamp = (self.server.sampled + " ") if options.get("timestamps") == ["true"] else ""
            self.send_response(200)
            self.send_header("Content-Type", "text/plain")
            self.end_headers()
            line = "prior container stopped" if prior else "worker received request"
            self.wfile.write((stamp + "\x1b]0;fixture-title-injection\a" + line + "\n").encode())
            self.wfile.flush()
            if options.get("follow") == ["true"] and not prior:
                try:
                    for _ in range(7):
                        time.sleep(0.3)
                        self.wfile.write((stamp + "worker dispatched job\n").encode())
                except (BrokenPipeError, ConnectionResetError, ssl.SSLError):
                    pass
            return
        elif route.startswith(("api/v1/namespaces/ops/events?", "api/v1/events?")):
            options = parse_qs(urlparse(self.path).query)
            warning = {
                "metadata": {"namespace": "ops", "uid": "event-warning"},
                "involvedObject": {"kind": "Pod", "name": "worker", "namespace": "ops", "uid": "pod-worker"},
                "type": "Warning", "reason": "FailedScheduling", "count": 3,
                "message": "\x1b]0;fixture-title-injection\aFixture reported insufficient memory",
                "source": {"component": "default-scheduler"},
                "firstTimestamp": started, "lastTimestamp": self.server.sampled,
            }
            normal = dict(warning, reason="Scheduled", type="Normal", count=1, message="Fixture assigned worker")
            unrelated = dict(normal, involvedObject={"kind": "Pod", "name": "old-worker", "uid": "pod-old-worker"})
            events = [warning, normal, unrelated]
            if route.startswith("api/v1/events?"):
                events.append(dict(normal, metadata={"namespace": "kube-system"}, reason="ClusterFixture"))
            if options.get("fieldSelector") not in (None, ["involvedObject.uid=pod-worker"]):
                self.send_error(400)
                return
            data = listing("Event", events)
        elif route == "api/v1/namespaces/ops/pods/worker":
            data = {"kind": "Pod", "apiVersion": "v1", **pod}
        elif route == "apis/metrics.k8s.io/v1beta1/nodes?limit=250":
            data = {"kind": "NodeMetricsList", "apiVersion": "metrics.k8s.io/v1beta1", "items": [
                {"metadata": {"name": "node-one"}, "timestamp": self.server.sampled,
                 "window": "15s", "usage": {"cpu": "500m", "memory": "4Gi"}}]}
        elif route == "apis/metrics.k8s.io/v1beta1/namespaces/ops/pods?limit=250":
            data = {"kind": "PodMetricsList", "apiVersion": "metrics.k8s.io/v1beta1", "items": [
                pod_metric("worker", "980m", "950Mi", self.server.sampled),
                pod_metric("redis", "25m", "120Mi", self.server.sampled),
                pod_metric("nginx", "10m", "64Mi", self.server.sampled),
                pod_metric("stale-worker", "75m", "64Mi", self.server.stale),
                pod_metric("partial-api", "70m", "100Mi", self.server.sampled),
            ]}
        elif route == "apis/metrics.k8s.io/v1beta1/namespaces/ops/pods/worker":
            data = {"kind": "PodMetrics", "apiVersion": "metrics.k8s.io/v1beta1",
                    **pod_metric("worker", "980m", "950Mi", self.server.sampled)}
        elif route == "api/v1/pods?limit=250":
            if target == "restricted":
                self.send_error(403)
                return
            data = listing("Pod", ops_pods + system_pods)
        elif route == "apis/apiextensions.k8s.io/v1/customresourcedefinitions?limit=250":
            data = {"kind": "CustomResourceDefinitionList", "apiVersion": "apiextensions.k8s.io/v1",
                    "items": [crd()]}
        elif route == "apis/apiextensions.k8s.io/v1/customresourcedefinitions/widgets.fleet.example.test":
            data = {"kind": "CustomResourceDefinition", "apiVersion": "apiextensions.k8s.io/v1", **crd()}
        elif route == "apis/fleet.example.test/v1/namespaces/ops/widgets?limit=250":
            data = {"kind": "WidgetList", "apiVersion": "fleet.example.test/v1", "items": [widget()]}
        elif route == "apis/fleet.example.test/v1/namespaces/ops/widgets/demo":
            data = {"kind": "Widget", "apiVersion": "fleet.example.test/v1", **widget()}
        else:
            self.send_error(404)
            return
        body = json.dumps(data).encode()
        try:
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
        except (BrokenPipeError, ConnectionResetError, ssl.SSLError):
            if target != "slow":
                raise

    def reject_method(self):
        self.server.requests.append((self.command, self.path, False))
        self.send_error(405)

    do_POST = do_PUT = do_PATCH = do_DELETE = do_CONNECT = do_HEAD = do_OPTIONS = reject_method

    def log_message(self, *_):
        pass


def source(home, filename, endpoint, credential, context, cluster=None, namespace="ops"):
    file = home / filename
    cluster = cluster or filename.removesuffix(".yaml")
    file.write_text(f"""apiVersion: v1
kind: Config
clusters:
- name: {cluster}
  cluster:
    server: {endpoint}
    certificate-authority: fixture.crt
users:
- name: viewer
  user:
{credential}
contexts:
- name: {context}
  context: {{cluster: {cluster}, user: viewer, namespace: {namespace}}}
current-context: {context}
""", encoding="utf-8")
    file.chmod(0o600)
    return file


def inventory(home):
    return {str(p.relative_to(home)): (p.stat().st_mode, hashlib.sha256(p.read_bytes()).hexdigest())
            for p in home.rglob("*") if p.is_file()}


def capture(args, home, api):
    origin = f"https://127.0.0.1:{api.server_port}"
    lab = source(home, "ok-infra.yaml", origin + "/lab", "    token: fixture-lab", "default", cluster="default")
    degraded = source(home, "degraded.yaml", origin + "/degraded", "    token: fixture-degraded", "default")
    default_dir = home / ".kube"
    default_dir.mkdir()
    (default_dir / "fixture.crt").write_bytes((home / "fixture.crt").read_bytes())
    source(default_dir, "config", origin + "/lab", "    token: fixture-lab", "lab-context", cluster="default-lab")
    restricted = source(home, "restricted.yaml", origin + "/restricted", "    token: fixture-restricted", "restricted-context")
    partial = source(home, "partial.yaml", origin + "/partial", "    token: fixture-partial", "partial-context")
    offline = source(home, "offline.yaml", origin + "/offline", "    token: fixture-offline", "offline-context")
    scoped = source(home, "scope.yaml", origin + "/scope", "    token: fixture-scope", "scope-context",
                    namespace="empty-home")
    before = inventory(home)
    capture_signet(args, home, api, lab)
    esc, down, up = b"\x1b", b"\x1b[B", b"\x1b[A"
    terminal = Terminal(args.binary, [], home, 152, 40, kubeconfigs=(lab, degraded))

    def go(t, alias):
        t.send(b":" + alias.encode() + b"\r")

    try:
        terminal.wait("Resource explorer", "Target  ok-infra", "ns ops", "%C/R", "%C/L", "%M/R", "%M/L",
                      "196%!!", "93%!!", "Pending", "Failed", "~75%", "N/A", "partial-api")
        terminal.capture(args.output, "01-active-context-pods", args.font)
        assert all(path.startswith("/lab/") for _, path, _ in api.requests), api.requests
        terminal.send(b"o")
        terminal.wait("Fleet overview", "0.5 / 2 cores allocatable", "4.0 GiB / 8.0 GiB allocatable", "Not connected")
        terminal.capture(args.output, "02-fleet-overview", args.font)

        go(terminal, "po")
        terminal.wait("Resource explorer", "%C/R", "196%")
        terminal.send(b"s")
        terminal.wait("Sort column", "CPU/request", "d Toggles direction")
        terminal.send(b"d" + down * 8 + b"\r")
        terminal.wait("Sort CPU/request DESC", "%C/R ↓", "196%", "redis", "nginx")
        text = terminal.text()
        assert text.index("worker") < text.index("redis") < text.index("nginx"), text
        terminal.capture(args.output, "03-sort-utilization", args.font)
        terminal.send(b"p")
        terminal.wait("Quick filter", "CPU over request")
        terminal.send(down + b"\r")
        terminal.wait("Quick  CPU over request", "worker")
        assert "redis" not in terminal.text()
        terminal.capture(args.output, "04-quick-filter", args.font)
        terminal.send(b"m")
        terminal.wait("C REQ", "M LIMIT", "500m", "950Mi")
        terminal.send(b"\r")
        terminal.wait("DETAILS  ·  worker", "CONTAINER  ·  worker", "196%!!", "93%!!", "MEM limit")
        terminal.capture(args.output, "05-container-utilization", args.font)
        terminal.send(esc)
        terminal.wait("PODS", "Sort CPU/request DESC")

        go(terminal, "ns")
        terminal.wait("Namespace selector", "All Namespaces", "kube-system", "analytics")
        terminal.capture(args.output, "06-namespace-selector", args.font)
        terminal.send(b"system")
        terminal.wait("Find  system", "kube-system")
        assert "analytics" not in terminal.text()
        terminal.send(b"\r")
        # Clear the Pods quick filter before checking the new namespace inventory.
        terminal.wait("Resource explorer", "ns kube-system", "No objects match")
        terminal.send(b"p")
        terminal.wait("Quick filter", "Clear quick filter")
        terminal.send(up + b"\r")
        terminal.wait("coredns-689b67fb74-2xsm7", "API route unavailable")

        go(terminal, "svc")
        terminal.wait("Services", "ns kube-system", "kube-dns", "TYPE", "READY EP", "1/2", "180d")
        terminal.capture(args.output, "15-services-readiness", args.font)
        terminal.send(b"\r")
        terminal.wait("DETAILS  ·  kube-dns", "Ready endpoints  1/2", "Cluster IP", "198.51.100.10")
        terminal.capture(args.output, "16-service-details", args.font)
        go(terminal, "deploy")
        terminal.wait("Deployments", "ns kube-system", "coredns")
        go(terminal, "no")
        terminal.wait("Nodes", "cluster-wide", "node-one", "compute", "8/110", "0.5/2")
        terminal.capture(args.output, "17-nodes-table", args.font)
        terminal.send(b"m")
        terminal.wait("Workload budgets", "1.3", "4.5", "nvidia.com/gpu 2/4")
        terminal.capture(args.output, "18-node-workload-preset", args.font)
        terminal.send(b"\r")
        terminal.wait("NODE UTILIZATION", "0.5 / 2 cores allocatable", "1.3 cores", "KubeletHasSufficientMemory",
                      "nvidia.com/gpu  2 allocatable", "p Pods on node")
        terminal.capture(args.output, "19-node-details", args.font)
        terminal.send(b"p")
        terminal.wait("Scheduled on  node-one", "ns kube-system", "coredns-689b67fb74-2xsm7")
        terminal.capture(args.output, "20-pods-on-node", args.font)
        go(terminal, "ing")
        terminal.wait("Ingresses", "ns kube-system", "internal-console")
        terminal.send(b"\r")
        terminal.wait("DETAILS  ·  internal-console", "console.fixture.invalid")
        terminal.send(b"f")
        terminal.wait("Resource explorer", "ns kube-system", "Ingresses")
        terminal.capture(args.output, "07-ingress-fullscreen", args.font)

        go(terminal, "crd")
        terminal.wait("CRDs", "cluster-wide", "widgets.fleet.example.test")
        go(terminal, "ns")
        terminal.wait("Namespace selector", "All Namespaces", "kube-system")
        terminal.send(b"all")
        terminal.wait("Find  all", "All Namespaces")
        terminal.send(b"\r")
        terminal.wait("all namespaces", "coredns-689b67fb74-2xsm7")
        terminal.capture(args.output, "08-all-namespaces", args.font)

        terminal.send(b"c")
        terminal.wait("Context explorer", "CURRENT", "Not connected", "Same context name", "Enter Connect")
        terminal.capture(args.output, "09-duplicate-contexts", args.font)
        assert all(path.startswith("/lab/") for _, path, _ in api.requests), api.requests
        switch_at = len(api.requests)
        terminal.send(up + b"\r")
        terminal.wait("Target health", "Target  degraded", "API responded", "Nodes  ·  0/1 ready", "Degraded")
        terminal.capture(args.output, "10-degraded-target", args.font)
    finally:
        terminal.close()

    switch_requests = list(api.requests)
    assert any(path == "/degraded/version" for _, path, _ in switch_requests[switch_at:]), switch_requests
    required_requests = (
        "/lab/api/v1/namespaces?limit=250",
        "/lab/api/v1/pods?limit=250",
        "/lab/api/v1/namespaces/kube-system/services?limit=250",
        "/lab/apis/discovery.k8s.io/v1/namespaces/kube-system/endpointslices?limit=250",
        "/lab/api/v1/pods?fieldSelector=spec.nodeName%3Dnode-one&limit=250",
        "/lab/api/v1/namespaces/kube-system/pods?fieldSelector=spec.nodeName%3Dnode-one&limit=250",
        "/lab/apis/apps/v1/namespaces/kube-system/deployments?limit=250",
        "/lab/apis/networking.k8s.io/v1/namespaces/kube-system/ingresses/internal-console",
        "/lab/apis/apiextensions.k8s.io/v1/customresourcedefinitions?limit=250",
        "/lab/apis/metrics.k8s.io/v1beta1/namespaces/ops/pods/worker",
    )
    assert all(path in {req[1] for req in switch_requests} for path in required_requests), switch_requests

    cases = (
        ("default-home", [], (), ("Target  default-lab", "196%!!"), 6),
        ("flag-overrides-environment", ["--kubeconfig", str(lab)], (degraded,), ("Target  ok-infra", "196%!!"), 6),
        ("directory-only", ["--directory", str(default_dir)], (degraded,), ("No current context declared", "Not connected"), 0),
    )
    source_checks = {}
    for label, flags, env, expected, count in cases:
        api.requests.clear()
        terminal = Terminal(args.binary, flags, home, 128, 40, kubeconfigs=env)
        try:
            terminal.wait(*expected)
            if count:
                terminal.send(b"o")
                terminal.wait("Fleet overview", "0.5 / 2 cores allocatable")
        finally:
            terminal.close()
        assert len(api.requests) == count and all(path.startswith("/lab/") for _, path, _ in api.requests), api.requests
        source_checks[label] = list(api.requests)

    api.requests.clear()
    terminal = Terminal(args.binary, ["--kubeconfig", str(restricted)], home, 60, 22, monochrome=True)
    try:
        terminal.wait("Resource explorer", "ns ops", "%C/R", "%M/L", "196%!!")
        terminal.capture(args.output, "11-narrow-monochrome-pods", args.font)
        go(terminal, "ns")
        terminal.wait("Namespace selector", "Forbidden", "All Namespaces")
        terminal.send(b"kube-system")
        terminal.wait("Use namespace kube-system")
        terminal.send(b"\r")
        terminal.wait("ns kube-system", "coredns")
        terminal.capture(args.output, "12-namespace-rbac-fallback", args.font)
        go(terminal, "ns")
        terminal.wait("Namespace selector", "Forbidden", "All Namespaces")
        terminal.send(b"\r")
        terminal.wait("all namespaces", "Forbidden")
    finally:
        terminal.close()
    source_checks["rbac-restricted"] = list(api.requests)

    api.requests.clear()
    terminal = Terminal(args.binary, [], home, 80, 24, light=True, kubeconfigs=(lab, degraded))
    try:
        terminal.wait("Resource explorer", "%C/R", "%M/L", "196%!!", "▶ PODS")
        terminal.send(b"\t")
        terminal.wait("▶ FLEET", "196%!!")
        terminal.capture(args.output, "13-sidebar-focus-light", args.font)
        terminal.send(b"f")
        terminal.wait("▶ PODS", "Resource explorer", "ns ops", "%M/L")
        assert "▶ FLEET" not in terminal.text()
        terminal.capture(args.output, "14-pods-fullscreen-light", args.font)
    finally:
        terminal.close()
    source_checks["sidebar-and-fullscreen"] = list(api.requests)

    for target, path, reason in [
        ("partial", partial, "Deployments forbidden"),
        ("offline", offline, "HTTPS endpoint could not be reached"),
    ]:
        api.requests.clear()
        terminal = Terminal(args.binary, ["--ascii", "--kubeconfig", str(path)], home, 94, 29, monochrome=True)
        try:
            terminal.wait("Resource explorer", "%C/R", "196%!!")
            terminal.send(b"o")
            terminal.wait("Fleet overview", "1 monitored")
            terminal.send(b"\r")
            terminal.wait("Target health", reason)
            if target == "partial":
                assert "? partial RBAC" in terminal.text()
            assert all(p.startswith("/"+target+"/") for _, p, _ in api.requests), api.requests
            terminal.capture(args.output, f"{21 if target == 'partial' else 22}-{target}-reason", args.font)
            if target == "partial":
                terminal.send(b"o")
                terminal.wait("Fleet overview", "CPU  [#", "0.5 / 2 cores allocatable")
                assert "█" not in terminal.text()
                terminal.capture(args.output, "23-ascii-fleet-bars", args.font)
        finally:
            terminal.close()
        source_checks[target] = list(api.requests)

    def highlight_namespace(t, name):
        go(t, "browse namespaces")
        t.wait("cluster-wide · Namespaces", name, "x Pods in namespace")
        t.send(b"/" + name.encode())
        t.wait("1/2", "Enter Apply filter")
        t.send(b"\r")
        t.wait("Filter " + name, "x Pods in namespace")

    api.requests.clear()
    terminal = Terminal(args.binary, ["--kubeconfig", str(scoped)], home, 128, 40)
    try:
        terminal.wait("Resource explorer", "ns empty-home", "Empty")
        highlight_namespace(terminal, "cert-manager")
        terminal.send(b"\r")
        terminal.wait("DETAILS  ·  cert-manager", "x Pods in namespace")
        terminal.send(b"x")
        terminal.wait("ns cert-manager · Pods", "1/1  ·  Sort Name", "Running")
        terminal.capture(args.output, "46-pods-from-namespace-details", args.font)
        highlight_namespace(terminal, "empty-home")
        terminal.send(b"x")
        terminal.wait("ns empty-home · Pods", "Empty")
        go(terminal, "deploy")
        terminal.wait("Deployments", "ns empty-home", "Empty")
        terminal.send(b"o")
        terminal.wait("Fleet overview", "3/3", "Healthy", "Complete")
        terminal.capture(args.output, "24-health-from-empty-namespace", args.font)
        go(terminal, "deploy")
        terminal.wait("Deployments", "ns empty-home", "Empty")
        go(terminal, "ns")
        terminal.wait("Namespace selector", "2 discovered", "cert-manager")
        terminal.send(b"cert")
        terminal.wait("Find  cert", "cert-manager")
        terminal.send(b"\r")
        terminal.wait("Resource explorer", "ns cert-manager", "cainjector", "webhook", "Available")
        terminal.capture(args.output, "25-cert-manager-explorer", args.font)
        terminal.send(b"o")
        terminal.wait("Fleet overview", "3/3", "Healthy", "Complete")
        terminal.send(b"r")
        deadline = time.monotonic() + 6
        while sum(path == "/scope/apis/apps/v1/deployments?limit=250" for _, path, _ in api.requests) < 2:
            assert time.monotonic() < deadline, api.requests
            terminal.receive(0.1)
        terminal.wait("Fleet overview", "3/3", "Healthy", "Complete")
        terminal.send(b"\r")
        terminal.wait("Target health", "Cluster-wide", "Health      Healthy", "Coverage    Complete", "Deployments  ·  3/3 available")
        deadline = time.monotonic() + 6
        while "Refresh in progress" in terminal.text():
            assert time.monotonic() < deadline, terminal.text()
            terminal.receive(0.1)
        terminal.capture(args.output, "26-health-after-namespace-switch", args.font)
    finally:
        terminal.close()

    scope_requests = list(api.requests)
    assert sum(path == "/scope/apis/apps/v1/deployments?limit=250" for _, path, _ in scope_requests) >= 2, scope_requests
    assert any(path == "/scope/apis/apps/v1/namespaces/empty-home/deployments?limit=250" for _, path, _ in scope_requests)
    assert any(path == "/scope/apis/apps/v1/namespaces/cert-manager/deployments?limit=250" for _, path, _ in scope_requests)
    assert any(path == "/scope/api/v1/namespaces/cert-manager/pods?limit=250" for _, path, _ in scope_requests)
    source_checks["namespace-independent-health"] = scope_requests

    assert inventory(home) == before, "the terminal session changed its fixture inputs"
    api.requests[:] = switch_requests+[request for requests in source_checks.values() for request in requests]
    for method, path, correct in api.requests:
        assert method == "GET" and correct, (method, path)
    (args.output / "terminal-checks.json").write_text(json.dumps({
        "process_exited": True, "fixture_inventory_restored": True,
        "requests": [{"method": method, "path": path, "expected_account": ok}
                     for method, path, ok in api.requests],
        "fixture_origin": origin, "startup_context_source": "ok-infra.yaml",
        "first_switch_request_index": switch_at, "source_check_request_counts": {
            name: len(requests) for name, requests in source_checks.items()
        },
        "dimensions": ["152x40 dark", "128x40 dark", "80x24 light", "60x22 monochrome", "94x29 ASCII"],
        "dashboard_cpu": "25%", "dashboard_memory": "50%",
        "pod_cpu_request": "196%", "pod_memory_limit": "93%",
    }, indent=2) + "\n", encoding="utf-8")


def capture_signet(args, home, api, kubeconfig):
    cases = (
        ("31-signet-dark", 108, 27, [], False, False, "color"),
        ("32-signet-light", 108, 27, [], False, True, "color"),
        ("33-signet-monochrome", 108, 27, [], True, False, "mono"),
        ("34-signet-ascii", 108, 27, ["--ascii"], True, False, "ascii"),
        ("35-signet-narrow", 80, 27, [], False, False, "hidden"),
        ("36-signet-disabled", 108, 27, ["--no-branding"], False, False, "hidden"),
        ("37-signet-short", 108, 22, [], False, False, "hidden"),
    )
    for label, width, height, flags, monochrome, light, mode in cases:
        terminal = Terminal(args.binary, flags, home, width, height, monochrome=monochrome,
                            light=light, kubeconfigs=(kubeconfig,))
        try:
            terminal.wait("Resource explorer", "ns ops", "196%!!", "? Help")
            terminal.capture(args.output, label, args.font)
            header = terminal.screen.display[:4]
            assert all("READ ONLY" not in line for line in header), header
            assert terminal.screen.display[-1].strip(), terminal.text()
            if mode == "hidden":
                assert "Resource explorer" in header[0] and "──" in header[1] and "Target" in header[2], header
                continue
            assert "Resource explorer" in header[1][:-9] and "Target" in terminal.screen.display[4], header
            assert all(line[-8:].strip() for line in header), header
            if mode == "ascii":
                assert all(line[-8:].isascii() for line in header), header
            else:
                signet = [line[-8:] for line in header]
                flip_vertical = str.maketrans("▄◥◤▝▀▜▖▗▛▘", "▀◢◣▗▄▟▘▝▙▖")
                assert signet[:2] == [line.translate(flip_vertical) for line in reversed(signet[2:])], signet
                faces = {terminal.screen.buffer[y][x].fg for y in range(4) for x in range(width - 8, width)
                         if terminal.screen.buffer[y][x].data.strip()}
                if mode == "color":
                    assert len(faces) == 8 and ("2e75cf" if light else "76d1ff") in faces, faces
                else:
                    assert faces == {"default"}, faces
        finally:
            terminal.close()
    assert all(method == "GET" and path.startswith("/lab/") and account
               for method, path, account in api.requests), api.requests
    (args.output / "signet-requests.json").write_text(json.dumps([
        dict(method=method, path=path, expected_account=account) for method, path, account in api.requests
    ], indent=2) + "\n", encoding="utf-8")
    api.requests.clear()


def capture_configured_fleet(args, home, api):
    """Run the same private CLI and TUI with a real, fixture-only fleet file."""
    api.requests.clear()
    api.slow_started.clear()
    session_home = home / "fleet-home"
    session_home.mkdir()
    (session_home / "fixture.crt").write_bytes((home / "fixture.crt").read_bytes())
    fleet_file = session_home / ".config" / "ok2" / "config.yaml"
    origin = f"https://127.0.0.1:{api.server_port}"
    references = {
        name: source(session_home, name + ".yaml", f"{origin}/{endpoint}",
                     f"    token: fixture-{endpoint}", "duplicate", cluster="default")
        for name, endpoint in (("ok-infra", "infra"), ("ok-ai", "ai"), ("ok-mgmt", "slow"),
                               ("ok-shared", "shared"), ("manual", "manual"))
    }
    directory = session_home / "discovery"
    directory.mkdir()
    (directory / "fixture.crt").write_bytes((home / "fixture.crt").read_bytes())
    source(directory, "unrelated.yaml", origin + "/unrelated", "    token: fixture-unrelated", "stray")
    env = {"HOME": str(session_home), "PATH": os.defpath, "LANG": "en_US.UTF-8"}

    def config(*argv):
        result = subprocess.run([str(args.binary), "config", *argv], env=env, cwd=session_home,
                                capture_output=True, check=True, text=True, timeout=8)
        return result.stdout.strip()

    config("init")
    for name, path in references.items():
        flags = ["--auto-connect"] if name != "manual" else []
        if name == "ok-infra":
            flags.append("--active")
        config("add", *flags, name, str(path))
    listing = config("list")
    validation = config("validate")
    assert "Default active ok-infra" in listing and "Valid fleet configuration  ·  5 targets" in validation
    assert "fixture-" not in fleet_file.read_text() and not api.requests
    (args.output / "configured-clusters.txt").write_text(listing + "\n\n" + validation + "\n", encoding="utf-8")
    before = inventory(session_home)

    terminal = Terminal(args.binary, ["--directory", str(directory)], session_home, 145, 38)
    try:
        terminal.wait("Resource explorer", "Target  ok-infra", "ns ops", "196%!!")
        terminal.send(b"o")
        terminal.wait("Fleet overview", "3 connected", "4 monitored", "Not connected")
        assert api.slow_started.wait(timeout=1), api.requests
        terminal.capture(args.output, "27-configured-fleet-concurrent", args.font)
        terminal.send(b":config\r")
        terminal.wait("Fleet configuration", "Default active  ok-infra", "5 configured clusters",
                      "ok-mgmt", "Monitored", "Timed out", "manual")
        terminal.capture(args.output, "28-configured-fleet-view", args.font)
        terminal.send(b"\x1b")
        terminal.wait("Fleet overview", "Healthy · Complete", "× ok-mgmt Timed out")
        sidebar = [line.partition(" │ ")[0].strip() for line in terminal.text().splitlines() if " │ " in line]
        assert "› ✓ ok-infra" in sidebar and "✓ ok-ai" in sidebar and "✓ ok-shared" in sidebar, sidebar
        assert sum("Complete" in line for line in sidebar) == 1, sidebar
        terminal.capture(args.output, "30-compact-fleet-sidebar", args.font)
    finally:
        terminal.close()

    startup = list(api.requests)
    versions = {path for method, path, account in startup if method == "GET" and account and path.endswith("/version")}
    assert versions == {"/infra/version", "/ai/version", "/shared/version", "/slow/version"}, startup
    assert all(method == "GET" and account and not path.startswith(("/manual/", "/unrelated/"))
               for method, path, account in startup), startup
    assert inventory(session_home) == before

    api.requests.clear()
    terminal = Terminal(args.binary, ["--config", str(fleet_file)], session_home, 115, 32,
                        kubeconfigs=(references["ok-ai"],))
    try:
        terminal.wait("Resource explorer", "Target  ok-ai", "ns ops", "196%!!")
        terminal.capture(args.output, "29-configured-fleet-shell-precedence", args.font)
    finally:
        terminal.close()

    assert inventory(session_home) == before
    request_trace = list(api.requests)
    assert any(path.startswith("/ai/api/v1/namespaces/ops/pods") for _, path, _ in request_trace), request_trace
    assert all(method == "GET" and account and not path.startswith(("/manual/", "/unrelated/"))
               for method, path, account in request_trace), request_trace
    (args.output / "fleet-config-checks.json").write_text(json.dumps({
        "reference_only": True, "fixture_inventory_restored": True, "offline_validation": True,
        "default_active": "ok-infra", "shell_override_active": "ok-ai",
        "unrelated_requests": 0, "manual_requests": 0, "failure_isolated": "slow version probe",
        "startup_requests": [dict(method=m, path=p, expected_account=a) for m, p, a in startup],
        "shell_override_requests": [dict(method=m, path=p, expected_account=a) for m, p, a in request_trace],
    }, indent=2) + "\n", encoding="utf-8")


def capture_operations(args, home, api):
    api.requests.clear()
    kubeconfig = home / "ok-infra.yaml"
    before = inventory(home)
    terminal = Terminal(args.binary, ["--log-tail", "42"], home, 140, 32, kubeconfigs=(kubeconfig,))
    try:
        terminal.wait("Resource explorer", "196%!!", "worker")
        terminal.send(b"/worker\r")
        terminal.wait("stale-worker", "worker")
        terminal.send(b"\x1b[Bd")
        terminal.wait("Describe resource", "Pods/worker", "OOMKilled", "exit 137", "FailedScheduling")
        assert "old-worker" not in terminal.text()
        terminal.capture(args.output, "38-describe-pod", args.font)
        terminal.send(b"l")
        terminal.wait("Pod logs", "Container  worker", "tail 42", "Enter starts")
        terminal.send(b"\r")
        terminal.wait("worker received request", "worker dispatched job")
        assert terminal.screen.title != "fixture-title-injection"
        terminal.send(b"p")
        terminal.wait("Scroll paused")
        terminal.send(b"/dispatched\r")
        terminal.wait("Filter  dispatched", "worker dispatched job")
        assert "worker received request" not in terminal.text()
        terminal.capture(args.output, "39-live-pod-logs", args.font)
        terminal.send(b"/\x1b")
        deadline = time.monotonic() + 6
        while "Filter  dispatched" in terminal.text():
            assert time.monotonic() < deadline, terminal.text()
            terminal.receive(0.1)
        terminal.send(b"v")
        terminal.wait("Previous true", "Enter starts the log stream")
        terminal.send(b"\r")
        terminal.wait("prior container stopped")
        terminal.capture(args.output, "40-previous-pod-logs", args.font)
        terminal.send(b"\x1b")
        terminal.wait("Resource explorer")
        terminal.send(b":events\r")
        terminal.wait("Kubernetes events", "Fixture reported insufficient memory", "Scheduled")
        assert terminal.screen.title != "fixture-title-injection"
        terminal.send(b"a")
        terminal.wait("all namespaces", "ClusterFixture")
        terminal.send(b"w")
        terminal.wait("warnings only true", "FailedScheduling")
        assert "ClusterFixture" not in terminal.text()
        terminal.capture(args.output, "41-cluster-events", args.font)
    finally:
        terminal.close()
    assert inventory(home) == before
    trace = list(api.requests)
    assert any("previous=true" in path for _, path, _ in trace), trace
    assert any("involvedObject.uid%3Dpod-worker" in path for _, path, _ in trace), trace
    assert any(path.startswith("/lab/api/v1/events?") for _, path, _ in trace), trace
    assert all(method == "GET" and account and path.startswith("/lab/") for method, path, account in trace)
    (args.output / "operations-requests.json").write_text(json.dumps([
        dict(method=method, path=path, expected_account=account) for method, path, account in trace
    ], indent=2) + "\n", encoding="utf-8")


def capture_native_forwards(args, home):
    infra, ai, ca = args.forward_fixtures
    for fixture in (infra, ai):
        endpoint = urlparse(fixture)
        assert endpoint.scheme == "https" and endpoint.hostname == "127.0.0.1" and endpoint.port
        assert endpoint.netloc == f"127.0.0.1:{endpoint.port}" and not (endpoint.path or endpoint.query or endpoint.fragment)
    (home / "fixture.crt").write_bytes(Path(ca).read_bytes())
    first = source(home, "ok-infra.yaml", infra, "    token: fixture-ok-infra", "duplicate", "ok-infra")
    second = source(home, "ok-ai.yaml", ai, "    token: fixture-ok-ai", "duplicate", "ok-ai")
    before = inventory(home)
    terminal = Terminal(args.binary, [], home, 135, 32, kubeconfigs=(first, second))
    try:
        terminal.wait("Resource explorer", "Target  ok-infra", "worker")
        terminal.send(b":forward\r")
        terminal.wait("Review port forward", "Resolved Pod  worker", "Listen on  127.0.0.1")
        terminal.capture(args.output, "42-forward-review", args.font)
        terminal.send(b"\r")
        terminal.wait("Press Enter to start this forward")
        terminal.send(b"\r")
        terminal.wait("Port forward manager", "ok-infra / ops / Pods/worker", "Ready", "http://127.0.0.1:")
        terminal.send(b"\x1b")
        terminal.wait("Resource explorer")
        terminal.send(b"c")
        terminal.wait("Context explorer", "ok-ai", "› ok-infra")
        terminal.send(b"\x1b[A")
        terminal.wait("› ok-ai")
        terminal.send(b"\r")
        terminal.wait("Target health", "Target  ok-ai", "API responded")
        terminal.send(b":svc\r")
        terminal.wait("Resource explorer", "Services", "demo")
        terminal.send(b":forward\r")
        terminal.wait("Review port forward", "Service 80", "worker:8080")
        terminal.capture(args.output, "43-service-forward-review", args.font)
        terminal.send(b"\r")
        terminal.wait("Press Enter to start this forward")
        terminal.send(b"\r")
        terminal.wait("Port forward manager", "ok-ai / ops / Services/demo", "ok-infra / ops / Pods/worker")
        deadline = time.monotonic() + 6
        while terminal.text().count("Ready") < 2:
            assert time.monotonic() < deadline, terminal.text()
            terminal.receive(0.1)
        terminal.capture(args.output, "44-multicluster-forward-manager", args.font)
        terminal.send(b"x")
        terminal.wait("Stopped", "Ready")
        terminal.capture(args.output, "45-stop-individual-forward", args.font)
    finally:
        terminal.close()
    assert inventory(home) == before



def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", type=lambda p: Path(p).resolve(), required=True)
    parser.add_argument("--output", type=lambda p: Path(p).resolve(), required=True)
    parser.add_argument("--font", type=Path, required=True)
    parser.add_argument("--forward-fixtures", nargs=3, metavar=("INFRA", "AI", "CA"))
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="ok2-ux-", dir="/tmp") as work:
        home = Path(work).resolve()
        if args.forward_fixtures:
            capture_native_forwards(args, home)
            return
        subprocess.run(
            ["openssl", "req", "-x509", "-nodes", "-newkey", "rsa:2048", "-days", "1",
             "-subj", "/CN=127.0.0.1", "-addext", "subjectAltName=IP:127.0.0.1",
             "-keyout", "fixture.key", "-out", "fixture.crt"],
            cwd=home, check=True, timeout=10, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )
        with ThreadingHTTPServer(("127.0.0.1", 0), Version) as api:
            tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
            tls.load_cert_chain(home / "fixture.crt", home / "fixture.key")
            api.socket = tls.wrap_socket(api.socket, server_side=True)
            api.requests = []
            now = datetime.now(timezone.utc)
            api.sampled = now.isoformat(timespec="seconds")
            api.started = (now - timedelta(minutes=5)).isoformat(timespec="seconds")
            api.stale = (now - timedelta(seconds=75)).isoformat(timespec="seconds")
            api.older = (now - timedelta(days=180, hours=4)).isoformat(timespec="seconds")
            api.slow_started = threading.Event()
            thread = threading.Thread(target=api.serve_forever, kwargs={"poll_interval": 0.05}, daemon=True)
            thread.start()
            try:
                capture(args, home, api)
                capture_configured_fleet(args, home, api)
                capture_operations(args, home, api)
            finally:
                api.shutdown()
                thread.join(timeout=2)
                if thread.is_alive():
                    raise RuntimeError("The fixture server did not stop")


if __name__ == "__main__":
    main()
