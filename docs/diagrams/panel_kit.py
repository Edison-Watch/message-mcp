"""Shared Hackbox drawing helpers for the README panels and the architecture diagram."""
import os, icons_lib as L
from icons_lib import I, E, defs
L.KEEP.add("whatsapp")
HERE = os.path.dirname(os.path.abspath(__file__))
BK, GR, CY, WH, G2, G3, GN, RD, AM = "#000000", "#9BA4A6", "#C3FFFD", "#FFFFFF", "#383838", "#1C1C1C", "#00C781", "#FF3B4D", "#F5B041"
MONO = "'JetBrains Mono','IBM Plex Mono',ui-monospace,Menlo,monospace"

def T(x, y, t, size=14, fill=GR, anchor="start", weight=400, mono=False):
    f = f"font-family:{MONO};" if mono else ""
    return f'<text x="{x}" y="{y}" text-anchor="{anchor}" style="{f}font-size:{size}px;font-weight:{weight};fill:{fill}">{t}</text>'

def box(x, y, w, h, stroke=CY, tag=None, sw=1.5, fill=BK):
    s = f'<rect x="{x}" y="{y}" width="{w}" height="{h}" fill="{fill}" stroke="{stroke}" stroke-width="{sw}"/>'
    if tag is not None:
        tw, th = w * .4, max(h * .1, 16)
        s += f'<rect x="{x+sw/2}" y="{y+sw/2}" width="{tw:.1f}" height="{th:.1f}" fill="{CY}"/>'
        if tag: s += T(x + 8, y + th / 2 + 5, tag, 11, BK, weight=700, mono=True)
    return s

WA = lambda x, y, s: E("whatsapp", x, y, s)
def arrow(x1, y1, x2, y2, c=CY, w=2.5, both=False, dash=""):
    return f'<path d="M{x1} {y1}L{x2} {y2}" stroke="{c}" stroke-width="{w}" fill="none" {dash} marker-end="url(#m{c[1:]})"' + (f' marker-start="url(#m{c[1:]})"' if both else "") + "/>"
def chip(x, y, t, c=CY, fill=BK, anchor="middle", icon=None):
    w = len(t) * 8 + 26 + (22 if icon else 0); rx = {"middle": x - w / 2, "start": x, "end": x - w}[anchor]
    s = f'<rect x="{rx:.0f}" y="{y-17}" width="{w:.0f}" height="26" fill="{fill}" stroke="{c}"/>'
    tx = rx + 13
    if icon: s += I(icon, rx + 9, y - 13, 18, c); tx += 22
    return s + T(tx, y + 1, t, 13, c, weight=700, mono=True)
def title(t, sub):
    return (f'<rect x="36" y="26" width="34" height="34" fill="none" stroke="{CY}" stroke-width="2"/><rect x="37" y="27" width="13.6" height="3.4" fill="{CY}"/>'
            + T(86, 52, t, 26, WH, weight=800) + T(88, 76, sub, 12, GR, weight=600, mono=True))
def page(name, W, H, body):
    marks = "".join(f'<marker id="m{c[1:]}" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse"><path d="M0,0L10,5L0,10z" fill="{c}"/></marker>' for c in (CY, GR, GN, RD))
    dots = "".join(f'<rect x="{x}" y="{y}" width="2" height="2" fill="{CY}" opacity=".45"/>' for x in range(50, W, 50) for y in range(100, H, 50) if (x * 7 + y * 3) % 11 == 0)
    html = f'''<!doctype html><html><head><meta charset="utf-8"><style>body{{margin:0;background:#000}}text{{font-family:Inter,Arial,sans-serif}}</style></head>
<body><svg width="{W}" height="{H}" viewBox="0 0 {W} {H}" xmlns="http://www.w3.org/2000/svg" style="display:block;background:#000"><defs>{defs}{marks}</defs>{dots}{body}</svg></body></html>'''
    open(os.path.join(HERE, f"{name}.html"), "w").write(html)
    return W, H


# ---------- brand logos (Simple Icons, CC0; see icons/brands/README.md) ----------
import json, re as _re
_BR = os.path.join(HERE, "icons", "brands")
BRANDS = json.load(open(os.path.join(_BR, "brands.json")))
NETS = ["whatsapp", "telegram", "googlemessages", "instagram", "messenger", "linkedin", "x", "line", "signal", "slack"]
FULL_ONLY = {"telegram", "line"}
OPTIONAL = {"signal", "slack"}

def logo(n, x, y, s=56, dim=False):
    """App-style tile: brand-colored rounded square with the white glyph. dim greys it out."""
    d = _re.search(r'<path d="([^"]+)"', open(os.path.join(_BR, n + ".svg")).read()).group(1)
    bg = "#" + BRANDS[n]["hex"]
    stroke = ""
    if bg.upper() == "#000000": bg, stroke = "#161616", ' stroke="#3a3a3a" stroke-width="1.5"'
    if dim: bg, stroke = "#141414", ' stroke="#333" stroke-width="1.5"'
    g = s * .56; o = (s - g) / 2
    return (f'<g opacity="{.55 if dim else 1}"><rect x="{x}" y="{y}" width="{s}" height="{s}" rx="{s*.24:.1f}" fill="{bg}"{stroke}/>'
            f'<svg x="{x+o:.1f}" y="{y+o:.1f}" width="{g:.1f}" height="{g:.1f}" viewBox="0 0 24 24"><path d="{d}" fill="{"#555" if dim else "#fff"}"/></svg></g>')
def name(n): return BRANDS[n]["title"]

# message-mcp's own logo: the SealGate catalog icon, one source for both
_MM = open(os.path.join(HERE, "..", "..", "sealgate", "message-mcp.svg")).read()
_MM_INNER = _re.search(r"<svg[^>]*>(.*)</svg>", _MM, _re.S).group(1)


def mm_logo(x, y, s=64, edge=True):
    """message-mcp logo at (x, y), s px square. edge draws a faint outline so the black tile reads on black."""
    e = f'<rect x="{x}" y="{y}" width="{s}" height="{s}" rx="{s*14/64:.1f}" fill="none" stroke="{CY}" stroke-opacity=".35" stroke-width="1.5"/>' if edge else ""
    return f'<svg x="{x}" y="{y}" width="{s}" height="{s}" viewBox="0 0 64 64">{_MM_INNER}</svg>' + e


def mm_logo_html(s=32):
    """The same logo as inline HTML, for the MacBook screen."""
    return _MM.replace("<svg ", f'<svg width="{s}" height="{s}" style="flex:none;border-radius:{s*14/64:.0f}px" ', 1)
