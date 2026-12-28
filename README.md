# pathshape

**Summarize large path listings into a few layout patterns, with exact file counts and bytes.**

[Install](#install) · [CLI](#cli-quickstart) · [Go](#go-library) · [Python](#python) · [Docs](docs/README.md) · [Varve](https://github.com/varveio/varve)

[![CI](https://github.com/varveio/pathshape/actions/workflows/ci.yml/badge.svg)](https://github.com/varveio/pathshape/actions/workflows/ci.yml)
[![PyPI](https://img.shields.io/pypi/v/pathshape?color=143c44)](https://pypi.org/project/pathshape/)
[![Go Reference](https://pkg.go.dev/badge/github.com/varveio/pathshape.svg)](https://pkg.go.dev/github.com/varveio/pathshape)
[![Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-143c44)](LICENSE)

![pathshape --width 134 testdata/inputs/data.tsv.gz showing 3 patterns covering 8,077 of 8,084 entries and all 63.3 TiB with amber cross-segment links and cyan variable fields and companion suffixes](docs/images/pathshape-hero.png)

*Three patterns cover 8,077 of 8,084 entries and all 63.3 TiB in `testdata/inputs/data.tsv.gz`. Amber links matching folder and filename IDs (`{A=…}` / `{=A}`); cyan marks varying fields and paired companion suffixes (`{.cram,.cram.crai}`).*

`du` shows how much space each directory uses. `pathshape` finds the repeating filename patterns and folder layouts across a directory tree or object listing, then recounts every entry for exact file counts and byte totals — without reading file contents.

`pathshape` is the pattern engine behind [**Varve**](https://varve.io) ([GitHub](https://github.com/varveio/varve)), which adds parallel S3/GCS/Azure bucket listing, monthly prefix cost estimates, and a persistent record of descriptions and owner tags.

## Install

**Homebrew (macOS and Linux)**

```bash
brew install varveio/tap/pathshape
```

**Python + CLI (Linux, macOS, Windows — bundles the static binary, zero dependencies)**

```bash
pip install pathshape
```

Or run without installing via `uvx pathshape /path/to/data`. See [Installation](docs/install.md) for [GitHub Releases](https://github.com/varveio/pathshape/releases) archives, verification, and building from source (`go install`). `pathshape` is pre-1.0; flags, JSON fields, and Go APIs may change between minor releases.

## CLI quickstart

```bash
# Summarize a local directory (skips symbolic links, never reads file contents)
pathshape /path/to/data

# Read plain or gzip-compressed listings directly (from a repo checkout)
pathshape testdata/inputs/data.tsv.gz --fields

# Pipe from find (NUL-delimited for arbitrary filenames)
find /path/to/data -type f -print0 | pathshape -0

# Keep sizes too (GNU find)
find /path/to/data -type f -printf '%s\t%P\0' | pathshape -0 --input size-key

# Pipe from AWS CLI (auto-detects aws s3 ls --recursive output)
aws s3 ls s3://1000genomes/1000G_2504_high_coverage/ --no-sign-request --recursive | pathshape
```

### Rules, parallel replay, and selection

```bash
# Learn rules once, then recount streams in one pass across workers
pathshape --emit-rules rules.json listing.tsv
pathshape --rules rules.json --workers 4 < listing.tsv

# Print exact paths owned by pattern group 1 or falling in Outside
pathshape --rules rules.json --select 1 listing.tsv
pathshape --rules rules.json --outside listing.tsv
```

Saved rules also match new sibling folders with the same internal structure. If a new file fits both a repeated-folder and a file-name pattern, the report leaves repeated folders out and says so on stderr; learn the rules again to get them back. See [CLI reference](docs/cli.md) for `--estimate`, `--explain`, `--json`, input formats, and exit codes, and [Rules JSON format](docs/rules-format.md) for the schema.

## Go library

```bash
go get github.com/varveio/pathshape
```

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

For sharded or streaming inputs, `Sampler.Merge`, `Learn`, and concurrent `CountLane` workers recount across goroutines without holding the listing in memory. See [Go library guide](docs/library.md) and [example_test.go](example_test.go).

## Python

`pip install pathshape` installs both the `pathshape` CLI and a zero-dependency Python wrapper (Python 3.9+) that returns the `Summary` JSON as a standard dictionary:

```python
import pathshape

entries = [
    (f"warehouse/dt=2026-01-{day:02d}/part-{i:04d}.parquet", 64 * 1024 * 1024)
    for day in range(1, 11)
    for i in range(100)
] + [("warehouse/_SUCCESS", 0)]

summary = pathshape.summarize(entries)
for group in summary["top"]:
    print(f"{group['measure']['file_count']:>6,}  {group['template']}")
#  1,000  warehouse/dt={1}/part-{2}.parquet  (JSON templates use numbered slots)
```

`pathshape.summarize_dir("/path/to/data")` summarizes a local directory directly.

## Design guarantees

- **Sampled discovery, exact recount.** Pass 1 samples up to 65,536 names (reserving 32 slots for the largest files) to learn frozen `Rules`. Pass 2 counts every entry against those rules so each file counts once (`--estimate` skips Pass 2).
- **Honest abstention.** When a tree has no dominant repeating structure, `pathshape` abstains instead of inventing loose wildcards, and shows the few patterns it did find above the folders to inspect next.
- **Bounded memory, parallel recount.** Sampling, rule learning, and field evidence have fixed upper bounds independent of input size, and disjoint shards merge in any order ([memory bounds](docs/architecture.md#complexity-and-memory-bounds)).
- **Read-only and terminal-safe.** Directory walks skip symbolic links and never read file contents; terminal output escapes control characters.
- **Minimal dependencies.** The Go library depends only on `golang.org/x/text` for Unicode terminal widths; the CLI adds no external dependencies.

## Documentation

- [Documentation index](docs/README.md)
- [Installation](docs/install.md) — Homebrew, PyPI / `uvx`, release archives, and Go source installs
- [CLI reference](docs/cli.md) — input formats, stdin spill vs. single-pass modes, flags, exit codes
- [Go library guide](docs/library.md) — `Compute`, `From*` adapters, `Sampler`, `Learn`, `Rules`, parallel `CountLane`, `WriteExplain`
- [Python guide](docs/python.md) — `summarize`, `summarize_dir`, streaming iterators, and CLI invocation from Python
- [Architecture](docs/architecture.md) — the 4-layer engine, sibling corroboration gates, memory costs, and limits
- [Prior art and related work](docs/prior-art.md) — comparison with log parsers, string profilers, URL clusterers, and data-lake catalogs
- [Rules JSON format](docs/rules-format.md) — `RulesFormat` 4 schema and validation rules
- [Benchmarks](docs/benchmarks.md) — reproducible throughput and peak-RSS scorecard
- [Testing](docs/testing.md) — unit tests, exhaustive oracle, fuzzers, cliff & RSS sweep

## Part of Varve

Need to list large S3, GCS, or Azure buckets directly, save offline Parquet inventories, or browse costs and tags in a UI? Try [**Varve**](https://varve.io) ([GitHub](https://github.com/varveio/varve)) — `varve summary` runs `pathshape` directly against cloud buckets and local disks.

## License

Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
