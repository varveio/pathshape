# Copyright 2026 Varve Systems Ltd
# SPDX-License-Identifier: Apache-2.0
"""Summarize large path listings into repeating layout patterns with exact counts."""

from __future__ import annotations

from importlib.metadata import PackageNotFoundError, version as _package_version
import json
import os
import shutil
import subprocess
import sys
import threading
from pathlib import Path
from typing import Any, Iterable, Union

try:
    __version__ = _package_version("pathshape")
except PackageNotFoundError:
    __version__ = "0.0.0.dev0"

__all__ = ["PathshapeError", "__version__", "binary_path", "main", "summarize", "summarize_dir"]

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

    Iterates ``entries`` on the calling thread so thread-affine iterators
    (such as ``sqlite3.Cursor``) work safely, drains subprocess stdout and
    stderr concurrently, and propagates any exception raised by ``entries``.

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

    first_payload = _encode_entry(first, weighted)

    with subprocess.Popen(
        [str(binary_path()), *args],
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
    ) as proc:
        assert proc.stdin is not None and proc.stdout is not None and proc.stderr is not None

        stdout_chunks: list[bytes] = []
        stderr_chunks: list[bytes] = []

        def _drain(stream: Any, dest: list[bytes]) -> None:
            try:
                dest.append(stream.read())
            finally:
                try:
                    stream.close()
                except OSError:
                    pass

        out_thread = threading.Thread(target=_drain, args=(proc.stdout, stdout_chunks), daemon=True)
        err_thread = threading.Thread(target=_drain, args=(proc.stderr, stderr_chunks), daemon=True)
        out_thread.start()
        err_thread.start()

        caller_exc: BaseException | None = None
        try:
            if _write_bytes(proc.stdin, first_payload):
                for item in it:
                    payload = _encode_entry(item, weighted)
                    if not _write_bytes(proc.stdin, payload):
                        break
        except BaseException as exc:  # noqa: BLE001
            caller_exc = exc
            try:
                proc.kill()
            except OSError:
                pass
        finally:
            try:
                proc.stdin.close()
            except OSError:
                pass
            code = proc.wait()
            out_thread.join()
            err_thread.join()

    if caller_exc is not None:
        raise caller_exc

    stdout_bytes = b"".join(stdout_chunks)
    stderr_bytes = b"".join(stderr_chunks)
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
    target = os.fspath(path)
    if target == "-":
        target = os.path.join(".", "-")
    args = _common_args(prefix=prefix, estimate=False, workers=workers, rules=rules)
    args.extend(["--", target])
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


def _encode_utf8(text: str) -> bytes:
    try:
        return text.encode("utf-8")
    except UnicodeEncodeError as exc:
        raise ValueError("pathshape entries must be valid UTF-8 strings") from exc


def _encode_entry(item: Entry, weighted: bool) -> bytes:
    if weighted:
        if not isinstance(item, tuple) or len(item) != 2:
            raise TypeError(f"expected (path, size) tuple, got {type(item).__name__}")
        path, size = item
        if not isinstance(path, str):
            raise TypeError(f"expected str path in (path, size) tuple, got {type(path).__name__}")
        if isinstance(size, bool) or not isinstance(size, int):
            raise TypeError(f"expected int size in (path, size) tuple, got {type(size).__name__}")
        if "\n" in path or "\r" in path or "\x00" in path:
            raise ValueError("weighted pathshape entries cannot contain newline or NUL bytes")
        if path.startswith("./"):
            path = path[2:]
        return _encode_utf8(f"{int(size)}\t{path}\n")
    if not isinstance(item, str):
        raise TypeError(f"expected str path, got {type(item).__name__}")
    if "\x00" in item:
        raise ValueError("pathshape entries cannot contain NUL bytes")
    return _encode_utf8(item) + b"\x00"


def _write_bytes(stream: Any, payload: bytes) -> bool:
    """Write payload to subprocess stdin; return False only if the child pipe closed."""
    try:
        stream.write(payload)
        return True
    except BrokenPipeError:
        return False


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
