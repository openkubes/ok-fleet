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
    def __init__(self, binary, args, home, width, height, monochrome=False):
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

        background, foreground = "#0d1117", "#e2e8f0"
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
        self.server.requests.append((self.command, self.path, self.headers.get("Authorization") == "Bearer fixture-lab"))
        data = b'{"gitVersion":"v1.37.4+fixture"}'
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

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
    lab = source(home, "edge-lab.yaml", origin + "/lab", "    token: fixture-lab", "edge")
    stage = source(home, "edge-stage.yaml", origin + "/stage", "    token: fixture-stage", "edge")
    managed = source(home, "managed.yaml", origin, "    exec: {command: /no-fixture-plugin}", "managed")
    before = inventory(home)
    command = [
        "--kubeconfig", str(lab), "--kubeconfig", str(stage), "--kubeconfig", str(managed),
        "--alias", f"edge-lab={lab}#edge", "--alias", f"edge-stage={stage}#edge",
    ]
    terminal = Terminal(args.binary, command, home, 104, 24)
    try:
        terminal.wait("READ ONLY", "edge-lab", "edge-stage", "Same context name", "Enter Review")
        terminal.capture(args.output, "01-context-explorer", args.font)
        assert not api.requests, "discovery contacted the fixture"

        terminal.send(b"\r")
        terminal.wait("Context review", "Disconnected", "t Trust & probe")
        terminal.send(b"\r")
        assert not api.requests, "review contacted the fixture"
        terminal.capture(args.output, "02-trust-review", args.font)

        terminal.send(b"t")
        terminal.wait("Trusted this session", "API responded", "v1.37.4+fixture", "Retry")
        terminal.capture(args.output, "03-verified-read-only-probe", args.font)
        assert api.requests == [("GET", "/lab/version", True)]
    finally:
        terminal.close()

    narrow = Terminal(args.binary, command, home, 60, 20, monochrome=True)
    try:
        narrow.wait("Context explorer", "READ ONLY", "managed")
        narrow.send(b"/managed")
        narrow.wait("Filter /", "managed", "Blocked")
        narrow.send(b"\r\r")
        narrow.wait("Context review", "Exec auth", "Credential plugins are unavailable")
        narrow.send(b"t")
        assert api.requests == [("GET", "/lab/version", True)]
        narrow.capture(args.output, "04-blocked-exec-narrow", args.font)
    finally:
        narrow.close()

    assert inventory(home) == before, "the terminal session changed its fixture inputs"
    (args.output / "terminal-checks.json").write_text(json.dumps({
        "process_exited": True, "fixture_inventory_restored": True,
        "requests": [{"method": method, "path": path, "expected_account": ok}
                     for method, path, ok in api.requests],
        "captures": ["discovery", "pre-trust review", "trusted endpoint", "blocked exec at 60 columns"],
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
