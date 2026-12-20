#!/usr/bin/env python3
"""Record the README product demo from the real ok2 binary against simulated fixtures.

Isolation (enforced, not configurable):
  * a fresh temporary HOME; the environment is built from scratch, so no
    KUBECONFIG, kubeconfig, fleet configuration or credential of the operator
    is visible to ok2;
  * every target is a fixture cluster served by fixtureserver on 127.0.0.1;
  * the AI provider is a local Ollama stub on 127.0.0.1 with a simulated answer;
  * afterwards every recorded request must be a GET to a fixture cluster.

Usage:
  python3 scripts/demo/capture-demo.py --binary ok2 --expect-sha256 <digest> \
      --fixtureserver <built fixtureserver> --font /System/Library/Fonts/Menlo.ttc \
      --output docs/assets/demo
"""
import argparse
import errno
import fcntl
import hashlib
import json
import os
import pty
import select
import shutil
import signal
import struct
import subprocess
import sys
import tempfile
import termios
import threading
import time
from pathlib import Path

import pyte
from PIL import Image, ImageDraw, ImageFont

sys.path.insert(0, str(Path(__file__).resolve().parent))
import fixtures  # noqa: E402
from ollama_stub import OllamaStub  # noqa: E402

COLS, ROWS = 120, 34
CLUSTERS = ("prod-eu", "virt-lab", "gpu-lab")


class Screen(pyte.Screen):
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


class Stream(pyte.ByteStream):
    csi = {**pyte.ByteStream.csi, "b": "repeat", "I": "forward_tab", "Z": "backward_tab", "S": "scroll_up", "T": "scroll_down"}
    events = pyte.ByteStream.events | {"repeat", "forward_tab", "backward_tab", "scroll_up", "scroll_down"}


