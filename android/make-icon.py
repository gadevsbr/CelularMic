#!/usr/bin/env python3
"""Gera o ícone do CelularMic (app Android + .ico do exe) com Pillow.

Desenho: quadrado arredondado em gradiente menta -> verde com um
microfone branco no centro — mesma identidade da janela do PC e do app.
Uso: python3 make-icon.py [pasta-android] [arquivo.ico]
"""
import math
import os
import sys

from PIL import Image, ImageDraw

TEAL = (45, 212, 191)
GREEN = (47, 191, 113)


def lerp(a, b, t):
    return tuple(round(a[i] + (b[i] - a[i]) * t) for i in range(3))


def draw_icon(size):
    scale = 4  # supersampling p/ bordas suaves
    s = size * scale
    img = Image.new("RGBA", (s, s), (0, 0, 0, 0))
    px = img.load()
    for y in range(s):
        for x in range(s):
            t = (x + y) / (2 * s)
            px[x, y] = lerp(TEAL, GREEN, t) + (255,)
    mask = Image.new("L", (s, s), 0)
    ImageDraw.Draw(mask).rounded_rectangle([0, 0, s - 1, s - 1], radius=s * 0.22, fill=255)
    img.putalpha(mask)

    d = ImageDraw.Draw(img)
    cx, cy = s / 2, s / 2
    cap_w, cap_h = s * 0.24, s * 0.42
    d.rounded_rectangle(
        [cx - cap_w / 2, cy - cap_h * 0.72, cx + cap_w / 2, cy + cap_h * 0.28],
        radius=cap_w / 2, fill=(255, 255, 255, 255))
    lw = max(2, round(s * 0.055))
    d.arc([cx - s * 0.23, cy - s * 0.18, cx + s * 0.23, cy + s * 0.28],
          start=0, end=180, fill=(255, 255, 255, 255), width=lw)
    d.line([cx, cy + s * 0.28, cx, cy + s * 0.38], fill=(255, 255, 255, 255), width=lw)
    d.line([cx - s * 0.16, cy + s * 0.38, cx + s * 0.16, cy + s * 0.38],
           fill=(255, 255, 255, 255), width=lw)
    return img.resize((size, size), Image.LANCZOS)


def main():
    android_dir = sys.argv[1] if len(sys.argv) > 1 else os.path.dirname(os.path.abspath(__file__))
    ico_path = sys.argv[2] if len(sys.argv) > 2 else None
    for density, size in [("mdpi", 48), ("hdpi", 72), ("xhdpi", 96),
                          ("xxhdpi", 144), ("xxxhdpi", 192)]:
        folder = os.path.join(android_dir, "res", "drawable-" + density)
        os.makedirs(folder, exist_ok=True)
        draw_icon(size).save(os.path.join(folder, "ic_launcher.png"))
    if ico_path:
        base = draw_icon(256)
        base.save(ico_path, format="ICO",
                  sizes=[(16, 16), (24, 24), (32, 32), (48, 48), (64, 64), (128, 128), (256, 256)])
    print("ícones gerados")


if __name__ == "__main__":
    main()
