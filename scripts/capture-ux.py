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
import ssl
import struct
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


class CaptureStream(pyte.ByteStream):
    csi = {**pyte.ByteStream.csi, "b": "repeat", "I": "forward_tab", "Z": "backward_tab"}
    events = pyte.ByteStream.events | {"repeat", "forward_tab", "backward_tab"}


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


def pod_object(name, phase, request, limit, started):
    bounds = {"requests": {"cpu": request, "memory": "512Mi"}, "limits": {"memory": "1Gi"}}
    if limit is not None:
        bounds["limits"]["cpu"] = limit
    return {"metadata": {"uid": "pod-" + name, "name": name, "namespace": "ops",
                         "creationTimestamp": started},
            "spec": {"nodeName": "node-one", "containers": [{"name": name, "resources": bounds}]},
            "status": {"phase": phase, "containerStatuses": [
                {"name": name, "ready": True, "restartCount": 2 if name == "worker" else 0,
                 "state": {"running": {"startedAt": started}}}],
                "conditions": [{"type": "Ready", "status": "True"}]}}


def pod_metric(name, cpu, memory, sampled):
    return {"metadata": {"name": name, "namespace": "ops"}, "timestamp": sampled, "window": "15s",
            "containers": [{"name": name, "usage": {"cpu": cpu, "memory": memory}}]}


class Version(BaseHTTPRequestHandler):
    def do_GET(self):
        target, _, route = self.path.lstrip("/").partition("/")
        account = self.headers.get("Authorization") == "Bearer fixture-" + target
        self.server.requests.append((self.command, self.path, account))
        if not account:
            self.send_error(401)
            return
        if target == "slow" and route == "version":
            self.server.slow_started.set()
            time.sleep(5.15)
        pod = pod_object("worker", "Running", "500m", "1", self.server.started)
        node = {"metadata": {"uid": "node-one", "name": "node-one", "creationTimestamp": self.server.started},
                "status": {"conditions": [{"type": "Ready", "status": "False" if target == "degraded" else "True"}],
                           "allocatable": {"cpu": "2", "memory": "8Gi"}}}
        if route == "version":
            data = {"gitVersion": "v1.37.4+fixture"}
        elif route == "api/v1/nodes?limit=250":
            data = {"kind": "NodeList", "apiVersion": "v1", "items": [node]}
        elif route == "apis/apps/v1/namespaces/ops/deployments?limit=250":
            data = {"kind": "DeploymentList", "apiVersion": "apps/v1", "items": [
                {"metadata": {"uid": "deployment-one", "name": "worker", "namespace": "ops", "generation": 2},
                 "spec": {"replicas": 2}, "status": {"observedGeneration": 2, "availableReplicas": 2}}
            ]}
        elif route == "api/v1/namespaces/ops/pods?limit=250":
            data = {"kind": "PodList", "apiVersion": "v1", "items": [
                pod, pod_object("redis", "Running", "100m", "500m", self.server.started),
                pod_object("nginx", "Running", "100m", None, self.server.started),
            ]}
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
            ]}
        elif route == "apis/metrics.k8s.io/v1beta1/namespaces/ops/pods/worker":
            data = {"kind": "PodMetrics", "apiVersion": "metrics.k8s.io/v1beta1",
                    **pod_metric("worker", "980m", "950Mi", self.server.sampled)}
        elif route == "api/v1/pods?limit=250":
            self.send_error(403)
            return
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

    def log_message(self, *_):
        pass


def source(home, filename, endpoint, credential, context, cluster=None):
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
  context: {{cluster: {cluster}, user: viewer, namespace: ops}}
