# Go library guide

Import `github.com/varveio/pathshape` to embed layout discovery, exact recounting, and table rendering in Go programs.

## High-level entry points

### `Compute` and `From*` adapters

`Compute` runs both passes over a replayable `Scan` (`func(add func(key string, size int64) error) error`):

- `FromPaths(paths []string)` — replays path names with unknown sizes (`UnknownLength`).
- `FromSlice(entries []Entry)` — replays `{Path, Size}` pairs.
- `FromSeq(seq func() iter.Seq2[string, int64])` — replays a Go iterator factory. Because `Compute` makes two passes, `seq` is invoked twice and must yield the same entries each time.
- `FromFS(fsys fs.FS)` — walks regular files in any `io/fs.FS` (including `os.DirFS` and `embed.FS`).

```go
summary, err := pathshape.Compute(ctx, pathshape.FromFS(os.DirFS("/data/runs")))
if err != nil {
	return err
}
```

For POSIX filesystems that report allocated disk blocks, device/inode hard-link identities, and directory entries, use `ComputeFilesystem` with a `FilesystemScan`.

## Streaming and parallel pipeline

For listings too large to keep in memory—or stored across parallel shards such as Parquet files or S3 key ranges—use the three-stage API directly:

### 1. Sample (`Sampler` and `Sampler.Merge`)

Each worker creates its own `Sampler` with `NewSampler(InferenceSampleK)` and feeds entries via `Sampler.Add(key, size)`. Combine disjoint shard samplers with `Sampler.Merge`:

```go
s1 := pathshape.NewSampler(pathshape.InferenceSampleK)
s2 := pathshape.NewSampler(pathshape.InferenceSampleK)
// feed shard 1 into s1 and shard 2 into s2 ...
s1.Merge(s2)
```

For disjoint shards with unique, consistently spelled keys, `Sampler.Merge` selects the same sample as a single sampler using the smallest shard limit.

### 2. Learn and serialize (`Learn` and `Rules`)

Call `Learn(ctx, sampler, prefix)` to freeze candidate rules from the merged sample. `Rules.Prefix()` returns the normalized scope prefix the rules were learned for, and `Rules` marshals and unmarshals cleanly with `encoding/json` (`RulesFormat` 3):

```go
rules, err := pathshape.Learn(ctx, s1, "")
if err != nil {
	return err
}
encoded, err := json.Marshal(rules)
```

See [Rules JSON format](rules-format.md) for validation guarantees on `json.Unmarshal`.

### 3. Recount (`Rules.Recount` or parallel `Rules.Count`)

- **Single-lane replay:** Call `rules.Recount(ctx, scan, totalCount)`. Pass `UnknownCount` (`-1`) if total file count is not known ahead of time.
- **Parallel replay:** Create one `Count` via `rules.Count(totalCount)`, allocate one `CountLane` (`count.Lane()`) and one `ScopeTally` per goroutine, feed each shard into its lane and tally (stripping `rules.Prefix()` for `ScopeTally.Add`), then fold lanes into `count` (`count.Fold(lane)`) and merge tallies (`tally.Merge(&other)`). Finally call `count.Summary(ctx, tally.Figures())`.

```go
count := rules.Count(pathshape.UnknownCount)
prefix := rules.Prefix()
// Per worker goroutine:
//   lane := count.Lane()
//   var tally pathshape.ScopeTally
//   for each (key, size):
//     lane.Add(key, size)
//     tally.Add(strings.TrimPrefix(key, prefix), size)
// After workers finish:
//   count.Fold(lane)
//   tally.Merge(&workerTally)
summary, err := count.Summary(ctx, tally.Figures())
```

Workers can merge disjoint tallies in any order. Counts and known byte totals remain exact for each frozen rule. The file-count bound can affect numeric gap counts, and the 4,096-folder route cap can change which rows appear in `Top` and what remains in `Outside`.

See [Exact recount and field evidence](architecture.md#exact-recount-and-field-evidence).

### Single-pass estimate (`Rules.Summarize`)

If you cannot replay the input, call `rules.Summarize(ctx, sampler)` with the unchanged sampler used to learn the rules. When `sampler.Complete()` is true, it recounts the retained entries exactly and leaves `Summary.Inference.Estimate` nil. Otherwise it estimates file shares and sets `Summary.Inference.Estimate`.

A sampler becomes incomplete when the total entry count exceeds its configured limit or an ineligible key exceeds 4 KiB.

## Selecting paths by owner (`Summary.Matcher`)

To enumerate the exact files owned by a pattern row, a displayed group, or `Outside`, call `summary.Matcher()`:

```go
matcher := summary.Matcher()
for _, entry := range entries {
	group := matcher.MatchGroup(entry.Path, entry.Size) // 1..matcher.Groups(), or 0 for Outside
	row := matcher.MatchRow(entry.Path, entry.Size)     // 0..len(summary.Top)-1, or -1 for Outside
	_, _ = group, row
}
```

Unlike evaluating an individual `Predicate.Matches` in isolation, `Matcher` reproduces the full ownership semantics of the summary—including claim priority, omitted rules (whose keys land in `Outside`), and repeated-folder fallback—and is safe for concurrent use.

## Rendering tables

`WriteTable(w, summary, label, observed, options)` renders the summary into a terminal-safe report (pass `""` for `observed` to omit the `"inventory of …"` header suffix):

- `TableOptions.Width` sets the target column width (`0` for unlimited).
- `TableOptions.Fields` expands `{#}` and `{*}` placeholders to observed ranges, missing-value indicators, and code sets.
- `TableOptions.All` disables folding of smaller rows.
- `TableOptions.FolderCommand` formats `Next:` drill-down commands for abstaining summaries.

See [example_test.go](../example_test.go) for runnable examples verified by `go test`.
