"""Export the two approved finishes and the optically simplified status symbol."""

from pathlib import Path
import argparse
import json
import xml.etree.ElementTree as ET
import numpy as np
from PIL import Image, ImageDraw

here = Path(__file__).resolve().parent
root = here.parents[1]
res = root / "resources"
icons = res / "icons"
# Wider strokes keep the coloured Windows tray legible on its dark plate.
# Each cubic continues from the previous endpoint, on an 18 × 18 grid.
tray_pages = [
    [
        (1, 12),
        (1, 6, 1, 5, 3.5, 3.8),
        (5, 3, 6.5, 2.25, 8, 1.55),
        (8.6, 1.25, 9, 1.5, 9, 2.2),
        (9, 4, 9, 7, 9, 9.6),
        (9, 12, 4.2, 11.5, 3.6, 16),
        (3.45, 17, 1, 15.6, 1, 12),
    ],
    [
        (5.2, 15.35),
        (6.8, 11.9, 10.4, 13.6, 10.4, 9.35),
        (10.4, 7.3, 10.4, 5.8, 10.4, 4.7),
        (10.4, 4.3, 10.6, 4.2, 11, 4.05),
        (11.5, 3.85, 12.2, 3.55, 12.8, 3.35),
        (13.45, 3.1, 13.65, 3.5, 13.55, 4.2),
        (12.1, 14.9, 12.5, 13.2, 5.55, 15.7),
        (5.2, 15.85, 5.05, 15.7, 5.2, 15.35),
    ],
    [
        (9.7, 16),
        (14, 15, 13.7, 12, 14.7, 7.8),
        (14.8, 7.35, 15, 7.25, 15.4, 7.1),
        (16.85, 6.5, 17.3, 6.45, 17.12, 7.6),
        (16.35, 14.5, 15.25, 16.5, 9.8, 16.5),
        (9.35, 16.5, 9.3, 16.1, 9.7, 16),
    ],
]


def menu_pages():
    # Each leaf in menu.svg is one closed M C… Z contour in point coordinates.
    for path in ET.parse(here / "menu.svg").getroot():
        d = path.attrib["d"]
        yield [
            tuple(map(float, s.split()))
            for s in d.removeprefix("M").removesuffix(" Z").split(" C")
        ]


def symbol(pages, colors, plate=None):
    im = Image.new("RGBA", (576, 576))
    draw = ImageDraw.Draw(im)
    if plate:
        draw.rounded_rectangle(
            (0, 0, 575, 575), 130, fill=plate, outline="#eee9dd", width=17
        )
    for page, ink in zip(pages, colors):
        points = [np.array(page[0])]
        for seg in page[1:]:
            a = points[-1]
            b, c, d = np.array(seg).reshape(3, 2)
            points.extend(
                (1 - t) ** 3 * a
                + 3 * (1 - t) ** 2 * t * b
                + 3 * (1 - t) * t * t * c
                + t**3 * d
                for t in np.linspace(0, 1, 64)
            )
        draw.polygon([tuple(p * 32) for p in points], fill=ink)
    return im


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--menu-only", action="store_true")
    args = parser.parse_args()
    mono = symbol(menu_pages(), ["black"] * 3)
    mono.save(here / "symbol.png")
    mono.resize((36, 36), Image.Resampling.LANCZOS).save(icons / "menu.png")
    if args.menu_only:
        raise SystemExit(0)

    mask = Image.open(root / "build/brand/matte.png").getchannel("A")
    slate = Image.open(here / "source/slate.png").convert("RGB")
    for suffix, name, accent, rear in [
        ("", "Default", "#ff9e92", "#dc7974"),
        ("-dev", "Dev", "#b4b5ff", "#8f90e1"),
    ]:
        tray = symbol(tray_pages, ["#fff8e9", accent, rear], "#252326")
        tray.resize((32, 32), Image.Resampling.LANCZOS).save(
            icons / ("tray" + suffix + ".png")
        )
        # Remove the original plate contribution at antialiased edges.
        full = Image.open(res / ("icon" + suffix + ".png")).convert("RGB")
        a = np.asarray(mask, dtype=float)[:, :, None] / 255
        rgb = (np.asarray(full) - (1 - a) * np.asarray(slate)) / np.maximum(a, 1 / 255)
        mark = Image.fromarray(np.clip(rgb.round(), 0, 255).astype("uint8"))
        mark.putalpha(mask)
        doc = here / (name + ".icon")
        mark.save(doc / "Assets/Pages.png")
        data = {
            "fill": {"automatic-gradient": "extended-srgb:0.135,0.125,0.14,1.0"},
            "groups": [
                {
                    "name": "Pages",
                    "layers": [{"name": "Pages", "image-name": "Pages.png"}],
                    "specular": False,
                    "glass": False,
                }
            ],
            "supported-platforms": {"squares": ["macOS"]},
        }
        (doc / "icon.json").write_text(json.dumps(data, indent=2) + "\n")
