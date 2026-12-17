"""Generates the README overview images as HTML:
  architecture  agent -> message-mcp -> every messaging app
  local, cloud  the two columns of the local vs cloud table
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
B.append(mm_logo(442, 206, 96) + label(490, 336, "message-mcp", 16, WH, w=700) + label(490, 356, "one binary", 12, GR, w=400, mono=True))
B.append(f'<line x1="566" y1="190" x2="566" y2="370" stroke="{GR}" stroke-opacity=".35" stroke-width="1"/>')
B.append(I("shield", 590, 204, 44, CY) + label(646, 224, "policy gate", 17, WH, "start", 700) + label(646, 245, "every send checked", 12, GR, "start", 400, True))
B.append(I("lock", 590, 296, 44, CY) + label(646, 316, "encrypted storage", 17, WH, "start", 700) + label(646, 337, "sessions, messages", 12, GR, "start", 400, True))
B.append(arrow(816, 275, 944, 275, CY, both=True))
for i, n in enumerate(CORE):
    x = 1010 + (i % 4) * 130; y = 150 + (i // 4) * 140
    B.append(logo(n, x, y, 64) + label(x + 32, y + 90, name(n), 12, WH, w=600))
SIZES["architecture"] = page("architecture", 1580, 450, "".join(B))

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


def apps_col(x, cy, s=40, gap=10):
    """The 8 app logos in 2 columns x 4 rows, vertically centred on cy."""
    top = cy - (4 * s + 3 * gap) / 2
    return "".join(logo(n, x + (i % 2) * (s + gap), top + (i // 2) * (s + gap), s) for i, n in enumerate(CORE))


def under(x1, x2, y, t, logo=False):
    """Bracket under a part of the picture, with a short caption (and the message-mcp logo before it)."""
    tx = (x1 + x2) / 2 + (16 if logo else 0); tw = len(t) * 8.4
    lg = mm_logo(tx - tw / 2 - 34, y + 18, 26, edge=False) if logo else ""
    return (f'<path d="M{x1} {y}V{y+10}H{x2}V{y}" fill="none" stroke="{CY}" stroke-width="2"/>'
            + lg + T(tx, y + 36, t, 14, CY, "middle", 700, True))


W2, H2, AX2 = 800, 400, 690

# local: the MacBook runs message-mcp, then straight to the apps
LW = 440; LH = LW * DEVICE_H / DEVICE_W; top = 30; mid = top + LH / 2
B = [arrow(LW + 46, mid, AX2 - 14, mid, CY, 2.5, both=True) + chip((LW + 46 + AX2) / 2, mid - 18, "direct", CY),
     apps_col(AX2, mid), under(50, LW + 10, top + LH + 22, "message-mcp runs on your computer", logo=True)]
H_ = macbook(30, top, LW, claude_screen("Tell Sam on WhatsApp I'm 10 min late", mm_logo_html(34) + "messages_send ✓", "Sent to Sam on WhatsApp."), uid="local", chassis="silver")
SIZES["local"] = page_html("local", W2, H2, "".join(B), H_)

# cloud: the agent can live anywhere; message-mcp and SealGate sit in the cloud
cx0, cw, ch = 205, 420, 260
mid = 175; cy0 = mid - ch * .55
B = [node(70, mid - 52, "bot", "Agent", "anywhere", 72),
     arrow(116, mid, cx0 + 36, mid, CY, 2.5, both=True, dash='stroke-dasharray="7 5"') + chip(162, mid - 18, "HTTPS", CY),
     cloud(cx0, cy0, cw, ch)]
iy = mid - 6
B.append(I("shield", cx0 + 96, iy - 26, 48, CY) + T(cx0 + 120, iy + 46, "SealGate", 15, WH, "middle", 700)
         + T(cx0 + 120, iy + 64, "or OAuth", 11, GR, "middle", mono=True))
B.append(arrow(cx0 + 158, iy - 2, cx0 + 232, iy - 2, CY, 2.5, both=True))
B.append(mm_logo(cx0 + 254, iy - 28, 52) + T(cx0 + 280, iy + 46, "message-mcp", 15, WH, "middle", 700)
         + T(cx0 + 280, iy + 64, "one folder per user", 11, GR, "middle", mono=True))
B.append(arrow(cx0 + 418, mid, AX2 - 14, mid, CY, 2.5, both=True) + apps_col(AX2, mid))
B.append(under(cx0 + 40, cx0 + cw - 30, cy0 + ch + 22, "message-mcp runs in the cloud", logo=True))
SIZES["cloud"] = page_html("cloud", W2, H2, "".join(B), "")

# ---------- 3. examples: real requests, start to finish ----------
def bubble(x, y, w, h, t):
    """The user's request, as a chat bubble."""
    return (f'<rect x="{x}" y="{y}" width="{w}" height="{h}" rx="22" fill="#2a2a28" stroke="#3a3a37"/>'
            + T(x + 26, y + h / 2 + 9, t, 25, WH, weight=500))


def tool(x, y, t, w=236):
    """A message-mcp tool call chip."""
    return (f'<rect x="{x}" y="{y}" width="{w}" height="40" rx="8" fill="{BK}" stroke="{CY}" stroke-width="1.5"/>'
            + T(x + w / 2, y + 27, t, 19, CY, "middle", 700, True))


EX = [  # (request, tools, apps, outcome lines, ok)
    ("What did I miss today?", ["chats_list", "messages_read"], ["whatsapp", "telegram", "linkedin"],
     ["3 chats need a reply", "Sam, Priya, Team standup"], True),
    ("Tell Priya Thursday 3pm works", ["messages_reply"], ["linkedin"],
     ["Replied in her chat", "policy check passed"], True),
    ("Send the launch post to all 40 contacts", ["messages_send"], ["whatsapp"],
     ["Blocked: broadcast limit", "nothing sent, logged"], False),
]
W3, RH, TOP = 1580, 190, 130
B = [title("What it looks like", "EXAMPLES")]
for i, (req, tools, apps, out, ok) in enumerate(EX):
    y = TOP + i * RH; mid = y + 60
    col = GN if ok else RD
    B.append(T(52, mid + 8, f"0{i+1}", 20, GR, weight=700, mono=True))
    B.append(bubble(96, mid - 38, 520, 76, req))
    B.append(arrow(628, mid, 676, mid, CY, 2.5))
    B.append(mm_logo(688, mid - 32, 64))
    ty = mid - (len(tools) * 40 + (len(tools) - 1) * 8) / 2
    for j, t in enumerate(tools):
        B.append(tool(772, ty + j * 48, t))
    B.append(arrow(1020, mid, 1066, mid, col, 2.5))
    for j, n in enumerate(apps):
        B.append(logo(n, 1078 + j * 50, mid - 21, 42, dim=not ok))
    B.append(T(1248, mid - 4, ("✓ " if ok else "✕ ") + out[0], 21, col, weight=700))
    B.append(T(1272, mid + 24, out[1], 15, GR, mono=True))
    if i < len(EX) - 1:
        B.append(f'<line x1="52" y1="{y + RH - 30}" x2="{W3 - 52}" y2="{y + RH - 30}" stroke="{GR}" stroke-opacity=".2"/>')
SIZES["examples"] = page("examples", W3, TOP + len(EX) * RH, "".join(B))

open(os.path.join(HERE, "overview.sizes"), "w").write("".join(f"{k} {w} {h}\n" for k, (w, h) in SIZES.items()))
