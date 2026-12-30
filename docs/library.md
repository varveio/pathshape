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

### `FilesystemScan` and hard-link accounting

`ComputeFilesystem(ctx, scan)` summarizes a POSIX filesystem using allocated disk space (`allocated`) alongside logical file lengths (`length`). The `FilesystemScan` callback is invoked twice (with `recount == false` for sampling and `recount == true` for recounting) and returns `ScopeFigures` for the scope:

- **Additive vs. deduplicated totals:** Standard `Compute` / `Scan` listings are strictly additive (`sum(top[].Measure.Count) + Outside.Measure.Count == Total.Count`). A custom `FilesystemScan` adapter may deduplicate hard-linked regular files by `(device, inode)` in its returned `ScopeFigures` (`Total`, `Direct`, `Children`) while emitting each directory link path to `emit(key, allocated, length)` for pattern matching.
- **When an inode spans rows (`Summary.SharedIdentities`):** If hard links to the same inode fall into different pattern rows (or into both a row and `Outside`), the sum of row counts plus `Outside.Measure.Count` can exceed the deduplicated `Total.Count`. `pathshape` detects this during publication and sets `Summary.SharedIdentities = true` (`"shared_file_identities": true` in JSON).
- **Non-file blocks (`ScopeFigures.Others`):** Directory and symlink block allocations belong in `ScopeFigures.Others` (and `ScopeFolder.NonFiles`), so byte-coverage abstention checks compare matched file bytes against file bytes rather than directory metadata overhead.

For reading the marshaled `Summary` JSON produced by `Compute`, `ComputeFilesystem`, `Recount`, or `Summarize`, see the [Summary JSON consumer guide](json.md).

## Streaming and parallel pipeline

For listings too large to keep in memory—or stored across parallel shards such as Parquet files or S3 key ranges—use the three-stage API directly:

### 1. Sample (`Sampler` and `Sampler.Merge`)

Each worker creates its own `Sampler` with `NewSampler(InferenceSampleK)` and feeds entries via `Sampler.Add(key, size)`. Combine disjoint shard samplers with `Sampler.Merge`:

```go
s1 := pathshape.NewSampler(pathshape.InferenceSampleK)
s2 := pathshape.NewSampler(pathshape.InferenceSampleK)
// feed shard 1 into s1 and shard 2 into s2 ...
if err := s1.Merge(s2); err != nil {
	return err
}
```

For disjoint shards with unique, consistently spelled keys, `Sampler.Merge` selects the same sample as a single sampler using the smallest shard limit.

### 2. Learn and serialize (`Learn` and `Rules`)

Call `Learn(ctx, sampler, prefix)` to freeze candidate rules from the merged sample. Pass `""` for the root scope, or a normalized prefix already ending in `/` (the library does not add a trailing `/` or strip `./`, and callers must supply keys matching that scope). `Rules.Prefix()` returns the scope prefix the rules were learned for, and `Rules` marshals and unmarshals cleanly with `encoding/json` (`RulesFormat` 4):

```go
rules, err := pathshape.Learn(ctx, s1, "")
if err != nil {
	return err
}
encoded, err := json.Marshal(rules)
if err != nil {
	return err
}
```

See [Rules JSON format](rules-format.md) for validation guarantees on `json.Unmarshal`.

### 3. Recount (`Rules.Recount` or parallel `Rules.Count`)

- **Single-lane replay:** Call `rules.Recount(ctx, scan, totalCount)`. Pass `UnknownCount` (`-1`) if total file count is not known ahead of time.
- **Parallel replay:** Create one `Count` via `rules.Count(totalCount)`, allocate one `CountLane` (`count.Lane()`) and one `ScopeTally` per worker goroutine, feed each shard into its lane and tally (stripping `rules.Prefix()` for `ScopeTally.Add`), then fold lanes into `count` (`count.Fold(lane)`) and merge tallies (`tally.Merge(&workerTally)`). Check errors returned by `CountLane.Add`, `ScopeTally.Add`, `Count.Fold`, and `ScopeTally.Merge`. Finally call `count.Summary(ctx, tally.Figures())` (which returns an error if entries were counted without matching scope figures).

```go
// Pseudocode outline; see ExampleCount in example_test.go for a runnable version.
count := rules.Count(pathshape.UnknownCount)
prefix := rules.Prefix()
var tally pathshape.ScopeTally
// Per worker goroutine (check returned errors on Add):
//   lane := count.Lane()
//   var workerTally pathshape.ScopeTally
//   for each (key, size):
//     _ = lane.Add(key, size)
//     _ = workerTally.Add(strings.TrimPrefix(key, prefix), size)
// After workers finish:
//   if err := count.Fold(lane); err != nil { return err }
//   if err := tally.Merge(&workerTally); err != nil { return err }
summary, err := count.Summary(ctx, tally.Figures())
```

