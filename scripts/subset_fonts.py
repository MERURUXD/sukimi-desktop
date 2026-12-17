"""Subset the Noto Sans SC variable font for embedding in resources/resources.go.

Usage: python scripts/subset_fonts.py <NotoSansSC[wght].ttf> [output path]
Download the input font from ofl/notosanssc in github.com/google/fonts.
Requires fonttools.

Includes GB2312, common Big5 characters, JIS level 1 kanji, kana, punctuation,
and characters from the UI catalogs. Missing glyphs fall back to system fonts.
Preserves the weight axis and OpenType features, but removes hinting.
"""

import json
import pathlib
import sys

from fontTools import subset
from fontTools.ttLib import TTFont

ROOT = pathlib.Path(__file__).resolve().parent.parent
RANGES = [
    (0x0020, 0x007E),  # ASCII
    (0x00A0, 0x00FF),  # Latin-1
    (0x2000, 0x206F),  # 通用标点
    (0x2100, 0x218F),  # 字母式符号、数字形式
    (0x2190, 0x21FF),  # 箭头
    (0x2460, 0x24FF),  # 带圈数字
    (0x2500, 0x25FF),  # 制表符、几何图形
    (0x3000, 0x30FF),  # CJK 标点、假名
    (0x31F0, 0x31FF),  # 片假名扩展
    (0xFF00, 0xFFEF),  # 全角
]


def double_byte(encoding, lead, trail):
    chars = set()
    for hi in range(lead[0], lead[1] + 1):
        for lo in range(trail[0], trail[1] + 1):
            try:
                chars.add(bytes([hi, lo]).decode(encoding))
            except UnicodeDecodeError:
                pass
    return chars


def charset():
    chars = {chr(c) for lo, hi in RANGES for c in range(lo, hi + 1)}
    chars |= double_byte("gb2312", (0xA1, 0xF7), (0xA1, 0xFE))
    chars |= double_byte("big5", (0xA4, 0xC6), (0x40, 0xFE))
    chars |= double_byte("shift_jis", (0x88, 0x98), (0x40, 0xFC))
    for path in (ROOT / "locales").glob("*.json"):
        catalog = json.loads(path.read_text("utf-8"))
        chars |= set("".join(v for k, v in catalog.items() if isinstance(v, str) and not k.startswith("@")))
    return chars


def main():
    src = pathlib.Path(sys.argv[1])
    out = pathlib.Path(sys.argv[2]) if len(sys.argv) > 2 else ROOT / "resources/fonts/notosanssc/NotoSansSC.ttf"
    font = TTFont(src)
    cmap = font.getBestCmap()
    unicodes = sorted(ord(ch) for ch in charset() if ord(ch) in cmap)
    opts = subset.Options()
    opts.layout_features = ["*"]
    opts.name_IDs = ["*"]
    opts.name_languages = ["*"]
    opts.hinting = False
    opts.notdef_outline = True
    sub = subset.Subsetter(opts)
    sub.populate(unicodes=unicodes)
    sub.subset(font)
    out.parent.mkdir(parents=True, exist_ok=True)
    font.save(out)
    print(f"Wrote {len(unicodes)} characters to {out} ({out.stat().st_size / 1024 / 1024:.1f} MB)")


if __name__ == "__main__":
    main()
