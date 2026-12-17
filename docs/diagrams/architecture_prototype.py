"""Generates docs/diagrams/architecture-prototype.html (the original hosted + on-device prototype diagram); render with: node render.js architecture-prototype 1700 1060"""
import os, icons_lib as gen
from icons_lib import I, E, defs
gen.KEEP.add('whatsapp')
WA=lambda x,y,s: E('whatsapp',x,y,s)
def waimg(s): return f'<svg width="{s}" height="{s}" style="display:inline-block;vertical-align:middle">'+WA(0,0,s)+'</svg>'
BK,GR,CY,WH,PW="#000000","#9BA4A6","#C3FFFD","#F9F9F9","#FFFFFF"
G2,G3,GN,RD="#383838","#1C1C1C","#00C781","#FF3B4D"
MONO="'JetBrains Mono','IBM Plex Mono',ui-monospace,Menlo,monospace"
O=[];A=O.append; W,H=1700,1060
def T(x,y,t,size=13,fill=GR,anchor="start",weight=400,mono=False):
    f=f"font-family:{MONO};" if mono else ""
    return f'<text x="{x}" y="{y}" text-anchor="{anchor}" style="{f}font-size:{size}px;font-weight:{weight};fill:{fill}">{t}</text>'
def box(x,y,w,h,stroke=CY,tag=None,sw=1.5,fill=BK,dash=""):
    s=f'<rect x="{x}" y="{y}" width="{w}" height="{h}" fill="{fill}" stroke="{stroke}" stroke-width="{sw}" {dash}/>'
    if tag is not None:
        tw,th=w*0.4,h*0.1
        s+=f'<rect x="{x+sw/2}" y="{y+sw/2}" width="{tw:.1f}" height="{th:.1f}" fill="{CY}"/>'
        if tag: s+=T(x+8,y+sw/2+th/2+4,tag,min(11,th*0.62),BK,weight=700,mono=True)
    return s

def cloud(x,y,w,h,seg,stroke,sw=1.5,dash=""):
    import itertools
    sizes=itertools.cycle([1.25,0.8,1.05,0.9,1.15])
    def edge(p0,p1,top=False):
        (x0,y0),(x1,y1)=p0,p1; L=((x1-x0)**2+(y1-y0)**2)**.5
        parts=[];acc=0
        while acc<L-1:
            s=seg*next(sizes)*(1.35 if top else 1); s=min(s,L-acc)
            if L-acc-s<seg*0.5: s=L-acc
            parts.append(s);acc+=s
        d="";acc=0
        for s in parts:
            acc+=s; px=x0+(x1-x0)*acc/L; py=y0+(y1-y0)*acc/L; r=s*0.58
            d+=f" A {r:.1f} {r:.1f} 0 0 1 {px:.1f} {py:.1f}"
        return d
    P=[(x,y),(x+w,y),(x+w,y+h),(x,y+h)]
    d=f"M {x} {y}"+edge(P[0],P[1],True)+edge(P[1],P[2])+edge(P[2],P[3])+edge(P[3],P[0])+" Z"
    return f'<path d="{d}" fill="{BK}" stroke="{stroke}" stroke-width="{sw}" stroke-linejoin="round" {dash}/>'

def cloud2(shapes,stroke,sw=1.6):
    def sh(s,fill):
        if s[0]=="c": return f'<circle cx="{s[1]}" cy="{s[2]}" r="{s[3]}" fill="{fill}"/>'
        return f'<rect x="{s[1]}" y="{s[2]}" width="{s[3]}" height="{s[4]}" rx="{s[5]}" fill="{fill}"/>'
    out=f'<g stroke="{stroke}" stroke-width="{sw*2}">'+"".join(sh(s,stroke) for s in shapes)+'</g>'
    return out+"".join(sh(s,BK) for s in shapes)
def pill(x,y,t,ic,col=CY,anchor="middle"):
    w=len(t)*7+34; rx={"middle":x-w/2,"end":x-w,"start":x}[anchor]
    return f'<rect x="{rx:.0f}" y="{y-14}" width="{w:.0f}" height="22" fill="{BK}" stroke="{col}" stroke-width="1"/>'+I(ic,rx+7,y-10,14,col)+T(rx+26,y+1,t,11,col,weight=700,mono=True)
# background grid markers
for gx in range(50,W,50):
    for gy in range(100,H-40,50):
        if (gx*7+gy*3)%11==0: A(f'<rect x="{gx}" y="{gy}" width="2" height="2" fill="{CY}" opacity=".55"/>')
