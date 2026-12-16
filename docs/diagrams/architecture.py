"""Generates architecture.html: one binary, a local (stdio) and a cloud (HTTPS) route, every network.
Render with `node render.js architecture 1580 780`."""
from panel_kit import *

W, H = 1580, 780
DASH = 'stroke-dasharray="8 6"'
def tagbox(x, y, w, h, tag, stroke=G2, fill=G3, sw=1.5):
    tw = len(tag) * 8.2 + 18
    return (f'<rect x="{x}" y="{y}" width="{w}" height="{h}" fill="{fill}" stroke="{stroke}" stroke-width="{sw}"/>'
            f'<rect x="{x+sw/2}" y="{y+sw/2}" width="{tw:.0f}" height="22" fill="{CY}"/>' + T(x + 9, y + 16, tag, 12, BK, weight=700, mono=True))

B = [title("Agent ⇄ your messages: local + cloud", "ARCHITECTURE / v3 / ONE BINARY · ANY NETWORK")]

# ---------- left: the two ways in ----------
B.append(box(60, 140, 260, 210, CY, "LOCAL") + I("laptop", 160, 185, 60, CY)
         + T(190, 278, "MCP client", 19, WH, "middle", 700)
         + T(190, 302, "Claude · Cursor · any", 12, GR, "middle", mono=True)
         + T(190, 322, "on your computer", 12, GR, "middle", mono=True))
B.append(box(60, 410, 260, 250, CY, "CLOUD") + I("bot", 90, 460, 44, CY) + T(146, 480, "Agent", 17, WH, weight=700)
         + T(146, 499, "hosted or desktop", 11, GR, mono=True)
         + arrow(112, 512, 112, 548, CY, 2, dash=DASH)
         + I("shield", 90, 556, 44, CY) + T(146, 576, "SealGate", 17, WH, weight=700)
         + T(146, 595, "signed JWT, or OAuth", 11, GR, mono=True)
         + T(146, 611, "(Claude.ai, ChatGPT)", 11, GR, mono=True))
B.append(arrow(324, 245, 396, 245, CY, both=True) + chip(360, 228, "stdio", CY))
B.append(arrow(324, 580, 396, 580, CY, both=True, dash=DASH) + chip(360, 563, "HTTPS /mcp", CY))

# ---------- centre: message-mcp ----------
B.append(tagbox(400, 130, 640, 540, "MESSAGE-MCP · ONE BINARY", CY, BK, 2))
B.append(T(420, 190, "same code in both routes: your computer, or a server with one folder per user", 12, GR, mono=True))
# 01 tools
B.append(tagbox(420, 235, 150, 245, "01 TOOLS") + I("mcp", 465, 285, 60, CY)
         + T(495, 380, "20 tools", 18, WH, "middle", 700)
         + "".join(T(495, 404 + i * 18, t, 11, GR, "middle", mono=True) for i, t in enumerate(["read · search", "send · react", "media · login"])))
B.append(arrow(572, 357, 596, 357, CY))
# 02 policy
B.append(tagbox(600, 235, 230, 245, "02 POLICY"))
rules = [("reply", "reply-first"), ("gauge", "rate caps"), ("clock", "new-acct"), ("ban", "broadcast"), ("power", "kill switch"), ("list", "audit log")]
for i, (ic, t) in enumerate(rules):
    x = 612 + (i % 2) * 106; y = 270 + (i // 2) * 68
    B.append(f'<rect x="{x}" y="{y}" width="100" height="60" fill="{BK}" stroke="{G2}"/>' + I(ic, x + 38, y + 8, 24, CY) + T(x + 50, y + 50, t, 11, WH, "middle", 600, True))
B.append(arrow(832, 357, 856, 357, GN))
# 03 connectors
B.append(tagbox(860, 235, 160, 245, "03 BRIDGES") + I("plug", 910, 285, 60, CY)
         + T(940, 380, "networks", 18, WH, "middle", 700)
         + "".join(T(940, 404 + i * 18, t, 11, GR, "middle", mono=True) for i, t in enumerate(["mautrix", "bridgev2", "in-process"])))
# 04 storage
B.append(tagbox(420, 520, 600, 130, "04 STORAGE") + I("lock", 445, 560, 48, CY)
         + T(512, 580, "encrypted SQLite: sessions · messages · media · audit", 15, WH, weight=700)
         + T(512, 606, "key in the OS keychain (local) or a server secret (cloud)", 12, GR, mono=True)
         + T(512, 626, "cloud: users/&lt;hash&gt;/ per user, none can see another's", 12, GR, mono=True))
B.append(f'<path d="M940 482V516" stroke="{GR}" stroke-width="2" marker-end="url(#m{GR[1:]})" marker-start="url(#m{GR[1:]})"/>')

# ---------- right: networks ----------
B.append(arrow(1044, 357, 1146, 357, CY, both=True))
B.append(chip(1095, 316, "HOME IP", CY) + chip(1095, 410, "STATIC IP", CY))
B.append(T(1095, 336, "local", 11, GR, "middle", mono=True) + T(1095, 430, "cloud", 11, GR, "middle", mono=True))
nets = [("WhatsApp", ""), ("Telegram", "FULL"), ("Google Messages", ""), ("Instagram", ""), ("Messenger", ""),
        ("LinkedIn", ""), ("X", ""), ("LINE", "FULL"), ("Signal", "TAG"), ("Slack", "TAG")]
B.append(T(1150, 152, "YOUR ACCOUNTS", 12, CY, weight=700, mono=True))
for i, (n, kind) in enumerate(nets):
    x = 1150 + (i % 2) * 195; y = 168 + (i // 2) * 98
    dash = DASH if kind == "TAG" else ""
    stroke = GR if kind == "TAG" else CY
    B.append(f'<rect x="{x}" y="{y}" width="182" height="80" fill="{BK}" stroke="{stroke}" stroke-width="1.5" {dash}/>')
    B.append(WA(x + 14, y + 20, 40) if n == "WhatsApp" else I("bubble", x + 16, y + 22, 36, stroke))
    B.append(T(x + 62, y + 46, n, 13 if len(n) > 10 else 17, WH if kind != "TAG" else GR, weight=700))
    if kind:
        lab = "full only" if kind == "FULL" else "build tag"
        c = AM if kind == "FULL" else GR
        B.append(f'<rect x="{x+62}" y="{y+56}" width="{len(lab)*7.4+12:.0f}" height="16" fill="none" stroke="{c}"/>' + T(x + 68, y + 68, lab, 10, c, weight=700, mono=True))

# ---------- legend ----------
y = 730
B.append(f'<path d="M60 {y-5}H120" stroke="{CY}" stroke-width="2.5"/>' + T(134, y, "LOCAL ROUTE (STDIO)", 12, WH, weight=700, mono=True))
B.append(f'<path d="M330 {y-5}H390" stroke="{CY}" stroke-width="2.5" {DASH}/>' + T(404, y, "CLOUD ROUTE (HTTPS)", 12, WH, weight=700, mono=True))
B.append(f'<rect x="610" y="{y-13}" width="14" height="14" fill="none" stroke="{AM}" stroke-width="2"/>' + T(634, y, "FULL ONLY: NOT IN LITE (18 MB VS 29 MB)", 12, WH, weight=700, mono=True))
B.append(f'<rect x="980" y="{y-13}" width="14" height="14" fill="none" stroke="{GR}" stroke-width="2" stroke-dasharray="3 2"/>' + T(1004, y, "BUILD TAG: BUILD FROM SOURCE", 12, WH, weight=700, mono=True))

page("architecture", W, H, "".join(B))
