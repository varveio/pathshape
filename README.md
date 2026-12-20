[![CI](https://github.com/varveio/pathshape/actions/workflows/ci.yml/badge.svg)](https://github.com/varveio/pathshape/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/varveio/pathshape.svg)](https://pkg.go.dev/github.com/varveio/pathshape)

# Pathshape

**Summarize large path listings into a few layout patterns, with exact file counts and bytes.**

Give Pathshape a directory tree, a newline-delimited list of paths, or an object-store listing. It learns the repeating naming layouts from a bounded sample, freezes them as explicit rules, and recounts every path against those rules. Every file is counted in at most one row, and anything outside the selected patterns is accounted for explicitly.

> **Want offline `du`, cost estimates, tags, and a persistent record?** Pathshape is the filename-pattern engine behind [**Varve**](https://github.com/varveio/varve)—offline `du`, monthly bucket prefix costs, descriptions and inheritable tag rollups, and a browser UI over saved inventories.

## Example

Summarize a 6,659-file, 49.3 TiB genomic archive listing (`testdata/inputs/1000G_2504_high_coverage.tsv.gz`):

```console
$ gzip -dc testdata/inputs/1000G_2504_high_coverage.tsv.gz | pathshape --width 80
stdin  6,659 files · 49.3 TiB · inventory of 2026-12-20 13:56 UTC
  9 patterns hold 6,624 files (99%) · 49.2 TiB (>99%) · from 6,659 sampled names
      FILES        SIZE  PATTERN
      5,008    37.6 TiB  per suffix: data/…/{HG,NA}{#}.final{.cram,.cram.crai}
                .cram 2,504 files · 37.6 TiB | .cram.crai 2,504 files · 3.2 GiB
                         e.g. data/ERR3239276/NA06985.final.cram
      1,396    10.1 TiB  per suffix: additional_698_related/…/{HG,NA}{#}.final{…
                .cram 698 files · 10.1 TiB | .cram.crai 698 files · 916.5 MiB
         44     1.5 TiB  per suffix: working/…/20201028_CCDG_14151_B01_GRM_WGS_…
                .gz 22 files · 1.5 TiB | .gz.tbi 22 files · 2.9 MiB
  + 6 smaller patterns · 176 files · 76.1 GiB · --all shows them
  Outside all 9 patterns: 35 files · 80.3 GiB
  {#} a number · {*} a name · --fields shows ranges and counts
```

When a directory has no dominant repeating layout, Pathshape abstains instead of inventing loose wildcards and shows the largest folders to explore next.

## Design guarantees

- **Discovery is sampled. Recount is exact.** Pass 1 samples up to 65,536 eligible names (`InferenceSampleK`), combining deterministic priority sampling with the largest files, to learn a small set of frozen `Rules`. Pass 2 counts every file against those rules in deterministic `claimOrder` so each file belongs to at most one row.
- **Bounded memory.** Sampling, discovery, field-range bitmaps, and example retention all have hard upper bounds independent of total input size.
- **Deterministic and parallelizable.** `Sampler.Merge`, `CountLane` + `Count.Fold`, and `ScopeTally.Merge` produce the exact same `Summary` regardless of how input is sharded across workers.
- **Read-only and safe on untrusted names.** The CLI never reads file contents and never follows symbolic links. Terminal output escapes control characters and edge whitespace.
- **Minimal dependencies.** The CLI uses the Go standard library plus this module; the library depends only on `golang.org/x/text` for Unicode terminal display widths.

## Install

Requires Go 1.26.3 or newer. Pathshape is pre-1.0; flags, JSON fields, and Go APIs may change between minor releases.

Install the CLI:

```bash
CGO_ENABLED=0 go install github.com/varveio/pathshape/cmd/pathshape@latest
```

Add the Go library to a module:

```bash
go get github.com/varveio/pathshape
```

## CLI quickstart

```bash
# Summarize a local directory (does not follow symlinks or read file contents)
pathshape /path/to/data

# Pipe from find (null-delimited for arbitrary filenames)
find /path/to/data -type f -print0 | pathshape -0

# Pipe from AWS CLI (auto-detects aws s3 ls --recursive output)
aws s3 ls s3://1000genomes/1000G_2504_high_coverage/ --no-sign-request --recursive | pathshape

# Save learned rules once, then recount streams in a single pass across 4 workers
pathshape --emit-rules rules.json listing.tsv
pathshape --rules rules.json --workers 4 < listing.tsv

# Single-pass sample estimate (no stdin buffering or temp spill)
aws s3 ls s3://my-bucket/ --recursive | pathshape --estimate

# Machine-readable JSON output
pathshape --json /path/to/data
```

See [CLI reference](docs/cli.md) for input formats, stdin buffering, flags, and exit codes.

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
	_ = pathshape.WriteTable(os.Stdout, summary, "runs", "example", pathshape.TableOptions{
		Width:  80,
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

## Documentation

- [Documentation index](docs/README.md)
- [CLI reference](docs/cli.md) — input formats, stdin spill vs. single-pass modes, flags, exit codes
- [Go library guide](docs/library.md) — `Compute`, `From*` adapters, `Sampler`, `Learn`, `Rules`, parallel `CountLane`
- [Architecture](docs/architecture.md) — the 4-layer engine, sibling corroboration gates, bounded memory, and limits
- [Rules JSON format](docs/rules-format.md) — `RulesFormat` 3 schema and validation rules
- [Testing and benchmarks](docs/testing.md) — unit tests, exhaustive oracle, fuzzers, cliff & RSS sweep

## License

Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