# title + hackbox
A(f'<rect x="36" y="22" width="40" height="40" fill="none" stroke="{CY}" stroke-width="2"/><rect x="37" y="23" width="16" height="4" fill="{CY}"/>')
A(T(92,52,"WhatsApp ⇄ Agent: hosted + on-device",28,PW,weight=800))
A(T(94,76,"ARCHITECTURE / v2 / HUMANIP",11,GR,mono=True,weight=600))
DY=0
A(f'<g transform="translate(0,{DY})">')
# railway region
A(box(250,110,835,770,G2,None,1.2,BK,'stroke-dasharray="6 6"'))
A(I("cloud",268,122,22,GR)+T(298,139,"humanip",14,PW,weight=700,mono=True))
# agent
A(box(20,425,180,160,CY,"AGENT"))
A(I("bot",74,452,64,CY)+T(110,548,"Agent",17,PW,"middle",700)+T(110,568,"your app",12,GR,"middle"))
# gateway
A(box(280,250,250,450,CY,"01 POLICY"))
A(I("shield",298,308,40,CY)+T(348,326,"mcp-gateway",17,PW,weight=700)+T(348,344,"every send checked",11,GR,mono=True))
rules=[("user","user↔acct",CY),("reply","reply-first",GN),("gauge","rate caps",CY),("clock","new-acct",CY),("ban","broadcast",RD),("power","kill switch",RD),("list","audit log",CY),("card","plan limits",CY)]
for i,(ic,t,c) in enumerate(rules):
    col,row=i%2,i//2; x=296+col*114; y=366+row*80
    A(f'<rect x="{x}" y="{y}" width="104" height="70" fill="{G3}" stroke="{G2}"/>'+I(ic,x+38,y+9,28,c)+T(x+52,y+58,t,11,PW,"middle",600,True))
# synapse
A(box(580,395,180,155,CY,"MATRIX"))
A(I("server",642,425,52,CY)+T(670,503,"Synapse",17,PW,"middle",700)+T(670,522,"homeserver",11,GR,"middle",mono=True))
# postgres
A(box(580,640,180,165,GR,None))
A(I("db",630,652,80)+T(670,760,"Postgres",17,PW,"middle",700)+I("key",616,772,15,GR)+T(637,784,"session keys",11,GR,mono=True))
# hosted bridges
A(box(810,150,250,345,CY,"02 HOSTED"))
A(T(935,206,"Hosted bridges",17,PW,"middle",700)+T(935,223,"paid · always on",11,GR,"middle",mono=True))
for j,ip in enumerate(["A","B"]):
    y=236+j*124
    A(f'<rect x="832" y="{y}" width="206" height="110" fill="{G3}" stroke="{G2}"/>')
    for k in range(3):
        yy=y+12+k*24
        A(f'<rect x="846" y="{yy}" width="128" height="16" fill="{BK}" stroke="{G2}"/>'+"".join(f'<rect x="{852+m*8}" y="{yy+4}" width="3" height="8" fill="{G2}"/>' for m in range(14))+f'<rect x="986" y="{yy+5}" width="6" height="6" fill="{GN}"/><rect x="998" y="{yy+5}" width="6" height="6" fill="{GN if k!=1 else CY}"/>')
    A(f'<rect x="846" y="{y+84}" width="84" height="18" fill="{BK}" stroke="{CY}"/>'+I("globe",851,y+86,13,CY)+T(869,y+97,f"IP_{ip}",11,CY,weight=700,mono=True)+I("user",942,y+86,13,GR)+T(959,y+97,"×25",11,GR,weight=700,mono=True))
    A(WA(1006,y+76,28))