current-context: {context}
""", encoding="utf-8")
    file.chmod(0o600)
    return file


def inventory(home):
    return {str(p.relative_to(home)): (p.stat().st_mode, hashlib.sha256(p.read_bytes()).hexdigest())
            for p in home.rglob("*") if p.is_file()}


def capture(args, home, api):
    origin = f"https://127.0.0.1:{api.server_port}"
    lab = source(home, "lab.yaml", origin + "/lab", "    token: fixture-lab", "lab-context")
    degraded = source(home, "degraded.yaml", origin + "/degraded", "    token: fixture-degraded", "lab-context")
    default_dir = home / ".kube"
    default_dir.mkdir()
    (default_dir / "fixture.crt").write_bytes((home / "fixture.crt").read_bytes())
    source(default_dir, "config", origin + "/lab", "    token: fixture-lab", "lab-context", cluster="default-lab")
    before = inventory(home)
    esc, down, up = b"\x1b", b"\x1b[B", b"\x1b[A"
    terminal = Terminal(args.binary, [], home, 128, 40, kubeconfigs=(lab, degraded))
    try:
        terminal.wait("Fleet overview", "lab/lab-context", "Observed CPU 25%", "MEM 50%", "Not connected")
        assert len(api.requests) == 4 and all(path.startswith("/lab/") for _, path, _ in api.requests), api.requests
        terminal.capture(args.output, "01-fleet-weighted-utilization", args.font)
        terminal.send(b"x")
        terminal.wait("Resource explorer", "%C/R", "%M/L", "196%", "93%", "worker")
        terminal.capture(args.output, "02-pod-operations-ratios", args.font)

        terminal.send(b"s")
        terminal.wait("Sort column", "CPU/request", "d Direction")
        terminal.send(b"d" + down * 8 + b"\r")
        terminal.wait("Sort CPU/request DESC", "196%", "redis", "nginx")
        text = terminal.text()
        assert text.index("worker") < text.index("redis") < text.index("nginx"), text
        terminal.capture(args.output, "03-numeric-sort-descending", args.font)

        terminal.send(b"p")
        terminal.wait("Quick filter", "CPU over request")
        terminal.send(down + b"\r")
        terminal.wait("Quick  CPU over request", "worker")
        assert "redis" not in terminal.text()
        terminal.capture(args.output, "04-quick-filter-over-request", args.font)
        terminal.send(b"m")
        terminal.wait("C REQ", "M LIMIT", "500m", "950Mi")
        terminal.capture(args.output, "05-absolute-metrics-preset", args.font)

        terminal.send(b"\r")
        terminal.wait("DETAILS  ·  worker", "CONTAINER  ·  worker", "196%", "93%", "MEM limit")
        terminal.capture(args.output, "06-container-metrics-and-limit-bars", args.font)

        terminal.send(esc)
        terminal.wait("PODS", "worker")
        terminal.send(b"c")
        terminal.wait("Context explorer", "CURRENT", "Not connected", "Same context name", "Enter Connect")
        terminal.capture(args.output, "07-duplicate-contexts", args.font)
        assert len(api.requests) == 8 and all(path.startswith("/lab/") for _, path, _ in api.requests), api.requests
        terminal.send(up + b"\r")
        terminal.wait("Target health", "degraded/lab-context", "API responded", "Nodes  ·  0/1 ready", "Degraded")
        terminal.capture(args.output, "08-switch-to-degraded-target", args.font)
        terminal.send(b"f")
        terminal.wait("degraded/lab-context", "READ ONLY", "TARGET HEALTH")
        terminal.capture(args.output, "09-fullscreen-target-health", args.font)
    finally:
        terminal.close()

    assert len(api.requests) == 12, api.requests
    assert all(path.startswith("/degraded/") for _, path, _ in api.requests[8:]), api.requests
    switch_requests = list(api.requests)

    cases = (
        ("default-home", [], (), ("default-lab/lab-context", "Observed CPU 25%"), 4),
        ("flag-overrides-environment", ["--kubeconfig", str(lab)], (degraded,), ("lab/lab-context", "Observed CPU 25%"), 4),
        ("directory-only", ["--directory", str(default_dir)], (degraded,), ("No current context declared", "Not connected"), 0),
    )
    source_checks = {}
    for label, flags, env, expected, count in cases:
        api.requests.clear()
        terminal = Terminal(args.binary, flags, home, 128, 40, kubeconfigs=env)
        try:
            terminal.wait(*expected)
        finally:
            terminal.close()
        assert len(api.requests) == count and all(path.startswith("/lab/") for _, path, _ in api.requests), api.requests
        source_checks[label] = list(api.requests)

    assert inventory(home) == before, "the terminal session changed its fixture inputs"
    api.requests[:] = switch_requests+[request for requests in source_checks.values() for request in requests]
    assert any(path.endswith("/metrics.k8s.io/v1beta1/namespaces/ops/pods/worker") for _, path, _ in api.requests)
    for method, path, correct in api.requests:
        assert method == "GET" and correct, (method, path)
    (args.output / "terminal-checks.json").write_text(json.dumps({
        "process_exited": True, "fixture_inventory_restored": True,
        "requests": [{"method": method, "path": path, "expected_account": ok}
                     for method, path, ok in api.requests],
        "fixture_origin": origin, "startup_context_source": "lab.yaml",
        "first_switch_request_index": 8, "source_check_request_counts": {
            name: len(requests) for name, requests in source_checks.items()
        },
        "dimensions": ["128x40 dark"], "dashboard_cpu": "25%", "dashboard_memory": "50%",
        "pod_cpu_request": "196%", "pod_memory_limit": "93%",
    }, indent=2) + "\n", encoding="utf-8")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", type=lambda p: Path(p).resolve(), required=True)
    parser.add_argument("--output", type=lambda p: Path(p).resolve(), required=True)
    parser.add_argument("--font", type=Path, required=True)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="okf-ux-", dir="/tmp") as work:
        home = Path(work).resolve()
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
            api.slow_started = threading.Event()
            thread = threading.Thread(target=api.serve_forever, kwargs={"poll_interval": 0.05}, daemon=True)
            thread.start()
            try:
                capture(args, home, api)
            finally:
                api.shutdown()
                thread.join(timeout=2)
                if thread.is_alive():
                    raise RuntimeError("The fixture server did not stop")


if __name__ == "__main__":
    main()
