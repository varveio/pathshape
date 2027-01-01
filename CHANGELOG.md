# Changelog

All notable changes to pathshape are documented in this file.

## [Unreleased]

## [0.4.0] - 2027-01-01

### Added

- **Stratified byte-share estimates (`estimate.go`, `output.go`, `explain.go`):** Added `Row.ByteShare` (`estimated_byte_share` in JSON) and `Estimate.CoveredBytes` (`covered_byte_share` in JSON) for incomplete-sample (`sample_estimate`) summaries using a stratified ratio estimator (heavy files counted 1:1, sampled non-heavy bytes scaled to exact remaining eligible bytes). Both fields remain `nil` and omitted when sizes are unknown, partial, zero, or non-heavy bytes cannot be scaled. Updated estimate table output to render `FILES%  BYTES%  PATTERN` (falling back to `SHARE  PATTERN` when byte shares are absent) and filter default rows at the `>= 1%` file-or-byte share threshold.
- **Outside filename visibility (`TableOptions.ShowOutside`, `--show-outside N`):** Print up to `N` representative outside-pattern filenames in `WriteTable` even without `--full` (including in folders view and wrapped to `Width`), or override `--full`'s default outside count; emits a stderr note when `--estimate` produces an incomplete-sample estimate.
- **Partial grids (`Row.Combinations`, `Row.PossibleCombinations`):** Say how many of the possible combinations of its fields' values a pattern has where some are absent (`1,203 of 1,240 possible combinations`; `combinations` and `possible_combinations` in JSON). A name that the listing repeats counts once. A pattern with more than 65,536 combinations, which are not counted, says so (`at most 99,999 of 100,000 possible combinations`).
- **Next folder (`Summary.NextPrefix`, `next_prefix` in JSON):** Name the folder with the most bytes left out whose own answer would show patterns that this one does not, by its path in the scope with a slash at the end. Where nearly all that is left out is in one folder, name one further down (`big/alpha/`). `Next:` offers that folder, and is not printed where there is none. Before, it offered the largest folder, also where a look inside showed nothing new.
- **Table without column heads (`TableOptions.NoHeader`).**

### Changed