# wsproxy
A(box(810,640,250,165,CY,"03 TUNNEL"))
A(I("tunnel",905,672,58,CY)+T(935,752,"wsproxy",17,PW,"middle",700)+I("lock",878,766,14,GR)+T(898,778,"no open ports",11,GR,mono=True))
# whatsapp node
A(cloud2([("r",1170,238,240,87,43.5),("c",1237,250,48),("c",1302,232,62),("c",1357,257,36)],CY,1.8))
A(WA(1270,190,64)+T(1290,288,"WhatsApp servers",16,PW,"middle",700)+T(1290,306,"linked-device protocol",11,GR,"middle",mono=True))
# arrows
mk=lambda i,c: f'<marker id="{i}" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse"><path d="M0,0L10,5L0,10z" fill="{c}"/></marker>'
A(f'''<g fill="none" stroke="{GR}" stroke-width="1.6">
<path d="M200 505H276" marker-end="url(#a)" marker-start="url(#a)"/>
<path d="M530 470H576" marker-end="url(#a)" marker-start="url(#a)"/>
<path d="M670 550V636" marker-end="url(#a)"/>
<path d="M760 440H785V330H806" marker-end="url(#a)" marker-start="url(#a)"/>
<path d="M760 520H785V720H806" marker-end="url(#a)" marker-start="url(#a)"/></g>
<path d="M1060 290H1166" fill="none" stroke="{CY}" stroke-width="2.5" marker-end="url(#c)" marker-start="url(#c)"/>
<path d="M1414 290H1466" fill="none" stroke="{CY}" stroke-width="2.5" marker-end="url(#c)" marker-start="url(#c)"/>
<path d="M1140 800H1100V720H1064" fill="none" stroke="{CY}" stroke-width="2.5" stroke-dasharray="7 6" marker-end="url(#c)"/>
<path d="M1300 640V330" fill="none" stroke="{CY}" stroke-width="2.5" stroke-dasharray="7 6" marker-end="url(#c)" marker-start="url(#c)"/>''')
A(pill(238,490,"MCP","mcp",GR)); A(pill(1160,352,"STATIC_IP","globe")); A(pill(1310,470,"HOME_IP","home",CY,"start"))
# legend
ly=955
A(f'<line x1="40" y1="{ly}" x2="90" y2="{ly}" stroke="{CY}" stroke-width="2.5"/>'+T(100,ly+4,"HOSTED ROUTE",11,PW,weight=700,mono=True))
A(f'<line x1="230" y1="{ly}" x2="280" y2="{ly}" stroke="{CY}" stroke-width="2.5" stroke-dasharray="7 6"/>'+T(290,ly+4,"ON-DEVICE ROUTE (WSS)",11,PW,weight=700,mono=True))
A(f'<rect x="490" y="{ly-6}" width="12" height="12" fill="{GN}"/>'+T(510,ly+4,"ALLOWED",11,PW,weight=700,mono=True)+f'<rect x="590" y="{ly-6}" width="12" height="12" fill="{RD}"/>'+T(610,ly+4,"BLOCKED",11,PW,weight=700,mono=True))
for n,t in enumerate(["01 policy gate","02 static-IP shards","03 outbound tunnel","04 runs on your Mac"]):
    A(f'<rect x="{40+n*190}" y="{ly+30}" width="22" height="16" fill="{CY}"/>'+T(44+n*190,ly+42,t[:2],10,BK,weight=700,mono=True)+T(68+n*190,ly+43,t[3:],12,GR,mono=True))
