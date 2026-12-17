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
from macbook import macbook, claude_screen, DEVICE_W, DEVICE_H


def page_html(name, W, H, svg_body, html):
    """Like page(), plus absolutely positioned HTML (the MacBook frames) over the SVG."""
    page(name, W, H, svg_body)
    f = os.path.join(HERE, f"{name}.html")
    t = open(f).read().replace("<body><svg", '<body><div style="position:relative;width:%dpx;height:%dpx"><svg' % (W, H), 1)
    open(f, "w").write(t.replace("</svg></body>", "</svg>" + html + "</div></body>"))
    return W, H


def cloud(x, y, w, h):
    """Cloud outline: union of a rounded base and four circles, stroked once around the outside."""
    parts = [f'<rect x="{x+.1*w:.0f}" y="{y+.45*h:.0f}" width="{.8*w:.0f}" height="{.55*h:.0f}" rx="{.27*h:.0f}"/>']
    for cx, cy, r in ((.25, .58, .3), (.46, .4, .4), (.69, .46, .33), (.84, .68, .26)):
        parts.append(f'<circle cx="{x+cx*w:.0f}" cy="{y+cy*h:.0f}" r="{r*h:.0f}"/>')
    shapes = "".join(parts)
    return (f'<g fill="none" stroke="{CY}" stroke-width="5">{shapes}</g>'
            f'<g fill="#050b0b" stroke="none">{shapes}</g>')


def apps(x, cy, s=44, gap=10):
    out = ""
    for i, n in enumerate(CORE):
        out += logo(n, x + (i % 4) * (s + gap), cy - s - gap / 2 + (i // 4) * (s + gap), s)
    return out


LW = 400; LH = LW * DEVICE_H / DEVICE_W
rows = [("LOCAL", "JUST YOU · RUNS WHILE YOUR CLIENT IS OPEN · YOUR HOME IP", 130,
         "Tell Sam on WhatsApp I'm 10 min late", "message-mcp · messages_send ✓", "Sent to Sam on WhatsApp."),
        ("CLOUD", "MANY USERS, EACH KEPT APART · ALWAYS ON · ONE STATIC IP", 540,
         "Reply to Maya on LinkedIn: Thursday works", "message-mcp · messages_reply ✓", "Replied to Maya on LinkedIn.")]
B = [title("Local or cloud", "SAME MESSAGE-MCP, TWO PLACES TO RUN IT")]
H_ = ""
AX = 1300  # apps column
for tag, sub, y0, u, tool, rep in rows:
    tw = len(tag) * 8.5 + 20
    B.append(f'<rect x="60" y="{y0}" width="{tw:.0f}" height="24" fill="{CY}"/>' + T(70, y0 + 18, tag, 13, BK, weight=700, mono=True)
             + T(80 + tw, y0 + 18, sub, 12, GR, weight=600, mono=True))
    top = y0 + 44
    mid = top + LH / 2
    if tag == "LOCAL":
        H_ += macbook(60, top, LW, claude_screen(u, tool, rep), uid=tag.lower(), chassis="silver")
    else:  # the agent can live anywhere: just the robot
        B.append(node(60 + LW / 2, mid - 70, "bot", "Agent", "runs anywhere", 96))
    B.append(apps(AX, mid) + T(AX + 103, mid + 72, "your apps", 15, WH, "middle", 700))
    if tag == "LOCAL":
        B.append(arrow(LW + 84, mid, AX - 24, mid, CY, 2.5, both=True) + chip((LW + 60 + AX) / 2, mid - 18, "direct", CY))
        B.append(f'<path d="M80 {top+LH+26}V{top+LH+36}H{LW+40}V{top+LH+26}" fill="none" stroke="{CY}" stroke-width="2"/>'
                 + T(60 + LW / 2, top + LH + 60, "message-mcp runs on your computer", 14, CY, "middle", 700, True))
    else:
        cx0, cw, ch = 560, 640, 300
        cy0 = mid - ch * .55
        B.append(arrow(LW - 40, mid, cx0 + 50, mid, CY, 2.5, both=True, dash='stroke-dasharray="8 6"') + chip((LW - 40 + cx0 + 50) / 2, mid - 18, "HTTPS", CY))
        B.append(cloud(cx0, cy0, cw, ch))
        iy = mid - 20
        B.append(I("shield", cx0 + 150, iy - 28, 56, CY) + T(cx0 + 178, iy + 56, "SealGate", 16, WH, "middle", 700)
                 + T(cx0 + 178, iy + 76, "or OAuth", 12, GR, "middle", mono=True))
        B.append(arrow(cx0 + 222, iy, cx0 + 334, iy, CY, 2.5, both=True))
        B.append(I("server", cx0 + 362, iy - 28, 56, CY) + T(cx0 + 390, iy + 56, "message-mcp", 16, WH, "middle", 700)
                 + T(cx0 + 390, iy + 76, "one folder per user", 12, GR, "middle", mono=True))
        B.append(arrow(cx0 + 612, mid, AX - 24, mid, CY, 2.5, both=True))
SIZES["modes"] = page_html("modes", 1580, 930, "".join(B), H_)

# ---------- 3. full vs lite (one slim strip) ----------
B = []
for tag, x0, mb, nets in (("FULL", 60, 29, CORE), ("LITE", 820, 18, [n for n in CORE if n not in FULL_ONLY])):
    B.append(f'<rect x="{x0}" y="30" width="700" height="90" fill="none" stroke="{CY}" stroke-width="1.5"/>'
             f'<rect x="{x0+.75}" y="30.75" width="58" height="24" fill="{CY}"/>' + T(x0 + 10, 48, tag, 13, BK, weight=700, mono=True))
    for i, n in enumerate(nets):
        B.append(logo(n, x0 + 80 + i * 52, 53, 44))
    B.append(T(x0 + 680, 84, f"{mb} MB", 26, WH, "end", 800, True))
SIZES["variants"] = page("variants", 1580, 150, "".join(B))

open(os.path.join(HERE, "overview.sizes"), "w").write("".join(f"{k} {w} {h}\n" for k, (w, h) in SIZES.items()))
