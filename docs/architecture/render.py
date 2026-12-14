# SPDX-License-Identifier: AGPL-3.0-or-later
"""Render the README architecture diagram: python3 docs/architecture/render.py"""

from pathlib import Path

OUT = Path(__file__).parent
W, H = 1200, 860
FONT = "Inter, -apple-system, 'Segoe UI', Helvetica, Arial, sans-serif"

THEMES = {
    "light": {
        "bg": "#f8fafc", "box": "#ffffff", "box_stroke": "#c9d1e8", "chip": "#f3f5fb", "chip_stroke": "#e4e8f4",
        "title": "#101a37", "text": "#313e6b", "muted": "#7283b8",
        "accent": "#9333ea", "accent_soft": "#faf5ff", "accent_chip": "#f3e8ff", "accent_text": "#6b21a8",
        "manage": "#313e6b", "tunnel": "#a855f7", "tunnel_text": "#9333ea", "traffic": "#7283b8",
    },
    "dark": {
        "bg": "#0d142c", "box": "#141c3a", "box_stroke": "#313e6b", "chip": "#18213f", "chip_stroke": "#222c52",
        "title": "#f3f5fb", "text": "#c9d1e8", "muted": "#7283b8",
        "accent": "#c084fc", "accent_soft": "#1c1640", "accent_chip": "#2a1d52", "accent_text": "#e9d5ff",
        "manage": "#c9d1e8", "tunnel": "#c084fc", "tunnel_text": "#e9d5ff", "traffic": "#7283b8",
    },
}


def esc(s):
    return s.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;")


def text(x, y, s, size, fill, weight=400, anchor="middle"):
    return (f'<text x="{x}" y="{y}" font-family="{FONT}" font-size="{size}" font-weight="{weight}" '
            f'fill="{fill}" text-anchor="{anchor}">{esc(s)}</text>')


def rect(x, y, w, h, fill, stroke, r=12, dash=None, sw=1.5):
    d = f' stroke-dasharray="{dash}"' if dash else ""
    return f'<rect x="{x}" y="{y}" width="{w}" height="{h}" rx="{r}" fill="{fill}" stroke="{stroke}" stroke-width="{sw}"{d}/>'


def chip(t, x, y, w, label, sub=None, accent=False, dash=None):
    fill, stroke, fg = (t["accent_chip"], t["accent"], t["accent_text"]) if accent else (t["chip"], t["chip_stroke"], t["text"])
    h = 46 if sub else 34
    out = [rect(x, y, w, h, fill, stroke, r=8, dash=dash, sw=1.2)]
    if sub:
        out.append(text(x + w / 2, y + 19, label, 13, fg, 600))
        out.append(text(x + w / 2, y + 36, sub, 11, t["muted"]))
    else:
        out.append(text(x + w / 2, y + 22, label, 13, fg, 600))
    return out


def arrow(x1, y1, x2, y2, color, marker, dash=None, both=False):
    d = f' stroke-dasharray="{dash}"' if dash else ""
    start = f' marker-start="url(#{marker}-start)"' if both else ""
    return (f'<line x1="{x1}" y1="{y1}" x2="{x2}" y2="{y2}" stroke="{color}" stroke-width="2"{d}'
            f'{start} marker-end="url(#{marker})"/>')


def markers(t):
    out = ["<defs>"]
    for name, color in (("manage", t["manage"]), ("tunnel", t["tunnel"]), ("traffic", t["traffic"])):
        out.append(f'<marker id="{name}" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" '
                   f'orient="auto"><path d="M0,0 L10,5 L0,10 z" fill="{color}"/></marker>')
        out.append(f'<marker id="{name}-start" viewBox="0 0 10 10" refX="1" refY="5" markerWidth="7" markerHeight="7" '
                   f'orient="auto"><path d="M10,0 L0,5 L10,10 z" fill="{color}"/></marker>')
    out.append("</defs>")
    return out


def location(t, x, y, name, kind, top_label, top_sub, gateway, runner=False):
    w, h = 340, 250
    out = [rect(x, y, w, h, t["box"], t["box_stroke"])]
    out.append(text(x + 18, y + 28, name, 15, t["title"], 700, "start"))
    out.append(text(x + 18, y + 47, kind, 12, t["muted"], 400, "start"))
    out += chip(t, x + 18, y + 62, w - 36, top_label, top_sub)
    cw = (w - 36 - 16) / 3
    for i, label in enumerate(("Apps", "Databases", "Volumes")):
        out += chip(t, x + 18 + i * (cw + 8), y + 122, cw, label)
    if runner:
        out += chip(t, x + 18, y + 162, w - 36, "Build runner (optional)", dash="5 4")
    out += chip(t, x + 18, y + 200, w - 36, gateway, accent=True)
    return out