A('</g>')
svg=f'<svg width="{W}" height="{H}" viewBox="0 0 {W} {H}" style="position:absolute;left:0;top:0"><defs>{defs}{mk("a",GR)}{mk("c",CY)}</defs>'+"".join(O)+'</svg>'
def ic(n,s,c): return f'<svg width="{s}" height="{s}" style="display:inline-block;vertical-align:middle"><defs>{defs}</defs>{I(n,0,0,s,c)}</svg>'
F="font-family:Inter,Arial;"
# ---------- MacBook (space black, from eito.me/ui) ----------
DW,DH=1000,640; BEZ,RIM=13,6; LW,LH=DW+38,DH+38; BH,OV=26,40; BW=LW+OV*2; DEVW,DEVH=BW,LH+BH
cx=BW/2; base=f"M 46 1 L {cx-54} 1 Q {cx} 12 {cx+54} 1 L {BW-46} 1 L {BW-1} {BH-11} Q {BW-1} {BH} {BW-12} {BH} L 12 {BH} Q 1 {BH} 1 {BH-11} Z"
row=lambda icn,c,t1,t2,right: f'<div style="display:flex;align-items:center;gap:14px;padding:14px 18px;background:#0c0c0c;border:1.5px solid {G2}">{ic(icn,34,c)}<div><div style="font-size:22px;font-weight:700;color:#fff">{t1}</div><div style="font-size:19px;color:{GR};font-family:{MONO}">{t2}</div></div><span style="margin-left:auto;font-size:22px;color:{CY};font-weight:800">{right}</span></div>'
mac_screen=f'''<div style="position:absolute;inset:0;background:#000"></div>
<div style="position:absolute;inset:0;background-image:radial-gradient({CY} 1.2px,transparent 1.2px);background-size:40px 40px;opacity:.25"></div>
<div style="position:absolute;left:120px;top:60px;width:760px;height:540px;background:#050505;border:1.5px solid {G2};overflow:hidden;{F}">
 <div style="height:52px;background:#111;display:flex;align-items:center;padding:0 20px;gap:10px;border-bottom:1.5px solid {G2}">
  <span style="width:15px;height:15px;border-radius:50%;background:#ff5f57"></span><span style="width:15px;height:15px;border-radius:50%;background:#febc2e"></span><span style="width:15px;height:15px;border-radius:50%;background:#28c840"></span>
  <span style="flex:1;text-align:center;font-size:21px;font-weight:700;color:#fff;margin-right:70px;font-family:{MONO}">WHATSAPP_BRIDGE</span></div>
 <div style="display:flex;gap:24px;padding:28px">
  <div style="width:300px;border:2px solid {CY};padding:26px;text-align:center;position:relative">
   <div style="position:absolute;left:0;top:0;width:40%;height:10%;background:{CY}"></div>
   <div style="width:120px;height:120px;margin:22px auto 0">{waimg(120)}</div>
   <div style="margin-top:22px;font-size:30px;font-weight:800;color:#fff;display:flex;align-items:center;justify-content:center;gap:12px"><span style="width:16px;height:16px;background:{GN}"></span>Connected</div>
   <div style="margin-top:12px;font-size:20px;color:{GR};font-family:{MONO}">+44 7353 ••• 667</div>
   <div style="margin-top:20px;display:flex;align-items:center;justify-content:center;gap:10px;font-size:19px;color:{CY};font-weight:700;font-family:{MONO}">{ic("home",26,CY)}HOME_WIFI</div>
  </div>
  <div style="flex:1;display:flex;flex-direction:column;gap:14px">
   {row("chat","#25D366","Eito","hey sup","↓").replace(ic("chat",34,"#25D366"),waimg(34))}
   {row("bot",CY,"Agent reply","Hi from Claude","✓✓")}
   <div style="display:flex;align-items:center;gap:14px;padding:14px 18px;border:1.5px solid {GN};background:#04140d">{ic("shield",32,GN)}<div style="font-size:20px;font-weight:700;color:{GN};font-family:{MONO}">POLICY OK · 12/60 HR</div></div>
   <div style="display:flex;align-items:center;justify-content:space-between;padding:6px 4px 0;font-size:21px;color:#fff;font-weight:600">Agent can reply<span style="width:64px;height:34px;background:{CY};position:relative"><span style="position:absolute;right:3px;top:3px;width:28px;height:28px;background:#000"></span></span></div>
  </div></div></div>'''
