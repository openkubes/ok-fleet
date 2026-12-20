#!/usr/bin/env python3
"""Generate the README hero banner (light and dark SVG, plus PNG renderings).

Usage: python3 scripts/demo/banner.py docs/assets   (PNG needs: pip install resvg-py)
"""
import sys
from pathlib import Path

W, H = 1280, 360
THEMES = {
    "dark": dict(bg0="#0d1117", bg1="#121b2b", title="#f8fafc", text="#cbd5e1", muted="#94a3b8",
                 chip="#1b2433", chip_line="#2b3a50", win="#0b1220", win_line="#2b3a50", bar="#1e293b",
                 k8s="#5eead4", vm="#60a5fa", gpu="#fb923c", ai="#c4b5fd"),
    "light": dict(bg0="#f8fafc", bg1="#e8f0fa", title="#0f172a", text="#334155", muted="#64748b",
                  chip="#ffffff", chip_line="#cbd5e1", win="#ffffff", win_line="#cbd5e1", bar="#e2e8f0",
                  k8s="#0d9488", vm="#2563eb", gpu="#ea580c", ai="#7c3aed"),
}
SANS = "Inter, 'Helvetica Neue', Helvetica, Arial, sans-serif"
MONO = "'SFMono-Regular', Menlo, Consolas, 'DejaVu Sans Mono', monospace"
PILLARS = (("k8s", "Kubernetes", 136), ("vm", "Virtual Machines", 178), ("gpu", "GPUs", 86), ("ai", "AI diagnostics", 160))


def svg(t):
    chips, x = [], 280
    for key, label, w in PILLARS:
        chips.append(f'<rect x="{x}" y="226" width="{w:.0f}" height="34" rx="17" fill="{t["chip"]}" stroke="{t["chip_line"]}"/>'
                     f'<circle cx="{x + 17}" cy="243" r="5" fill="{t[key]}"/>'
                     f'<text x="{x + 29}" y="248.5" font-family="{SANS}" font-size="15" font-weight="600" fill="{t["text"]}">{label}</text>')
        x += w + 10
    # abstract emblem: four tiles, one per pillar
    emblem = "".join(f'<rect x="{72 + (i % 2) * 64}" y="{118 + (i // 2) * 64}" width="56" height="56" rx="12" fill="{t[k]}"/>'
                     for i, (k, _, _) in enumerate(PILLARS))
    # stylized terminal: three clusters of nodes
    term = [f'<rect x="930" y="62" width="290" height="236" rx="14" fill="{t["win"]}" stroke="{t["win_line"]}"/>',
            f'<rect x="930" y="62" width="290" height="30" rx="14" fill="{t["bar"]}"/>',
            f'<rect x="930" y="80" width="290" height="12" fill="{t["bar"]}"/>']
    term += [f'<circle cx="{950 + i * 16}" cy="77" r="4.5" fill="{t["muted"]}" opacity="0.6"/>' for i in range(3)]
    term.append(f'<text x="1206" y="82" text-anchor="end" font-family="{MONO}" font-size="12" fill="{t["muted"]}">ok2</text>')
    for col, key in enumerate(("k8s", "vm", "gpu")):
        cx = 948 + col * 90
        term.append(f'<rect x="{cx}" y="108" width="76" height="16" rx="4" fill="{t[key]}" opacity="0.9"/>')
        for row in range(3):
            y = 134 + row * 50
            term.append(f'<rect x="{cx}" y="{y}" width="76" height="40" rx="6" fill="none" stroke="{t["win_line"]}"/>')
            fill = 18 + ((col * 3 + row) * 17) % 40
            term.append(f'<rect x="{cx + 8}" y="{y + 9}" width="60" height="5" rx="2.5" fill="{t["bar"]}"/>'
                        f'<rect x="{cx + 8}" y="{y + 9}" width="{fill}" height="5" rx="2.5" fill="{t[key]}"/>')
            for d in range(3 - (row + col) % 2):
                term.append(f'<circle cx="{cx + 12 + d * 12}" cy="{y + 27}" r="3.5" fill="{t[key if d else "ai"]}"/>')
    return f'''<svg xmlns="http://www.w3.org/2000/svg" width="{W}" height="{H}" viewBox="0 0 {W} {H}" role="img" aria-labelledby="title desc">
<title id="title">OpenKubes Fleet</title>
<desc id="desc">One Terminal. Any Cluster. See your fleet in motion. Kubernetes, virtual machines, GPUs and AI diagnostics in a read-only terminal. By Kubernauts GmbH.</desc>
<defs><linearGradient id="bg" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="{t["bg0"]}"/><stop offset="1" stop-color="{t["bg1"]}"/></linearGradient></defs>
<rect width="{W}" height="{H}" rx="18" fill="url(#bg)"/>
{emblem}
<text x="276" y="150" font-family="{SANS}" font-size="62" font-weight="800" letter-spacing="-1" fill="{t["title"]}">OpenKubes Fleet</text>
<text x="280" y="196" font-family="{SANS}" font-size="25" font-weight="500" fill="{t["text"]}">One Terminal. Any Cluster. See your fleet in motion.</text>
{"".join(chips)}
<text x="280" y="314" font-family="{MONO}" font-size="15" fill="{t["muted"]}">$ ok2  ·  read-only  ·  agentless  ·  Apache-2.0</text>
<text x="1220" y="330" text-anchor="end" font-family="{SANS}" font-size="14" fill="{t["muted"]}">by Kubernauts GmbH</text>
{"".join(term)}
</svg>
'''


def main():
    out = Path(sys.argv[1])
    out.mkdir(parents=True, exist_ok=True)
    for name, theme in THEMES.items():
        text = svg(theme)
        (out / f"hero-{name}.svg").write_text(text, encoding="utf-8")
        try:
            import resvg_py
        except ImportError:
            continue
        png = resvg_py.svg_to_bytes(svg_string=text, width=W * 2, height=H * 2,
                                    sans_serif_family="Helvetica Neue", monospace_family="Menlo")
        (out / f"hero-{name}.png").write_bytes(bytes(png))


if __name__ == "__main__":
    main()
