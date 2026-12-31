# CLI reference

The `pathshape` command reads a local directory or a listing of paths and prints either a terminal table or a JSON `Summary`.

```text
pathshape [flags] [PATH]
```

Flags may appear before or after `PATH` (use `--` to terminate flags). With no `PATH` (or `PATH` `-`), `pathshape` reads a listing from standard input (printing a short stderr hint when no `PATH` is given on an interactive terminal). When `PATH` is a local directory, `pathshape` refuses a direct symbolic link argument (including a trailing-slash directory symlink such as `linkdir/`), skips symlink entries encountered during the walk, never reads inventoried file contents, prunes unrelated subtrees when `--prefix` is set, and skips unreadable subdirectories with a capped warning to stderr instead of aborting the walk. Supported process-substitution pipes (such as `<(cmd)`) are accepted as input paths.

## Input formats

When reading from a file or standard input, gzip-compressed listings (`.gz` files or gzipped stdin streams) are decompressed transparently, and `--input` selects the line parser (default `auto`):

| Value | Line format | Example |
| --- | --- | --- |
| `auto` | Detects `s3-ls`, tab-separated `size-key` or `key-size`, or plain `paths` from the first 32 nonempty lines (use an explicit `--input` for automated scripts) | Any of the rows below |
| `paths` | One path per line (sizes unknown) | `runs/2026-01-01/part-0001.parquet` |
| `size-key` | `<size>\t<path>` | `4096\truns/2026-01-01/part-0001.parquet` |
| `key-size` | `<path>\t<size>` | `runs/2026-01-01/part-0001.parquet\t4096` |
| `s3-ls` | `aws s3 ls --recursive` output (`YYYY-MM-DD HH:MM:SS <size> <key>`); skips `PRE ` lines and `--summarize` totals, and rejects `--human-readable` sizes | `2026-03-01 12:00:00 1024 align/HG00096.cram` |

Before a listing with sizes, `auto` skips leading `#` comment lines (with a note on stderr) and one tab-separated header row. Any other line there is an error rather than a silent switch to plain `paths`.

Pass `-0` (or `--null`) to read NUL-delimited records: path names such as `find . -type f -print0` writes, or sizes and paths with `--input size-key` or `key-size`, such as `find . -type f -printf '%s\t%P\0'` (GNU find). A path in a NUL-delimited record may hold tabs and newlines. A leading UTF-8 BOM is stripped from the first newline-delimited record (including explicit formats) and from the first NUL-delimited record. Plain `paths` strip one leading `./`, while TSV (`size-key`, `key-size`) and `s3-ls` inputs preserve keys as written.

## Execution modes

pathshape supports three execution modes:

1. **Two-pass exact summary (default).** Pass 1 samples up to 65,536 eligible names (`InferenceSampleK`) to learn frozen rules. Pass 2 replays the full input to count every file against those rules and verifies via order-independent entry fingerprints that both passes observed the same set of `(path, size)` entries.
   - Regular files are kept open and rewound directly between passes.
   - Local directories are walked once on Pass 1 and buffered up to `--buffer` (default 16 MiB, spilling to an unlinked temp file if larger) so Pass 2 replays the exact same point-in-time snapshot even on active directory trees.
   - Standard input (and non-regular files such as FIFOs) is buffered in memory up to `--buffer` (default 16 MiB) and spilled to a temporary file if larger (`--buffer 0` spills on the first nonempty write). On Unix, spill files are unlinked immediately when supported, with cleanup on close otherwise.
