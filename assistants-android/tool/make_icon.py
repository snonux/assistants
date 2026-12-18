#!/usr/bin/env python3
"""Draws the launcher icon from the repository's logo (../assets/logo.svg)
and writes every size Android and the store listing need. Run from
assistants-android/: python3 tool/make_icon.py

The SVG is rendered once, large, by ImageMagick (`magick`, with librsvg);
Pillow scales and composes the sizes, as in webterm-android's tool.
"""
import subprocess
import tempfile
from pathlib import Path

from PIL import Image, ImageDraw

LOGO = Path('../assets/logo.svg')
# A light tint of the logo's blue: the bubble reads on it, and it is the
# adaptive icon's background (values/colors.xml has the same colour).
BACKGROUND = (238, 241, 253, 255)
RES = Path('android/app/src/main/res')
LEGACY = {'mdpi': 48, 'hdpi': 72, 'xhdpi': 96, 'xxhdpi': 144, 'xxxhdpi': 192}
ADAPTIVE = {'mdpi': 108, 'hdpi': 162, 'xhdpi': 216, 'xxhdpi': 324, 'xxxhdpi': 432}
BIG = 2048


def render_logo():
    """The logo as a BIG x BIG RGBA image on transparency."""
    with tempfile.TemporaryDirectory() as tmp:
        out = Path(tmp) / 'logo.png'
        subprocess.run(['magick', '-background', 'none', '-density', '3000', str(LOGO),
                        '-resize', f'{BIG}x{BIG}', str(out)], check=True)
        return Image.open(out).convert('RGBA')


def mark(logo, size, scale):
    """The logo centred on a transparent square; scale is its share of the side."""
    img = Image.new('RGBA', (size, size), (0, 0, 0, 0))
    side = round(size * scale)
    small = logo.resize((side, side), Image.LANCZOS)
    img.alpha_composite(small, ((size - side) // 2, (size - side) // 2))
    return img


def legacy(logo, size):
    """Full icon: rounded light square with the logo, for old launchers."""
    big = size * 4
    img = Image.new('RGBA', (big, big), (0, 0, 0, 0))
    ImageDraw.Draw(img).rounded_rectangle([0, 0, big - 1, big - 1], radius=big * 0.2, fill=BACKGROUND)
    img.alpha_composite(mark(logo, big, 0.78))
    return img.resize((size, size), Image.LANCZOS)


def main():
    logo = render_logo()
    for density, size in LEGACY.items():
        legacy(logo, size).save(RES / f'mipmap-{density}' / 'ic_launcher.png')
    for density, size in ADAPTIVE.items():
        # The launcher masks the outer third: the logo stays in the middle.
        mark(logo, size * 4, 0.56).resize((size, size), Image.LANCZOS).save(
            RES / f'mipmap-{density}' / 'ic_launcher_foreground.png')
    legacy(logo, 512).save('fastlane/metadata/android/en-US/images/icon.png')


if __name__ == '__main__':
    main()
