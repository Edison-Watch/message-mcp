"""Plain HTML/CSS port of the iPhone 15 Pro frame from eito.me/ui/iphone-mock (IPhoneMock),
plus simple chat screens in the style of each messaging app.

The device is authored in a 430 x 920 logical canvas and scaled as one unit with a CSS
transform, as in the original."""
import itertools

DEVICE_W, DEVICE_H, DEVICE_RADIUS, FRAME, SCREEN_RADIUS = 430, 920, 68, 14, 55
SCREEN_W, SCREEN_H = DEVICE_W - 34, DEVICE_H - 34  # 396 x 886
FONT = "-apple-system,BlinkMacSystemFont,'SF Pro Text',Inter,'Segoe UI',Roboto,Helvetica,Arial,sans-serif"
RAILS = {
    "natural": "linear-gradient(90deg,#2c2c2e 0%,#8b8b90 12%,#5a5a5f 30%,#3d3d40 50%,#5a5a5f 70%,#9a9a9f 88%,#2c2c2e 100%)",
    "black": "linear-gradient(90deg,#141416 0%,#4a4a4d 12%,#2a2a2c 30%,#151517 50%,#2a2a2c 70%,#525256 88%,#131315 100%)",
    "blue": "linear-gradient(90deg,#2a3340 0%,#7d8a9c 12%,#495260 30%,#333c48 50%,#495260 70%,#8792a4 88%,#28313d 100%)",
}
_IDS = itertools.count(1)


def _button(side, top, h):
    g = "linear-gradient(90deg,#3a3a3d,#6b6b70 60%,#48484b)" if side == "left" else "linear-gradient(90deg,#48484b,#6b6b70 40%,#3a3a3d)"
    return f'<div style="position:absolute;top:{top}px;height:{h}px;width:4px;{side}:-3px;z-index:1;border-radius:2px;background:{g};box-shadow:inset 0 1px 1px rgba(255,255,255,.25)"></div>'


def iphone(left, top, width, screen, titanium="natural", dim=False):
    """The phone at (left, top), `width` px wide, with `screen` HTML (396 x 886) inside."""
    s = width / DEVICE_W
    shadow = "0 30px 60px -15px rgba(0,0,0,.55),0 4px 12px rgba(0,0,0,.4),inset 0 0 0 1px rgba(255,255,255,.18),inset 0 -2px 6px rgba(0,0,0,.5)"
    island = ('<div style="position:absolute;top:12px;left:50%;transform:translateX(-50%);width:118px;height:34px;border-radius:20px;'
              'background:#000;display:flex;align-items:center;justify-content:flex-end;padding-right:12px;box-sizing:border-box">'
              '<div style="width:11px;height:11px;border-radius:50%;background:radial-gradient(circle at 35% 30%,#2b3a4a 0%,#0a0f16 55%,#000 100%)"></div></div>')
    glare = f'<div style="position:absolute;inset:0;border-radius:{SCREEN_RADIUS}px;background:linear-gradient(125deg,rgba(255,255,255,.10) 0%,rgba(255,255,255,0) 22%);pointer-events:none"></div>'
    veil = f'<div style="position:absolute;inset:0;border-radius:{SCREEN_RADIUS}px;background:rgba(0,0,0,.35)"></div>' if dim else ""
    return f'''
<div style="position:absolute;left:{left}px;top:{top}px;width:{DEVICE_W*s:.1f}px;height:{DEVICE_H*s:.1f}px">
 <div style="position:relative;width:{DEVICE_W}px;height:{DEVICE_H}px;transform:scale({s:.4f});transform-origin:top left">
  {_button("left", 196, 30)}{_button("left", 250, 62)}{_button("left", 330, 62)}{_button("right", 286, 104)}
  <div style="position:absolute;inset:0;border-radius:{DEVICE_RADIUS}px;background:{RAILS[titanium]};padding:{FRAME}px;box-shadow:{shadow};box-sizing:border-box">
   <div style="width:100%;height:100%;border-radius:{SCREEN_RADIUS+2}px;background:#000;padding:3px;box-sizing:border-box">
    <div style="position:relative;width:100%;height:100%;border-radius:{SCREEN_RADIUS}px;overflow:hidden;background:#000">
     {screen}{island}{glare}{veil}
    </div>
   </div>
  </div>
 </div>
</div>'''


# ---------- screens ----------

def _status(ink):
    bars = "".join(f'<rect x="{i*4.6}" y="{9-i*3}" width="3" height="{3+i*3}" rx="1" fill="{ink}"/>' for i in range(4))
    return (f'<div style="height:54px;flex:none;display:flex;align-items:center;justify-content:space-between;padding:8px 30px 0">'
            f'<span style="font-size:17px;font-weight:600;color:{ink}">9:41</span>'
            f'<span style="display:flex;gap:7px;align-items:center"><svg width="18" height="12" viewBox="0 0 18 12">{bars}</svg>'
            f'<svg width="28" height="13" viewBox="0 0 28 13"><rect x=".5" y=".5" width="23" height="12" rx="3.5" fill="none" stroke="{ink}" stroke-opacity=".4"/>'
            f'<rect x="2" y="2" width="18" height="9" rx="2" fill="{ink}"/><rect x="25" y="4" width="2" height="5" rx="1" fill="{ink}" fill-opacity=".4"/></svg></span></div>')