2. **Single-pass recount with saved rules (`--rules FILE`).** Loads a `RulesFormat` 5 JSON file and recounts the input in one streaming pass with no stdin buffering or temporary spill. Combine with `--workers N` to distribute counting across concurrent `CountLane` workers. Saved repeated-folder rules use open sibling matching (with explicit exclusions for colliding non-members seen during learning), so new sibling folders with matching internal structure join the folder pattern automatically on later replays. If saved rules leave more than half of the files outside patterns, a `note:` is emitted to stderr.
3. **Single-pass sampled estimate (`--estimate`).** Samples the stream in one pass and summarizes from memory (`Rules.Summarize`) with no temporary spill. If the sample is complete (`<= InferenceSampleK` total entries and no ineligible key exceeding 4 KiB; see [Go library guide](library.md#single-pass-estimate-rulessummarize)), the output is exact (`sample_frozen_recount`); otherwise it produces a stratified estimate of file shares (and byte shares when all sizes are known and eligible files hold bytes) (`sample_estimate`).

Use `--emit-rules FILE` to save the learned `Rules` JSON alongside a normal summary. `--emit-rules` refuses to overwrite the explicitly supplied input `PATH` (including same-file aliases detected via `os.SameFile`). Passing `--emit-rules -` writes rules JSON directly to stdout in a single pass (skipping Pass 2 recount and stdin spill) and cannot be combined with summary output flags (`--json`, `--explain`, `--full`, `--show-outside`, `--values`).

## Flags

| Flag | Default | Description |
| --- | --- | --- |
| `--input FORMAT` | `auto` | Listing format: `auto`, `paths`, `size-key`, `key-size`, or `s3-ls`. |
| `-0`, `--null` | `false` | Read NUL-delimited records instead of newline-delimited lines. |
| `--prefix PREFIX` | `""` | Restrict the summary to paths under `PREFIX` (normalized with a trailing `/`). |
| `--json` | `false` | Write the `Summary` object as indented JSON. |
| `--explain` | `false` | Print a diagnostic report explaining caps, abstention thresholds, admitted rules, field profiles, and uncovered branches. |
| `--emit-rules FILE` | `""` | Write learned `Rules` JSON (`RulesFormat` 5) to `FILE` (or `-` for rules-only stdout). |
| `--rules FILE` | `""` | Load saved `Rules` JSON and run a single-pass exact recount. |
| `--select N` | `0` | Print the exact paths owned by 1-based pattern group `N` (the `group` of the JSON rows and the position in the table, whose default form leaves out the smallest groups; same claim priority, omitted rules, and folder fallback; NUL-delimited with `-0`). |
| `--outside` | `false` | Print the exact paths falling in `Outside` (unmatched or claimed by omitted rules; NUL-delimited with `-0`). |
| `--estimate` | `false` | Single-pass sampled estimate without a second pass. |
| `--workers N` | `1` | Concurrent recount lanes (`>= 1`, capped at `2 * GOMAXPROCS`; past 4,096 immediate folders, per-folder route capping can affect displayed row selection while per-rule counts stay exact). |
| `--full` | `false` | Show all retained pattern groups (up to 15) and retained immediate folders (up to 32) without folding smaller rows, plus up to 8 outside examples and up to 5 descriptor files in the patterns view. |
| `--show-outside N` | `0` | Show up to `N` representative outside-pattern filenames (from `Outside.Sample`, up to 32 retained) in the table, even without `--full`, or override `--full`'s default outside display count. Emits a stderr note when `--estimate` produces an incomplete-sample estimate (which omits outside examples). |
| `--values` | `false` | Show the values of each field beneath its pattern: how many, their range and its gaps, and the commonest. |
| `--width N` | `0` | Table width in terminal columns (`0` for unlimited). |
| `--no-color` | `false` | Disable ANSI color in terminal output (also disabled when stdout is not a terminal, `NO_COLOR` is set, or `TERM=dumb`). |
| `--buffer BYTES` | `16777216` | In-memory stdin buffer before spilling to a temp file. |
| `-h`, `--help` | `false` | Print usage, grouped flags, examples, and documentation URL to stdout. |
| `--version` | `false` | Print binary version (falling back to Go build metadata when unstamped), commit, build date, algorithm version, rules format, and documentation URL. |

### Flag combinations

- `--estimate` and `--rules` are mutually exclusive.
- `--explain` and `--json` are mutually exclusive.
- `-0` / `--null` works with every `--input` except `s3-ls`; with `auto` (default) it reads plain paths.
- When combining `--prefix` with `--rules`, a nonempty `--prefix` must match the prefix stored in the rules file.
- `--select` and `--outside` write names unchanged to a file or pipe, with a stderr note when a newline-delimited name holds a newline (use `-0`). On a terminal they are [escaped](json.md#escaped-names), as they are in the report.
- `--select` (`>= 1`) and `--outside` are mutually exclusive and cannot be combined with `--estimate`, `--json`, `--explain`, `--full`, `--show-outside`, `--values`, or `--emit-rules -`.
- `--emit-rules -` cannot be combined with `--json`, `--explain`, `--full`, `--show-outside`, or `--values`.

## Output

- **Terminal table (default):** Renders top pattern groups, the ones with the most bytes first (the most files where no size is known; the head of the table says which), per-suffix breakdowns for sidecar families, exact outside counts (or estimated file and byte shares for incomplete `--estimate` runs, where default output shows pattern groups holding at least `1%` of estimated files or bytes and folds smaller patterns into a summary line unless `--full` is set), `--prefix` in the header when set, a stderr note when file sizes are partially unknown, and, when abstaining, at most three of the largest patterns above the folders, and a `Next:` command for the folder with the most left to find. There is no `Next:` where every folder would show the same patterns again, or none. Names are [escaped](json.md#escaped-names).
- **Combinations in the table:** `1,203 of 1,240 possible combinations` stands below a pattern that at least half of them are there for, or whose fields list every value, as in `run-{01,02}/step-{10,11,12}.bin`. Below that, two numbers that merely go together would read as a grid with holes. `--values` prints the line for every pattern that has the count, and the JSON always holds it. More than 65,536 combinations are not counted: the line then says `at most 99,999 of 100,000 possible combinations`, by the number of files, or that they are too many to check.
- **Repeated names in a listing:** Each entry counts as a file. Combinations and gaps count each name once.
- **JSON (`--json`):** Emits the `Summary` struct (distinct from the replayable `Rules` JSON written by `--emit-rules`; see [Summary JSON consumer guide](json.md) and [Rules JSON format](rules-format.md)). Rule predicates inside `top[].rule` use the same sentinel-free `literals`/`captures` encoding as `Rules` JSON (no NUL bytes), `prefix` is included when `--prefix` is set, `covered` reports `file_share` and `size_share` fractions, and `outside.measure` reports outside totals; incomplete `--estimate` summaries omit `covered` and `outside` and report estimated shares under `inference.estimate` (`covered_file_share` and, when sizes are complete and positive, `covered_byte_share`), `top[].estimated_file_share`, and `top[].estimated_byte_share`. `unsized_files` appears on `Measure` objects when sizes are partially or wholly unknown.

### Summary JSON example

```bash
printf '100\tReport (1).pdf\n200\tReport (2).pdf\n300\tReport (3).pdf\n50\tREADME.md\n' | pathshape --json
```

Excerpt of the `Summary` JSON produced:

```json
{
  "algorithm_version": "sample-frozen-23",
  "inference": {
    "sample_size": 4,
    "method": "sample_frozen_recount",
    "capped": false,
    "cap_reasons": []
  },
  "descriptive_totals": {
    "file_count": 4,
    "size_bytes": 650
  },
  "covered": {
    "file_share": 0.75,
    "size_share": 0.9230769230769231
  },
  "top": [
    {
      "template": "Report ({1}).pdf",
      "measure": {
        "file_count": 3,
        "size_bytes": 600
      },
      "group": 1,
      "examples": [
        "Report (1).pdf",
        "Report (2).pdf",
        "Report (3).pdf"
      ]
    }
  ],
  "outside": {
    "measure": {
      "file_count": 1,
      "size_bytes": 50
    },
    "unnamed_count": 0
  },
  "abstain": false
}
```

## Exit codes

`pathshape` catches `SIGINT` (and `SIGTERM` on Unix) to cancel blocking reads, clean up temporary spill files, and exit with status `1`.

| Code | Meaning |
| --- | --- |
| `0` | Success (including `-h`, `--help`, and `--version`). |
| `1` | Runtime error (I/O failure, malformed rules file, unreadable input, or signal cancellation). |
| `2` | Invalid flags or argument combination. |
