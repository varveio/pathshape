// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing/fstest"

	"github.com/varveio/pathshape"
)

func ExampleFromPaths() {
	paths := []string{
		"runs/2026-01-01/part-0001.parquet",
		"runs/2026-01-01/part-0002.parquet",
		"runs/2026-01-02/part-0001.parquet",
		"runs/2026-01-02/part-0002.parquet",
		"README.md",
	}

	summary, err := pathshape.Compute(context.Background(), pathshape.FromPaths(paths))
	if err != nil {
		panic(err)
	}
	fmt.Printf("total=%d covered=%d outside=%d\n", summary.Total.Count, summary.Matched.Count, summary.Outside.Measure.Count)
	for _, row := range summary.Top {
		fmt.Printf("%d %s\n", row.Measure.Count, row.Display())
	}
	// Output:
	// total=5 covered=4 outside=1
	// 4 runs/{2026-01-01,2026-01-02}/part-{0001,0002}.parquet
}

func ExampleFromFS() {
	fsys := fstest.MapFS{
		"logs/2026-03-01.log": {Data: make([]byte, 128)},
		"logs/2026-03-02.log": {Data: make([]byte, 256)},
		"logs/2026-03-03.log": {Data: make([]byte, 512)},
	}

	summary, err := pathshape.Compute(context.Background(), pathshape.FromFS(fsys))
	if err != nil {
		panic(err)
	}
	fmt.Printf("files=%d bytes=%d pattern=%s\n", summary.Total.Count, summary.Total.Size, summary.Top[0].Display())
	// Output:
	// files=3 bytes=896 pattern=logs/{2026-03-01,2026-03-02,2026-03-03}.log
}

func ExampleRules_Recount() {
	entries := []pathshape.Example{
		{Key: "align/HG00096.cram", Size: 1000},
		{Key: "align/HG00096.cram.crai", Size: 10},
		{Key: "align/HG00097.cram", Size: 1200},
		{Key: "align/HG00097.cram.crai", Size: 12},
		{Key: "align/HG00098.cram", Size: 1100},
		{Key: "align/HG00098.cram.crai", Size: 11},
	}

	// Pass 1: sample and learn frozen rules.
	sampler := pathshape.NewSampler(pathshape.InferenceSampleK)
	for _, e := range entries {
		if err := sampler.Add(e.Key, e.Size); err != nil {
			panic(err)
		}
	}
	rules, err := pathshape.Learn(context.Background(), sampler, "")
	if err != nil {
		panic(err)
	}

	// Rules round-trip cleanly as versioned JSON (RulesFormat 3).
	raw, err := json.Marshal(rules)
	if err != nil {
		panic(err)
	}
	var loaded pathshape.Rules
	if err := json.Unmarshal(raw, &loaded); err != nil {
		panic(err)
	}

	// Pass 2: exact recount against the loaded rules.
	summary, err := loaded.Recount(context.Background(), pathshape.FromSlice(entries), pathshape.UnknownCount)
	if err != nil {
		panic(err)
	}
	if err := pathshape.WriteTable(os.Stdout, summary, "align", "example", pathshape.TableOptions{Width: 80}); err != nil {
		panic(err)
	}
	// Output:
	// align  6 files · 3.3 KiB · inventory of example
	//   1 pattern holds 6 files (100%) · 3.3 KiB (100%) · from 6 sampled names
	//       FILES        SIZE  PATTERN
	//           6     3.3 KiB  per suffix: align/HG{#}{.cram,.cram.crai}
	//                 .cram 3 files · 3.2 KiB | .cram.crai 3 files · 33 B
	//                          e.g. align/HG00096.cram
	//   Outside the pattern: 0 files · 0 B
	//   {#} a number · {*} a name · --fields shows ranges and counts
}

func ExampleCount() {
	shardA := []pathshape.Example{
		{Key: "batch/part-0001.csv", Size: 100},
		{Key: "batch/part-0002.csv", Size: 200},
	}
	shardB := []pathshape.Example{
		{Key: "batch/part-0003.csv", Size: 300},
		{Key: "batch/part-0004.csv", Size: 400},
	}

	// Pass 1: sample shards independently and merge.
	sa := pathshape.NewSampler(pathshape.InferenceSampleK)
	sb := pathshape.NewSampler(pathshape.InferenceSampleK)
	for _, e := range shardA {
		_ = sa.Add(e.Key, e.Size)
	}
	for _, e := range shardB {
		_ = sb.Add(e.Key, e.Size)
	}
	sa.Merge(sb)

	rules, err := pathshape.Learn(context.Background(), sa, "")
	if err != nil {
		panic(err)
	}

	// Pass 2: recount shards on independent lanes and merge ScopeTally figures.
	count := rules.Count(pathshape.UnknownCount)
	laneA, laneB := count.Lane(), count.Lane()
	var tallyA, tallyB pathshape.ScopeTally
	for _, e := range shardA {
		_ = laneA.Add(e.Key, e.Size)
		_ = tallyA.Add(e.Key, e.Size)
	}
	for _, e := range shardB {
		_ = laneB.Add(e.Key, e.Size)
		_ = tallyB.Add(e.Key, e.Size)
	}
	_ = count.Fold(laneA)
	_ = count.Fold(laneB)
	_ = tallyA.Merge(&tallyB)

	summary, err := count.Summary(context.Background(), tallyA.Figures())
	if err != nil {
		panic(err)
	}
	fmt.Printf("%d files · %d bytes · %s\n", summary.Total.Count, summary.Total.Size, summary.Top[0].Display())
	// Output:
	// 4 files · 1000 bytes · batch/part-{0001,0002,0003,0004}.csv
}
