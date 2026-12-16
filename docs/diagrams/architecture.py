"""Generates the three README overview images as HTML:
  architecture  agent -> message-mcp -> every messaging app
  modes         local vs cloud
  variants      full vs lite
Render each with render.js (sizes in overview.sizes)."""
from panel_kit import *

SIZES = {}
CORE = [n for n in NETS if n not in OPTIONAL]


def card(x, y, w, h, tag):
    tw = len(tag) * 8.5 + 20
    return (f'<rect x="{x}" y="{y}" width="{w}" height="{h}" fill="{BK}" stroke="{CY}" stroke-width="1.5"/>'
            f'<rect x="{x+.75}" y="{y+.75}" width="{tw:.0f}" height="24" fill="{CY}"/>' + T(x + 10, y + 18, tag, 13, BK, weight=700, mono=True))


def label(x, y, t, size=14, c=WH, anchor="middle", w=600, mono=False):
    return T(x, y, t, size, c, anchor, w, mono)


def node(cx, y, icon, t, sub=None, s=52, c=CY):
    out = (L._I("laptop", cx - s / 2, y, s, c) if icon == "pc" else I(icon, cx - s / 2, y, s, c)) + label(cx, y + s + 26, t, 16, WH, w=700)
    return out + (label(cx, y + s + 46, sub, 12, GR, w=400, mono=True) if sub else "")


def mini_apps(x, y, s=30, gap=8):
    picks = ["whatsapp", "telegram", "instagram", "linkedin"]
    return "".join(logo(n, x + (i % 2) * (s + gap), y + (i // 2) * (s + gap), s) for i, n in enumerate(picks))


def fact(x, y, icon, t):
    return I(icon, x, y - 18, 22, CY) + label(x + 34, y, t, 15, WH, "start", 500)


# ---------- 1. architecture ----------
B = [title("One server, every messaging app", "ARCHITECTURE")]
B.append(box(60, 160, 200, 230, CY, "AGENT") + node(160, 215, "bot", "Agent", "Claude, ChatGPT, ...", 64))
B.append(arrow(266, 275, 404, 275, CY, both=True) + chip(335, 258, "MCP", CY))
B.append(box(410, 140, 400, 270, CY, "MESSAGE-MCP"))
B.append(I("shield", 450, 205, 52, CY) + label(520, 228, "policy gate", 20, WH, "start", 700) + label(520, 252, "every send checked", 13, GR, "start", 400, True))
B.append(I("lock", 450, 300, 52, CY) + label(520, 323, "encrypted storage", 20, WH, "start", 700) + label(520, 347, "sessions and messages", 13, GR, "start", 400, True))
B.append(arrow(816, 275, 944, 275, CY, both=True))
for i, n in enumerate(NETS):
    x = 975 + (i % 5) * 112; y = 150 + (i // 5) * 140
    B.append(logo(n, x, y, 64, n in OPTIONAL) + label(x + 32, y + 90, name(n), 12, GR if n in OPTIONAL else WH, w=600))
B.append(logo("signal", 60, 450, 18, True) + label(88, 464, "OPTIONAL: BUILD FROM SOURCE", 12, GR, "start", 700, True))
SIZES["architecture"] = page("architecture", 1580, 500, "".join(B))

# ---------- 2. local vs cloud ----------
B = [title("Local or cloud", "SAME BINARY, TWO PLACES TO RUN IT")]
cards = [
    ("LOCAL", 60, [("bot", "Agent", "your MCP client"), ("pc", "message-mcp", "on your computer")], "stdio",
     [("user", "Just you"), ("clock", "Runs while your client is open"), ("key", "Key in your OS keychain"), ("home", "Sends from your home IP")]),
    ("CLOUD", 810, [("bot", "Agent", "any MCP client"), ("shield", "SealGate", "or OAuth"), ("server", "message-mcp", "on a server")], "HTTPS",
     [("user", "Many users, each kept apart"), ("power", "Always on"), ("key", "Key in a server secret"), ("globe", "Sends from one static IP")]),
]
for tag, x0, nodes, link, facts in cards:
    B.append(card(x0, 120, 710, 420, tag))
    n = len(nodes) + 1
    step = 620 / n
    xs = [x0 + 45 + step * (i + .5) for i in range(n)]
    for i, (ic, t, sub) in enumerate(nodes):
        B.append(node(xs[i], 185, ic, t, sub))
    B.append(mini_apps(xs[-1] - 34, 180) + label(xs[-1], 286, "your apps", 16, WH, w=700))
    for i in range(n - 1):
        a, b = xs[i] + 52, xs[i + 1] - 52
        dash = 'stroke-dasharray="8 6"' if tag == "CLOUD" and i == 1 else ""
        B.append(arrow(a, 211, b, 211, CY, 2.5, both=True, dash=dash))
        if (tag == "LOCAL" and i == 0) or (tag == "CLOUD" and i == 1):
            B.append(chip((a + b) / 2, 190, link, CY))
    B.append(f'<path d="M{x0+30} 335H{x0+680}" stroke="{G2}"/>')
    for i, (ic, t) in enumerate(facts):
        B.append(fact(x0 + 50, 385 + i * 44, ic, t))
SIZES["modes"] = page("modes", 1580, 580, "".join(B))

# ---------- 3. full vs lite ----------
B = [title("Full or lite", "SAME TOOLS AND POLICY · LITE LEAVES OUT TELEGRAM AND LINE")]
MAXW, MAXMB = 400, 89
for tag, x0, dl, disk, drop in (("FULL", 60, 29, 89, set()), ("LITE", 810, 18, 50, FULL_ONLY)):
    B.append(card(x0, 120, 710, 380, tag))
    for i, n in enumerate(CORE):
        x = x0 + 60 + (i % 4) * 150; y = 165 + (i // 4) * 105
        gone = n in drop
        B.append(logo(n, x + 38, y, 56, gone) + label(x + 66, y + 78, name(n), 12, GR if gone else WH, w=600))
        if gone:
            B.append(f'<path d="M{x+40} {y+54}L{x+92} {y+2}" stroke="{RD}" stroke-width="3"/>')
    for j, (what, mb, full_mb) in enumerate((("download", dl, 29), ("on disk", disk, 89))):
        y = 400 + j * 44
        w = MAXW * mb / MAXMB
        B.append(label(x0 + 40, y + 15, what, 13, GR, "start", 500, True))
        B.append(f'<rect x="{x0+140}" y="{y}" width="{w:.0f}" height="22" fill="{CY if tag == "FULL" else GN}"/>')
        txt = f"{mb} MB" + ("" if tag == "FULL" else f"  ({round(100 - 100 * mb / full_mb)}% smaller)")
        B.append(label(x0 + 152 + w, y + 16, txt, 14, WH, "start", 700, True))
B.append(logo("signal", 60, 528, 22, True) + logo("slack", 88, 528, 22, True)
         + label(122, 544, "Signal and Slack are optional extras in either build (build from source)", 13, GR, "start", 500, True))
SIZES["variants"] = page("variants", 1580, 580, "".join(B))

open(os.path.join(HERE, "overview.sizes"), "w").write("".join(f"{k} {w} {h}\n" for k, (w, h) in SIZES.items()))
