// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

// Package pathshape summarizes large path listings into a small set of layout
// patterns with exact file counts and byte totals.
//
// Discovery is sampled; recount is exact. Given a replayable stream of
// (path, size) pairs—from a local directory, cloud object-store inventory,
// archive manifest, or URL listing—pathshape learns candidate layout rules
// from a deterministic bounded sample (up to InferenceSampleK eligible names)
// and then recounts every file in the input against the frozen rules so that
// each file belongs to at most one pattern and total = covered + outside.
//
// # High-level API
//
// For most callers, pass a replayable [Scan] (built directly or with
// [FromPaths], [FromSlice], [FromFS], or [FromSeq]) to [Compute], then render
// the [Summary] with [WriteTable] or marshal it to JSON:
//
//	summary, err := pathshape.Compute(ctx, pathshape.FromPaths(paths))
//
// # Streaming and parallel API
//
// For billion-object listings or multi-scope rollups, split the two passes
// explicitly:
//
//  1. Feed disjoint shards into one or more [Sampler] values and combine them
//     with [Sampler.Merge].
//  2. Call [Learn] to freeze a serializable [Rules] value (versioned JSON via
//     [Rules.MarshalJSON] / [Rules.UnmarshalJSON], [RulesFormat]).
//  3. Recount single-threaded with [Rules.Recount], or fan out across
//     goroutines with [Rules.Count], per-goroutine [CountLane] values, and
//     [ScopeTally] (combining shards with [Count.Fold] and [ScopeTally.Merge]).
//
// # Architecture
//
// The engine is organized into four layers:
//
//  1. Lexical tokenizer (tokens.go, vocabulary.go): splits one segment into
//     literal runs and fixed or provisional captures without inspecting siblings.
//  2. Sibling corroboration and discovery (discover.go, token_reading.go,
//     folders.go, learn.go): inspects all sampled siblings together and promotes
//     only corroborated captures into frozen rules.
//  3. Exact recount and aggregation (rules.go, recount.go, count.go, fields.go,
//     scope_tally.go): applies frozen rules in deterministic order with exact
//     counts, byte totals, and bounded numeric range checks.
//  4. Presentation and wire encoding (output.go, render.go, table.go,
//     rules_json.go): ranks rows, folds sidecar suffixes, formats adaptive
//     terminal tables, and encodes sentinel-free versioned Rules JSON.
package pathshape