macbook=f'''<div style="position:absolute;left:1125px;top:612px;width:{DEVW*0.5}px;height:{DEVH*0.5}px"><div style="width:{DEVW}px;height:{DEVH}px;transform:scale(0.5);transform-origin:top left;position:relative">
<svg width="{BW}" height="{BH}" style="position:absolute;left:0;top:{LH}px"><defs><linearGradient id="mb" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#54545a"/><stop offset=".4" stop-color="#3c3c40"/><stop offset="1" stop-color="#242427"/></linearGradient></defs><path d="{base}" fill="url(#mb)"/><path d="M 46 1 L {cx-54} 1 Q {cx} 12 {cx+54} 1 L {BW-46} 1" fill="none" stroke="rgba(255,255,255,.14)" stroke-width="1.2"/></svg>
<div style="position:absolute;left:{OV}px;top:0;width:{LW}px;height:{LH}px;border-radius:26px;background:linear-gradient(180deg,#48484b,#37373a 55%,#2c2c2e);padding:{RIM}px;box-sizing:border-box;box-shadow:inset 0 1px 0 rgba(255,255,255,.2)">
<div style="width:100%;height:100%;border-radius:20px;background:#050505;padding:{BEZ}px;box-sizing:border-box">
<div style="position:relative;width:100%;height:100%;border-radius:8px;overflow:hidden;background:#000">{mac_screen}
<div style="position:absolute;top:0;left:50%;transform:translateX(-50%);width:190px;height:20px;background:#050505;border-radius:0 0 11px 11px"></div>
</div></div></div></div></div>'''
# ---------- iPhone (black titanium, WhatsApp dark mode) ----------
bubble=lambda txt,t,out: f'''<div style="align-self:{"flex-end" if out else "flex-start"};max-width:80%;background:{"#005c4b" if out else "#1f2c34"};border-radius:14px;padding:12px 16px 8px;font-size:24px;color:#e9edef">{txt}<div style="text-align:right;font-size:16px;color:#8696a0">{t}{' <b style="color:#53bdeb">✓✓</b>' if out else ''}</div></div>'''
phone_screen=f'''<div style="position:absolute;inset:0;background:#0b141a;{F}display:flex;flex-direction:column"><div style="height:64px;background:#1f2c34"></div>
<div style="background:#1f2c34;color:#e9edef;display:flex;align-items:center;gap:14px;padding:6px 18px 16px"><span style="font-size:30px">‹</span><span style="width:52px;height:52px;border-radius:50%;background:#3b4a54;display:flex;align-items:center;justify-content:center;font-size:24px;font-weight:800">E</span><div><div style="font-size:25px;font-weight:700">Eito</div><div style="font-size:18px;color:#8696a0">online</div></div></div>
<div style="flex:1;display:flex;flex-direction:column;gap:16px;padding:24px 18px">
<div style="align-self:center;background:#182229;color:#8696a0;font-size:17px;padding:8px 14px;border-radius:8px;display:flex;gap:8px;align-items:center">{ic("laptop",22,"#8696a0")}linked device: your Mac</div>
{bubble("hey sup","01:35",False)}{bubble("Hi from Claude 👋","01:36",True)}
<div style="align-self:flex-end;display:flex;align-items:center;gap:6px;font-size:16px;color:{CY};font-weight:700;font-family:{MONO}">{ic("bot",20,CY)}SENT_BY_AGENT</div></div>
<div style="display:flex;gap:10px;padding:12px 14px 34px;background:#1f2c34"><div style="flex:1;height:52px;border-radius:26px;background:#2a3942"></div><div style="width:52px;height:52px;border-radius:50%;background:#00a884"></div></div></div>'''
PW_,PH=430,920; ps=0.48
phone=f'''<div style="position:absolute;left:1472px;top:118px;width:{PW_*ps}px;height:{PH*ps}px"><div style="width:{PW_}px;height:{PH}px;transform:scale({ps});transform-origin:top left;position:relative">
<div style="position:absolute;top:286px;height:104px;width:3px;right:-1px;background:#4a4a4d"></div><div style="position:absolute;top:250px;height:62px;width:3px;left:-1px;background:#4a4a4d"></div>
<div style="position:absolute;inset:0;border-radius:68px;background:linear-gradient(90deg,#141416 0%,#4a4a4d 12%,#2a2a2c 30%,#151517 50%,#2a2a2c 70%,#525256 88%,#131315 100%);padding:14px;box-sizing:border-box;box-shadow:inset 0 0 0 1px rgba(255,255,255,.18)">
<div style="width:100%;height:100%;border-radius:57px;background:#000;padding:3px;box-sizing:border-box"><div style="position:relative;width:100%;height:100%;border-radius:55px;overflow:hidden">{phone_screen}
<div style="position:absolute;top:12px;left:50%;transform:translateX(-50%);width:118px;height:34px;border-radius:20px;background:#000"></div></div></div></div></div></div>'''
cap=lambda x,y,t,c: f'<div style="position:absolute;left:{x}px;top:{y}px;font:700 12px {MONO};color:{c};display:flex;gap:6px;align-items:center;letter-spacing:.02em">{t}</div>'
extra=cap(1494,566,ic("phone",16,GR)+"YOUR WHATSAPP (PRIMARY)",GR)+cap(1215,984,ic("laptop",16,CY)+"04 · YOUR MAC · ON-DEVICE",CY)
open(os.path.join(os.path.dirname(os.path.abspath(__file__)),'architecture-prototype.html'),'w').write(f'''<!doctype html><html><head><meta charset="utf-8"><style>body{{margin:0;background:#000;font-family:Inter,"Helvetica Neue",Arial,sans-serif}}text{{font-family:Inter,Arial}}</style></head>
<body><div style="position:relative;width:{W}px;height:{H}px;background:#000">{svg}<div style="position:absolute;left:0;top:{DY}px;width:{W}px;height:{H-DY}px">{phone}{macbook}{extra}</div></div></body></html>''')
