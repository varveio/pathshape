# Changelog

All notable changes to pathshape are documented in this file.

## [Unreleased]

### Added

- **Ownership-aware path selection (`Summary.Matcher`, `--select N`, `--outside`):** Extract the exact paths owned by any displayed pattern group `1..N` or falling into `Outside`, matching claim priority, omitted rules, merged sidecar groups, and repeated-folder fallback (supports `-0` NUL-delimited output and `--rules` replay).

### Changed

- **Tokenizer, folder discovery & algorithm versions (`tokens.go`, `discover.go`, `folders.go`, `learn.go`):**
  - Recognize space-preceded parenthesized and bracketed decimal counters in filenames (`Report (1).pdf` … `Report (40).pdf`, `doc [1].txt`) while keeping attached brackets (`run(001)`) and directory titles (`Glass Orchard (2022)/`) literal.
  - Accept Unicode letter stems before ASCII decimal digits (`фото001.jpg`, `写真01.png`, `café1.pdf`) using an ASCII fast path.
  - Group single-digit folder counters with multi-digit siblings (`day1`–`day9` with `day10`–`day30` → `day{1..30}/...`; `chr1`–`chr9` with `chr10`–`chr22` → `chr{1..22}/...`) while keeping uncorroborated single-digit folders literal or category-eligible.
  - Walk folder discovery breadth-first with a fair per-node work share so one heterogeneous subtree cannot starve sibling subtrees, and surface `folder_sibling_limit` and `folder_work_limit` in `Summary.Inference.Reasons` (`capped: true`).
  - Bumped `AlgorithmVersion` to `sample-frozen-16` and `EstimateVersion` to `sample-estimate-9` (kept `RulesFormat` 3); previously serialized `sample-frozen-15` rules are rejected and must be re-learned.
- **Wide-tree parallel recount (`scanner.go`):** Replace the O(4,096) linear eviction scan in `laneState.admit` with a lazy O(log 4,096) max-heap, turning wide descending-folder multi-worker recounts from a slowdown into a speedup with identical output.
- **CLI ergonomics & safety (`cmd/pathshape`):** Write `-h`/`--help` to `stdout` with grouped `--flag` formatting and reordered examples; print `https://varve.io/pathshape` in `--version` and `Docs: https://varve.io/pathshape` in `--help`; fall back to `runtime/debug.ReadBuildInfo` when unstamped; strip UTF-8 BOMs and skip initial non-numeric TSV header rows in `--input=auto`; catch `SIGTERM` alongside `SIGINT` and unlink stdin spill files immediately on Unix; refuse `--emit-rules` overwriting `PATH` and trailing-slash symlinks (`linkdir/`) while allowing process-substitution pipes (`<(cmd)`); print a TTY stdin hint, cancel blocking stdin reads promptly on signal, skip unreadable subdirectories with capped warnings, show `--prefix` in table headers, and wire `Next:` folder hints.
- **CI & docs:** Build `Dockerfile` and smoke-test `--buffer 0` stdin spill in CI, expand incomplete-estimate table tests across all display flags, note saved-rules repeated-folder membership in `README.md`, and clean up residual storage-specific wording in library comments.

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
