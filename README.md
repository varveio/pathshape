[![CI](https://github.com/varveio/pathshape/actions/workflows/ci.yml/badge.svg)](https://github.com/varveio/pathshape/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/varveio/pathshape.svg)](https://pkg.go.dev/github.com/varveio/pathshape)

# pathshape

**Summarize large path listings into a few layout patterns, with exact file counts and known byte totals.**

Give pathshape a directory tree, a newline-delimited list of paths, or an object-store listing. It learns the repeating naming layouts from a bounded sample, freezes them as explicit rules, and recounts every path against those rules. Every file is counted in at most one row, and anything outside the selected patterns is accounted for explicitly.

> **Summarizing big cloud buckets directly?** `pathshape` is the pattern engine behind [**Varve**](https://varve.io) ([GitHub](https://github.com/varveio/varve)), which adds parallel S3/GCS/Azure listing, offline Parquet inventories, monthly prefix cost estimates, and a persistent record of descriptions and owner tags.

## Example

Summarize a 6,659-file, 49.3 TiB genomic archive listing (`testdata/inputs/1000G_2504_high_coverage.tsv.gz`):

```console
$ gzip -dc testdata/inputs/1000G_2504_high_coverage.tsv.gz | pathshape
stdin  6,659 files · 49.3 TiB
  9 patterns hold 6,624 files (99%) · 49.2 TiB (>99%) · from 6,659 sampled names
      FILES        SIZE  PATTERN
      5,008    37.6 TiB  per suffix: data/ERR{3239276..3243163 · >256 values}/{HG,NA}{00096..21144 · >256 values}.final{.cram,.cram.crai}
                .cram 2,504 files · 37.6 TiB | .cram.crai 2,504 files · 3.2 GiB
                         e.g. data/ERR3239276/NA06985.final.cram
      1,396    10.1 TiB  per suffix: additional_698_related/data/ERR{3988761..3989458}/{HG,NA}{00405..20358 · >256 values}.final{.cram,.cram.crai}
                .cram 698 files · 10.1 TiB | .cram.crai 698 files · 916.5 MiB
         44     1.5 TiB  per suffix: working/20201028_3202_raw_GT_with_annot/20201028_CCDG_14151_B01_GRM_WGS_2020-08-05_chr{1..22}.recalibrated_variants.vcf{.gz,.gz.tbi}
                .gz 22 files · 1.5 TiB | .gz.tbi 22 files · 2.9 MiB
  + 6 smaller patterns · 176 files · 76.1 GiB · --all shows them
  Outside all 9 patterns: 35 files · 80.3 GiB
```

When a directory has no dominant repeating layout, pathshape abstains instead of inventing loose wildcards and surfaces folders to explore next.

## Design guarantees

- **Discovery is sampled. Default recount is exact.** Pass 1 samples up to 65,536 eligible names (`InferenceSampleK`), reserving up to 32 slots for the largest files, to learn frozen `Rules`. Pass 2 counts every entry against those rules so each entry belongs to at most one selected row. (`--estimate` skips Pass 2, recounting complete samples exactly and estimating shares otherwise.)
- **Bounded discovery and field state.** Sampling, rule learning, per-row field bitmaps, and example retention have hard upper bounds independent of total input size. See [Architecture](docs/architecture.md#complexity-and-memory-bounds) for scope-folder and worker scaling.
- **Mergeable and parallelizable.** For disjoint shards of unique keys, `Sampler.Merge`, `CountLane` + `Count.Fold`, and `ScopeTally.Merge` combine in any order with exact per-rule file counts and known byte totals. See [Parallel recount](docs/architecture.md#exact-recount-and-field-evidence) for route-cap details.
- **Read-only and safe on untrusted names.** Directory scans read regular-file names and sizes, skip symbolic links, and never read file contents. Terminal output escapes control characters and component-edge ASCII spaces.
- **Minimal dependencies.** The CLI uses the Go standard library plus this module; the library depends only on `golang.org/x/text` for Unicode terminal display widths.

## Install

pathshape is pre-1.0; flags, JSON fields, and Go APIs may change between minor releases.

### Prebuilt binaries (macOS, Linux, Windows)

Install with Homebrew:

```bash
brew install varveio/tap/pathshape
```

Or download a signed archive and `SHA256SUMS` from [GitHub Releases](https://github.com/varveio/pathshape/releases) (static single binary for Linux, macOS, and Windows on `amd64` and `arm64`, with Apple notarization, Windows Authenticode signatures, and GitHub Artifact Attestations).

### Python (CLI + library)

Prebuilt wheels bundle the signed `pathshape` binary for Linux (`manylinux`/`musllinux`), macOS, and Windows with zero third-party Python dependencies (Python 3.9+):

```bash
pip install pathshape
```

### From source / Go library

Requires Go 1.26.3 or newer:

```bash
# Install the CLI
CGO_ENABLED=0 go install github.com/varveio/pathshape/cmd/pathshape@latest

# Add the Go library to a module
go get github.com/varveio/pathshape
```

## CLI quickstart

```bash
# Summarize a local directory (skips symbolic links and never reads file contents)
pathshape /path/to/data

# Pipe from find (null-delimited for arbitrary filenames)
find /path/to/data -type f -print0 | pathshape -0

# Pipe from AWS CLI (auto-detects aws s3 ls --recursive output)
aws s3 ls s3://1000genomes/1000G_2504_high_coverage/ --no-sign-request --recursive | pathshape

# Save learned rules once, then recount streams in a single pass (workers capped at 2×GOMAXPROCS)
pathshape --emit-rules rules.json listing.tsv
pathshape --rules rules.json --workers 4 < listing.tsv

# Extract exact paths behind a pattern group or in Outside (pipeline-safe with -0)
pathshape --rules rules.json --select 1 listing.tsv
pathshape --rules rules.json --outside listing.tsv

# Single-pass sample estimate (no stdin buffering or temp spill)
aws s3 ls s3://my-bucket/ --recursive | pathshape --estimate

# Inspect why patterns were selected, capped, or abstained
pathshape --explain /path/to/data

# Machine-readable JSON output
pathshape --json /path/to/data
```

Saved repeated-folder rules use open sibling matching (with explicit exclusions for colliding non-members seen during learning), so new sibling folders with the same internal structure join the pattern automatically on later `--rules` replays. See [CLI reference](docs/cli.md) for input formats, the [Summary JSON example](docs/cli.md#summary-json-example), flags, and exit codes, and [Rules JSON format](docs/rules-format.md) for saved-rules compatibility.

## Go library quickstart

### Simple two-pass summary

```go
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/varveio/pathshape"
)

func main() {
	paths := []string{
		"runs/2026-01-01/part-0001.parquet",
		"runs/2026-01-01/part-0002.parquet",
		"runs/2026-01-02/part-0001.parquet",
		"runs/2026-01-02/part-0002.parquet",
		"README.md",
	}

	summary, err := pathshape.Compute(context.Background(), pathshape.FromPaths(paths))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	_ = pathshape.WriteTable(os.Stdout, summary, "runs", "", pathshape.TableOptions{
		Fields: true,
	})
}
```

### Streaming and parallel recount

For large or sharded inventories, separate sampling, rule learning, and parallel counting:

1. Feed each shard into its own [`Sampler`](https://pkg.go.dev/github.com/varveio/pathshape#Sampler), then combine them with `Sampler.Merge`.
2. Call [`Learn`](https://pkg.go.dev/github.com/varveio/pathshape#Learn) to produce frozen [`Rules`](https://pkg.go.dev/github.com/varveio/pathshape#Rules) (which marshal cleanly to JSON).
3. Create a [`Count`](https://pkg.go.dev/github.com/varveio/pathshape#Rules.Count), spawn one [`CountLane`](https://pkg.go.dev/github.com/varveio/pathshape#Count.Lane) and [`ScopeTally`](https://pkg.go.dev/github.com/varveio/pathshape#ScopeTally) per worker goroutine, fold them with `Count.Fold` and `ScopeTally.Merge`, and finish with `Count.Summary`.

See [Go library guide](docs/library.md) and the runnable examples in [example_test.go](example_test.go).

## Python quickstart

```python
import pathshape

entries = [
    ("runs/2026-01-01/part-0001.parquet", 4096),
    ("runs/2026-01-01/part-0002.parquet", 4096),
    ("runs/2026-01-02/part-0001.parquet", 4096),
    ("runs/2026-01-02/part-0002.parquet", 4096),
    ("README.md", 512),
]

summary = pathshape.summarize(entries)
print(summary["top"][0]["template"], summary["outside"]["measure"])
```

`summarize()` accepts any iterable of paths or `(path, size)` tuples (including streaming iterators such as a `boto3` S3 paginator or `sqlite3.Cursor`). See [Python guide](docs/python.md) for `summarize_dir()`, `estimate=True`, and saved-rules replay.

## Related work

`du` shows how much space each directory uses. pathshape finds naming patterns and repeated folder layouts, then counts the files and known bytes each pattern covers.

The approach draws on log template mining, string profiling, and sequence detection. See [Prior art and related work](docs/prior-art.md) for comparisons and [Architecture](docs/architecture.md#algorithmic-properties) for the algorithm and its limits.

## Documentation

- [Documentation index](docs/README.md)
- [CLI reference](docs/cli.md) — input formats, stdin spill vs. single-pass modes, flags, exit codes
- [Go library guide](docs/library.md) — `Compute`, `From*` adapters, `Sampler`, `Learn`, `Rules`, parallel `CountLane`, `WriteExplain`
- [Python guide](docs/python.md) — `summarize`, `summarize_dir`, streaming iterators, and CLI invocation from Python
- [Architecture](docs/architecture.md) — the 4-layer engine, algorithmic properties, sibling corroboration gates, memory costs, and limits
- [Prior art and related work](docs/prior-art.md) — comparison with log parsers, string profilers, URL clusterers, and data-lake catalogs
- [Rules JSON format](docs/rules-format.md) — `RulesFormat` 4 schema and validation rules
- [Benchmarks](docs/benchmarks.md) — reproducible throughput and peak-RSS scorecard
- [Testing and benchmarks](docs/testing.md) — unit tests, exhaustive oracle, fuzzers, cliff & RSS sweep

## Part of Varve

`pathshape` infers layout shapes from any path listing and runs standalone as a Go library or CLI. [**Varve**](https://varve.io) ([GitHub](https://github.com/varveio/varve)) pairs it with fast parallel cloud-bucket listing, prefix cost estimates, and a persistent record of what each path is for across re-listings.

## License

Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
