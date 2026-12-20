# Copyright 2026 Varve Systems Ltd
# SPDX-License-Identifier: Apache-2.0

from __future__ import annotations

import os
import subprocess
import sys
import tempfile
import unittest
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "python"))

import pathshape  # noqa: E402


class TestPathshapePythonWrapper(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        if os.environ.get("PATHSHAPE_BIN"):
            cls.bin_path = Path(os.environ["PATHSHAPE_BIN"])
            cls._tmpdir = None
            return
        cls._tmpdir = tempfile.TemporaryDirectory(prefix="pathshape-py-test-")
        exe = "pathshape.exe" if sys.platform == "win32" else "pathshape"
        cls.bin_path = Path(cls._tmpdir.name) / exe
        subprocess.run(
            ["go", "build", "-o", str(cls.bin_path), "./cmd/pathshape"],
            cwd=str(ROOT),
            check=True,
        )
        os.environ["PATHSHAPE_BIN"] = str(cls.bin_path)

    @classmethod
    def tearDownClass(cls) -> None:
        if cls._tmpdir is not None:
            cls._tmpdir.cleanup()

    def test_summarize_paths(self) -> None:
        paths = [f"runs/2026-01-01/part-{i:04d}.parquet" for i in range(1, 9)] + ["README.md"]
        summary = pathshape.summarize(paths)
        self.assertEqual(summary["descriptive_totals"]["file_count"], 9)
        self.assertEqual(summary["without_template"]["measure"]["file_count"], 1)
        self.assertEqual(len(summary["top"]), 1)

    def test_summarize_weighted_and_prefix(self) -> None:
        entries = [(f"data/shard-{i:03d}.bin", 100 * i) for i in range(1, 7)]
        entries.append(("other/ignore.bin", 9999))
        summary = pathshape.summarize(entries, prefix="data")
        self.assertEqual(summary["descriptive_totals"]["file_count"], 6)
        self.assertEqual(summary["descriptive_totals"]["size_bytes"], 2100)

    def test_summarize_empty(self) -> None:
        summary = pathshape.summarize([])
        self.assertEqual(summary["descriptive_totals"]["file_count"], 0)

    def test_summarize_dir(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            logs = Path(tmp) / "logs"
            logs.mkdir()
            for i in range(1, 6):
                (logs / f"day-{i:02d}.log").write_bytes(b"hello")
            summary = pathshape.summarize_dir(tmp)
            self.assertEqual(summary["descriptive_totals"]["file_count"], 5)
            self.assertEqual(summary["descriptive_totals"]["size_bytes"], 25)

    def test_build_wheel_smoke(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            pkg = Path(tmp) / "packages" / "linux_amd64"
            pkg.mkdir(parents=True)
            (pkg / "pathshape").write_bytes(self.bin_path.read_bytes())
            out = Path(tmp) / "wheels"
            subprocess.run(
                [
                    sys.executable,
                    str(ROOT / "python" / "scripts" / "build_wheel.py"),
                    "--packages",
                    str(Path(tmp) / "packages"),
                    "--version",
                    "v0.1.0-rc.1",
                    "--platform",
                    "linux_amd64",
                    "--out",
                    str(out),
                ],
                check=True,
            )
            wheels = list(out.glob("*.whl"))
            self.assertEqual(len(wheels), 1)
            self.assertIn("0.1.0rc1-py3-none-manylinux_2_17_x86_64", wheels[0].name)
            with zipfile.ZipFile(wheels[0]) as zf:
                names = set(zf.namelist())
                self.assertIn("pathshape/__init__.py", names)
                self.assertIn("pathshape/_bin/pathshape", names)
                self.assertIn("pathshape-0.1.0rc1.dist-info/RECORD", names)
                self.assertIn("pathshape-0.1.0rc1.dist-info/entry_points.txt", names)


if __name__ == "__main__":
    unittest.main()
