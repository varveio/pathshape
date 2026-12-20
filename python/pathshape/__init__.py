# Copyright 2026 Varve Systems Ltd
# SPDX-License-Identifier: Apache-2.0
"""Summarize large path listings into repeating layout patterns with exact counts."""

from __future__ import annotations

import json
import os
import shutil
import subprocess
import sys
import threading
from pathlib import Path
from typing import Any, Iterable, Union

__all__ = ["PathshapeError", "binary_path", "main", "summarize", "summarize_dir"]

Entry = Union[str, tuple[str, int]]


class PathshapeError(RuntimeError):
    """Raised when the pathshape CLI exits with an error."""

    def __init__(self, message: str, exit_code: int = 1) -> None:
        super().__init__(message)
        self.exit_code = exit_code


def binary_path() -> Path:
    """Return the path to the pathshape executable."""
    override = os.environ.get("PATHSHAPE_BIN")
    if override:
        p = Path(override)
        if not p.is_file():
            raise FileNotFoundError(f"PATHSHAPE_BIN does not exist: {p}")
        return p

    exe = "pathshape.exe" if sys.platform == "win32" else "pathshape"
    bundled = Path(__file__).resolve().parent / "_bin" / exe
    if bundled.is_file():
        return bundled

    found = shutil.which(exe)
    if found:
        return Path(found)
    raise FileNotFoundError(
        "pathshape binary not found (install a platform wheel, put pathshape on PATH, or set PATHSHAPE_BIN)"
    )


def summarize(
    entries: Iterable[Entry],
    *,
    prefix: str | None = None,
    estimate: bool = False,
    workers: int = 1,
    rules: str | os.PathLike[str] | None = None,
) -> dict[str, Any]:
    """Summarize an iterable of path strings or (path, size) tuples.

    Returns the parsed JSON Summary dictionary produced by the pathshape CLI.
    """
    it = iter(entries)
    try:
        first = next(it)
    except StopIteration:
        return _run_json(_common_args(prefix=prefix, estimate=estimate, workers=workers, rules=rules) + ["-0"], b"")

    weighted = not isinstance(first, str)
    args = _common_args(prefix=prefix, estimate=estimate, workers=workers, rules=rules)
    if weighted:
        args.extend(["--input", "size-key"])
    else:
        args.append("-0")

    with subprocess.Popen(
        [str(binary_path()), *args],
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
    ) as proc:
        assert proc.stdin is not None and proc.stdout is not None and proc.stderr is not None

        write_err: list[BaseException] = []

        def _writer() -> None:
            try:
                _write_entry(proc.stdin, first, weighted)
                for item in it:
                    _write_entry(proc.stdin, item, weighted)
            except BrokenPipeError:
                pass
            except BaseException as exc:  # noqa: BLE001
                write_err.append(exc)
            finally:
                try:
                    proc.stdin.close()
                except OSError:
                    pass

        thread = threading.Thread(target=_writer, daemon=True)
        thread.start()
        stdout_bytes = proc.stdout.read()
        stderr_bytes = proc.stderr.read()
        code = proc.wait()
        thread.join()

    if write_err:
        raise write_err[0]
    if code != 0:
        msg = stderr_bytes.decode("utf-8", errors="replace").strip() or f"pathshape exited with status {code}"
        raise PathshapeError(msg, exit_code=code)
    return json.loads(stdout_bytes.decode("utf-8"))


def summarize_dir(
    path: str | os.PathLike[str],
    *,
    prefix: str | None = None,
    workers: int = 1,
    rules: str | os.PathLike[str] | None = None,
) -> dict[str, Any]:
    """Summarize regular files under a local directory (without following symlinks)."""
    args = _common_args(prefix=prefix, estimate=False, workers=workers, rules=rules)
    args.append(os.fspath(path))
    return _run_json(args, None)


def main(argv: list[str] | None = None) -> int:
    """Invoke the bundled pathshape CLI and return its exit code."""
    cmd = [str(binary_path()), *(sys.argv[1:] if argv is None else argv)]
    if sys.platform != "win32" and argv is None:
        os.execv(cmd[0], cmd)
    return subprocess.call(cmd)


def _common_args(
    *,
    prefix: str | None,
    estimate: bool,
    workers: int,
    rules: str | os.PathLike[str] | None,
) -> list[str]:
    args = ["--json"]
    if prefix:
        args.extend(["--prefix", prefix])
    if estimate:
        args.append("--estimate")
    if workers != 1:
        args.extend(["--workers", str(workers)])
    if rules is not None:
        args.extend(["--rules", os.fspath(rules)])
    return args


def _write_entry(stream: Any, item: Entry, weighted: bool) -> None:
    if weighted:
        if not isinstance(item, tuple) or len(item) != 2:
            raise TypeError(f"expected (path, size) tuple, got {type(item).__name__}")
        path, size = item
        if "\n" in path or "\r" in path or "\x00" in path:
            raise ValueError("weighted pathshape entries cannot contain newline or NUL bytes")
        stream.write(f"{int(size)}\t{path}\n".encode("utf-8"))
    else:
        if not isinstance(item, str):
            raise TypeError(f"expected str path, got {type(item).__name__}")
        if "\x00" in item:
            raise ValueError("pathshape entries cannot contain NUL bytes")
        stream.write(item.encode("utf-8") + b"\x00")


def _run_json(args: list[str], stdin_data: bytes | None) -> dict[str, Any]:
    proc = subprocess.run(
        [str(binary_path()), *args],
        input=stdin_data,
        capture_output=True,
        check=False,
    )
    if proc.returncode != 0:
        msg = proc.stderr.decode("utf-8", errors="replace").strip() or f"pathshape exited with status {proc.returncode}"
        raise PathshapeError(msg, exit_code=proc.returncode)
    return json.loads(proc.stdout.decode("utf-8"))
