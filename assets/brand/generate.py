#!/usr/bin/env python3
"""Generates every apman brand SVG from exact geometry. Usage: python3 generate.py [outdir]"""
import math, os, sys
def f(v): return f"{v:.2f}".rstrip('0').rstrip('.')
def ring(cx,cy,R,r):  # outer cw, inner ccw (nonzero-safe)
    return (f"M{f(cx-R)},{f(cy)}a{f(R)},{f(R)} 0 1,1 {f(2*R)},0a{f(R)},{f(R)} 0 1,1 {f(-2*R)},0z"
            f"M{f(cx-r)},{f(cy)}a{f(r)},{f(r)} 0 1,0 {f(2*r)},0a{f(r)},{f(r)} 0 1,0 {f(-2*r)},0z")
def rect(x,y,w,h): return f"M{f(x)},{f(y)}h{f(w)}v{f(h)}h{f(-w)}z"
def arch(cx,cy,R,r):
    return f"M{f(cx-R)},{f(cy)}A{f(R)},{f(R)} 0 0,1 {f(cx+R)},{f(cy)}H{f(cx+r)}A{f(r)},{f(r)} 0 0,0 {f(cx-r)},{f(cy)}z"
def stem_cut(x,y,w,h,c):  # rect with top-right chamfer
    return f"M{f(x)},{f(y)}H{f(x+w-c)}L{f(x+w)},{f(y+c)}V{f(y+h)}H{f(x)}z"
# ---- wordmark: x-height 40, weight 9, gap 7
def g_a(x,cut=0): return ring(x+20,20,20,11)+(stem_cut(x+31,0,9,40,cut) if cut else rect(x+31,0,9,40))
def g_p(x): return ring(x+20,20,20,11)+rect(x,0,9,58)
def g_n(x): return rect(x,0,9,40)+arch(x+20,20,20,11)+rect(x+31,20,9,20)
def g_m(x): return rect(x,0,9,40)+arch(x+16.5,16.5,16.5,7.5)+rect(x+24,16.5,9,23.5)+arch(x+40.5,16.5,16.5,7.5)+rect(x+48,16.5,9,23.5)
def word(cut=0): return g_a(0,cut)+g_p(47)+g_m(94)+g_a(158,cut)+g_n(205)
WORD_W, WORD_H = 245, 58
# ---------------------------------------------------------------- symbol
# "Hex orbit": an app package (soft isometric box) inside a ring of six rounded
# segments that follow the box's own hexagon -- apman managing your AppImages.
# The design box is 100 x 100, centred on (50, 50). Gaps are real transparency.
OUT = sys.argv[1] if len(sys.argv) > 1 else os.path.dirname(os.path.abspath(__file__))
os.makedirs(OUT + '/icon', exist_ok=True)
EMB, INK, PAP = "#FF5B2E", "#15161B", "#F4F1EA"

BOX = 26          # box circumradius
BOX_ROUND = 3.8   # corner rounding of the box silhouette
SEAM = 2.6        # gap between box faces
ORBIT = 40        # circumradius of the orbit hexagon
ORBIT_W = 9       # orbit stroke width
ORBIT_INSET = .17 # each segment stops this far (fraction of an edge) short of the corners

# box face gradients, top to bottom: light top, mid left, deep right
FACE_GRAD = {'top': ("#FFA47A", "#FF7A4A"), 'left': ("#FF6A3D", "#EF4D21"), 'right': ("#DD4A20", "#B5360F")}
# orbit colour per variant; the free-form app icon uses a soft slate gradient that reads on dark and light docks
ORBIT_COL = {'': INK, '-dark': PAP, '-mono': 'currentColor'}
ICON_ORBIT_GRAD = ("#737884", "#3B3E47")

def pts(p): return "M" + "L".join(f"{f(a)},{f(b)}" for a, b in p) + "z"
def hexpts(s, cx=50, cy=50):
    k = .866 * s
    return [(cx, cy-s), (cx+k, cy-s/2), (cx+k, cy+s/2), (cx, cy+s), (cx-k, cy+s/2), (cx-k, cy-s/2)]
def cube_faces(cx, cy, s):
    k = .866 * s
    T, UR, LR = (cx, cy-s), (cx+k, cy-s/2), (cx+k, cy+s/2)
    B, LL, UL, C = (cx, cy+s), (cx-k, cy+s/2), (cx-k, cy-s/2), (cx, cy)
    return pts([T, UR, C, UL]), pts([UL, C, B, LL]), pts([C, UR, LR, B])