class Terminal:
    def __init__(self, binary, args, env, cwd):
        self.screen = Screen(COLS, ROWS)
        self.stream = Stream(self.screen)
        self.master, slave = pty.openpty()
        fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", ROWS, COLS, 0, 0))
        try:
            self.process = subprocess.Popen([str(binary), *args], stdin=slave, stdout=slave, stderr=slave,
                                            env=env, cwd=cwd, start_new_session=True)
        finally:
            os.close(slave)

    def send(self, keys):
        os.write(self.master, keys)

    def text(self):
        return "\n".join(line.rstrip() for line in self.screen.display)

    def pump(self, seconds):
        end = time.monotonic() + seconds
        while time.monotonic() < end:
            ready, _, _ = select.select([self.master], [], [], 0.05)
            if ready:
                try:
                    data = os.read(self.master, 65536)
                except OSError as err:
                    if err.errno != errno.EIO:
                        raise
                    data = b""
                self.stream.feed(data)

    def wait(self, *expected, timeout=15):
        end = time.monotonic() + timeout
        while time.monotonic() < end:
            if all(word in self.text() for word in expected):
                return
            self.pump(0.1)
        raise AssertionError(f"expected {expected!r} on screen:\n{self.text()}")

    def close(self):
        try:
            os.killpg(self.process.pid, signal.SIGTERM)
            self.process.wait(timeout=3)
        except (ProcessLookupError, subprocess.TimeoutExpired):
            try:
                os.killpg(self.process.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
        os.close(self.master)


# ----- rendering -----

BG, FG = "#0d1117", "#e2e8f0"
BASIC = {"black": "#101419", "red": "#fb7185", "green": "#5eead4", "brown": "#eab308", "yellow": "#fde047",
         "blue": "#8bb4ff", "magenta": "#d8b4fe", "cyan": "#5eead4", "white": "#e2e8f0",
         "brightblack": "#94a3b8", "brightwhite": "#f8fafc"}
BADGE = {"SIMULATED DATA": "#334155", "EXPERIMENTAL": "#b45309", "SIMULATED AI ANSWER": "#6d28d9",
         "LOCAL SHELL": "#0f766e"}


class Renderer:
    def __init__(self, font_path):
        self.font = ImageFont.truetype(str(font_path), 15)
        self.bold = ImageFont.truetype(str(font_path), 15, index=1) if str(font_path).endswith(".ttc") else self.font
        self.cw, self.ch, self.inset, self.bar = round(self.font.getlength("M")), 20, 16, 40

    def color(self, value, default):
        if value == "default":
            return default
        if len(value) == 6 and all(c in "0123456789abcdefABCDEF" for c in value):
            return "#" + value
        return BASIC.get(value, default)

    def frame(self, screen, title, badges):
        w = 2 * self.inset + self.cw * COLS
        h = self.bar + 2 * self.inset + self.ch * ROWS
        img = Image.new("RGB", (w, h), BG)
        d = ImageDraw.Draw(img)
        d.rectangle((0, 0, w, self.bar - 1), fill="#161b22")
        d.text((self.inset, 11), title, font=self.bold, fill="#f8fafc")
        x = w - self.inset
        for b in reversed(badges):
            tw = round(self.font.getlength(b)) + 16
            x -= tw
            d.rounded_rectangle((x, 8, x + tw, self.bar - 9), radius=5, fill=BADGE[b])
            d.text((x + 8, 11), b, font=self.font, fill="#f8fafc")
            x -= 8
        for row in range(ROWS):
            for col in range(COLS):
                ch = screen.buffer[row][col]
                fg, bg = self.color(ch.fg, FG), self.color(ch.bg, BG)
                if ch.reverse:
                    fg, bg = bg, fg
                px, py = self.inset + col * self.cw, self.bar + self.inset + row * self.ch
                if bg != BG:
                    d.rectangle((px, py, px + self.cw - 1, py + self.ch - 1), fill=bg)
                if ch.data.strip():
                    d.text((px, py), ch.data, font=self.bold if ch.bold else self.font, fill=fg)
        return img


# ----- recording -----

class Recorder:
    def __init__(self, term, renderer):
        self.term, self.renderer, self.frames = term, renderer, []
        self.title, self.badges = "", ["SIMULATED DATA"]

    def scene(self, title, *badges):
        self.title, self.badges = title, ["SIMULATED DATA", *badges]

    def shot(self, ms, settle=0.6):
        self.term.pump(settle)
        img = self.renderer.frame(self.term.screen, self.title, self.badges)
        if self.frames and self.frames[-1][0].tobytes() == img.tobytes():
            self.frames[-1][1] += ms
        else:
            self.frames.append([img, ms])

    def type(self, text, ms=70):
        for ch in text:
            self.term.send(ch.encode())
            self.shot(ms, settle=0.05)


def run(args):
    binary = Path(args.binary).resolve()
    digest = hashlib.sha256(binary.read_bytes()).hexdigest()
    if args.expect_sha256 and digest != args.expect_sha256:
        sys.exit(f"binary digest {digest} != expected {args.expect_sha256}")
    # A fixed, neutral path: it appears in the copyable next steps on screen.
    home = Path("/tmp/ok2-demo")
    if home.exists():
        sys.exit(f"{home} exists; remove it or wait for the other capture to finish")
    home.mkdir(mode=0o700)
    procs = []
    try:
        subprocess.run(["openssl", "req", "-x509", "-nodes", "-newkey", "rsa:2048", "-days", "1",
                        "-subj", "/CN=127.0.0.1", "-addext", "subjectAltName=IP:127.0.0.1",
                        "-keyout", "fixture.key", "-out", "fixture.crt"],
                       cwd=home, check=True, capture_output=True, timeout=20)
        (home / "fixtures.json").write_text(json.dumps({n: c.store for n, c in fixtures.build().items()}))
        server = subprocess.Popen([str(args.fixtureserver), "-fixtures", str(home / "fixtures.json"),
                                   "-cert", str(home / "fixture.crt"), "-key", str(home / "fixture.key"),
                                   "-log", str(home / "requests.log")], stdout=subprocess.PIPE, text=True)
        procs.append(server)
        origin = f"https://127.0.0.1:{int(server.stdout.readline())}"
        stub = OllamaStub()
        threading.Thread(target=stub.serve_forever, daemon=True).start()

        env = {"HOME": str(home), "PATH": "/usr/bin:/bin", "LANG": "en_US.UTF-8", "TERM": "xterm-256color",
               "COLORTERM": "truecolor", "SHELL": "/bin/sh", "PS1": "operator$ "}
        for name in CLUSTERS:
            kc = home / f"{name}.yaml"
            kc.write_text(f"""apiVersion: v1
kind: Config
clusters:
- name: {name}
  cluster:
    server: {origin}/{name}
    certificate-authority: fixture.crt
users:
- name: viewer
  user:
    token: demo-{name}
contexts:
- name: {name}
  context: {{cluster: {name}, user: viewer, namespace: default}}
current-context: {name}
""")
            kc.chmod(0o600)
        for kc in home.glob("*.yaml"):  # isolation guard: loopback fixture endpoints only
            servers = [l.split("server:")[1].strip() for l in kc.read_text().splitlines() if "server:" in l]
            assert servers and all(s.startswith("https://127.0.0.1:") for s in servers), (kc, servers)

        def config(*argv):
            subprocess.run([str(binary), "config", *argv], env=env, cwd=home, check=True,
                           capture_output=True, timeout=10)
        config("init")
        for i, name in enumerate(CLUSTERS):
            config("add", "--auto-connect", *(["--active"] if i == 0 else []), name, str(home / f"{name}.yaml"))

        term = Terminal(binary, ["--ai-provider", "ollama", "--ai-model", "demo-stub",
                                 "--ai-endpoint", f"http://127.0.0.1:{stub.server_port}"], env, home)
        procs.append(term)
        rec = Recorder(term, Renderer(args.font))
        k = {"up": b"\x1b[A", "down": b"\x1b[B", "esc": b"\x1b", "enter": b"\r"}

        def palette(cmd):
            term.send(b":")
            rec.shot(250, settle=0.3)
            rec.type(cmd)
            term.send(k["enter"])

        # 1 Fleet overview
        rec.scene("Fleet overview — three clusters, one terminal")
        term.wait("Resource explorer")
        term.send(b"o")
        term.wait("Metrics coverage  3/3")
        rec.shot(3200, settle=1.0)
        term.send(b"f")  # full width for the views below

        # 2 Kubernetes topology
        rec.scene("Live Kubernetes topology — read-only watches")
        palette("topology")
        term.wait("LIVE", "eu-worker-1")
        rec.shot(3400, settle=1.0)

        # 3 VM topology
        term.send(k["esc"])
        term.wait("Fleet overview")
        rec.scene("Virtual machines — KubeVirt hosts and VMs")
        palette("vm-topology")
        term.wait("VM Topology", "virt-host-1")
        rec.shot(3400, settle=1.0)

        # 4 GPU topology
        term.send(k["esc"])
        term.wait("Fleet overview")
        rec.scene("GPU topology — advertised GPUs and their workloads", "EXPERIMENTAL")
        palette("gpu-topology")
        term.wait("GPU Topology", "gpu-node-1")
        rec.shot(3600, settle=1.0)

        # 5 Diagnostics
        term.send(k["esc"])
        term.wait("Fleet overview")
        rec.scene("Diagnostics — evidence-based findings with read-only next steps")
        palette("diagnose")
        term.wait("read-only diagnostics", "pod-failing")
        rec.shot(3000, settle=1.5)
        for _ in range(6):  # to prod-eu payments-api pod-failing
            term.send(k["down"])
            rec.shot(160, settle=0.15)
        term.wait("payments-api")
        term.send(k["enter"])
        rec.shot(3400, settle=1.0)

        # 6 AI consent and interpretation
        rec.scene("AI consent — preview the exact, pseudonymized payload first", "SIMULATED AI ANSWER")
        term.send(b"a")
        rec.shot(3800, settle=1.0)
        term.send(k["enter"])
        rec.shot(900, settle=0.3)
        rec.scene("AI interpretation — cited, unverified, never executed", "SIMULATED AI ANSWER")
        term.wait("Observed", "Likely causes", timeout=20)
        rec.shot(4800, settle=0.8)

        # 7 Operator shell
        term.send(k["esc"])
        term.pump(0.6)
        rec.scene("Operator shell — your shell, outside the read-only boundary", "LOCAL SHELL")
        term.send(b"!")
        term.wait("OPERATOR SHELL")
        rec.shot(3200, settle=0.6)
        term.send(k["enter"])
        term.wait("operator$")
        rec.shot(600, settle=0.4)
        rec.type("echo $OK2_OPERATOR_SHELL\r", ms=60)
        rec.shot(1400, settle=0.5)
        rec.type("exit\r", ms=60)
        term.wait("Back in OK Fleet")
        rec.shot(2600, settle=0.8)
        term.close()
        procs.remove(term)

        server.send_signal(signal.SIGTERM)
        server.wait(timeout=5)
        procs.remove(server)
        stub.shutdown()
        audit(home, stub)
        return rec.frames
    finally:
        for p in procs:
            try:
                p.close() if isinstance(p, Terminal) else p.kill()
            except Exception:
                pass
        shutil.rmtree(home, ignore_errors=True)


def audit(home, stub):
    lines = (home / "requests.log").read_text().splitlines()
    assert lines, "no fixture requests recorded"
    for line in lines:
        method, path = line.split(" ", 1)
        assert method == "GET", line
        assert path.split("/")[1] in CLUSTERS, line
    assert len(stub.bundles) == 1, stub.bundles
    print(f"audit: {len(lines)} requests, all GET to fixture clusters; 1 AI bundle to the loopback stub "
          f"(share level {stub.bundles[0]['share_level']})")


def write(frames, out, width):
    out.mkdir(parents=True, exist_ok=True)
    scale = width / frames[0][0].width
    size = (width, round(frames[0][0].height * scale) // 2 * 2)
    imgs = [f.resize(size, Image.LANCZOS) for f, _ in frames]
    durations = [ms for _, ms in frames]
    imgs[0].save(out / "ok2-demo-poster.png", optimize=True)
    sample = imgs[::max(1, len(imgs) // 12)]
    sheet = Image.new("RGB", (size[0], size[1] * len(sample)))
    for i, im in enumerate(sample):
        sheet.paste(im, (0, i * size[1]))
    pal = sheet.quantize(colors=192, method=Image.Quantize.MEDIANCUT)
    gif = [im.quantize(palette=pal, dither=Image.Dither.NONE) for im in imgs]
    gif[0].save(out / "ok2-demo.gif", save_all=True, append_images=gif[1:], duration=durations, loop=0,
                optimize=True, disposal=1)
    import imageio_ffmpeg
    with tempfile.TemporaryDirectory() as tmp:
        lst = []
        for i, (im, ms) in enumerate(zip(imgs, durations)):
            p = Path(tmp) / f"{i:04d}.png"
            im.save(p)
            lst.append(f"file '{p}'\nduration {ms / 1000:.3f}")
        lst.append(f"file '{Path(tmp) / f'{len(imgs) - 1:04d}.png'}'")
        (Path(tmp) / "list.txt").write_text("\n".join(lst) + "\n")
        subprocess.run([imageio_ffmpeg.get_ffmpeg_exe(), "-y", "-loglevel", "error", "-f", "concat", "-safe", "0",
                        "-i", str(Path(tmp) / "list.txt"), "-vf", "fps=25,format=yuv420p", "-c:v", "libx264",
                        "-preset", "slow", "-crf", "22", "-movflags", "+faststart", str(out / "ok2-demo.mp4")],
                       check=True, timeout=300)
    print(f"{len(imgs)} frames, {sum(durations) / 1000:.1f}s, {size[0]}x{size[1]}")


def main():
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("--binary", required=True)
    p.add_argument("--expect-sha256", default="")
    p.add_argument("--fixtureserver", required=True)
    p.add_argument("--font", required=True)
    p.add_argument("--output", type=Path, required=True)
    p.add_argument("--width", type=int, default=1100)
    args = p.parse_args()
    write(run(args), args.output, args.width)


if __name__ == "__main__":
    main()