Workers can merge disjoint tallies in any order. Counts and known byte totals remain exact for each frozen rule. The file-count bound can affect numeric gap counts, and the 4,096-folder route cap can change which rows appear in `Top` and what remains in `Outside`.

See [Exact recount and field evidence](architecture.md#exact-recount-and-field-evidence).

### Single-pass estimate (`Rules.Summarize`)

If you cannot replay the input, call `rules.Summarize(ctx, sampler)` with the unchanged sampler used to learn the rules. When `sampler.Complete()` is true, it recounts the retained entries exactly and leaves `Summary.Inference.Estimate` nil. Otherwise it computes stratified estimates of file shares (and byte shares when all sizes are known and eligible files hold bytes) and sets `Summary.Inference.Estimate`.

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

## Rendering tables and explanations

`WriteTable(w, summary, label, observed, options)` renders the summary into a terminal-safe report (pass `""` for `observed` to omit the `"inventory of …"` header suffix):

- `TableOptions.Width` sets the target column width (`0` for unlimited). A pattern wider than the column goes on in further lines and is never cut; one that would take more than two lines has its long fields written `{#}`, `{date}`, or `{*}`, unless another pattern would then print the same. A `Next:` command that does not fit has a line of its own, whole.
- `TableOptions.Color` enables restrained ANSI styling for terminal output (cyan variable placeholders, amber cross-segment back-references, dimmed headers and notes); width fitting and control-character escaping always run on plain text before styling.
- `TableOptions.Values` adds, beneath each printed layout, a line for each field: how many values, their range and its gaps, and the commonest.
- `TableOptions.Names` holds the names of the options that hints mention, as the calling program spells them: `OptionNames{Values: "--values", Full: "--full"}` by default. A hint for an option that is on is not printed.
- `TableOptions.UnknownSize` stands for a size that is not known (`"unknown"` by default).
- `TableOptions.Full` disables folding of smaller rows and displays up to 8 outside examples and up to 5 descriptor files in the patterns view.
- `TableOptions.ShowOutside` prints up to `ShowOutside` representative filenames from `Summary.Outside.Sample` (up to 32 retained) even when `Full` is false, and overrides `Full`'s default outside example limit when both are set.
- `TableOptions.NoHeader` leaves out the lines of column heads (`FILES  SIZE  PATTERN`).
- `TableOptions.NextCommand` makes the command of the `Next:` line from `Summary.NextPrefix`, a path in the scope with a slash at its end. Without it, or where no folder has patterns that the report does not show, there is no such line.
- `TableOptions.FolderSizes` is the command to suggest where the scope has more folders than the answer lists. Without it, the report says only that there are more. Neither command is ever cut to the width.
- `TableOptions.Replayed` labels the header sample count as `rules learned from N sampled names` when replaying saved rules.

Rows are listed largest first: by bytes where any size is known, by files otherwise. Notation that a report uses (`{hex}`, `{name · N values}`, `{N paths}`, `{A=…}`, `per suffix:`) is explained in one `Key:` line below the table.

### Rebuilding a stored summary

A program that keeps an answer in a form of its own and rebuilds the `Summary` to print it must carry `Version`, and passes it to `RestoreSummary(version, summary)`, which refuses an empty one. `WriteTable`, `WriteExplain`, and the JSON encoding give gaps and combinations only where `Summary.Version` is this release's: the figures of another version may mean something else, and those of an unknown one could. Elsewhere they say that both are left out (a line under the table, `claims_omitted` in JSON, `Summary.ClaimsOmitted()` in Go).

Besides the totals and rows, carry `NextPrefix`, `Outside.Skipped`, `Row.Combinations`, `Row.PossibleCombinations`, and each field's statistics as they were, `DistinctNumbers` and `MissingExamples` included.

`Row.Template` and `Row.Display()` escape the names' own text. See [Escaped names](json.md#escaped-names) for the scheme and how to read the fields out of a template.

`WriteExplain(w, summary, label)` renders a diagnostic breakdown of algorithm version, cap reasons, abstention thresholds, admitted rule types (leaf vs. open/closed repeated-folder), per-field profiles, omitted rules, and top uncovered branches.

See [example_test.go](../example_test.go) for runnable examples verified by `go test`.
