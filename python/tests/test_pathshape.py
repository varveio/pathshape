# Copyright 2026 Varve Systems Ltd
# SPDX-License-Identifier: Apache-2.0

from __future__ import annotations

import os
import sqlite3
import stat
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
        self.assertEqual(summary["outside"]["measure"]["file_count"], 1)
        self.assertAlmostEqual(summary["covered"]["file_share"], 8 / 9)
        self.assertEqual(len(summary["top"]), 1)

    def test_summarize_weighted_and_prefix(self) -> None:
        entries = [(f"data/shard-{i:03d}.bin", 100 * i) for i in range(1, 7)]
        entries.append(("other/ignore.bin", 9999))
        summary = pathshape.summarize(entries, prefix="data")
        self.assertEqual(summary["prefix"], "data/")
        self.assertEqual(summary["descriptive_totals"]["file_count"], 6)
        self.assertEqual(summary["descriptive_totals"]["size_bytes"], 2100)

    def test_summarize_weighted_rejects_invalid_sizes_and_accepts_zero(self) -> None:
        class FormattedInt(int):
            def __format__(self, spec: str) -> str:
                return "1"

        zero_entries = [(f"empty/part-{i:02d}.dat", 0) for i in range(1, 5)]
        summary = pathshape.summarize(zero_entries)
        self.assertEqual(summary["descriptive_totals"]["file_count"], 4)
        self.assertEqual(summary["descriptive_totals"]["size_bytes"], 0)

        sub_entries = [(f"sub/part-{i:02d}.dat", FormattedInt(1024)) for i in range(1, 5)]
        sub_summary = pathshape.summarize(sub_entries)
        self.assertEqual(sub_summary["descriptive_totals"]["size_bytes"], 4096)

        for bad_size in (True, False, 1.8, "123"):
            with self.subTest(position="first", bad_size=bad_size):
                with self.assertRaises(TypeError):
                    pathshape.summarize([("a/item-01.dat", bad_size)])
            with self.subTest(position="later", bad_size=bad_size):
                with self.assertRaises(TypeError):
                    pathshape.summarize([("a/item-01.dat", 10), ("a/item-02.dat", bad_size)])

    def test_summarize_leading_dot_slash_parity(self) -> None:
        paths = ["./a/item-01.csv", "./a/item-02.csv", "./a/item-03.csv"]
        weighted = [(p, 100) for p in paths]
        s_paths = pathshape.summarize(paths, prefix="a")
        s_weighted = pathshape.summarize(weighted, prefix="a")
        self.assertEqual(s_paths["descriptive_totals"]["file_count"], 3)
        self.assertEqual(s_weighted["descriptive_totals"]["file_count"], 3)

    def test_upstream_broken_pipe_propagates(self) -> None:
        def failing_records():
            yield "runs/part-0001.csv"
            raise BrokenPipeError("upstream stopped")

        with self.assertRaisesRegex(BrokenPipeError, "upstream stopped"):
            pathshape.summarize(failing_records())

    def test_sqlite_cursor_same_thread(self) -> None:
        conn = sqlite3.connect(":memory:")
        try:
            conn.execute("CREATE TABLE files (path TEXT, size INTEGER)")
            conn.executemany(
                "INSERT INTO files VALUES (?, ?)",
                [(f"batch/part-{i:03d}.parquet", 1024) for i in range(1, 9)],
            )
            cursor = conn.execute("SELECT path, size FROM files")
            summary = pathshape.summarize(cursor)
            self.assertEqual(summary["descriptive_totals"]["file_count"], 8)
            self.assertEqual(summary["descriptive_totals"]["size_bytes"], 8192)
        finally:
            conn.close()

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

    def test_summarize_dir_leading_dash(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            weird = Path(tmp) / "-weird"
            weird.mkdir()
            for i in range(1, 5):
                (weird / f"part-{i:02d}.csv").write_bytes(b"abc")
            prev = os.getcwd()
            try:
                os.chdir(tmp)
                summary = pathshape.summarize_dir("-weird")
            finally:
                os.chdir(prev)
            self.assertEqual(summary["descriptive_totals"]["file_count"], 4)
            self.assertEqual(summary["descriptive_totals"]["size_bytes"], 12)

    def test_summarize_dir_dash_does_not_read_stdin(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            prev = os.getcwd()
            try:
                os.chdir(tmp)
                with self.assertRaises(pathshape.PathshapeError):
                    pathshape.summarize_dir("-")
                dash = Path(tmp) / "-"
                dash.mkdir()
                for i in range(1, 5):
                    (dash / f"item-{i:02d}.dat").write_bytes(b"xy")
                summary = pathshape.summarize_dir("-")
            finally:
                os.chdir(prev)
            self.assertEqual(summary["descriptive_totals"]["file_count"], 4)
            self.assertEqual(summary["descriptive_totals"]["size_bytes"], 8)

    def test_summarize_keeps_sizes_of_names_with_newlines(self) -> None:
        entries = [(f"a/f-{i:03d}.txt", 100) for i in range(1, 5)] + [("odd\nname\there\r", 7)]
        summary = pathshape.summarize(entries)
        self.assertEqual(summary["descriptive_totals"], {"file_count": 5, "size_bytes": 407})
        with self.assertRaisesRegex(ValueError, "NUL"):
            pathshape.summarize([("a\x00b", 1)])

    def test_summarize_rejects_surrogate_non_utf8(self) -> None:
        with self.assertRaisesRegex(ValueError, "valid UTF-8"):
            pathshape.summarize(["bad/\udcff.bin"])
        with self.assertRaisesRegex(ValueError, "valid UTF-8"):
            pathshape.summarize([("bad/\udcff.bin", 10)])

    def test_build_wheel_and_run_bundled_binary(self) -> None:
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
                    "v0.2.0-rc.1",
                    "--platform",
                    "linux_amd64",
                    "--out",
                    str(out),
                ],
                check=True,
            )
            wheels = list(out.glob("*.whl"))
            self.assertEqual(len(wheels), 1)
            self.assertIn(
                "0.2.0rc1-py3-none-manylinux_2_17_x86_64.manylinux2014_x86_64.musllinux_1_1_x86_64",
                wheels[0].name,
            )
            extract = Path(tmp) / "site"
            with zipfile.ZipFile(wheels[0]) as zf:
                names = set(zf.namelist())
                self.assertIn("pathshape/__init__.py", names)
                self.assertIn("pathshape/_bin/pathshape", names)
                self.assertIn("pathshape-0.2.0rc1.dist-info/RECORD", names)
                self.assertIn("pathshape-0.2.0rc1.dist-info/entry_points.txt", names)
                meta_text = zf.read("pathshape-0.2.0rc1.dist-info/METADATA").decode("utf-8")
                self.assertIn("Project-URL: Homepage, https://varve.io/pathshape", meta_text)
                self.assertIn("Project-URL: Documentation, https://github.com/varveio/pathshape/tree/v0.2.0-rc.1/docs", meta_text)
                self.assertIn("https://github.com/varveio/pathshape/blob/v0.2.0-rc.1/docs/cli.md", meta_text)
                self.assertIn("https://raw.githubusercontent.com/varveio/pathshape/v0.2.0-rc.1/docs/images/pathshape-hero.png", meta_text)
                self.assertIn("https://github.com/varveio/pathshape/blob/v0.2.0-rc.1/LICENSE", meta_text)
                self.assertIn("Keywords: filesystem,s3,storage,patterns,filenames,inventory,cli", meta_text)
                self.assertIn("Classifier: Topic :: System :: Filesystems", meta_text)
                self.assertNotIn("](docs/", meta_text)
                self.assertNotIn("](LICENSE)", meta_text)
                wheel_text = zf.read("pathshape-0.2.0rc1.dist-info/WHEEL").decode("utf-8")
                self.assertIn("Tag: py3-none-manylinux_2_17_x86_64\n", wheel_text)
                self.assertIn("Tag: py3-none-manylinux2014_x86_64\n", wheel_text)
                self.assertIn("Tag: py3-none-musllinux_1_1_x86_64\n", wheel_text)
                zf.extractall(extract)
            bundled = extract / "pathshape" / "_bin" / "pathshape"
            bundled.chmod(bundled.stat().st_mode | stat.S_IXUSR)

            # Verify the extracted wheel resolves and executes its bundled binary with PATHSHAPE_BIN unset.
            if sys.platform.startswith("linux"):
                env = {k: v for k, v in os.environ.items() if k != "PATHSHAPE_BIN"}
                env["PYTHONPATH"] = str(extract)
                proc = subprocess.run(
                    [
                        sys.executable,
                        "-c",
                        "import pathshape; "
                        "assert pathshape.__version__ == '0.2.0rc1', pathshape.__version__; "
                        "s = pathshape.summarize(['a/1.txt','a/2.txt','a/3.txt']); "
                        "assert s['descriptive_totals']['file_count'] == 3, s",
                    ],
                    env=env,
                    capture_output=True,
                    text=True,
                    check=False,
                )
                self.assertEqual(proc.returncode, 0, msg=proc.stderr)

    def test_rewrite_readme_links_and_images_pins_ref(self) -> None:
        sys.path.insert(0, str(ROOT / "python" / "scripts"))
        import build_wheel  # noqa: E402

        sample = (
            "See [CLI](docs/cli.md#flags), [Abs](https://example.com/x), "
            "[Anchor](#top), ![Chart](docs/images/chart.png), "
            "[![Apache-2.0](https://img.shields.io/badge/a-b-c)](LICENSE), and "
            "![Badge](https://img.shields.io/badge/a-b-c)."
        )
        got = build_wheel._rewrite_readme_links(sample, "v0.2.0")
        self.assertIn("[CLI](https://github.com/varveio/pathshape/blob/v0.2.0/docs/cli.md#flags)", got)
        self.assertIn("[Abs](https://example.com/x)", got)
        self.assertIn("[Anchor](#top)", got)
        self.assertIn("![Chart](https://raw.githubusercontent.com/varveio/pathshape/v0.2.0/docs/images/chart.png)", got)
        self.assertIn(
            "[![Apache-2.0](https://img.shields.io/badge/a-b-c)](https://github.com/varveio/pathshape/blob/v0.2.0/LICENSE)",
            got,
        )
        self.assertIn("![Badge](https://img.shields.io/badge/a-b-c)", got)
        self.assertEqual(build_wheel.default_doc_ref("0.2.0.dev0"), "main")
        self.assertEqual(build_wheel.default_doc_ref("v0.2.0"), "v0.2.0")


if __name__ == "__main__":
    unittest.main()
