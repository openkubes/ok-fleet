#!/usr/bin/env python3
"""Exercise the built terminal UI against an isolated HTTPS fixture."""
import argparse
import errno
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


class Terminal:
    def __init__(self, binary, args, home, width, height, monochrome=False, light=False):
        self.light = light
        self.screen = pyte.Screen(width, height)
        self.stream = pyte.ByteStream(self.screen)
        self.master, slave = pty.openpty()
        fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", height, width, 0, 0))
        env = {
            "PATH": os.defpath, "HOME": str(home), "TERM": "xterm-256color",
            "COLORTERM": "truecolor", "LANG": "en_US.UTF-8",
        }
        if monochrome:
            env["NO_COLOR"] = "1"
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

    def wait(self, *expected):
        deadline = time.monotonic() + 6
        while time.monotonic() < deadline:
            if all(word in self.text() for word in expected):
                return
            ready, _, _ = select.select([self.master], [], [], 0.1)
            if ready:
                try:
                    data = os.read(self.master, 65536)
                except OSError as err:
                    if err.errno != errno.EIO:
                        raise
                    break
                if not data:
                    break
                self.stream.feed(data)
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
        pod = {"metadata": {"uid": "pod-" + target, "name": "worker", "namespace": "ops"},
               "spec": {"nodeName": "node-one", "containers": [{"name": "worker"}, {"name": "proxy"}]},
               "status": {"phase": "Running", "containerStatuses": [
                   {"name": "worker", "ready": True, "restartCount": 2, "state": {"running": {}}},
                   {"name": "proxy", "ready": True, "state": {"running": {}}}],
                   "conditions": [{"type": "Ready", "status": "True"}]}}
        if route == "version":
            data = {"gitVersion": "v1.37.4+fixture"}
        elif route == "api/v1/nodes?limit=250":
            data = {"kind": "NodeList", "apiVersion": "v1", "items": [
                {"metadata": {"uid": "node-one", "name": "node-one"},
                 "status": {"conditions": [{"type": "Ready", "status": "True"}]}}
            ]}
        elif route == "apis/apps/v1/namespaces/ops/deployments?limit=250":
            data = {"kind": "DeploymentList", "apiVersion": "apps/v1", "items": [
                {"metadata": {"uid": "deployment-one", "name": "worker", "namespace": "ops", "generation": 2},
                 "spec": {"replicas": 2}, "status": {"observedGeneration": 2, "availableReplicas": 2}}
            ]}
        elif route == "api/v1/namespaces/ops/pods?limit=250":
            data = {"kind": "PodList", "apiVersion": "v1", "items": [
                pod, {"metadata": {"uid": "db", "name": "redis", "namespace": "ops"}, "status": {"phase": "Pending"}},
                {"metadata": {"uid": "ingress", "name": "nginx", "namespace": "ops"}, "status": {"phase": "Running"}},
            ]}
        elif route == "api/v1/namespaces/ops/pods/worker":
            data = {"kind": "Pod", "apiVersion": "v1", **pod}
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


def source(home, filename, endpoint, credential, context):
    file = home / filename
    file.write_text(f"""apiVersion: v1
kind: Config
clusters:
- name: {filename.removesuffix(".yaml")}
  cluster:
    server: {endpoint}
    certificate-authority: fixture.crt
users:
- name: viewer
  user:
{credential}
contexts:
- name: {context}
  context: {{cluster: {filename.removesuffix(".yaml")}, user: viewer, namespace: ops}}
current-context: elsewhere
""", encoding="utf-8")
    file.chmod(0o600)
    return file


def inventory(home):
    return {p.name: (p.stat().st_mode, hashlib.sha256(p.read_bytes()).hexdigest()) for p in home.iterdir()}


def capture(args, home, api):
    origin = f"https://127.0.0.1:{api.server_port}"
    lab = source(home, "lab.yaml", origin + "/lab", "    token: fixture-lab", "lab-context")
    cmd = ["--kubeconfig", str(lab), "--allow-crd", "fleet.example.test/v1/widgets@namespaced"]
    before = inventory(home)
    esc = b"\x1b"
    terminal = Terminal(args.binary, cmd, home, 120, 40)
    try:
        terminal.wait("Fleet overview", "lab/lab-context", "Review to trust")
        terminal.send(b"x")
        terminal.wait("Resource explorer", "Review and trust", "Enter Details")
        assert not api.requests, "untrusted browsing contacted the fixture"
        terminal.send(b"\r")
        terminal.wait("Context review", "t Trust & probe")
        terminal.send(b"t")
        terminal.wait("Trusted this session", "API responded")
        terminal.send(esc)
        terminal.wait("Resource explorer", "worker", "redis", "nginx", "Enter Details")
        terminal.capture(args.output, "01-pods-in-reviewed-namespace", args.font)
        terminal.send(b"\r")
        terminal.wait("DETAILS  ·  worker", "CONTAINERS", "worker · App", "restarts 2")
        terminal.capture(args.output, "02-pod-and-container-details", args.font)
        terminal.send(esc)
        terminal.wait("Enter Details")
        terminal.send(b"n")
        terminal.wait("Blank selects all namespaces")
        terminal.send(b"\x15\r")
        terminal.wait("all namespaces", "Forbidden", "Enter Details")
        terminal.capture(args.output, "03-all-namespaces-forbidden", args.font)
        terminal.send(b"n")
        terminal.wait("Blank selects all namespaces")
        terminal.send(b"ops\r")
        terminal.wait("ns ops", "worker", "Enter Details")
        terminal.send(b":Browse CRDs")
        terminal.wait("Browse CRDs", "Command palette")
        terminal.send(b"\r")
        terminal.wait("widgets.fleet.example.test", "CRDs", "Enter Details")
        terminal.send(b"\r")
        terminal.wait("blocked by resource allowlist", "v Browse instances")
        terminal.capture(args.output, "04-crd-served-version-allowlist", args.font)
        terminal.send(b"v")
        terminal.wait("demo", "widgets", "Metadata only", "Enter Details")
        terminal.send(b"\rf")
        terminal.wait("DETAILS  ·  demo", "Metadata only", "READ ONLY", "ns ops")
        assert "fixture-payload-omitted" not in terminal.text()
        terminal.capture(args.output, "05-custom-resource-metadata-fullscreen", args.font)
    finally:
        terminal.close()

    assert inventory(home) == before, "the terminal session changed its fixture inputs"
    assert len(api.requests) >= 11, api.requests
    assert any(path == "/lab/api/v1/pods?limit=250" for _, path, _ in api.requests)
    assert any(path.endswith("/widgets/demo") for _, path, _ in api.requests)
    for method, path, correct in api.requests:
        assert method == "GET" and correct and "/v2/" not in path, (method, path)
    (args.output / "terminal-checks.json").write_text(json.dumps({
        "process_exited": True, "fixture_inventory_restored": True,
        "requests": [{"method": method, "path": path, "expected_account": ok}
                     for method, path, ok in api.requests],
        "dimensions": ["120x40 dark"],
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
