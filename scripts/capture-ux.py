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
        if route == "version":
            data = {"gitVersion": "v1.37.4+fixture"}
        elif route == "api/v1/nodes?limit=250":
            if target == "restricted":
                self.send_error(403)
                return
            state = "False" if target == "stage" else "True"
            data = {"kind": "NodeList", "apiVersion": "v1", "items": [
                {"metadata": {"uid": "node-one"}, "status": {"conditions": [{"type": "Ready", "status": state}]}}
            ]}
        elif route == "apis/apps/v1/namespaces/ops/deployments?limit=250":
            data = {"kind": "DeploymentList", "apiVersion": "apps/v1", "items": [
                {"metadata": {"uid": "deployment-one", "namespace": "ops", "generation": 2},
                 "spec": {"replicas": 2}, "status": {"observedGeneration": 2,
                 "availableReplicas": 1 if target == "stage" else 2}}
            ]}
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
    command = []
    for context, target in [("a-slow", "slow"), ("b-lab", "lab"), ("c-stage", "stage"),
                            ("d-restricted", "restricted"), ("e-managed", "managed")]:
        auth = "    exec: {command: /no-fixture-plugin}" if target == "managed" else f"    token: fixture-{target}"
        path = source(home, f"{target}.yaml", origin + "/" + target, auth, context)
        command += ["--kubeconfig", str(path), "--alias", f"{target}={path}#{context}"]
    before = inventory(home)

    def approve(terminal, label, expected):
        terminal.send(b"\r")
        terminal.wait("Context review", label, "t Trust & probe")
        terminal.send(b"t")
        terminal.wait("Trusted this session", *expected)

    down, up, esc = b"\x1b[B", b"\x1b[A", b"\x1b"
    terminal = Terminal(args.binary, command, home, 120, 40)
    try:
        terminal.wait("Fleet overview", "READ ONLY", "managed", "Enter Open")
        terminal.send(b"\r")
        terminal.wait("Context review", "a-slow", "Disconnected")
        terminal.send(b"\r")
        assert not api.requests, "discovery or unconfirmed review contacted the fixture"
        terminal.send(b"t")
        assert api.slow_started.wait(timeout=2), "slow fixture never started"
        terminal.send(esc)
        terminal.wait("Fleet overview", "Checking")
        terminal.send(down)
        terminal.wait("Target  lab/b-lab")
        approve(terminal, "b-lab", ("API responded",))
        assert not any(path.startswith("/slow/api/") for _, path, _ in api.requests)
        terminal.send(esc)
        terminal.wait("Fleet overview", "Healthy", "Enter Open")
        terminal.capture(args.output, "01-fleet-during-delayed-target", args.font)
        terminal.send(down)
        terminal.wait("Target  stage/c-stage")
        approve(terminal, "c-stage", ("API responded",))
        terminal.send(esc)
        terminal.wait("Fleet overview", "Degraded")
        terminal.send(down)
        terminal.wait("Target  restricted/d-restricted")
        approve(terminal, "d-restricted", ("API responded",))
        terminal.send(esc)
        terminal.wait("Fleet overview", "Partial", "Timed out", "Enter Open")
        terminal.capture(args.output, "02-fleet-overview-dark", args.font)
        terminal.send(up)
        terminal.wait("Target  stage/c-stage")
        terminal.send(b"\rf")
        terminal.wait("Target health", "stage/c-stage", "ns ops", "1 below desired", "READ ONLY")
        assert "FLEET  [focus]" not in terminal.text()
        terminal.capture(args.output, "03-fullscreen-target-health", args.font)
    finally:
        terminal.close()

    light = Terminal(args.binary, command, home, 80, 24, light=True)
    try:
        light.wait("Fleet overview", "READ ONLY")
        light.send(b"\x1b]11;rgb:ffff/ffff/ffff\x1b\\")
        light.send(down)
        light.wait("lab/b-lab")
        approve(light, "b-lab", ("API responded",))
        light.send(esc)
        light.wait("Fleet overview", "Healthy", "Enter Open")
        light.capture(args.output, "04-fleet-overview-light", args.font)
    finally:
        light.close()

    narrow = Terminal(args.binary, command, home, 60, 20, monochrome=True)
    try:
        narrow.wait("Fleet overview", "READ ONLY")
        narrow.send(b"c")
        narrow.wait("Context explorer", "e-managed", "Esc Fleet")
        narrow.send(b"/managed")
        narrow.wait("1 context", "Blocked")
        narrow.send(b"\r\r")
        narrow.wait("Context review", "Exec auth", "Credential plugins are unavailable")
        narrow.send(b"t")
        narrow.capture(args.output, "05-narrow-blocked-exec", args.font)
        narrow.send(esc)
        narrow.wait("Context explorer")
        narrow.send(esc)
        narrow.wait("Fleet overview", "managed/e-managed", "Blocked", "READ ONLY", "Enter Open")
        narrow.capture(args.output, "06-narrow-fleet-monochrome", args.font)
    finally:
        narrow.close()

    assert inventory(home) == before, "the terminal session changed its fixture inputs"
    assert len(api.requests) == 13, api.requests
    for method, path, correct in api.requests:
        assert method == "GET" and correct and "/managed/" not in path, (method, path)
    (args.output / "terminal-checks.json").write_text(json.dumps({
        "process_exited": True, "fixture_inventory_restored": True,
        "requests": [{"method": method, "path": path, "expected_account": ok}
                     for method, path, ok in api.requests],
        "dimensions": ["120x40 dark", "80x24 light", "60x20 monochrome"],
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