- **Patterns above the folders (`output.go`):** Where the patterns do not sum a scope up, print up to three of the largest above the folders, and one line that says how much all of them hold. Before, the report named a count of patterns found and showed none. `--full` shows every pattern.
- **Folders alike inside (`discover.go`):** Group folders that hold the same structure under names spelled apart (`llama-7b-lr3e-4`, `qwen-ft-v2`, `baseline`). Before, a few such training runs or tables gave each name its own rows, and many collapsed into one `{>256 paths}` row.
- **Outside sample and `--full` visibility (`pathshape.go`, `output.go`):** Raised `looseSampleSize` from `8` to `32` (up to 16 shallowest/descriptor-first and 16 largest outside entries) and expanded `--full` in the patterns view to display up to 8 outside examples (up from 3) and up to 5 descriptor files (up from 1) while keeping default compact table output unchanged.
- **Gaps (`count.go`, `output.go`):** Claim missing values only of a dense sequence: numbers or dates that fill at least four fifths of their range. Before, any range with holes had a count of "missing" numbers, for two chromosomes or five run IDs too. Count gaps between dates (`20240229`, `2024-02-29`) in calendar days, also where a folder's name holds more than the date (`dir-20240229`, now `DATE_COMPACT`), name the first five gaps (`1 missing: 00053`, `6 missing, e.g. 2, 3, 4, 5, 6`, `missing_examples` in JSON), and count the numbers behind mixed padding (`6 spellings of 3 numbers`, `distinct_numbers`). Working days that lack each weekend and no other day are no such sequence. `range_status` and `missing_count` are omitted where no claim is made.
- **Order of patterns (`publish.go`, `output.go`):** List patterns largest first, by bytes where any size is known and by files otherwise, and say so in the head of the table. Only patterns smaller than each one shown are folded into "smaller patterns". `top` in JSON and the `group` numbers are in the same order.
- **Repeated folders (`folders.go`):** Admit a repeated-folder pattern only where at least half of its different files have a path that another of its folders has too, but for the folders' own names in it (`alpha/T1_alpha.nii`, `beta/T1_beta.nii`). Unrelated files with names of like shapes (`alpha/alpha-1000.pdf`, `beta/beta-1100.pdf`) no longer count as `{alpha,beta,gamma}/{15 paths}`, whatever the number of shapes.
- **Answers of other versions (`pathshape.go`):** Leave the gaps and combinations of a stored summary out of tables, explanations, and JSON where another version made it, or an unknown one, and say so (`claims_omitted` in JSON, `Summary.ClaimsOmitted`). `RestoreSummary` sets the version of a summary that a program rebuilds and refuses an empty one.
- **Estimates (`estimate.go`):** Give a field of dates inside folder names (`dir-20240229`) the type `DATE_COMPACT`, as a count does.
- **Narrow tables (`output.go`, `render.go`):** Continue a wide pattern on further lines instead of cutting it. No two patterns print the same, the list of endings is whole, and a `Next:` command that does not fit has its own line instead of being dropped. Lines with figures or a command wrap instead of being cut.
- **Legend (`output.go`):** Explain the notation that a report uses, and only that, in one `Key:` line. Hints for options that are already on are gone.
- **Full report of an abstaining summary (`output.go`):** List each folder once: a folder with a line of what it leaves uncovered is no longer in the folder table too.
- **CLI flags (breaking, `cmd/pathshape`):** Rename `--fields` to `--values` and `--all` to `--full`, and remove `--patterns` and `--folders`. The report shows folders by itself where the patterns do not sum a scope up. The old names are not accepted.
- **Table options (breaking):** Rename `TableOptions.Fields` to `Values` and `TableOptions.All` to `Full`. Add `TableOptions.Names` for the option names that hints print (`--values` and `--full` by default) and `TableOptions.UnknownSize` for the word that stands for an unknown size. Rename `TableOptions.FolderCommand` to `NextCommand`, which gets `Summary.NextPrefix` with its slash. Remove `TableOptions.View`, `ViewLayouts` and `ViewFolders`, and `Summary.EqualityLegend`, which the `Key:` line replaces.
- **Versions:** Bumped `AlgorithmVersion` to `sample-frozen-24`, `EstimateVersion` to `sample-estimate-18`, and `RulesFormat` to 5, which adds `deepest_folder`; rules saved by an earlier release are rejected and must be re-learned.

### Fixed

- **Short folder names that look hexadecimal (`tokens.go`, `discover.go`):** Read `d1` … `d9` beside `d10` … `d200` as one series, `d{1..200}`. Before, a letter from `a` to `f` and one digit was taken for a hexadecimal ID and split off as `{hex}`. Where the folders of its length are read as hexadecimal IDs, such a name is one of them and no part of the series, with up to three letters (`abc1` beside `1ac4`, `7e7b`, …). This fixes a lone series, and several series that each reach two digits; a series beside a few sibling names that do not form one (`d1` … `d30` beside `e1`, `e2`, `e3`) can still split.
- **Counters after a backslash (`tokens.go`):** Find `f\\{01..30}.dat` in `f\01.dat` … `f\30.dat`, which gave `No pattern repeats here.`
- **Names with braces (`token_reading.go`, `render.go`):** Find patterns in names that hold `{` or `}`, which were left out without a word. Names that no pattern is compared with (too long, too deep, or not a file name) are counted in `Outside.Skipped` (`skipped_count` in JSON) and in the report.
- **Escaped names (breaking, `Row.Template`, `Row.Display`):** Write names in one scheme in which no two are the same: `\\`, `\{` and `\}` for a name's own backslash and braces, `\u{HEX}` for unsafe characters, and `\x{HEX}` for bytes that are not UTF-8. Every path that the report, `--outside` and `--select` on a terminal, and `skipping` warnings print is written this way. See [Escaped names](docs/json.md#escaped-names).

