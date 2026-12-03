#!/usr/bin/env python3
"""Render Hypercompact README H2/H3 headings as outlined brand-font SVG cards."""
from __future__ import annotations

import math
import os
import re
import subprocess
import tempfile
import xml.etree.ElementTree as ET
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
OUT_DIR = ROOT / "docs" / "assets" / "headings"

HEADINGS = [
    ("h2", "install-and-launch", "Install and launch"),
    ("h2", "example", "Example"),
    ("h3", "how-recovery-works", "How recovery works"),
    ("h3", "what-gets-compacted", "What gets compacted"),
    ("h2", "benchmarks", "Benchmarks"),
    ("h2", "optional-response-skill", "Optional response skill"),
    ("h2", "optional-launch-modes", "Optional launch modes"),
    ("h2", "documentation", "Documentation"),
]

SPECS = {
    "h2": {
        "height": 44,
        "card_bg": "#0e181b",
        "card_border": "#2a4448",
        "stroke_width": 1.2,
        "rx": 8,
        "text_color": "#f2f1f6",
        "font_family": "Barlow Condensed Bold",
        "font_size": 28,
        "letter_spacing": -0.2,
        "text_x": 40,
        "text_y": 31.5,
        "right_pad": 16,
        "bars": [
            (14, 14.5, 18, 3.2, 1.6, "#91e6d3"),
            (14, 20.4, 13, 3.2, 1.6, "#55d8bc"),
            (14, 26.3, 8, 3.2, 1.6, "#34494b"),
        ],
    },
    "h3": {
        "height": 32,
        "card_bg": "#122024",
        "card_border": "#263d41",
        "stroke_width": 1.0,
        "rx": 6,
        "text_color": "#dce9eb",
        "font_family": "Barlow Condensed SemiBold",
        "font_size": 20,
        "letter_spacing": -0.1,
        "text_x": 30,
        "text_y": 22.8,
        "right_pad": 13,
        "bars": [
            (11, 11.8, 12, 2.4, 1.2, "#91e6d3"),
            (11, 16.8, 7, 2.4, 1.2, "#55d8bc"),
        ],
    },
}


def build_source_svg(level: str, text: str, width: int) -> str:
    spec = SPECS[level]
    height = spec["height"]
    escaped = text.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;")
    bars_svg = "\n  ".join(
        f'<rect x="{x}" y="{y}" width="{w}" height="{h}" rx="{rx}" fill="{color}"/>'
        for x, y, w, h, rx, color in spec["bars"]
    )
    card_w = width - 1.5
    card_h = height - 1.5
    return (
        f'<svg xmlns="http://www.w3.org/2000/svg" width="{width}" height="{height}" '
        f'viewBox="0 0 {width} {height}">\n'
        f'  <rect x="0.75" y="0.75" width="{card_w}" height="{card_h}" rx="{spec["rx"]}" '
        f'fill="{spec["card_bg"]}" stroke="{spec["card_border"]}" '
        f'stroke-width="{spec["stroke_width"]}"/>\n'
        f'  {bars_svg}\n'
        f'  <text id="heading-text" x="{spec["text_x"]}" y="{spec["text_y"]}" '
        f'fill="{spec["text_color"]}" font-family="{spec["font_family"]}" '
        f'font-size="{spec["font_size"]}" letter-spacing="{spec["letter_spacing"]}">'
        f'{escaped}</text>\n'
        f'</svg>\n'
    )


def inkscape_env() -> dict[str, str]:
    env = os.environ.copy()
    env["XDG_CONFIG_HOME"] = "/tmp"
    env["XDG_CACHE_HOME"] = "/tmp"
    return env


def query_text_right(svg_path: Path, env: dict[str, str]) -> float:
    res = subprocess.run(
        ["inkscape", "--query-id=heading-text", "--query-x", "--query-width", str(svg_path)],
        check=True,
        capture_output=True,
        text=True,
        env=env,
    )
    lines = [line.strip() for line in res.stdout.strip().splitlines() if line.strip()]
    return float(lines[0]) + float(lines[1])


def clean_plain_svg(svg_path: Path, width: int, height: int) -> None:
    ET.register_namespace("", "http://www.w3.org/2000/svg")
    tree = ET.parse(svg_path)
    root = tree.getroot()

    root.set("width", str(width))
    root.set("height", str(height))
    root.set("viewBox", f"0 0 {width} {height}")

    for child in list(root):
        tag = child.tag.split("}")[-1]
        if tag == "metadata":
            root.remove(child)
        elif tag == "defs" and len(child) == 0:
            root.remove(child)

    for elem in root.iter():
        for attr in list(elem.attrib):
            if "inkscape" in attr or "sodipodi" in attr:
                del elem.attrib[attr]

    xml_text = ET.tostring(root, encoding="unicode")
    xml_text = re.sub(r"\s+xmlns:ns\d+=\"[^\"]+\"", "", xml_text)
    svg_path.write_text(xml_text + "\n", encoding="utf-8")


def render_one(level: str, slug: str, text: str, env: dict[str, str]) -> Path:
    spec = SPECS[level]
    height = spec["height"]
    out_path = OUT_DIR / f"{level}-{slug}.svg"

    with tempfile.TemporaryDirectory() as tmpdir:
        probe_path = Path(tmpdir) / "probe.svg"
        probe_path.write_text(build_source_svg(level, text, 640), encoding="utf-8")

        right_edge = query_text_right(probe_path, env)
        tight_width = max(int(math.ceil(right_edge + spec["right_pad"])), 80)

        final_src = Path(tmpdir) / "final.svg"
        final_src.write_text(build_source_svg(level, text, tight_width), encoding="utf-8")

        subprocess.run(
            [
                "inkscape",
                str(final_src),
                "--export-text-to-path",
                "--export-plain-svg",
                f"--export-filename={out_path}",
            ],
            check=True,
            capture_output=True,
            text=True,
            env=env,
        )

    clean_plain_svg(out_path, tight_width, height)

    rendered = out_path.read_text(encoding="utf-8")
    if "<text" in rendered:
        raise RuntimeError(f"Unconverted <text> element remained in {out_path}")
    if "<path" not in rendered:
        raise RuntimeError(f"Expected outlined <path> glyphs in {out_path}")

    return out_path


def main() -> None:
    OUT_DIR.mkdir(parents=True, exist_ok=True)
    for stale in OUT_DIR.glob("*-dark.svg"):
        stale.unlink()
    for stale in OUT_DIR.glob("*-light.svg"):
        stale.unlink()

    env = inkscape_env()
    generated = [render_one(level, slug, text, env) for level, slug, text in HEADINGS]
    print(f"Rendered {len(generated)} heading SVGs into {OUT_DIR.relative_to(ROOT)}")


if __name__ == "__main__":
    main()
