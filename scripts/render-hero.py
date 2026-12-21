#!/usr/bin/env python3
"""Render docs/images/pathshape-hero.png from real pathshape PTY ANSI output.

Usage:
    python3 scripts/render-hero.py [--font /path/to/mono.woff2-or-ttf]

Runs `go run ./cmd/pathshape testdata/inputs/data.tsv.gz --width 134` attached
to a real pseudo-terminal under TERM=xterm-256color, parses the emitted ANSI
escape codes, and renders a 2x rounded dark terminal PNG with Pillow.
"""

from __future__ import annotations

import argparse
import os
import pty
import re
import select
import shutil
import subprocess
import sys
from pathlib import Path
from PIL import Image, ImageDraw, ImageFont

ANSI_RE = re.compile(r"\x1b\[([0-9;]*)m")

BG = (22, 22, 22, 255)
COLORS = {
    "plain": (232, 236, 234, 255),
    "bold": (245, 248, 247, 255),
    "dim": (138, 146, 150, 255),
    "cyan": (69, 170, 184, 255),
    "amber": (229, 181, 103, 255),
}

DEFAULT_FONTS = [
    "/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf",
    "/usr/share/fonts/truetype/liberation/LiberationMono-Regular.ttf",
    "/System/Library/Fonts/SFNSMono.ttf",
    "/System/Library/Fonts/Menlo.ttc",
]


def capture_pty(cmd: list[str], cwd: Path) -> str:
    env = os.environ.copy()
    env["TERM"] = "xterm-256color"
    env.pop("NO_COLOR", None)
    master, slave = pty.openpty()
    proc = subprocess.Popen(
        cmd, cwd=cwd, env=env, stdout=slave, stderr=subprocess.PIPE
    )
    os.close(slave)
    out = bytearray()
    try:
        while True:
            ready, _, _ = select.select([master], [], [], 10)
            if not ready:
                break
            try:
                chunk = os.read(master, 4096)
            except OSError:
                break
            if not chunk:
                break
            out.extend(chunk)
    finally:
        os.close(master)
    _, stderr = proc.communicate()
    if proc.returncode != 0:
        raise RuntimeError(
            f"command failed ({proc.returncode}): {stderr.decode('utf-8', 'replace')}"
        )
    return out.decode("utf-8", "replace").replace("\r\n", "\n")


def parse_ansi(text: str) -> list[list[tuple[str, str]]]:
    lines: list[list[tuple[str, str]]] = []
    for raw_line in text.rstrip("\n").split("\n"):
        spans: list[tuple[str, str]] = []
        pos = 0
        style = "plain"
        for match in ANSI_RE.finditer(raw_line):
            if match.start() > pos:
                spans.append((raw_line[pos : match.start()], style))
            code = match.group(1)
            if code in ("", "0"):
                style = "plain"
            elif code == "1":
                style = "bold"
            elif code == "2":
                style = "dim"
            elif code == "36":
                style = "cyan"
            elif code == "33":
                style = "amber"
            pos = match.end()
        if pos < len(raw_line):
            spans.append((raw_line[pos:], style))
        lines.append(spans)
    return lines


def load_fonts(font_path: Path, size: int) -> tuple[ImageFont.FreeTypeFont, ImageFont.FreeTypeFont]:
    reg = ImageFont.truetype(str(font_path), size)
    bold = ImageFont.truetype(str(font_path), size)
    try:
        reg.set_variation_by_axes([400])
        bold.set_variation_by_axes([600])
    except Exception:
        bold_candidate = font_path.with_name(font_path.stem + "-Bold" + font_path.suffix)
        if bold_candidate.exists():
            bold = ImageFont.truetype(str(bold_candidate), size)
    return reg, bold


def resolve_font(explicit: str | None) -> Path:
    if explicit:
        path = Path(explicit)
        if not path.exists():
            raise FileNotFoundError(f"font not found: {path}")
        return path
    for candidate in DEFAULT_FONTS:
        path = Path(candidate)
        if path.exists():
            return path
    raise FileNotFoundError("no monospace font found; pass --font PATH")


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--font", help="Path to monospace font (.woff2/.ttf/.otf)")
    parser.add_argument(
        "--fixture",
        default="testdata/inputs/data.tsv.gz",
        help="Input fixture relative to repo root",
    )
    parser.add_argument("--width", type=int, default=134, help="Terminal column width")
    parser.add_argument(
        "--out",
        default="docs/images/pathshape-hero.png",
        help="Output PNG path relative to repo root",
    )
    args = parser.parse_args()

    repo = Path(__file__).resolve().parent.parent
    if not shutil.which("go"):
        print("error: go toolchain not found on PATH", file=sys.stderr)
        return 1

    ansi_out = capture_pty(
        ["go", "run", "./cmd/pathshape", "--width", str(args.width), args.fixture],
        cwd=repo,
    )
    full_ansi = (
        f"\x1b[36m$\x1b[0m pathshape --width {args.width} {args.fixture}\n" + ansi_out
    )
    lines = parse_ansi(full_ansi)

    font_reg, font_bold = load_fonts(resolve_font(args.font), 26)
    char_w = font_reg.getlength("M")
    max_cols = max(sum(len(text) for text, _ in line) for line in lines)
    img_w = 2258
    pad_x = max(48, int((img_w - max_cols * char_w) / 2))
    pad_y = 46
    line_h = int(26 * 1.54)
    img_h = pad_y * 2 + len(lines) * line_h

    img = Image.new("RGBA", (img_w, img_h), (0, 0, 0, 0))
    mask = Image.new("L", (img_w * 2, img_h * 2), 0)
    ImageDraw.Draw(mask).rounded_rectangle(
        [(0, 0), (img_w * 2 - 1, img_h * 2 - 1)], radius=52, fill=255
    )
    mask = mask.resize((img_w, img_h), Image.Resampling.LANCZOS)
    img.paste(Image.new("RGBA", (img_w, img_h), BG), (0, 0), mask)

    draw = ImageDraw.Draw(img)
    y = pad_y
    for line in lines:
        x = float(pad_x)
        for text, style in line:
            font = font_bold if style == "bold" else font_reg
            draw.text((x, y), text, font=font, fill=COLORS[style])
            x += font.getlength(text)
        y += line_h

    out_path = repo / args.out
    out_path.parent.mkdir(parents=True, exist_ok=True)
    img.save(out_path, optimize=True)
    print(f"Wrote {out_path} ({img.size[0]}x{img.size[1]}, {max_cols} cols)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