## [0.3.0] - 2026-12-22

### Security

- **Terminal escaping (`cmd/pathshape`):** Escape control and bidirectional characters of file names in error messages, `skipping` warnings, the suggested `Next:` command (written as a `$'...'` shell argument), and `--select` / `--outside` when stdout is a terminal. Piped `--select` / `--outside` output is unchanged, and a name that holds a newline now gets a stderr note.

### Fixed

- **Format detection (`cmd/pathshape`):** Stop a leading comment or banner line from making `--input=auto` read a whole sized listing as plain paths with no sizes. Leading `#` lines are skipped with a note, and any other line that disagrees with the listing below it is an error. A `--prefix` that matches nothing because keys start with `./` now says so.
- **CLI input handling (`cmd/pathshape`):** Treat `/dev/stdin` on Unix as stdin instead of refusing it as a symbolic link, and include `(auto-detected <format>; pass --input to override)` when an auto-detected listing format fails on a subsequent line.
- **CLI pass check (`cmd/pathshape`):** Sum entry fingerprints instead of XORing them, so a change among entries that repeat an even number of times no longer goes undetected between passes.
- **Python wrapper (`python/pathshape`):** Normalize `summarize_dir("-")` to `./-` so it never reads stdin, and raise `ValueError` instead of `UnicodeEncodeError` on non-UTF-8 surrogate path strings.
- **Sizes with NUL-delimited input (`cmd/pathshape`, `python/pathshape`):** Accept `--input size-key` and `key-size` with `-0`, so names that hold tabs or newlines can carry sizes. Python `(path, size)` entries use it and no longer reject newlines, and `key-size` splits at the last tab.

### Changed

