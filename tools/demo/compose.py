"""Turns the frames from record.js into the README GIF: a browser window and a phone side by side,
with the pointer, taps and the dragged picture drawn on top. Needs Pillow and ffmpeg (5.1 or newer).

    python3 compose.py <frames folder> <gif to write> <picture shown while dragging>
"""
import json
import os
import subprocess
import sys
import tempfile

from PIL import Image, ImageDraw, ImageFilter, ImageFont

if len(sys.argv) != 4:
    sys.exit(__doc__)
SRC, OUT, THUMB = sys.argv[1:]
spec = json.load(open(os.path.join(SRC, "frames.json")))
DW, DH = spec["desk"]["width"], spec["desk"]["height"]
PW, PH = spec["phone"]["width"], spec["phone"]["height"]
PAD, BAR, GAP, BEZEL = 28, 34, 44, 10
phone_w, phone_h = PW + 2 * BEZEL, PH + 2 * BEZEL
W = PAD + DW + GAP + phone_w + PAD
H = PAD + max(BAR + DH, phone_h) + PAD
DX, DY = PAD, PAD + (phone_h - (BAR + DH)) // 2 + 6   # browser window, top left
PX, PY = PAD + DW + GAP, PAD                           # phone, top left
SCREEN_Y = DY + BAR
BG = (236, 240, 246)
ACCENT = (47, 91, 234)


def load_font(size):
    for f in ("/usr/share/fonts/opentype/inter/Inter-Medium.otf", "/Library/Fonts/Inter-Medium.otf",
              "/System/Library/Fonts/Supplemental/Arial.ttf", "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
              "C:/Windows/Fonts/segoeui.ttf", "C:/Windows/Fonts/arial.ttf"):
        if os.path.exists(f):
            return ImageFont.truetype(f, size)
    return ImageFont.load_default(size)


def shadow(size, radius, blur=18, alpha=60):
    w, h = size
    s = Image.new("RGBA", (w + 4 * blur, h + 4 * blur), (0, 0, 0, 0))
    ImageDraw.Draw(s).rounded_rectangle((2 * blur, 2 * blur, 2 * blur + w, 2 * blur + h), radius, fill=(15, 23, 42, alpha))
    return s.filter(ImageFilter.GaussianBlur(blur))


def rounded_mask(size, radius):
    m = Image.new("L", size, 0)
    ImageDraw.Draw(m).rounded_rectangle((0, 0, size[0] - 1, size[1] - 1), radius, fill=255)
    return m


