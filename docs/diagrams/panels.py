"""Generates the README panels (roundtrip, quickstart, policy, ban-risk) as HTML; render with render.js <name>."""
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

SIZES = {}

# ---------- 1. round trip (proven live) ----------
B = [title("Proven end-to-end", "LIVE TEST · REAL WHATSAPP ACCOUNT · DELIVERY RECEIPT RECEIVED")]
nodes = [("PHONE", None, "Friend's phone", "WhatsApp"), ("BRIDGE", "bridge", "mautrix-whatsapp", "linked device"),
         ("MATRIX", "server", "Synapse", "homeserver"), ("MCP", "mcp", "matrix-mcp", "43 tools"), ("AGENT", "bot", "Agent", "reads + replies")]
xs = [60, 365, 670, 975, 1280]
for (tag, ic, name, sub), x in zip(nodes, xs):
    B.append(box(x, 170, 240, 200, CY, tag))
    B.append(WA(x + 85, 205, 70) if ic is None else I(ic, x + 85, 205, 70, CY))
    B.append(T(x + 120, 318, name, 19, WH, "middle", 700) + T(x + 120, 342, sub, 12, GR, "middle", mono=True))
for i in range(4):
    a, b = xs[i] + 240, xs[i + 1]
    B.append(arrow(a + 4, 240, b - 4, 240, CY) + arrow(b - 4, 300, a + 4, 300, GN))
B.append(chip(668, 140, '"hey sup"  →  matrix_read_room_recent', CY, icon="reply"))
B.append(chip(668, 420, '✓✓  "Hi from Claude"  ←  matrix_send_message', GN, icon="chat"))
B.append(f'<rect x="60" y="470" width="14" height="14" fill="{GN}"/>' + T(84, 482, "OUTBOUND REPLY DELIVERED · WhatsApp sent a delivery receipt", 13, WH, weight=700, mono=True))
SIZES["roundtrip"] = page("roundtrip", 1580, 520, "".join(B))

# ---------- 2. quickstart ----------
B = [title("Quickstart", "LOCAL PROTOTYPE · ~10 MIN · NO OPEN PORTS")]
def term(x, y, w, h, tag, lines):
    s = box(x, y, w, h, CY, tag) + f'<rect x="{x+1}" y="{y+40}" width="{w-2}" height="{h-41}" fill="#050505"/>'
    for i, (t, c) in enumerate(lines):
        s += T(x + 20, y + 74 + i * 26, t, 14, c, mono=True, weight=600 if c != GR else 400)
    return s
B.append(term(60, 120, 470, 300, "01 SETUP", [("$ prototype/setup.sh", WH), ("✓ synapse   sandbox.local", GN), ("✓ bridge    built from source", GN), ("✓ matrix-mcp logged in", GN), ("", GR), ("$ prototype/start.sh", WH), ("synapse: up · bridge: up", GN)]))
B.append(arrow(540, 270, 600, 270))
B.append(term(610, 120, 470, 300, "02 PAIR", [("$ login_phone.py +44…", WH), ("", GR), ("Pairing code:", GR)]))
B.append(f'<rect x="640" y="268" width="410" height="80" fill="none" stroke="{CY}" stroke-width="2"/>' + T(845, 322, "ABCD-1234", 40, CY, "middle", 800, True))
B.append(T(630, 398, "code lasts minutes, no QR race", 13, GR, mono=True))
B.append(arrow(1090, 270, 1150, 270))
# phone
px, py = 1170, 105
B.append(f'<rect x="{px}" y="{py}" width="190" height="380" rx="34" fill="#1a1a1c" stroke="#5a5a5f" stroke-width="5"/><rect x="{px+10}" y="{py+10}" width="170" height="360" rx="26" fill="#0b141a"/><rect x="{px+65}" y="{py+18}" width="60" height="14" rx="7" fill="#000"/>')
B.append(T(px + 95, py + 70, "Link with phone", 14, "#e9edef", "middle", 700) + T(px + 95, py + 88, "number instead", 14, "#e9edef", "middle", 700))
for i, ch in enumerate("ABCD1234"):
    cx = px + 22 + i * 19 + (8 if i > 3 else 0)
    B.append(f'<rect x="{cx}" y="{py+120}" width="16" height="24" fill="#1f2c34" stroke="#00a884"/>' + T(cx + 8, py + 138, ch, 13, "#e9edef", "middle", 700, True))
B.append(WA(px + 65, py + 190, 60) + T(px + 95, py + 290, "✓ linked", 16, GN, "middle", 800, True) + T(px + 95, py + 312, "WhatsApp Bridge", 12, "#8696a0", "middle"))
B.append(T(1265, 512, "03 TYPE CODE ON PHONE", 12, CY, "middle", 700, True))
B.append(arrow(1370, 270, 1430, 270) + box(1440, 170, 110, 200, GN, None) + I("bot", 1468, 200, 54, GN) + T(1495, 290, "agent", 15, WH, "middle", 700) + T(1495, 310, "can read", 12, GR, "middle", mono=True) + T(1495, 328, "+ reply", 12, GR, "middle", mono=True))
SIZES["quickstart"] = page("quickstart", 1580, 540, "".join(B))