- **Name separators (`tokens.go`):** Read `=`, `@`, `+`, `~`, `,` and `#` as separators inside names, beside space, `_`, `-` and `.`, so counters after them vary (Airflow's `attempt=1.log` … `attempt=3.log` → `attempt={1,2,3}.log`, `build+01.zip` … → `build+{01..40}.zip`).
- **Zero-byte S3 folder markers (`publish.go`, `output.go`, `pathshape.go`):** Exclude zero-byte trailing-slash object-store folder markers (`"dir/"` with size `0`) from the abstention file denominator while keeping them in `Total`, `Outside.Measure`, `Outside.Unnamed`, and `Outside.FolderMarkers` (`folder_marker_count` in JSON) so `Total == Matched + Outside` remains exact.
- **Dropped folder rules (`learn.go`, `cmd/pathshape`):** Report `folder_rules_dropped` in `cap_reasons` and a stderr note when a file that fits both a repeated-folder rule and a file-name rule makes a summary leave repeated folders out. Before, one such file could turn a two-row report into fifteen rows with no explanation.
- **Documentation (`docs/json.md`, `docs/library.md`, `docs/architecture.md`):** Added a worked Summary JSON consumer guide, documented the `FilesystemScan` hard-link and on-disk accounting contract, and documented the repeated-folder sampling limit and abstention/rollup policy.
- **Versions:** Bumped `AlgorithmVersion` to `sample-frozen-17` and `EstimateVersion` to `sample-estimate-10`; rules saved under `sample-frozen-16` are rejected and must be re-learned.

## [0.2.1] - 2026-12-21

### Changed

- **Numeric Hive `key=value` partitions (`estimate.go`, `count.go`, `render.go`):** Recognize decimal integer Hive partition values (such as `hour=00..23` and `month=01..12`) as `COUNTER` fields with exact range/gap statistics and range rendering (`hour={00..23}`, `month={01..12}`), widening back to `VAR` (`{N values}`) on mixed non-numeric values while keeping ISO and compact dates as `DATE_ISO` / `DATE_COMPACT`.
- **Saved-rules replay header (`TableOptions.Replayed`, `output.go`, `cmd/pathshape`):** Label the sample count in table headers as `rules learned from N sampled names` when replaying `--rules`, distinguishing the learning sample size from the replayed listing's file count.
- **Python package & PyPI presentation (`python/pathshape`, `python/scripts/build_wheel.py`, `README.md`, `docs/install.md`):** Expose `pathshape.__version__` via `importlib.metadata`; add PyPI `Keywords`, Trove classifiers, and relative Markdown image/badge URL rewriting (`raw.githubusercontent.com` / `blob/<tag>`); refresh `README.md` with a real colored PTY terminal hero capture (`docs/images/pathshape-hero.png`, reproducible via `scripts/render-hero.py`) and a dedicated `docs/install.md`.
- **Release workflow dependencies (`.github/workflows/release.yml`):** Updated `actions/upload-artifact` to `v7.0.2`, `actions/attest-build-provenance` to `v4.2.2`, and `pypa/gh-action-pypi-publish` to `v1.14.3`.

## [0.2.0] - 2026-12-21

### Added

- **Ownership-aware path selection (`Summary.Matcher`, `--select N`, `--outside`):** Extract the exact paths owned by any displayed pattern group `1..N` or falling into `Outside`, matching claim priority, omitted rules, merged sidecar groups, and repeated-folder fallback (supports `-0` NUL-delimited output and `--rules` replay).
- **Diagnostic observability (`WriteExplain`, `--explain`):** Render a zero-overhead diagnostic breakdown of algorithm version, cap reasons, abstention thresholds, admitted rule types (leaf vs. open/closed repeated-folder), per-field profiles, omitted patterns, and top uncovered branches.
- **Reproducible benchmarks (`docs/benchmarks.md`):** Publish wall-time, throughput, and peak-RSS measurements for 1M partitioned Parquet paths and 40k wide immediate-folder trees alongside memory scaling notes.
- **Python guide and musl wheels (`docs/python.md`, `python/scripts/build_wheel.py`):** Document the Python wrapper (`summarize`, `summarize_dir`, streaming iterators, binary resolution), add `musllinux_1_1` platform tags alongside `manylinux_2_17` with PEP 427 expanded `Tag:` entries, and rewrite relative README links to pinned GitHub release URLs in wheel `METADATA`.

### Fixed

- **Canonical Apache-2.0 `LICENSE` text for `pkg.go.dev`:** Restored the missing word `thereof` in Section 1 (`"Contribution"`), raising `google/licensecheck` coverage from 6.30% (`UNKNOWN`) to 100.00% (`Apache-2.0`) so `pkg.go.dev` displays package and CLI documentation.

### Changed

- **Tokenizer, discovery, folder rules & versioning (`tokens.go`, `discover.go`, `folders.go`, `learn.go`, `rules_json.go`, `estimate.go`, `render.go`):**
  - Recognize space-preceded parenthesized and bracketed decimal counters in filenames (`Report (1).pdf` … `Report (40).pdf`, `doc [1].txt`) while keeping attached brackets (`run(001)`) and directory titles (`Glass Orchard (2022)/`) literal.
  - Accept Unicode letter stems before ASCII decimal digits (`фото001.jpg`, `写真01.png`, `café1.pdf`) using an ASCII fast path.
  - Group single-digit folder counters with multi-digit siblings (`day1`–`day9` with `day10`–`day30` → `day{1..30}/...`; `chr1`–`chr9` with `chr10`–`chr22` → `chr{1..22}/...`) while keeping uncorroborated single-digit folders literal or category-eligible.
  - Render ISO and compact date values inside Hive `key=value` partitions as date ranges (`dt={2026-09-01..2026-11-30 · 90 values}`) instead of generic value counts, widening automatically to `{N values}` on mixed values.
  - Remove the global `sample_limit` step discontinuity on small-category fanout and open-enum corroboration so discovery behaves smoothly across `InferenceSampleK +/- 1`.
  - Generalize `FolderRule` past the 512-sibling allowlist via linear overflow cluster extension and open sibling matching (`open: true` with explicit `exclude` for colliding non-members, falling back to closed `names` above 512 collisions), fixing both >512 sibling folders and growing-dataset `--rules` replay.
  - Walk folder discovery breadth-first with a fair per-node work share so one heterogeneous subtree cannot starve sibling subtrees, and surface `folder_sibling_limit` and `folder_work_limit` in `Summary.Inference.Reasons` (`capped: true`).
  - Bumped `AlgorithmVersion` to `sample-frozen-16`, `EstimateVersion` to `sample-estimate-9`, and `RulesFormat` to `4`; previously serialized format-3 / `sample-frozen-15` rules are rejected and must be re-learned.
- **Wide-tree parallel recount & `Count.Summary` safety (`scanner.go`, `count.go`):** Replace the O(4,096) linear eviction scan in `laneState.admit` with a lazy O(log 4,096) max-heap (turning wide descending-folder 4-worker recounts into a 1.6× speedup), and fail loudly in `Count.Summary` when entries were recorded without passing `ScopeTally.Figures()`.
- **Summary JSON cleanup (`pathshape.go`, `count.go`, `estimate.go`, `learn.go`, `rules_json.go`):** Encode `Predicate`, `SegmentRule`, and `FolderRule` inside `Summary` JSON using the same sentinel-free `literals`/`captures` wire format as `RulesFormat` 4 (zero `\u0000` or `\u0001` bytes, valid in PostgreSQL `jsonb`); rename `covered.file_count`/`size_bytes` to `file_share`/`size_share`, rename `without_template` to `outside` (matching Varve's `PathPatterns` and `--outside`), remove always-null `modified_at` from `Example` JSON, and include `prefix` (`omitempty`) when a scope prefix is set.
- **Optional ANSI terminal color (`TableOptions.Color`, `--no-color`):** Style interactive terminal tables with bold headers, dimmed annotations, cyan variable placeholders, and amber cross-segment back-references (`{A=...}` / `{=A}`), always escaping and width-fitting plain text first and suppressing color on non-TTYs, `--no-color`, `NO_COLOR`, or `TERM=dumb`.
- **Table & CLI ergonomics (`output.go`, `cmd/pathshape`, `python/pathshape`):** Walk local directories once in two-pass mode (buffering Pass 1 into the spill snapshot to halve syscalls and avoid live-directory pass-mismatch failures); make cross-pass entry fingerprinting zero-allocation; include notable large folders (`UncoveredBranches`) in `--folders --all` when immediate folders are capped; reject `aws s3 ls --human-readable` explicitly; emit stderr `note:` diagnostics when saved `--rules` leave >50% of files outside patterns, `--prefix` matches nothing, or `-0` reads a newline-delimited stream; deduplicate `pathshape:` error prefixes and replace raw `bufio.ErrTooLong` with a clear length error; pass `--` before directory targets in Python `summarize_dir`; accept flags before or after `PATH` (respecting `--`); transparently decompress gzipped listing files (`.gz`) and stdin streams; suggest direct subfolder paths in `Next:` hints for local directories and prune unrelated subtrees with `fs.SkipDir` when `--prefix` is set; word-wrap range and equality legends cleanly at narrow `--width` values instead of truncating with `…`; write `-h`/`--help` to `stdout` with grouped `--flag` formatting and reordered examples; print `https://varve.io/pathshape` in `--version` and `Docs: https://varve.io/pathshape` in `--help`; fall back to `runtime/debug.ReadBuildInfo` when unstamped; strip UTF-8 BOMs and skip initial non-numeric TSV header rows in `--input=auto`; catch `SIGTERM` alongside `SIGINT` and unlink stdin spill files immediately on Unix; refuse `--emit-rules` overwriting `PATH` and trailing-slash symlinks (`linkdir/`) while allowing process-substitution pipes (`<(cmd)`); print a TTY stdin hint, cancel blocking stdin reads promptly on signal, skip unreadable subdirectories with capped warnings, show `--prefix` in table headers, and wire `Next:` folder hints.
- **CI & docs:** Build `Dockerfile` and smoke-test `--buffer 0` stdin spill in CI, expand incomplete-estimate table tests across all display flags, document all internal capture-kind byte codes in `tokens.go`, and clean up residual storage-specific wording in library comments.

## [0.1.1] - 2026-12-20

### Fixed

- **Estimated table rendering (`WriteTable`):** Incomplete-sample estimates (`--estimate` above `InferenceSampleK` or with ineligible >4 KiB keys) now render estimated file shares, sample size, and `sample_estimate` method instead of treating zeroed exact measures as an empty folder.
- **CLI cross-pass consistency (`cmd/pathshape`):** Regular listing files are now kept open and rewound via `Seek` instead of reopening by path, non-regular files (such as FIFOs) spill safely, and Pass 1 vs. Pass 2 entry fingerprints are verified across both single-worker and parallel `--workers` runs so changing inputs fail explicitly.
- **Partial-size reporting (`output.go`, `count.go`, `cmd/pathshape`):** Omit misleading `(100%)` byte percentages when unsized files sit outside patterns, expose `unsized_files` (`omitempty`) in `Measure` JSON, and emit a stderr note in CLI table mode when sizes are partially unknown.
- **Forced `--folders` view (`output.go`):** Use a neutral pattern-coverage heading when `--folders` is explicitly requested on a well-covered dataset instead of reporting `"No pattern sums this up"`.
- **Immutable published rules (`learn.go`):** Deep-clone `Predicate` (`Segments`, `Alternatives`, `Folder`, `Fixed`) so mutating returned `Summary.Top[].Rule` cannot affect frozen `Rules`.
- **Python wrapper (`python/pathshape`):** Consume caller iterables on the calling thread (fixing `sqlite3.Cursor` and other thread-affine iterators), drain stdout and stderr concurrently to avoid pipe deadlocks, isolate `BrokenPipeError` handling to `stdin.write()` so upstream generator errors propagate, and normalize leading `./` identically for string and `(path, size)` entries.
- **CLI & packaging hygiene:** Skip `aws s3 ls --recursive --summarize` footer lines (`Total Objects:` / `Total Size:`), add a writable `/tmp` directory to the `scratch` `Dockerfile` for stdin spill, check every release script individually with `bash -n` in CI, pin `pack` checkout to `inputs.commit` in manual release dry runs, add `FuzzRulesJSON`, and reconcile `testdata/README.md` OpenNeuro ID (`ds000001`), `docs/cli.md`, `docs/testing.md`, and `AGENTS.md`.

## [0.1.0] - 2026-12-20

### Added

- Initial standalone Go library (`github.com/varveio/pathshape`) extracted from Varve's filename-pattern engine (`sample-frozen-15` / `sample-estimate-8`, `RulesFormat` 3).
- High-level replayable scan adapters (`FromPaths`, `FromSlice` with `Entry`, `FromSeq`, `FromFS`) alongside the low-level streaming/parallel pipeline (`Sampler` + `Sampler.Merge`, `Learn`, JSON-serializable `Rules`, `Rules.Recount`, `Rules.Count` / `CountLane` + `ScopeTally.Merge`, and `Rules.Summarize`).
- Standalone static CLI (`cmd/pathshape`) supporting local directory walks (refusing symlinks and never reading file contents), stdin/file listing parsers (`auto`, `paths`, `size-key`, `key-size`, `s3-ls`, `-0`), streaming stdin temp-file spill, `--prefix`, `--emit-rules`, `--rules`, parallel `--workers`, `--estimate`, and `--json`.
- Signed 6-platform release archives (`linux`/`darwin`/`windows` × `amd64`/`arm64`) with Apple Developer ID notarization, Windows Authenticode signing, `SHA256SUMS`, and GitHub Artifact Attestations.
- Verification suite: golden dataset tables, deterministic layout fixtures, exhaustive reference oracle, 5-path differential matrix, fuzz targets, 35-case cliff & peak-RSS sweep (`internal/cmd/pathshape-bench`), and automated documentation link/spelling checks.
