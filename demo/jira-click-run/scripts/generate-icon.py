#!/usr/bin/env python3
import sys
from pathlib import Path
from PIL import Image, ImageDraw, ImageFilter

SIZES = {
    'icon_16x16.png': 16,
    'icon_16x16@2x.png': 32,
    'icon_32x32.png': 32,
    'icon_32x32@2x.png': 64,
    'icon_128x128.png': 128,
    'icon_128x128@2x.png': 256,
    'icon_256x256.png': 256,
    'icon_256x256@2x.png': 512,
    'icon_512x512.png': 512,
    'icon_512x512@2x.png': 1024,
}


def rounded_mask(size, radius):
    mask = Image.new('L', (size, size), 0)
    draw = ImageDraw.Draw(mask)
    pad = int(size * 0.035)
    draw.rounded_rectangle((pad, pad, size - pad, size - pad), radius=radius, fill=255)
    return mask


def gradient(size):
    img = Image.new('RGBA', (size, size))
    px = img.load()
    top = (86, 216, 255)
    mid = (87, 92, 239)
    bot = (24, 28, 82)
    for y in range(size):
        for x in range(size):
            t = min(1.0, (x * 0.45 + y * 0.78) / size)
            if t < 0.55:
                k = t / 0.55
                c = tuple(int(top[i] * (1 - k) + mid[i] * k) for i in range(3))
            else:
                k = (t - 0.55) / 0.45
                c = tuple(int(mid[i] * (1 - k) + bot[i] * k) for i in range(3))
            px[x, y] = (*c, 255)
    return img


def draw_icon(size):
    scale = 1
    canvas_size = size
    img = gradient(canvas_size)
    mask = rounded_mask(canvas_size, int(canvas_size * 0.18))
    img.putalpha(mask)

    glow = Image.new('RGBA', (canvas_size, canvas_size), (0, 0, 0, 0))
    gd = ImageDraw.Draw(glow)
    gd.ellipse((canvas_size * 0.05, canvas_size * 0.02, canvas_size * 0.75, canvas_size * 0.58), fill=(142, 245, 255, 70))
    glow = glow.filter(ImageFilter.GaussianBlur(canvas_size * 0.06))
    img = Image.alpha_composite(img, glow)

    draw = ImageDraw.Draw(img)
    def p(x, y):
        return (int(x * canvas_size), int(y * canvas_size))

    line = (218, 250, 255, 160)
    width = max(3, int(canvas_size * 0.027))
    thin = max(2, int(canvas_size * 0.022))
    paths = [
        [(0.26, 0.70), (0.42, 0.38), (0.70, 0.30)],
        [(0.29, 0.31), (0.52, 0.59), (0.75, 0.66)],
    ]
    for path in paths:
        draw.line([p(*pt) for pt in path], fill=line, width=width if path == paths[0] else thin, joint='curve')

    nodes = [
        (0.26, 0.70, 0.055),
        (0.42, 0.38, 0.064),
        (0.70, 0.30, 0.053),
        (0.52, 0.59, 0.058),
        (0.75, 0.66, 0.047),
        (0.29, 0.31, 0.044),
    ]
    for x, y, r in nodes:
        cx, cy = p(x, y)
        rr = int(r * canvas_size)
        draw.ellipse((cx - rr - width // 2, cy - rr - width // 2, cx + rr + width // 2, cy + rr + width // 2), fill=(255, 255, 255, 125))
        draw.ellipse((cx - rr, cy - rr, cx + rr, cy + rr), fill=(98, 230, 255, 235))
        hi = int(rr * 0.38)
        draw.ellipse((cx - hi, cy - hi, cx + hi // 2, cy + hi // 2), fill=(255, 255, 255, 125))

    sx, sy = p(0.61, 0.19)
    sparkle = int(canvas_size * 0.042)
    draw.line((sx, sy - sparkle, sx, sy + sparkle), fill=(255, 255, 255, 180), width=max(1, int(canvas_size * 0.01)))
    draw.line((sx - sparkle, sy, sx + sparkle, sy), fill=(255, 255, 255, 180), width=max(1, int(canvas_size * 0.01)))

    return img


def main():
    if len(sys.argv) != 2:
        print('usage: generate-icon.py <iconset-dir>', file=sys.stderr)
        return 2
    out = Path(sys.argv[1])
    out.mkdir(parents=True, exist_ok=True)
    for name, size in SIZES.items():
        draw_icon(size).save(out / name)
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