# ---------- 3. policy gate ----------
B = [title("Policy gate", "EVERY SEND IS CHECKED BEFORE IT REACHES WHATSAPP")]
reqs = [("reply in active chat", "reply", GN, "✓ ALLOWED"), ("same text → 40 chats", "list", RD, "✕ BROADCAST"),
        ("61st message this hour", "gauge", RD, "✕ RATE CAP"), ("message a stranger", "user", RD, "✕ REPLY-FIRST")]
B.append(box(60, 130, 190, 340, CY, "AGENT") + I("bot", 115, 230, 80, CY) + T(155, 350, "agent", 18, WH, "middle", 700) + T(155, 372, "wants to send", 12, GR, "middle", mono=True))
B.append(box(600, 130, 380, 340, CY, "01 POLICY") + I("shield", 625, 168, 40, CY) + T(675, 195, "mcp-gateway", 19, WH, weight=700))
rules = [("user", "acct map"), ("reply", "reply-first"), ("gauge", "rate caps"), ("clock", "new-acct"), ("ban", "broadcast"), ("power", "kill switch"), ("list", "audit log"), ("card", "plan limits")]
for i, (ic, t) in enumerate(rules):
    x = 622 + (i % 4) * 88; y = 225 + (i // 4) * 110
    B.append(f'<rect x="{x}" y="{y}" width="78" height="96" fill="{G3}" stroke="{G2}"/>' + I(ic, x + 21, y + 14, 36, CY) + T(x + 39, y + 78, t, 11, WH, "middle", 600, True))
for i, (t, ic, c, verdict) in enumerate(reqs):
    y = 170 + i * 82
    B.append(chip(270, y, t, GR, anchor="start", icon=ic) + arrow(540, y - 4, 596, y - 4, GR))
    if c == GN:
        B.append(arrow(984, y - 4, 1270, y - 4, GN) + chip(1127, y - 18, verdict, GN))
    else:
        B.append(f'<path d="M984 {y-4}H1040" stroke="{RD}" stroke-width="2.5"/>' + f'<path d="M1046 {y-12}l16 16M1062 {y-12}l-16 16" stroke="{RD}" stroke-width="3"/>' + chip(1080, y, verdict, RD, anchor="start"))
B.append(f'<rect x="1280" y="120" width="250" height="110" fill="none" stroke="{CY}" stroke-width="1.5"/>' + WA(1300, 140, 70) + T(1385, 172, "WhatsApp", 18, WH, weight=700) + T(1385, 194, "only safe sends", 12, GR, mono=True) + T(1385, 210, "arrive", 12, GR, mono=True))
B.append(f'<rect x="60" y="500" width="14" height="14" fill="{GN}"/>' + T(84, 512, "ALLOWED", 12, WH, weight=700, mono=True) + f'<rect x="190" y="500" width="14" height="14" fill="{RD}"/>' + T(214, 512, "BLOCKED + LOGGED", 12, WH, weight=700, mono=True))
SIZES["policy"] = page("policy", 1580, 540, "".join(B))

# ---------- 4. ban risk ----------
B = [title("Ban risk", "DRIVEN BY BEHAVIOR, NOT IP · NO UNOFFICIAL SETUP IS BAN-PROOF")]
rows = [("laptop", "on-device bridge, home IP", 1), ("globe", "hosted, dedicated static IP", 2), ("reply", "normal chatting, replies", 1),
        ("clock", "new number + instant automation", 3), ("list", "bulk sends to strangers", 5), ("user", "many accounts, one shared IP", 5)]
col = {1: GN, 2: GN, 3: AM, 4: RD, 5: RD}; lab = {1: "LOW", 2: "LOW", 3: "MEDIUM", 4: "HIGH", 5: "HIGH"}
for i, (ic, t, r) in enumerate(rows):
    y = 130 + i * 62
    B.append(I(ic, 60, y, 30, CY) + T(104, y + 21, t, 17, WH, weight=600))
    for k in range(5):
        B.append(f'<rect x="{560 + k*64}" y="{y+2}" width="56" height="26" fill="{col[r] if k < r else G3}" stroke="{G2}"/>')
    B.append(T(900, y + 21, lab[r], 14, col[r], weight=800, mono=True))
B.append(f'<rect x="1060" y="130" width="470" height="358" fill="none" stroke="{CY}" stroke-width="1.5"/><rect x="1061" y="131" width="188" height="16" fill="{CY}"/>' + T(1069, 144, "OUR DEFAULTS", 11, BK, weight=700, mono=True))
for i, (ic, t) in enumerate([("laptop", "on-device first"), ("globe", "few users per static IP"), ("shield", "policy on every send"), ("ban", "no proxy rotation"), ("list", "risk disclosed to users")]):
    y = 180 + i * 60
    B.append(I(ic, 1085, y, 28, CY) + T(1128, y + 20, t, 17, WH, weight=600))
SIZES["ban-risk"] = page("ban-risk", 1580, 530, "".join(B))

open(os.path.join(HERE, "panels.sizes"), "w").write("".join(f"{k} {w} {h}\n" for k, (w, h) in SIZES.items()))
