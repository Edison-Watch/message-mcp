"""Icon helpers shared by the diagram generators: inline line icons plus SVGs from docs/diagrams/icons."""
SYM={
'bot':'<rect x="4" y="8" width="16" height="12" rx="3"/><path d="M12 8V4.5"/><circle cx="12" cy="3.5" r="1"/><circle cx="9" cy="14" r="1.2" fill="currentColor"/><circle cx="15" cy="14" r="1.2" fill="currentColor"/><path d="M2 13v3M22 13v3"/>',
'shield':'<path d="M12 3l8 3v6c0 5-3.5 8-8 9-4.5-1-8-4-8-9V6z"/><path d="M8.5 12l2.5 2.5 4.5-5"/>',
'server':'<rect x="3" y="4" width="18" height="7" rx="2"/><rect x="3" y="13" width="18" height="7" rx="2"/><circle cx="7" cy="7.5" r="1" fill="currentColor"/><circle cx="7" cy="16.5" r="1" fill="currentColor"/><path d="M11 7.5h6M11 16.5h6"/>',
'db':'<ellipse cx="12" cy="5" rx="8" ry="3"/><path d="M4 5v14c0 1.7 3.6 3 8 3s8-1.3 8-3V5"/><path d="M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3"/>',
'bridge':'<path d="M2 18h20M4 18v-6M20 18v-6M4 12q8-9 16 0M9 8.7V18M15 8.7V18"/>',
'plug':'<path d="M9 2v6M15 2v6M6 8h12v3a6 6 0 0 1-12 0zM12 17v5"/>',
'chat':'<path d="M21 11.5a8.5 8.5 0 0 1-12.6 7.4L3 20.5l1.6-5A8.5 8.5 0 1 1 21 11.5z"/><path d="M9 9.5c0 3 2.5 5.5 5.5 5.5l1-1.5-2-1-1 1c-1-.5-1.5-1-2-2l1-1-1-2z" fill="currentColor" stroke="none"/>',
'laptop':'<rect x="4" y="5" width="16" height="11" rx="1.5"/><path d="M2 19.5h20"/>',
'cloud':'<path d="M7 19h10.5a4.5 4.5 0 0 0 .5-9 6.5 6.5 0 0 0-12.5 1.5A3.8 3.8 0 0 0 7 19z"/>',
'globe':'<circle cx="12" cy="12" r="9"/><path d="M3 12h18"/><ellipse cx="12" cy="12" rx="4" ry="9"/>',
'lock':'<rect x="5" y="11" width="14" height="10" rx="2"/><path d="M8 11V7a4 4 0 0 1 8 0v4"/>',
'home':'<path d="M3 11l9-7 9 7M5 9.5V20h14V9.5M10 20v-5h4v5"/>',
'key':'<circle cx="8" cy="15" r="4"/><path d="M11 12l9-9M17 6l3 3M14.5 8.5l2 2"/>',
'user':'<circle cx="12" cy="8" r="4"/><path d="M4 21c0-4 3.6-7 8-7s8 3 8 7"/>',
'reply':'<path d="M9 15L4 10l5-5"/><path d="M4 10h10a6 6 0 0 1 6 6v3"/>',
'gauge':'<path d="M4 18a8 8 0 1 1 16 0"/><path d="M12 18l4-6"/>',
'clock':'<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>',
'ban':'<circle cx="12" cy="12" r="9"/><path d="M5.6 5.6l12.8 12.8"/>',
'power':'<path d="M12 3v9"/><path d="M6.3 7a8 8 0 1 0 11.4 0"/>',
'list':'<path d="M8 6h13M8 12h13M8 18h13"/><circle cx="4" cy="6" r="1" fill="currentColor"/><circle cx="4" cy="12" r="1" fill="currentColor"/><circle cx="4" cy="18" r="1" fill="currentColor"/>',
'card':'<rect x="2.5" y="5" width="19" height="14" rx="2"/><path d="M2.5 10h19M6 15h4"/>',
'tunnel':'<path d="M3 20V12a9 9 0 0 1 18 0v8"/><path d="M7 20v-8a5 5 0 0 1 10 0v8"/><path d="M2 20h20"/>',
'qr':'<rect x="3" y="3" width="7" height="7"/><rect x="14" y="3" width="7" height="7"/><rect x="3" y="14" width="7" height="7"/><path d="M14 14h3v3M21 14v7h-4M14 21v-3"/>',
'moon':'<path d="M20 14.5A8 8 0 1 1 9.5 4a6.5 6.5 0 0 0 10.5 10.5z"/>',
'bubble':'<path d="M4 4.5h16v11.5H10l-6 4.5z"/><path d="M8 9h8M8 12.5h5"/>',
'phone':'<rect x="7" y="2.5" width="10" height="19" rx="2"/><path d="M11 18.5h2"/>',
}
defs="".join(f'<symbol id="i-{k}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">{v}</symbol>' for k,v in SYM.items())
def I(n,x,y,s=24,c="#1a1a2e"): return f'<use href="#i-{n}" x="{x}" y="{y}" width="{s}" height="{s}" style="color:{c}"/>'

import base64,re
import os
ED=os.path.join(os.path.dirname(os.path.abspath(__file__)),"icons")+"/"
def E(n,x,y,s=24,c="#1a1a2e"):
    t=open(ED+n+".svg").read()
    if n in KEEP: t=t
    else:
     t=re.sub(r'#000(000)?\b',c,t); t=t if '<mask' in t else re.sub(r'#fff(fff)?\b',c,t); t=t.replace("currentColor",c)
    if n not in KEEP: t=re.sub(r'<svg ',f'<svg fill="{c}" ',t,count=1) if 'fill=' not in t.split('>')[0] else t
    return f'<image href="data:image/svg+xml;base64,{base64.b64encode(t.encode()).decode()}" x="{x}" y="{y}" width="{s}" height="{s}"/>'
KEEP={"postgres"}
EXT={"db":"postgres","bot":"robot","shield":"shield-check","tunnel":"tunnel","laptop":"developer","mcp":"mcp"}
_I=I
def I(n,x,y,s=24,c="#1a1a2e"):
    return E(EXT[n],x,y,s,c) if n in EXT else _I(n,x,y,s,c)
def T(x,y,t,cls="s",anchor="start",st=""): return f'<text x="{x}" y="{y}" class="{cls}" text-anchor="{anchor}" style="{st}">{t}</text>'
def chip(x,y,ic,c): # rounded icon tile
    return f'<rect x="{x}" y="{y}" width="40" height="40" rx="10" fill="{c}" opacity=".14"/>'+I(ic,x+8,y+8,24,c)
def pill(x,y,t,ic,col="#333",anchor="middle",fs=12):
    w=len(t)*fs*0.6+36; rx={"middle":x-w/2,"end":x-w,"start":x}[anchor]
    return (f'<rect x="{rx:.0f}" y="{y-16}" width="{w:.0f}" height="24" rx="12" fill="#fff" stroke="{col}" stroke-width="1.2"/>'
            +I(ic,rx+8,y-12,15,col)+f'<text x="{rx+27:.0f}" y="{y}" style="font-size:{fs}px;font-weight:700;fill:{col}">{t}</text>')
def badge(cx,cy,n): return f'<g class="badge"><circle cx="{cx}" cy="{cy}" r="15"/><text x="{cx}" y="{cy+5}">{n}</text></g>'
