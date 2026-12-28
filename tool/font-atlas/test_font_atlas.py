#!/usr/bin/env python3
"""The files of package atlas are what the tool bakes, the same bytes each time, and an outline
reads back as it was packed. It names the fontTools and the brotli they came from: another
release may pack the web font otherwise."""

import argparse
import importlib.util
import tempfile
import unittest
from importlib.metadata import version
from pathlib import Path

HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("font_atlas", HERE / "font-atlas.py")
tool = importlib.util.module_from_spec(spec)
spec.loader.exec_module(tool)

CACHE = Path.home() / ".cache" / "font-atlas"
MADE_BY = {"fonttools": "4.68.0", "brotli": "1.2.1"}


class Bake(unittest.TestCase):
    def test_a_second_bake_is_the_same_bytes(self) -> None:
        with tempfile.TemporaryDirectory() as first, tempfile.TemporaryDirectory() as second:
            for out in (first, second):
                tool.bake(argparse.Namespace(fonts=None, cache=CACHE, out=out))
            for made in Path(first).iterdir():
                held = tool.REPO / "atlas" / made.name
                self.assertEqual(made.read_bytes(), (Path(second) / made.name).read_bytes(), made.name)
                self.assertEqual(made.read_bytes(), held.read_bytes(), f"{held} is not this tool's by {MADE_BY}")

    def test_the_files_name_what_made_them(self) -> None:
        self.assertEqual({name: version(name) for name in MADE_BY}, MADE_BY)

    def test_an_outline_reads_back(self) -> None:
        square = tool.polygon((0, 100), (300, 100), (300, -200), (0, -200))
        bent = [tool.Point(-70, 5, False), tool.Point(9000, 2, True), tool.Point(3, -9000, False)]
        outlines = tool.Outlines()
        at = [outlines.add([square]), outlines.add([bent, square])]
        self.assertEqual(outlines.add([square]), at[0])
        both = outlines.add([], [(at[0], 10, -20), (at[1], 0, 7)])
        moved = [[tool.Point(p.x + 10, p.y - 20, p.on) for p in square]]
        moved += [[tool.Point(p.x, p.y + 7, p.on) for p in c] for c in (bent, square)]
        self.assertEqual(tool.unpacked(bytes(outlines.data), both), moved)


if __name__ == "__main__":
    unittest.main()
