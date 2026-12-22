# Testing and benchmarks

pathshape ships with unit tests, golden table tests, an independent reference oracle, fuzz targets, a differential matrix, and a 35-case cliff and memory sweep.

## Standard checks

```bash
make check    # gofmt -l, go vet ./..., go test ./...
make race     # go test -race ./...
```

`go test ./...` runs:

- Root package unit tests, `Example*` doc tests, and `From*` adapter tests ([example_test.go](../example_test.go)).
- **Golden tables (`TestPinnedTables`):** Replays real public dataset listings in `testdata/inputs/` and compares rendered terminal tables against `testdata/tables/`.
- **Layout fixtures (`TestLayoutFixtures`):** Replays deterministic synthetic layouts in `testdata/layouts/`, cross-checking every count against an independent rule replay ([golden_test.go](../golden_test.go)).
- **Exhaustive oracle ([differential_test.go](../differential_test.go)):** Compares the production tokenizer, matcher, and rule builder against a simpler reference implementation.
- **Differential matrix (`TestDifferentialMatrix` in [helpers_test.go](../helpers_test.go)):** Verifies exact parity across five execution paths (`Compute` on root-scoped cases using the default sample limit, `Learn` -> `Recount`, JSON-serialized `Rules` -> `Recount`, parallel `CountLane` + `ScopeTally.Merge`, and JSON/table round-trip).
- **CLI tests (`./cmd/pathshape`):** Verifies directory walking, `s3-ls` parsing, `-0` null-delimited input, stdin spill to temp file, `--emit-rules` + `--rules --workers 4` replay parity, `--estimate`, `--version`, and exit codes.
- **Layout quality (`./internal/quality`):** Scores 36 labeled listings with B-cubed F1 against recorded floors in `internal/quality/testdata/scores.tsv` (skipped under `-short`).
- **Documentation tests (`./docs`):** Checks every relative Markdown link and heading anchor, and enforces American English spelling across all documentation and source files.

## Updating golden tables

When an intentional algorithm or formatting change updates rendered tables:

```bash
PATHSHAPE_UPDATE_TABLES=1 go test -count=1 -run 'TestPinnedTables|TestLayoutFixtures' .
git diff testdata/
```

Review every changed line in `testdata/` before committing.

To regenerate synthetic layout listings (rarely needed; listings are committed for determinism):

```bash
PATHSHAPE_GENERATE_LAYOUTS=1 go test -count=1 -run TestGenerateLayoutFixtures .
```

## Layout quality

The checks above prove that counts are right and show when output moves. `internal/quality` measures whether the reported rows group files the way a person would (row membership, not template specificity). It holds 36 generated listings, mostly not scientific, whose files are labeled by kind: data lakes, logs, training runs, backups, package caches, media and personal folders, some of which should have no pattern at all.

```bash
make quality
```

Each listing gets a B-cubed F1. *Precision* falls when a row joins unlike files, and *recall* falls when like files are split over rows or left out. An abstaining summary has no rows, so it scores 1 on unrelated files. *Thinned* is the worse score of two draws of nine files in ten.

File and byte coverage are printed beside the scores because they do not measure quality: one row that takes everything covers 100%.

`TestQuality` fails when a score falls more than `0.005` below the one in `internal/quality/testdata/scores.tsv`. After an improvement, record the new scores and review the difference:

```bash
PATHSHAPE_UPDATE_QUALITY=1 make quality
```

Change a label only where it is wrong, never because discovery misses it.

## Fuzzing

Fuzz targets cover key scanning, JSON rule decoding (`FuzzRulesJSON`), field range bitmaps, folder clustering, and differential parity. Run one target at a time with Go's native fuzzer:

```bash
go test -fuzz='^FuzzRulesJSON$' -fuzztime=30s .
```

List all available fuzz targets with `go test -list '^Fuzz' .`.

## Benchmarks and cliff sweep

Run standard microbenchmarks for learning and recounting:

```bash
go test -bench=BenchmarkLearnAndRecount -benchmem -run=^$ .
```

Run the 35-case cliff, starvation, metamorphic, and peak-RSS sweep (compiled under `-tags pathshapebench`):

```bash
make sweep
```

The sweep builds `internal/cmd/pathshape-bench`, exercises worst-case fan-out, deep trees, adversarial IDs, and memory bounds, and prints a Markdown report verifying every case passes with bounded work and memory.
