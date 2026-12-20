# Changelog

All notable changes to pathshape are documented in this file.

## [Unreleased]

## [0.1.0] - 2026-12-20

### Added

- Initial standalone Go library (`github.com/varveio/pathshape`) extracted from Varve's filename-pattern engine (`sample-frozen-15` / `sample-estimate-8`, `RulesFormat` 3).
- High-level replayable scan adapters (`FromPaths`, `FromSlice` with `Entry`, `FromSeq`, `FromFS`) alongside the low-level streaming/parallel pipeline (`Sampler` + `Sampler.Merge`, `Learn`, JSON-serializable `Rules`, `Rules.Recount`, `Rules.Count` / `CountLane` + `ScopeTally.Merge`, and `Rules.Summarize`).
- Standalone static CLI (`cmd/pathshape`) supporting local directory walks (refusing symlinks and never reading file contents), stdin/file listing parsers (`auto`, `paths`, `size-key`, `key-size`, `s3-ls`, `-0`), streaming stdin temp-file spill, `--prefix`, `--emit-rules`, `--rules`, parallel `--workers`, `--estimate`, and `--json`.
- Signed 6-platform release archives (`linux`/`darwin`/`windows` × `amd64`/`arm64`) with Apple Developer ID notarization, Windows Authenticode signing, `SHA256SUMS`, and GitHub Artifact Attestations.
- Verification suite: golden dataset tables, deterministic layout fixtures, exhaustive reference oracle, 5-path differential matrix, fuzz targets, 35-case cliff & peak-RSS sweep (`internal/cmd/pathshape-bench`), and automated documentation link/spelling checks.
