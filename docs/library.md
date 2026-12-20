# Go library guide

Import `github.com/varveio/pathshape` to embed layout discovery, exact recounting, and table rendering in Go programs.

## High-level entry points

### `Compute` and `From*` adapters

`Compute` runs both passes over a replayable `Scan` (`func(add func(key string, size int64) error) error`):

- `FromPaths(paths []string)` — replays path names with unknown sizes (`UnknownLength`).
- `FromSlice(entries []Example)` — replays `{Key, Size}` pairs.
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

`Sampler.Merge` is exact and order-independent: merging shards produces the same sample as feeding all entries into one sampler.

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

The resulting `Summary` matches single-lane `Compute` and `Rules.Recount` byte for byte regardless of shard boundaries.

### Single-pass estimate (`Rules.Summarize`)

If a second pass is unavailable, call `rules.Summarize(ctx, sampler)`. When all entries fit inside the sampler (`<= InferenceSampleK`), `Rules.Summarize` counts them exactly and leaves `Summary.Inference.Estimate` nil. When the scope is larger than the sample, it produces a `sample_estimate` summary with estimated file shares and sets `Summary.Inference.Estimate`.

## Rendering tables

`WriteTable(w, summary, label, source, options)` renders the summary into a terminal-safe report:

- `TableOptions.Width` sets the target column width (`0` for unlimited).
- `TableOptions.Fields` expands `{#}` and `{*}` placeholders to observed ranges, missing-value indicators, and code sets.
- `TableOptions.All` disables folding of smaller rows.
- `TableOptions.FolderCommand` formats `Next:` drill-down commands for abstaining summaries.

See [example_test.go](../example_test.go) for runnable examples verified by `go test`.