def orbit_path():
    V = hexpts(ORBIT); d = ""
    for i in range(6):
        a, b = V[i], V[(i+1) % 6]
        p = (a[0] + (b[0]-a[0])*ORBIT_INSET, a[1] + (b[1]-a[1])*ORBIT_INSET)
        q = (a[0] + (b[0]-a[0])*(1-ORBIT_INSET), a[1] + (b[1]-a[1])*(1-ORBIT_INSET))
        d += f"M{f(p[0])},{f(p[1])}L{f(q[0])},{f(q[1])}"
    return d

def symbol(variant, uid):
    """Return (defs, body). variant: '', '-dark', '-mono' or 'icon'."""
    mono = variant == '-mono'
    # box: faces clipped to a rounded hexagon, seams cut along the three inner edges
    s_in = BOX - BOX_ROUND/.866
    m = (f'<mask id="{uid}m" maskUnits="userSpaceOnUse" x="0" y="0" width="100" height="100">'
         f'<path d="{pts(hexpts(s_in))}" fill="#fff" stroke="#fff" stroke-width="{2*BOX_ROUND}" stroke-linejoin="round"/>'
         f'<path d="M50,50L{f(50-.866*BOX)},{f(50-BOX/2)}M50,50L{f(50+.866*BOX)},{f(50-BOX/2)}M50,50V{50+BOX}" '
         f'stroke="#000" stroke-width="{SEAM}" stroke-linecap="round"/></mask>')
    defs = m
    if mono:
        fills = ("currentColor",) * 3
    else:
        defs += "".join(f'<linearGradient id="{uid}{n}" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="{a}"/>'
                        f'<stop offset="1" stop-color="{b}"/></linearGradient>' for n, (a, b) in FACE_GRAD.items())
        fills = tuple(f"url(#{uid}{n})" for n in ('top', 'left', 'right'))
    faces = "".join(f'<path fill="{c}" d="{d}"/>' for d, c in zip(cube_faces(50, 50, BOX + 2), fills))
    if variant == 'icon':
        a, b = ICON_ORBIT_GRAD
        defs += (f'<linearGradient id="{uid}o" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="{a}"/>'
                 f'<stop offset="1" stop-color="{b}"/></linearGradient>')
        oc = f"url(#{uid}o)"
    else:
        oc = ORBIT_COL[variant]
    body = (f'<path fill="none" stroke="{oc}" stroke-width="{ORBIT_W}" stroke-linecap="round" d="{orbit_path()}"/>'
            f'<g mask="url(#{uid}m)">{faces}</g>')
    return defs, body

def doc(vb, defs, body):
    return (f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="{vb}" role="img" aria-label="apman">'
            f'<title>apman</title><defs>{defs}</defs>{body}</svg>\n')

TXT = {'': INK, '-dark': PAP, '-mono': 'currentColor'}
for suf in ('', '-dark', '-mono'):
    defs, body = symbol(suf, 'am')
    open(f'{OUT}/apman-symbol{suf}.svg', 'w').write(doc("2 2 96 96", defs, body))
    open(f'{OUT}/apman-wordmark{suf}.svg', 'w').write(
        doc(f"0 0 {WORD_W} {WORD_H}", '', f'<path fill="{TXT[suf]}" d="{word(4.5)}"/>'))
    # lockup: symbol (92 units of its box) scaled to 0.7, centred on the wordmark's x-height, 20 units of gap
    s = .70; sw = 92 * s; gap = 20
    top = 20 - 46*s; bot = max(WORD_H, 20 + 46*s)
    lock = (f'<g transform="translate({f(-4*s)} {f(20 - 50*s)}) scale({f(s)})">{body}</g>'
            f'<path fill="{TXT[suf]}" transform="translate({f(sw+gap)} 0)" d="{word(4.5)}"/>')
    open(f'{OUT}/apman-logo{suf}.svg', 'w').write(doc(f"-1 {f(top-1)} {f(sw+gap+WORD_W+2)} {f(bot-top+2)}", defs, lock))

# desktop app icon: free-form (no tile), soft slate orbit so it reads on dark and light docks
defs, body = symbol('icon', 'ai')
open(f'{OUT}/icon/apman.svg', 'w').write(doc("3 3 94 94", defs, body))