def render(t):
    out = [f'<svg xmlns="http://www.w3.org/2000/svg" width="{W}" height="{H}" viewBox="0 0 {W} {H}" role="img" '
           f'aria-label="Miabi architecture: one control plane managing several locations">']
    out += markers(t)
    out.append(rect(0, 0, W, H, t["bg"], t["bg"], r=16))

    out.append(rect(250, 28, 700, 92, t["box"], t["box_stroke"]))
    out.append(text(600, 50, "Your team", 15, t["title"], 700))
    cw = (700 - 36 - 5 * 8) / 6
    team = (("Web console", "browser"), ("CLI", "terminal · CI"), ("REST API", "scripts"),
            ("Terraform", "infra as code"), ("MCP", "AI agents"), ("GitOps", "manifests in Git"))
    for i, (label, sub) in enumerate(team):
        out += chip(t, 268 + i * (cw + 8), 62, cw, label, sub)

    out.append(arrow(600, 120, 600, 166, t["manage"], "manage"))
    out.append(text(612, 148, "HTTPS", 11, t["muted"], 400, "start"))

    cx, cy, cwid, chgt = 150, 168, 900, 196
    out.append(rect(cx, cy, cwid, chgt, t["accent_soft"], t["accent"], sw=2))
    out.append(text(cx + 22, cy + 32, "Miabi control plane", 17, t["title"], 700, "start"))
    out.append(text(cx + 22, cy + 52, "One Go binary holds the desired state, the API and the console", 12, t["muted"], 400, "start"))
    half = (cwid - 44 - 24) / 2
    lw = (half - 16) / 3
    for i, (label, sub) in enumerate((("REST API", "OpenAPI"), ("Web console", "embedded"), ("Worker", "deploys · backups"))):
        out += chip(t, cx + 22 + i * (lw + 8), cy + 70, lw, label, sub)
    rx = cx + 22 + half + 24
    for i, (label, sub) in enumerate((("PostgreSQL", "state"), ("Redis", "queue · cache"), ("Registry", "images"))):
        out += chip(t, rx + i * (lw + 8), cy + 70, lw, label, sub)
    out += chip(t, cx + 22, cy + 134, cwid - 44, "Gateway · TLS for the console, the API and default-location apps", accent=True)

    ly = 470
    xs = (30, 430, 830)
    out += location(t, xs[0], ly, "Location · default", "Docker on the control-plane host", "Local Docker socket", "no agent needed",
                    "Gateway · shared with the control plane")
    out += location(t, xs[1], ly, "Location · paris", "Standalone node, any provider", "Miabi agent", "dials out to the control plane",
                    "Gateway · TLS + routing", runner=True)
    out += location(t, xs[2], ly, "Location · frankfurt", "Swarm cluster, managers + workers", "Miabi agent", "dials out to the control plane",
                    "Gateway · TLS + routing")

    out.append(arrow(200, cy + chgt + 2, 200, ly - 2, t["manage"], "manage", both=True))
    for x in (600, 1000):
        out.append(arrow(x, ly - 2, x, cy + chgt + 2, t["tunnel"], "tunnel", dash="7 5"))
    for x in (612, 1012):
        out.append(text(x, 424, "outbound tunnel", 11, t["tunnel_text"], 600, "start"))

    uy = 770
    out.append(rect(250, uy, 700, 52, t["box"], t["box_stroke"]))
    out.append(text(600, uy + 31, "End users → your apps' domains", 15, t["title"], 700))
    for x in xs:
        mid = x + 170
        out.append(arrow(mid if mid == 600 else (mid + 600) / 2, uy - 2, mid, ly + 250 + 2, t["traffic"], "traffic"))
    out.append(text(612, 748, "app traffic goes straight to each location", 11, t["muted"], 400, "start"))

    lx, lyy = 30, 30
    for i, (label, key, dash) in enumerate((("management", "manage", None), ("agent tunnel", "tunnel", "7 5"), ("app traffic", "traffic", None))):
        y = lyy + 18 + i * 22
        d = f' stroke-dasharray="{dash}"' if dash else ""
        out.append(f'<line x1="{lx}" y1="{y}" x2="{lx + 34}" y2="{y}" stroke="{t[key]}" stroke-width="2"{d}/>')
        out.append(text(lx + 44, y + 4, label, 11, t["muted"], 400, "start"))

    out.append("</svg>")
    return "\n".join(out) + "\n"


for name, theme in THEMES.items():
    (OUT / f"architecture-{name}.svg").write_text(render(theme), encoding="utf-8")
