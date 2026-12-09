"""Assembles timed PNG frames into an optimized GIF of the given width."""
import json, sys
from PIL import Image
src, dst, width = sys.argv[1], sys.argv[2], int(sys.argv[3])
frames = json.load(open(f"{src}/frames.json"))
imgs, durs = [], []
for i, (path, t) in enumerate(frames):
    nxt = frames[i + 1][1] if i + 1 < len(frames) else t + 2500  # hold the last frame
    im = Image.open(path).convert("RGB")
    im = im.resize((width, round(im.height * width / im.width)), Image.LANCZOS)
    imgs.append(im)
    durs.append(max(20, nxt - t))
# One shared palette from a few frames keeps colours stable and the file small.
picks = [round(k * (len(imgs) - 1) / 7) for k in range(8)]
sample = Image.new("RGB", (width, imgs[0].height * len(picks)))
for k, idx in enumerate(picks):
    sample.paste(imgs[idx], (0, imgs[0].height * k))
pal = sample.quantize(colors=128, method=Image.Quantize.MEDIANCUT)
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
