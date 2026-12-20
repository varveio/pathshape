# CLI reference

The `pathshape` command reads a local directory or a listing of paths and prints either a terminal table or a JSON `Summary`.

```text
pathshape [flags] [PATH]
```

With no `PATH` (or `PATH` `-`), `pathshape` reads a listing from standard input (printing a short stderr hint when no `PATH` is given on an interactive terminal). When `PATH` is a local directory, `pathshape` walks its regular files without following symbolic links, never reads file contents, and skips unreadable subdirectories with a warning to stderr instead of aborting the walk.

## Input formats

When reading from a file or standard input, `--input` selects the line parser (default `auto`):

| Value | Line format | Example |
| --- | --- | --- |
| `auto` | Detects `s3-ls`, tab-separated `size-key` or `key-size` (stripping a UTF-8 BOM and skipping an initial non-numeric TSV header row), or plain `paths` from the first records (use an explicit `--input` for automated scripts) | Any of the rows below |
| `paths` | One path per line (sizes unknown) | `runs/2026-01-01/part-0001.parquet` |
| `size-key` | `<size>\t<path>` | `4096\truns/2026-01-01/part-0001.parquet` |
| `key-size` | `<path>\t<size>` | `runs/2026-01-01/part-0001.parquet\t4096` |
| `s3-ls` | `aws s3 ls --recursive` output (`YYYY-MM-DD HH:MM:SS <size> <key>`); skips `PRE ` lines and `--summarize` totals | `2026-03-01 12:00:00 1024 align/HG00096.cram` |

Pass `-0` (or `--null`) to read NUL-delimited path names such as `find . -type f -print0`. Leading `./` is stripped from plain paths.

## Execution modes

pathshape supports three execution modes:

1. **Two-pass exact summary (default).** Pass 1 samples up to 65,536 eligible names (`InferenceSampleK`) to learn frozen rules. Pass 2 replays the full input to count every file against those rules and verifies that both passes observed the same set of `(path, size)` entries.
   - Regular files are kept open and rewound directly between passes.
   - Standard input (and non-regular files such as FIFOs) is buffered in memory up to `--buffer` (default 16 MiB) and spilled to a temporary file if larger, then deleted automatically on exit.
2. **Single-pass recount with saved rules (`--rules FILE`).** Loads a `RulesFormat` 3 JSON file and recounts the input in one streaming pass with no stdin buffering or temporary spill. Combine with `--workers N` to distribute counting across concurrent `CountLane` workers. Note that repeated-folder rules store explicit discovered folder names, so newly added sibling folders fall into `Outside` until rules are re-learned.
3. **Single-pass sampled estimate (`--estimate`).** Samples the stream in one pass and summarizes from memory (`Rules.Summarize`) with no temporary spill. If the entire stream fits in the sampler (`<= InferenceSampleK`), the output is exact (`sample_frozen_recount`); larger streams produce an estimated file-share summary (`sample_estimate`).

Use `--emit-rules FILE` to save the learned `Rules` JSON alongside a normal summary. Passing `--emit-rules -` writes rules JSON directly to stdout in a single pass (skipping Pass 2 recount and stdin spill) and cannot be combined with summary output flags (`--json`, `--all`, `--fields`, `--folders`, `--patterns`).

## Flags

| Flag | Default | Description |
| --- | --- | --- |
| `--input FORMAT` | `auto` | Listing format: `auto`, `paths`, `size-key`, `key-size`, or `s3-ls`. |
| `-0`, `--null` | `false` | Read NUL-delimited paths instead of newline-delimited lines. |
| `--prefix PREFIX` | `""` | Restrict the summary to paths under `PREFIX` (normalized with a trailing `/`). |
| `--json` | `false` | Write the `Summary` object as indented JSON. |
| `--emit-rules FILE` | `""` | Write learned `Rules` JSON (`RulesFormat` 3) to `FILE` (or `-` for rules-only stdout). |
| `--rules FILE` | `""` | Load saved `Rules` JSON and run a single-pass exact recount. |
| `--select N` | `0` | Print the exact paths owned by 1-based pattern group `N` (matching table/JSON group order, claim priority, omitted rules, and folder fallback; NUL-delimited with `-0`). |
| `--outside` | `false` | Print the exact paths falling in `Outside` (unmatched or claimed by omitted rules; NUL-delimited with `-0`). |
| `--estimate` | `false` | Single-pass sampled estimate without a second pass. |
| `--workers N` | `1` | Concurrent recount lanes (`>= 1`, capped at `2 * GOMAXPROCS`; past 4,096 immediate folders, per-folder route capping can affect displayed row selection while per-rule counts stay exact). |
| `--all` | `false` | Show all retained pattern groups (up to 15) and retained immediate folders (up to 32) without folding smaller rows. |
| `--fields` | `false` | Show per-field ranges, continuity, and observed values. |
| `--folders` | `false` | Show immediate folders instead of patterns. |
| `--patterns` | `false` | Show learned patterns even when the summary abstains. |
| `--width N` | `0` | Table width in terminal columns (`0` for unlimited). |
| `--buffer BYTES` | `16777216` | In-memory stdin buffer before spilling to a temp file. |
| `--version` | `false` | Print binary version, commit, build date, algorithm version, and rules format. |

## Output

- **Terminal table (default):** Renders top pattern groups, per-suffix breakdowns for sidecar families, exact outside counts, and next-folder guidance when abstaining. Untrusted names escape control characters and leading or trailing spaces (`\u{20}`).
- **JSON (`--json`):** Emits the `Summary` struct (`algorithm_version`, `inference`, `descriptive_totals`, `covered`, `top`, `without_template`, `immediate_folders`, `largest_files`, `abstain`, and optional hints).

## Exit codes

| Code | Meaning |
| --- | --- |
| `0` | Success (including `--help` and `--version`). |
| `1` | Runtime error (I/O failure, malformed rules file, unreadable input, or interrupted signal). |
| `2` | Invalid flags or argument combination. |