# Everything that stays the same in every frame: background, shadows, window bar, phone body.
base = Image.new("RGBA", (W, H), BG + (255,))
base.alpha_composite(shadow((DW, BAR + DH), 10), (DX - 36, DY - 28))
base.alpha_composite(shadow((phone_w, phone_h), 44), (PX - 36, PY - 28))
win = Image.new("RGBA", (DW, BAR + DH), (0, 0, 0, 0))
wd = ImageDraw.Draw(win)
wd.rounded_rectangle((0, 0, DW - 1, BAR + DH - 1), 10, fill=(243, 244, 246, 255))
for i in range(3):
    wd.ellipse((14 + i * 18, BAR // 2 - 6, 26 + i * 18, BAR // 2 + 6), fill=(209, 213, 219))
pill_w = 300
px0 = (DW - pill_w) // 2
wd.rounded_rectangle((px0, 7, px0 + pill_w, BAR - 7), 10, fill=(255, 255, 255), outline=(226, 232, 240))
font, label = load_font(13), "Home Clipboard"
lx = (DW - wd.textlength(label, font=font)) // 2 + 8
grey = (107, 114, 128)
wd.rounded_rectangle((lx - 17, BAR // 2 - 2, lx - 7, BAR // 2 + 6), 2, fill=grey)       # padlock body
wd.arc((lx - 16, BAR // 2 - 8, lx - 8, BAR // 2 + 2), 180, 360, fill=grey, width=2)     # padlock loop
wd.text((lx, BAR // 2), label, font=font, fill=(75, 85, 99), anchor="lm")
base.alpha_composite(win, (DX, DY))
ImageDraw.Draw(base).rounded_rectangle((PX, PY, PX + phone_w - 1, PY + phone_h - 1), 44, fill=(17, 17, 20))
desk_mask = Image.new("L", (DW, DH), 255)                       # round the window's bottom corners
ImageDraw.Draw(desk_mask).rectangle((0, DH - 10, DW, DH), fill=0)
ImageDraw.Draw(desk_mask).rounded_rectangle((0, DH - 30, DW - 1, DH - 1), 10, fill=255)
phone_mask = rounded_mask((PW, PH), 34)

thumb = Image.open(THUMB).convert("RGBA")
thumb.thumbnail((104, 104))
card = Image.new("RGBA", (thumb.width + 8, thumb.height + 8), (255, 255, 255, 255))
card.alpha_composite(thumb, (4, 4))
card = card.rotate(-6, expand=True, resample=Image.BICUBIC)
card_shadow = shadow(card.size, 4, blur=8, alpha=90)

ARROW = [(0, 0), (0, 21), (5, 16), (9, 25), (13, 23), (9, 15), (16, 15)]


def draw_pointer(img, x, y):
    layer = Image.new("RGBA", img.size, (0, 0, 0, 0))
    d = ImageDraw.Draw(layer)
    pts = [(x + a, y + b) for a, b in ARROW]
    d.polygon([(a + 1, b + 1) for a, b in pts], fill=(0, 0, 0, 60))
    d.polygon(pts, fill=(255, 255, 255, 255), outline=(17, 17, 17, 255), width=1)
    img.alpha_composite(layer)


def draw_tap(img, x, y):
    layer = Image.new("RGBA", img.size, (0, 0, 0, 0))
    d = ImageDraw.Draw(layer)
    d.ellipse((x - 22, y - 22, x + 22, y + 22), fill=ACCENT + (70,), outline=ACCENT + (160,), width=2)
    d.ellipse((x - 8, y - 8, x + 8, y + 8), fill=ACCENT + (150,))
    img.alpha_composite(layer)


with tempfile.TemporaryDirectory() as work:
    lines = []
    for i, f in enumerate(spec["frames"]):
        img = base.copy()
        img.paste(Image.open(os.path.join(SRC, f["desk"])).convert("RGBA"), (DX, SCREEN_Y), desk_mask)
        img.paste(Image.open(os.path.join(SRC, f["phone"])).convert("RGBA"), (PX + BEZEL, PY + BEZEL), phone_mask)
        if f.get("tap"):
            draw_tap(img, PX + BEZEL + f["tap"]["x"], PY + BEZEL + f["tap"]["y"])
        c = f.get("cursor")
        if c:
            x, y = int(DX + c["x"]), int(SCREEN_Y + c["y"])
            if f.get("drag"):
                img.alpha_composite(card_shadow, (x - 14, y - 6))
                img.alpha_composite(card, (x - 2, y + 6))
            draw_pointer(img, x, y)
        name = f"c{i:04d}.png"
        img.convert("RGB").save(os.path.join(work, name))
        lines += [f"file '{name}'", f"duration {f['ms'] / 1000:.3f}"]
    lines.append(f"file 'c{len(spec['frames']) - 1:04d}.png'")   # ffmpeg needs the last frame twice
    with open(os.path.join(work, "list.txt"), "w") as fh:
        fh.write("\n".join(lines) + "\n")
    palette = ("split[a][b];[a]palettegen=max_colors=128:stats_mode=full[p];"
               "[b][p]paletteuse=dither=none:diff_mode=rectangle")
    subprocess.run(["ffmpeg", "-loglevel", "error", "-y", "-f", "concat", "-safe", "0", "-i", os.path.join(work, "list.txt"),
                    "-vf", palette, "-fps_mode", "vfr", "-loop", "0", OUT], check=True)
print(f"wrote {OUT}: {W}x{H}, {os.path.getsize(OUT) // 1024} KB")
