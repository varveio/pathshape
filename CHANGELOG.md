# Changelog

All notable changes to pathshape are documented in this file.

## [Unreleased]

### Changed

- **CLI ergonomics & identity (`cmd/pathshape`):** Print `https://varve.io/pathshape` in `--version` and `Docs: https://varve.io/pathshape` in `--help`; fall back to `runtime/debug.ReadBuildInfo` when linker stamps are absent (e.g., `go install`); print a brief stderr hint when invoked with no arguments on a terminal; cancel blocking stdin reads promptly on `SIGINT` while cleaning up spill files; skip unreadable subdirectories with a capped stderr warning instead of aborting local directory walks.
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
