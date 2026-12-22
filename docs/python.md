# Python guide

The `pathshape` Python package wraps the static `pathshape` binary with zero third-party Python dependencies (Python 3.9 or newer). Every call returns the same [Summary JSON](cli.md#summary-json-example) structure as `pathshape --json` as a standard Python dictionary.

## Installation and binary resolution

Platform wheels bundle the released `pathshape` executable (code-signed on macOS and Windows) for Linux (`manylinux_2_17` and `musllinux_1_1` on `x86_64` and `aarch64`), macOS (`x86_64` and `arm64`), and Windows (`amd64` and `arm64`).

When running directly from a source checkout (with `PYTHONPATH=python`), `binary_path()` resolves the executable in this order:

1. `PATHSHAPE_BIN` environment variable, if set (raises `FileNotFoundError` if the path does not exist).
2. The bundled executable inside the installed wheel (`pathshape/_bin/pathshape`).
3. `pathshape` on `PATH`.

## API reference

### `summarize(entries, *, prefix=None, estimate=False, workers=1, rules=None)`

Summarizes any Python iterable of path strings or `(path, size)` tuples and returns a `dict`:

- **Input framing:** Path-only iterables stream over `-0` (NUL-delimited); `(path, size)` iterables stream as `--input size-key` (`<size>\t<path>\n`).
- **Iterator safety:** `summarize()` consumes `entries` on the calling thread, drains subprocess `stdout` and `stderr` concurrently, and propagates any exception raised by `entries`. Thread-affine iterators such as `sqlite3.Cursor` work without copying into a list first.
- **Character restrictions:** Unweighted string entries cannot contain NUL bytes (`\x00`). Weighted `(path, size)` entries cannot contain `\n`, `\r`, or `\x00` bytes and raise `ValueError` if encountered. Sizes must be exact `int` values (not `bool` or `float`).
- **Options:** `prefix` scopes the summary to a path prefix; `estimate=True` runs single-pass sampling without buffering or disk spill; `workers` sets `--workers` for parallel recounts; `rules` passes a saved `--rules` JSON file path.

### `summarize_dir(path, *, prefix=None, workers=1, rules=None)`

Walks regular files under a local directory without following symbolic links and returns the Summary dictionary. Paths starting with `-` are passed safely after `--`.

### `main(argv=None)`, `binary_path()`, and `__version__`

- `main(argv)` invokes the bundled `pathshape` CLI and returns its exit code (useful when you want the formatted human-readable table or `--select` / `--explain`). Running `python -m pathshape` forwards directly to `main()`.
- `binary_path()` returns the resolved `pathlib.Path` to the `pathshape` executable.
- `__version__` holds the installed package version string (from `importlib.metadata`, or `"0.0.0.dev0"` in an uninstalled source checkout).

### Errors

Non-zero CLI exits raise `PathshapeError(message, exit_code)` (a `RuntimeError` subclass).

## Examples

### Summarize an in-memory or generated listing

```python
import pathshape

entries = [
    (f"warehouse/dt=2026-01-{day:02d}/part-{i:04d}.snappy.parquet", 64 * 1024 * 1024)
    for day in range(1, 11)
    for i in range(100)
] + [("warehouse/_SUCCESS", 0)]

summary = pathshape.summarize(entries)
totals = summary["descriptive_totals"]
outside = summary["outside"]["measure"]

print(f"{totals['file_count']:,} files, {totals['size_bytes']:,} bytes")
for group in summary["top"]:
    print(f"  {group['measure']['file_count']:>6,}  {group['template']}")
print(f"  Outside: {outside['file_count']} files ({outside['size_bytes']} bytes)")
```

### Stream an S3 bucket with `boto3`

For large buckets, pass `estimate=True` to keep the call single-pass without spilling keys to a temporary file, and skip or sanitize any keys containing newline characters before passing `(key, size)` tuples:

```python
import boto3
import pathshape

pages = boto3.client("s3").get_paginator("list_objects_v2").paginate(Bucket="my-bucket")
entries = (
    (obj["Key"], obj["Size"])
    for page in pages
    for obj in page.get("Contents", [])
    if "\n" not in obj["Key"] and "\r" not in obj["Key"]
)

summary = pathshape.summarize(entries, estimate=True)
print(summary["covered"], "abstain=", summary["abstain"])
```

### Summarize a local directory or print the CLI table

```python
import pathshape

# Structured JSON summary as a Python dict:
summary = pathshape.summarize_dir("./dataset", workers=4)

# Or render the human-readable terminal table directly:
pathshape.main(["./dataset"])
```

### Replay saved rules from Python

```python
import subprocess
import pathshape

# Learn and save rules once via the CLI:
subprocess.run([str(pathshape.binary_path()), "--emit-rules", "rules.json", "listing.tsv"], check=True)

# Recount new listings in a single pass against those frozen rules:
summary = pathshape.summarize(new_entries, rules="rules.json", workers=4)
```

See [CLI reference](cli.md) for the full Summary JSON schema and [Rules JSON format](rules-format.md) for saved-rules compatibility.
