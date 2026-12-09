"""Assembles timed PNG frames into an optimized GIF of the given width, with
each frame's step label in a band under the page."""
import json, sys
from PIL import Image, ImageDraw, ImageFont

BAND, BG, LINE, TEXT = 44, (5, 11, 20), (34, 211, 238), (230, 246, 255)
FONT = ImageFont.truetype("/usr/share/fonts/truetype/dejavu/DejaVuSansMono-Bold.ttf", 18)


def with_band(page, text):
    out = Image.new("RGB", (page.width, page.height + BAND), BG)
    out.paste(page, (0, 0))
    draw = ImageDraw.Draw(out)
    draw.line([(0, page.height), (page.width, page.height)], fill=LINE, width=2)
    draw.text((18, page.height + BAND // 2 + 1), text, font=FONT, fill=TEXT, anchor="lm")
    return out
src, dst, width = sys.argv[1], sys.argv[2], int(sys.argv[3])
frames = json.load(open(f"{src}/frames.json"))
imgs, durs = [], []
for i, (path, t, text) in enumerate(frames):
    nxt = frames[i + 1][1] if i + 1 < len(frames) else t + 2500  # hold the last frame
    im = Image.open(path).convert("RGB")
    im = im.resize((width, round(im.height * width / im.width)), Image.LANCZOS)
    imgs.append(with_band(im, text))
    durs.append(max(20, nxt - t))
# A palette per frame keeps each screen's colours true.
q = [im.quantize(colors=128, method=Image.Quantize.MEDIANCUT, dither=Image.Dither.NONE) for im in imgs]
# Merge identical consecutive frames.
outf, outd = [q[0]], [durs[0]]
for im, d in zip(q[1:], durs[1:]):
    if im.tobytes() == outf[-1].tobytes():
        outd[-1] += d
    else:
        outf.append(im); outd.append(d)
outf[0].save(dst, save_all=True, append_images=outf[1:], duration=outd, loop=0, optimize=True, disposal=1)
print(len(outf), "frames,", sum(outd) / 1000, "s")
