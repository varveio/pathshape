# pathshape documentation

pathshape summarizes large path listings into a small set of repeating layout patterns, with exact file counts and known byte totals in its default two-pass mode.

## Pages

- [Installation](install.md) — Homebrew, PyPI / `uvx`, release archives, and building from source with Go.
- [CLI reference](cli.md) — inputs, single-pass vs. two-pass modes, flags, output formats, and exit codes.
- [Go library guide](library.md) — `Compute`, `From*` adapters, `Sampler`, `Learn`, `Rules`, parallel `CountLane`, and `WriteTable`.
- [Python guide](python.md) — `summarize`, `summarize_dir`, streaming iterators, and bundled wheel behavior.
- [Architecture](architecture.md) — the 4-layer engine, algorithmic properties, sibling corroboration gates, memory costs, and known limits.
- [Prior art and related work](prior-art.md) — how pathshape relates to log template miners, string profilers, URL clusterers, data-lake catalogs, and `du`.
- [Summary JSON consumer guide](json.md) — reading `--json` output across exact recount and `--estimate` modes, shares, groups, outside counts, and abstention.
- [Rules JSON format](rules-format.md) — `RulesFormat` 4 schema, predicates, folder rules, and validation.
- [Benchmarks](benchmarks.md) — reproducible throughput and peak-RSS scorecard across structured listings and wide directory trees.
- [Testing and benchmarks](testing.md) — unit tests, exhaustive oracle, fuzzers, golden tables, and the cliff & RSS sweep.
- [Documentation style](style.md) — writing rules, American English, and automated checks.