def _avatar(initials, bg, size=40):
    return (f'<div style="flex:none;width:{size}px;height:{size}px;border-radius:50%;background:{bg};color:#fff;display:flex;'
            f'align-items:center;justify-content:center;font-weight:600;font-size:{size*.4:.0f}px">{initials}</div>')


def _home(ink):
    return f'<div style="height:30px;flex:none;display:flex;justify-content:center;align-items:center"><div style="width:138px;height:5px;border-radius:3px;background:{ink};opacity:.85"></div></div>'


def _chevron(c):
    return f'<svg width="14" height="24" viewBox="0 0 14 24"><path d="M12 2L2 12l10 10" stroke="{c}" stroke-width="3" fill="none" stroke-linecap="round" stroke-linejoin="round"/></svg>'


# Per-app look: header, canvas, bubbles. Plain colours only; no app assets.
THEMES = {
    "whatsapp": dict(bg="#efeae2", head="#f6f6f6", ink="#111b21", sub="#667781", accent="#007aff", inb="#ffffff", out="#d9fdd3", outink="#111b21", tick="#53bdeb"),
    "telegram": dict(bg="linear-gradient(160deg,#c9dcb0,#a9c79a 55%,#d4c98f)", head="#f7f7f7", ink="#000", sub="#8e8e93", accent="#037ee5", inb="#ffffff", out="#e1fec6", outink="#000", tick="#4fae4e"),
    "linkedin": dict(bg="#ffffff", head="#ffffff", ink="#000000e6", sub="#00000099", accent="#0a66c2", inb=None, out=None, outink="#000", tick="#0a66c2"),
}


def chat_screen(app, name, sub, initials, avatar_bg, msgs, divider=None, scale_text=1.35):
    """A chat thread in the style of `app`. msgs: (side 'in'/'out', sender or None, text, time).
    Type is larger than on a real phone so it still reads in the README."""
    t = THEMES[app]
    fs = 16.5 * scale_text
    head = (f'<div style="flex:none;background:{t["head"]};border-bottom:1px solid #00000014;display:flex;align-items:center;gap:12px;padding:6px 16px 12px">'
            f'{_chevron(t["accent"])}{_avatar(initials, avatar_bg, 46)}'
            f'<div style="min-width:0"><div style="font-weight:600;font-size:21px;color:{t["ink"]};white-space:nowrap">{name}</div>'
            f'<div style="font-size:15px;color:{t["sub"]};white-space:nowrap">{sub}</div></div></div>')
    rows = []
    if divider:
        rows.append(f'<div style="align-self:center;background:#00000026;color:#fff;font-size:15px;font-weight:600;padding:4px 14px;border-radius:12px">{divider}</div>')
    for side, sender, text, time in msgs:
        if side == "date":
            rows.append(f'<div style="align-self:center;background:{"#00000014" if app != "linkedin" else "transparent"};color:{t["sub"]};font-size:14px;font-weight:600;padding:3px 12px;border-radius:10px">{text}</div>')
            continue
        if app == "linkedin":
            who = "You" if side == "out" else name
            av = _avatar("Y" if side == "out" else initials, "#5f6b78" if side == "out" else avatar_bg, 40)
            rows.append(f'<div style="display:flex;gap:12px;align-items:flex-start">{av}<div>'
                        f'<div style="font-size:17px;font-weight:600;color:{t["ink"]}">{who} <span style="font-weight:400;color:{t["sub"]};font-size:14px">· {time}</span></div>'
                        f'<div style="font-size:{fs:.0f}px;line-height:1.35;color:{t["ink"]};margin-top:2px">{text}</div></div></div>')
            continue
        out = side == "out"
        bg = t["out"] if out else t["inb"]
        name_html = f'<div style="font-size:15px;font-weight:600;color:{sender[1]};margin-bottom:2px">{sender[0]}</div>' if sender else ""
        tick = f' <span style="color:{t["tick"]};font-weight:700">✓✓</span>' if out else ""
        rows.append(f'<div style="display:flex;justify-content:{"flex-end" if out else "flex-start"}">'
                    f'<div style="max-width:82%;background:{bg};color:{t["outink"]};padding:9px 13px 7px;border-radius:18px;'
                    f'border-{"bottom-right" if out else "bottom-left"}-radius:5px;box-shadow:0 1px 1px #0000001f">{name_html}'
                    f'<div style="font-size:{fs:.0f}px;line-height:1.3">{text}</div>'
                    f'<div style="text-align:right;font-size:13px;color:{t["sub"]};margin-top:2px">{time}{tick}</div></div></div>')
    thread = f'<div style="flex:1;display:flex;flex-direction:column;justify-content:flex-end;gap:12px;padding:14px 14px 10px;overflow:hidden">{"".join(rows)}</div>'
    composer = (f'<div style="flex:none;background:{t["head"]};padding:8px 14px;display:flex;gap:10px;align-items:center;border-top:1px solid #00000010">'
                f'<div style="flex:1;height:38px;border-radius:19px;background:#fff;border:1px solid #00000018"></div></div>')
    return (f'<div style="width:{SCREEN_W}px;height:{SCREEN_H}px;background:{t["bg"]};display:flex;flex-direction:column;'
            f'font-family:{FONT};-webkit-font-smoothing:antialiased;overflow:hidden">'
            f'<div style="background:{t["head"]}">{_status("#000")}</div>{head}{thread}{composer}'
            f'<div style="background:{t["head"]}">{_home("#000")}</div></div>')
