#!/usr/bin/env python3
"""Render the light macOS and Windows installer assets with Pillow."""
import argparse
from pathlib import Path
from tempfile import TemporaryDirectory

from PIL import Image, ImageChops, ImageDraw


TAURI = Path(__file__).resolve().parents[1] / "client" / "src-tauri"
OUTPUT = TAURI / "installer-assets"
WHITE = "#ffffff"
SURFACE = "#f4f4f5"
BORDER = "#e4e4e7"
ARROW = "#71717a"


def place_logo(canvas, logo, x, y, size):
    mark = logo.resize((size, size), Image.Resampling.LANCZOS)
    canvas.paste(mark, (x, y), mark)


def windows_brand(logo, destination, size, sidebar_width=0):
    image = Image.new("RGB", size, WHITE)
    draw = ImageDraw.Draw(image)
    width, height = size
    if sidebar_width:
        draw.rectangle((0, 0, sidebar_width - 2, height), fill=SURFACE)
        draw.line((sidebar_width - 1, 0, sidebar_width - 1, height), fill=BORDER)
        icon_size = 72
        place_logo(image, logo, (sidebar_width - icon_size) // 2, 48, icon_size)
    else:
        draw.line((0, height - 1, width, height - 1), fill=BORDER)
        place_logo(image, logo, width - 52, 8, 40)
    image.save(destination)


def render(output):
    output.mkdir(exist_ok=True)
    logo = Image.open(TAURI / "icons" / "icon.png").convert("RGBA")
    dmg = Image.new("RGB", (1320, 800), SURFACE)
    draw = ImageDraw.Draw(dmg)
    for center in (360, 960):
        draw.rounded_rectangle((center - 138, 202, center + 138, 478), radius=36, fill=WHITE, outline=BORDER, width=2)
    for x in range(526, 781, 22):
        draw.line((x, 340, x + 11, 340), fill=ARROW, width=4)
    draw.line((766, 324, 784, 340, 766, 356), fill=ARROW, width=4)
    dmg.save(output / "dmg-background.png", dpi=(144, 144))
    windows_brand(logo, output / "nsis-sidebar.bmp", (164, 314), sidebar_width=164)
    windows_brand(logo, output / "nsis-header.bmp", (150, 57))
    windows_brand(logo, output / "wix-dialog.bmp", (493, 312), sidebar_width=164)
    windows_brand(logo, output / "wix-banner.bmp", (493, 58))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true")
    if not parser.parse_args().check:
        render(OUTPUT)
        return
    with TemporaryDirectory() as tmp:
        output = Path(tmp)
        render(output)
        for generated in output.iterdir():
            checked_in = OUTPUT / generated.name
            if not checked_in.is_file():
                raise SystemExit(f"Installer asset needs regeneration: {checked_in}")
            with Image.open(checked_in) as committed, Image.open(generated) as expected:
                if (committed.size != expected.size or committed.info.get("dpi") != expected.info.get("dpi")
                        or ImageChops.difference(committed, expected).getbbox()):
                    raise SystemExit(f"Installer asset needs regeneration: {checked_in}")


if __name__ == "__main__":
    main()
