#!/usr/bin/env python3
"""Generate the README hero banner (light and dark SVG, plus PNG renderings).

The design is the owner's hero (ok-fleet-hero.svg); this script only adds the
matching light theme and the PNG renderings.

Usage: python3 scripts/demo/banner.py docs/assets   (PNG needs: pip install resvg-py)
"""
import sys
from pathlib import Path

W, H = 1200, 420
HEADLINE = "OpenKubes Fleet"
THEMES = {
    "dark": dict(bg="#0d1926", title="#ffffff", sub="#b4c6d8", rule="#304255",
                 k8s="#60a5fa", vm="#2dd4bf", gpu="#a3e635", ai="#c4b5fd"),
    "light": dict(bg="#f8fafc", title="#0f172a", sub="#475569", rule="#cbd5e1",
                  k8s="#2563eb", vm="#0d9488", gpu="#4d7c0f", ai="#7c3aed"),
}


def svg(t):
    return f'''<svg xmlns="http://www.w3.org/2000/svg" width="{W}" height="{H}" viewBox="0 0 {W} {H}" role="img" aria-labelledby="title desc">
<title id="title">{HEADLINE}</title>
<desc id="desc">One Terminal. Any Cluster. See your fleet in motion. Kubernetes, Virtual Machines, GPUs, AI. Observe. Understand. Operate. Apache-2.0, an open-source project by Kubernauts GmbH.</desc>
<rect width="{W}" height="{H}" rx="24" fill="{t["bg"]}"/>
<g font-family="Arial, Helvetica, sans-serif" text-anchor="middle"><text x="600" y="72" font-size="46" font-weight="700" fill="{t["title"]}">{HEADLINE}</text><text x="600" y="112" font-size="23" fill="{t["sub"]}">One Terminal. Any Cluster. See your fleet in motion.</text>
<g fill="none" stroke-width="4" stroke-linecap="round" stroke-linejoin="round">
<g transform="translate(150 193)" stroke="{t["k8s"]}"><rect x="-15" y="-35" width="30" height="25" rx="4"/><path d="M0 -10 V5 M-40 20 V5 H40 V20"/><rect x="-55" y="20" width="30" height="25" rx="4"/><rect x="25" y="20" width="30" height="25" rx="4"/></g>
<g transform="translate(450 193)" stroke="{t["vm"]}"><rect x="-45" y="-35" width="90" height="32" rx="6"/><rect x="-45" y="10" width="90" height="32" rx="6"/><path d="M-30 -19h2 M-30 26h2 M-10 -19h38 M-10 26h38"/></g>
<g transform="translate(750 193)" stroke="{t["gpu"]}"><rect x="-35" y="-35" width="70" height="70" rx="8"/><rect x="-18" y="-18" width="36" height="36" rx="4"/><path d="M-20 -35v-12 M0 -35v-12 M20 -35v-12 M-20 35v12 M0 35v12 M20 35v12 M-35 -20h-12 M-35 0h-12 M-35 20h-12 M35 -20h12 M35 0h12 M35 20h12"/></g>
<g transform="translate(1050 193)" stroke="{t["ai"]}"><path d="M0 -34 C-15 -49 -38 -33 -34 -15 C-53 -5 -47 20 -30 24 C-30 44 -8 48 0 32 C8 48 30 44 30 24 C47 20 53 -5 34 -15 C38 -33 15 -49 0 -34 V32 M-34 -15h16v15 M34 -15H18v15 M-30 24h15v-10 M30 24H15v-10"/><circle cx="-18" cy="4" r="4"/><circle cx="18" cy="4" r="4"/></g></g>
<g fill="{t["title"]}" font-size="22" font-weight="600"><text x="150" y="270">Kubernetes</text><text x="450" y="270">Virtual Machines</text><text x="750" y="270">GPUs</text><text x="1050" y="270">AI</text></g><path d="M60 300H1140" stroke="{t["rule"]}"/><text x="600" y="348" fill="{t["title"]}" font-size="30" font-weight="700">Observe. Understand. Operate.</text><text x="600" y="389" fill="{t["sub"]}" font-size="18">Apache-2.0 · An open-source project by Kubernauts GmbH</text></g></svg>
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
        png = resvg_py.svg_to_bytes(svg_string=text, width=W * 2, height=H * 2, sans_serif_family="Arial")
        (out / f"hero-{name}.png").write_bytes(bytes(png))


if __name__ == "__main__":
    main()
