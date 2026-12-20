#!/usr/bin/env python3
# Copyright 2026 Varve Systems Ltd
# SPDX-License-Identifier: Apache-2.0
"""Build PEP 427 platform wheels bundling prebuilt (and signed) pathshape binaries.

Zero third-party build dependencies: uses only the Python standard library so
release jobs stay deterministic and verifiable.
"""

from __future__ import annotations

import argparse
import base64
import hashlib
import re
import stat
import zipfile
from pathlib import Path

PLATFORM_TAGS = {
    "linux_amd64": ("pathshape", "manylinux_2_17_x86_64.manylinux2014_x86_64"),
    "linux_arm64": ("pathshape", "manylinux_2_17_aarch64.manylinux2014_aarch64"),
    "darwin_amd64": ("pathshape", "macosx_10_15_x86_64"),
    "darwin_arm64": ("pathshape", "macosx_11_0_arm64"),
    "windows_amd64": ("pathshape.exe", "win_amd64"),
    "windows_arm64": ("pathshape.exe", "win_arm64"),
}


def pep440_version(raw: str) -> str:
    v = raw.lstrip("v")
    m = re.fullmatch(r"(\d+\.\d+\.\d+)-rc\.(\d+)", v)
    if m:
        return f"{m.group(1)}rc{m.group(2)}"
    if re.fullmatch(r"\d+\.\d+\.\d+(?:\.dev\d+|rc\d+)?", v):
        return v
    raise ValueError(f"unsupported release version for PEP 440: {raw!r}")


def add_bytes(
    zf: zipfile.ZipFile,
    records: list[tuple[str, str, int]],
    arcname: str,
    data: bytes,
    *,
    executable: bool = False,
) -> None:
    info = zipfile.ZipInfo(arcname, date_time=(2026, 1, 1, 0, 0, 0))
    mode = 0o755 if executable else 0o644
    info.external_attr = (stat.S_IFREG | mode) << 16
    info.compress_type = zipfile.ZIP_DEFLATED
    zf.writestr(info, data)
    digest = base64.urlsafe_b64encode(hashlib.sha256(data).digest()).rstrip(b"=").decode("ascii")
    records.append((arcname, f"sha256={digest}", len(data)))


def build_wheel(
    repo_root: Path,
    pkg_dir: Path,
    platform_name: str,
    version: str,
    out_dir: Path,
) -> Path:
    exe_name, plat_tag = PLATFORM_TAGS[platform_name]
    binary = pkg_dir / platform_name / exe_name
    if not binary.is_file():
        raise FileNotFoundError(f"missing binary: {binary}")

    dist_info = f"pathshape-{version}.dist-info"
    wheel_name = f"pathshape-{version}-py3-none-{plat_tag}.whl"
    wheel_path = out_dir / wheel_name

    readme = (repo_root / "README.md").read_text(encoding="utf-8")
    metadata = "\n".join(
        [
            "Metadata-Version: 2.1",
            "Name: pathshape",
            f"Version: {version}",
            "Summary: Summarize large path listings into a few layout patterns, with exact file counts and bytes.",
            "Home-page: https://github.com/varveio/pathshape",
            "Author: Varve Systems Ltd",
            "License: Apache-2.0",
            "Project-URL: Repository, https://github.com/varveio/pathshape",
            "Project-URL: Documentation, https://github.com/varveio/pathshape/tree/main/docs",
            "Project-URL: Issues, https://github.com/varveio/pathshape/issues",
            "Requires-Python: >=3.9",
            "Description-Content-Type: text/markdown",
            "",
            readme,
        ]
    ).encode("utf-8")

    wheel_meta = "\n".join(
        [
            "Wheel-Version: 1.0",
            "Generator: pathshape-build-wheel",
            "Root-Is-Purelib: false",
            f"Tag: py3-none-{plat_tag}",
            "",
        ]
    ).encode("utf-8")

    entry_points = "[console_scripts]\npathshape = pathshape:main\n".encode("utf-8")

    py_src = repo_root / "python" / "pathshape"
    records: list[tuple[str, str, int]] = []
    with zipfile.ZipFile(wheel_path, "w", compression=zipfile.ZIP_DEFLATED, compresslevel=9) as zf:
        for py_file in sorted(py_src.glob("*.py")):
            add_bytes(zf, records, f"pathshape/{py_file.name}", py_file.read_bytes())

        add_bytes(zf, records, f"pathshape/_bin/{exe_name}", binary.read_bytes(), executable=True)

        for notice in ("LICENSE", "NOTICE", "THIRD_PARTY_NOTICES"):
            src = repo_root / notice
            if src.is_file():
                add_bytes(zf, records, f"{dist_info}/licenses/{notice}", src.read_bytes())

        add_bytes(zf, records, f"{dist_info}/METADATA", metadata)
        add_bytes(zf, records, f"{dist_info}/WHEEL", wheel_meta)
        add_bytes(zf, records, f"{dist_info}/entry_points.txt", entry_points)

        record_lines = [f"{name},{digest},{size}" for name, digest, size in records]
        record_lines.append(f"{dist_info}/RECORD,,")
        record_bytes = ("\n".join(record_lines) + "\n").encode("utf-8")
        info = zipfile.ZipInfo(f"{dist_info}/RECORD", date_time=(2026, 1, 1, 0, 0, 0))
        info.external_attr = (stat.S_IFREG | 0o644) << 16
        zf.writestr(info, record_bytes)

    return wheel_path


def main() -> int:
    parser = argparse.ArgumentParser(description="Build pathshape platform wheels from packaged binaries.")
    parser.add_argument("--packages", required=True, type=Path, help="Packages dir from scripts/release/build.sh --packages")
    parser.add_argument("--version", required=True, help="Release tag or version (e.g. v0.1.0)")
    parser.add_argument("--out", required=True, type=Path, help="Output directory for .whl files")
    parser.add_argument("--platform", action="append", help="Optional subset of platform keys (default: all 6)")
    args = parser.parse_args()

    repo_root = Path(__file__).resolve().parents[2]
    version = pep440_version(args.version)
    args.out.mkdir(parents=True, exist_ok=True)
    targets = args.platform or list(PLATFORM_TAGS.keys())
    for plat in targets:
        wheel = build_wheel(repo_root, args.packages, plat, version, args.out)
        print(wheel)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
