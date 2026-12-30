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
H_ = macbook(30, top, LW, claude_screen("Tell Sam on WhatsApp I'm 10 min late", mm_logo_html(34) + "whatsapp_send ✓", "Sent to Sam on WhatsApp."), uid="local", chassis="silver")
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

# ---------- 3. examples: the request, the tools, and the chat it lands in ----------
from iphone import iphone, chat_screen, DEVICE_W as PW, DEVICE_H as PH


def bubble(cx, y, w, h, t):
    """The user's request, as a chat bubble centred on cx."""
    x = cx - w / 2
    return (f'<rect x="{x}" y="{y}" width="{w}" height="{h}" rx="20" fill="#2a2a28" stroke="#3a3a37"/>'
            + T(cx, y + h / 2 + 8, t, 22, WH, "middle", 500))


def tool(x, y, t, size=17):
    """A message-mcp tool call chip; returns (svg, width)."""
    w = len(t) * size * .67 + 26
    return (f'<rect x="{x}" y="{y}" width="{w:.0f}" height="36" rx="7" fill="{BK}" stroke="{CY}" stroke-width="1.5"/>'
            + T(x + w / 2, y + 24, t, size, CY, "middle", 700, True)), w


EX = [
    dict(req="What did I miss today?", tools=["telegram_chats", "telegram_read"], app="telegram", ok=True,
         out=("3 chats need a reply", "Team standup, Sam, Priya"),
         screen=chat_screen("telegram", "Team standup", "5 members", "TS", "#e17076", [
             ("date", None, "Yesterday", None),
             ("in", ("Leo", "#3f8ae0"), "Shipped the new onboarding flow", "17:40"),
             ("out", None, "Nice work!", "17:52"),
             ("date", None, "3 unread messages", None),
             ("in", ("Maya", "#d65d4a"), "Standup moved to 10:30", "9:12"),
             ("in", ("Leo", "#3f8ae0"), "Can someone review my PR first?", "9:20"),
             ("in", ("Maya", "#d65d4a"), "Are you joining today?", "9:31")])),
    dict(req="Tell Priya Thursday 3pm works", tools=["linkedin_send"], app="linkedin", ok=True,
         out=("Replied in her chat", "policy check passed"),
         screen=chat_screen("linkedin", "Priya Shah", "Head of Partnerships", "PS", "#c37d16", [
             ("date", None, "LAST WEEK", None),
             ("out", None, "Thanks for the intro, Priya. Keen to chat about the partnership.", "Tue"),
             ("date", None, "TODAY", None),
             ("in", None, "Great to meet you last week! Does Thursday 3pm work for a call?", "9:30"),
             ("out", None, "Thursday 3pm works. Talk then!", "9:41")])),
    dict(req="Send the launch post to all 40 contacts", tools=["whatsapp_send"], app="whatsapp", ok=False,
         out=("Your account stays safe", "40 identical WhatsApp sends look like spam"),
         screen=chat_screen("whatsapp", "Alex Kim", "last seen today at 9:02", "AK", "#7c8ea0", [
             ("date", None, "Yesterday", None),
             ("in", None, "Are you coming to the launch?", "18:03"),
             ("out", None, "Wouldn't miss it", "18:10"),
             ("in", None, "See you there!", "18:11")])),
]
W3, CW, PWID = 1580, 527, 320
PHH = PWID * PH / PW
Y_REQ, Y_TOOL, Y_PHONE = 120, 222, 300
H3 = int(Y_PHONE + PHH + 100)
B, HTML = [title("What it looks like", "EXAMPLES")], []
for i, e in enumerate(EX):
    cx = CW * i + CW / 2
    col = GN if e["ok"] else CY
    B.append(T(cx - 245, Y_REQ - 10, f"0{i+1}", 16, GR, weight=700, mono=True))
    B.append(bubble(cx, Y_REQ, 470, 64, e["req"]))
    size = 17 if len(e["tools"]) == 1 else 15
    chips = [tool(0, 0, t, size) for t in e["tools"]]
    row_w = 40 + 12 + sum(w for _, w in chips) + 8 * (len(chips) - 1) + 12 + 34 + 10 + 38
    x = cx - row_w / 2
    B.append(arrow(cx, Y_REQ + 68, cx, Y_TOOL - 6, CY, 2))
    B.append(mm_logo(x, Y_TOOL, 40)); x += 52
    for t in e["tools"]:
        c, w = tool(x, Y_TOOL + 2, t, size); B.append(c); x += w + 8
    x += 4
    B.append(arrow(x, Y_TOOL + 20, x + 34, Y_TOOL + 20, col, 2.5)); x += 44
    B.append(logo(e["app"], x, Y_TOOL + 1, 38) if e["ok"] else I("shield", x, Y_TOOL + 1, 38, CY))
    B.append(arrow(cx, Y_TOOL + 46, cx, Y_PHONE - 8, col, 2, dash='' if e["ok"] else 'stroke-dasharray="6 5"'))
    HTML.append(iphone(cx - PWID / 2, Y_PHONE, PWID, e["screen"], dim=not e["ok"]))
    if not e["ok"]:
        shield = ('<svg width="30" height="30" viewBox="0 0 24 24" fill="none" stroke="%s" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">'
                  '<path d="M12 3l8 3v6c0 4.5-3.4 8.3-8 9-4.6-.7-8-4.5-8-9V6l8-3z"/><path d="M8.5 12l2.5 2.5 4.5-5"/></svg>') % CY
        HTML.append(f'<div style="position:absolute;left:{cx-130:.0f}px;top:{Y_PHONE+PHH/2-150:.0f}px;width:260px;padding:14px 0 12px;'
                    f'border:2px solid {CY};border-radius:12px;background:#031312;color:{CY};text-align:center;font-family:Inter,Arial,sans-serif">'
                    f'{shield}<div style="font-weight:800;font-size:20px;letter-spacing:.4px;margin-top:4px">BAN RISK AVOIDED</div>'
                    f'<div style="font-size:14px;color:{GR};margin-top:4px">held by the policy gate</div></div>')
    mark = I("shield", cx - 150, Y_PHONE + PHH + 24, 26, col) if not e["ok"] else ""
    B.append(mark + T(cx + (14 if not e["ok"] else 0), Y_PHONE + PHH + 44, ("✓ " if e["ok"] else "") + e["out"][0], 22, col, "middle", 700))
    B.append(T(cx, Y_PHONE + PHH + 72, e["out"][1], 15, GR, "middle", mono=True))
SIZES["examples"] = page_html("examples", W3, H3, "".join(B), "".join(HTML))

open(os.path.join(HERE, "overview.sizes"), "w").write("".join(f"{k} {w} {h}\n" for k, (w, h) in SIZES.items()))
