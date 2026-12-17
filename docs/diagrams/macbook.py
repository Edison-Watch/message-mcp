"""Plain HTML/CSS port of the MacBook frame from eito.me/ui/macbook-mock (MacBookMock), for diagrams.

The laptop is authored in the same 1118 x 704 logical canvas and scaled with one CSS transform.
`screen` is HTML laid out in the 1000 x 640 display."""

DISPLAY_W, DISPLAY_H, BEZEL, RIM = 1000, 640, 13, 6
INSET = BEZEL + RIM
LID_W, LID_H, LID_RADIUS, SCREEN_RADIUS = DISPLAY_W + INSET * 2, DISPLAY_H + INSET * 2, 26, 8
NOTCH_W, NOTCH_H, BASE_H, BASE_OVERHANG = 190, 20, 26, 40
BASE_W = LID_W + BASE_OVERHANG * 2
DEVICE_W, DEVICE_H = BASE_W, LID_H + BASE_H

CHASSIS = {
    "silver": dict(lid="linear-gradient(180deg,#e2e2e5,#c6c6ca 55%,#b4b4b8)", top="#ececed", mid="#cfcfd3", bot="#a8a8ad", edge="rgba(255,255,255,0.6)"),
    "spaceblack": dict(lid="linear-gradient(180deg,#48484b,#37373a 55%,#2c2c2e)", top="#54545a", mid="#3c3c40", bot="#242427", edge="rgba(255,255,255,0.14)"),
}


import itertools
_UIDS = itertools.count(1)


def macbook(left, top, width, screen, chassis="spaceblack", uid=None):
    uid = uid or f"mb{next(_UIDS)}"  # unique SVG ids per frame on one page
    s = width / DEVICE_W
    c = CHASSIS[chassis]
    cx, nr, nd, ti, br = BASE_W / 2, 54, 11, 46, 11
    base = (f"M {ti} 1 L {cx-nr} 1 Q {cx} {1+nd} {cx+nr} 1 L {BASE_W-ti} 1 L {BASE_W-1} {BASE_H-br} "
            f"Q {BASE_W-1} {BASE_H} {BASE_W-1-br} {BASE_H} L {br+1} {BASE_H} Q 1 {BASE_H} 1 {BASE_H-br} Z")
    groove = f"M {ti} 1 L {cx-nr} 1 Q {cx} {1+nd} {cx+nr} 1 L {BASE_W-ti} 1"
    return f'''
<div style="position:absolute;left:{left}px;top:{top}px;width:{DEVICE_W*s:.1f}px;height:{DEVICE_H*s:.1f}px">
 <div style="width:{DEVICE_W}px;height:{DEVICE_H}px;transform:scale({s:.5f});transform-origin:top left;position:relative">
  <div style="position:absolute;left:{DEVICE_W*.07:.0f}px;bottom:-14px;width:{DEVICE_W*.86:.0f}px;height:30px;border-radius:50%;background:radial-gradient(ellipse at center,rgba(195,255,253,.16),rgba(0,0,0,0) 72%);filter:blur(6px)"></div>
  <svg width="{BASE_W}" height="{BASE_H}" viewBox="0 0 {BASE_W} {BASE_H}" style="position:absolute;left:0;top:{LID_H}px">
   <defs><linearGradient id="{uid}-base" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="{c['top']}"/><stop offset=".4" stop-color="{c['mid']}"/><stop offset="1" stop-color="{c['bot']}"/></linearGradient></defs>
   <path d="{base}" fill="url(#{uid}-base)"/><path d="{groove}" fill="none" stroke="{c['edge']}" stroke-width="1.2"/>
  </svg>
  <div style="position:absolute;left:{BASE_OVERHANG}px;top:0;width:{LID_W}px;height:{LID_H}px;border-radius:{LID_RADIUS}px;background:{c['lid']};padding:{RIM}px;box-sizing:border-box;box-shadow:0 22px 48px -14px rgba(0,0,0,.5),inset 0 1px 0 rgba(255,255,255,.35),inset 0 0 0 .5px rgba(0,0,0,.25)">
   <div style="width:100%;height:100%;border-radius:{LID_RADIUS-RIM}px;background:#050505;padding:{BEZEL}px;box-sizing:border-box">
    <div style="position:relative;width:100%;height:100%;border-radius:{SCREEN_RADIUS}px;overflow:hidden;background:#000">
     {screen}
     <div style="position:absolute;top:0;left:50%;transform:translateX(-50%);width:{NOTCH_W}px;height:{NOTCH_H}px;background:#050505;border-bottom-left-radius:11px;border-bottom-right-radius:11px;display:flex;align-items:center;justify-content:center"><span style="width:6px;height:6px;border-radius:50%;background:radial-gradient(circle at 35% 30%,#223,#000 70%)"></span></div>
     <div style="position:absolute;inset:0;border-radius:{SCREEN_RADIUS}px;background:linear-gradient(120deg,rgba(255,255,255,.08) 0%,rgba(255,255,255,0) 24%)"></div>
    </div>
   </div>
  </div>
 </div>
</div>'''


def burst(size, color="#d97757"):
    rays = "".join(f'<rect x="11.05" y="1.8" width="1.9" height="9.2" rx=".95" transform="rotate({i*30} 12 12)"/>' for i in range(12))
    return f'<svg width="{size}" height="{size}" viewBox="0 0 24 24"><g fill="{color}">{rays}</g></svg>'


def claude_screen(user_text, tool_text, reply_text, tool_badge_color="#C3FFFD"):
    """Claude desktop (dark) chat, sized for the 1000 x 640 display, with large type so it reads when scaled down."""
    lights = "".join(f'<span style="width:14px;height:14px;border-radius:50%;background:{c};display:inline-block;margin-right:9px"></span>' for c in ("#ff5f57", "#febc2e", "#28c840"))
    return f'''
<div style="position:absolute;inset:0;background:#262624;font-family:Inter,Arial,sans-serif;color:#f5f4ee">
 <div style="position:absolute;left:0;top:0;bottom:0;width:170px;background:#1f1e1d;border-right:1px solid #ffffff14">
  <div style="position:absolute;left:22px;top:22px">{lights}</div>
  {''.join(f'<div style="position:absolute;left:22px;top:{90+i*46}px;width:{120-i*14}px;height:16px;border-radius:8px;background:#35332e"></div>' for i in range(5))}
 </div>
 <div style="position:absolute;left:170px;right:0;top:0;bottom:0;padding:64px 56px 0 56px">
  <div style="display:flex;justify-content:flex-end"><div style="background:#37342e;color:#f0ede4;border-radius:22px;padding:20px 28px;font-size:34px;line-height:1.3;max-width:600px">{user_text}</div></div>
  <div style="display:flex;gap:20px;margin-top:40px;align-items:flex-start">
   <div style="flex:none;margin-top:6px">{burst(46)}</div>
   <div>
    <div style="display:inline-flex;align-items:center;gap:12px;border:2px solid {tool_badge_color};color:{tool_badge_color};border-radius:12px;padding:10px 18px;font:600 26px 'JetBrains Mono','DejaVu Sans Mono',monospace">{tool_text}</div>
    <div style="font-size:34px;line-height:1.35;margin-top:22px">{reply_text}</div>
   </div>
  </div>
 </div>
</div>'''
