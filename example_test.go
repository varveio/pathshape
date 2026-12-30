// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"os"
	"testing"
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
	entries := []pathshape.Entry{
		{Path: "align/HG00096.cram", Size: 1000},
		{Path: "align/HG00096.cram.crai", Size: 10},
		{Path: "align/HG00097.cram", Size: 1200},
		{Path: "align/HG00097.cram.crai", Size: 12},
		{Path: "align/HG00098.cram", Size: 1100},
		{Path: "align/HG00098.cram.crai", Size: 11},
	}

	// Pass 1: sample and learn frozen rules.
	sampler := pathshape.NewSampler(pathshape.InferenceSampleK)
	for _, e := range entries {
		if err := sampler.Add(e.Path, e.Size); err != nil {
			panic(err)
		}
	}
	rules, err := pathshape.Learn(context.Background(), sampler, "")
	if err != nil {
		panic(err)
	}

	// Rules round-trip cleanly as versioned JSON (RulesFormat 4).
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
	if err := pathshape.WriteTable(os.Stdout, summary, "align", "", pathshape.TableOptions{Width: 80}); err != nil {
		panic(err)
	}
	// Output:
	// align  6 files · 3.3 KiB
	//   1 pattern holds 6 files (100%) · 3.3 KiB (100%) · from 6 sampled names
	//       FILES        SIZE  PATTERN
	//           6     3.3 KiB  per suffix: align/
	//                            HG{00096,00097,00098}{.cram,.cram.crai}
	//                 .cram 3 files · 3.2 KiB | .cram.crai 3 files · 33 B
	//                          e.g. align/HG00096.cram
	//   Outside the pattern: 0 files · 0 B
	//   Key: per suffix = files that differ only in their ending, counted together
}

func ExampleCount() {
	shardA := []pathshape.Entry{
		{Path: "batch/part-0001.csv", Size: 100},
		{Path: "batch/part-0002.csv", Size: 200},
	}
	shardB := []pathshape.Entry{
		{Path: "batch/part-0003.csv", Size: 300},
		{Path: "batch/part-0004.csv", Size: 400},
	}

	// Pass 1: sample shards independently and merge.
	sa := pathshape.NewSampler(pathshape.InferenceSampleK)
	sb := pathshape.NewSampler(pathshape.InferenceSampleK)
	for _, e := range shardA {
		_ = sa.Add(e.Path, e.Size)
	}
	for _, e := range shardB {
		_ = sb.Add(e.Path, e.Size)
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
		_ = laneA.Add(e.Path, e.Size)
		_ = tallyA.Add(e.Path, e.Size)
	}
	for _, e := range shardB {
		_ = laneB.Add(e.Path, e.Size)
		_ = tallyB.Add(e.Path, e.Size)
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

func TestFromHelpers(t *testing.T) {
	ctx := context.Background()

	t.Run("FromPaths", func(t *testing.T) {
		paths := []string{
			"runs/2026-01-01/part-0001.parquet",
			"runs/2026-01-01/part-0002.parquet",
			"runs/2026-01-02/part-0001.parquet",
			"runs/2026-01-02/part-0002.parquet",
		}
		got, err := pathshape.Compute(ctx, pathshape.FromPaths(paths))
		if err != nil {
			t.Fatal(err)
		}
		if got.Total.Count != 4 || !got.Total.Sizeless() || len(got.Top) != 1 {
			t.Fatalf("unexpected summary: total=%+v top=%d", got.Total, len(got.Top))
		}
	})

	t.Run("FromSlice", func(t *testing.T) {
		entries := []pathshape.Entry{
			{Path: "logs/2026-01-01.log", Size: 100},
			{Path: "logs/2026-01-02.log", Size: 200},
			{Path: "logs/2026-01-03.log", Size: 300},
		}
		got, err := pathshape.Compute(ctx, pathshape.FromSlice(entries))
		if err != nil {
			t.Fatal(err)
		}
		if got.Total.Count != 3 || got.Total.Size != 600 || len(got.Top) != 1 {
			t.Fatalf("unexpected summary: total=%+v top=%d", got.Total, len(got.Top))
		}
	})

	t.Run("FromSeq", func(t *testing.T) {
		entries := []pathshape.Entry{
			{Path: "img/frame-001.png", Size: 10},
			{Path: "img/frame-002.png", Size: 20},
			{Path: "img/frame-003.png", Size: 30},
		}
		seq := func() iter.Seq2[string, int64] {
			return func(yield func(string, int64) bool) {
				for _, e := range entries {
					if !yield(e.Path, e.Size) {
						return
					}
				}
			}
		}
		got, err := pathshape.Compute(ctx, pathshape.FromSeq(seq))
		if err != nil {
			t.Fatal(err)
		}
		if got.Total.Count != 3 || got.Total.Size != 60 || len(got.Top) != 1 {
			t.Fatalf("unexpected summary: total=%+v top=%d", got.Total, len(got.Top))
		}

		// Verify early stop propagates the callback error cleanly.
		sentinel := errors.New("stop")
		err = pathshape.FromSeq(seq)(func(string, int64) error { return sentinel })
		if !errors.Is(err, sentinel) {
			t.Fatalf("err = %v, want %v", err, sentinel)
		}

		// Reversed order on Pass 2 must still succeed because replay checks are order-independent.
		pass := 0
		reversedSeq := func() iter.Seq2[string, int64] {
			pass++
			cur := pass
			return func(yield func(string, int64) bool) {
				if cur%2 == 1 {
					for _, e := range entries {
						if !yield(e.Path, e.Size) {
							return
						}
					}
					return
				}
				for i := len(entries) - 1; i >= 0; i-- {
					if !yield(entries[i].Path, entries[i].Size) {
						return
					}
				}
			}
		}
		revGot, err := pathshape.Compute(ctx, pathshape.FromSeq(reversedSeq))
		if err != nil {
			t.Fatalf("reversed second pass failed: %v", err)
		}
		if revGot.Total.Count != 3 || revGot.Total.Size != 60 || len(revGot.Top) != 1 {
			t.Fatalf("unexpected reversed summary: total=%+v top=%d", revGot.Total, len(revGot.Top))
		}

		// Changed entries between passes must fail explicitly.
		driftPass := 0
		driftingSeq := func() iter.Seq2[string, int64] {
			driftPass++
			cur := driftPass
			return func(yield func(string, int64) bool) {
				for i, e := range entries {
					size := e.Size
					if cur > 1 && i == 0 {
						size += 1
					}
					if !yield(e.Path, size) {
						return
					}
				}
			}
		}
		if _, err := pathshape.Compute(ctx, pathshape.FromSeq(driftingSeq)); err == nil {
			t.Fatal("Compute succeeded when FromSeq entries changed between passes")
		}
	})

	t.Run("FromFS", func(t *testing.T) {
		fsys := fstest.MapFS{
			"a/item-01.txt": {Data: []byte("abc")},
			"a/item-02.txt": {Data: []byte("defg")},
			"a/item-03.txt": {Data: []byte("hijkl")},
			"empty":         {Mode: fs.ModeDir | 0o755},
		}
		got, err := pathshape.Compute(ctx, pathshape.FromFS(fsys))
		if err != nil {
			t.Fatal(err)
		}
		if got.Total.Count != 3 || got.Total.Size != 12 || len(got.Top) != 1 {
			t.Fatalf("unexpected summary: total=%+v top=%d", got.Total, len(got.Top))
		}
	})

	t.Run("NilGuards", func(t *testing.T) {
		if _, err := pathshape.Compute(ctx, pathshape.FromSeq(nil)); err == nil {
			t.Fatal("FromSeq(nil) succeeded, want error")
		}
		if _, err := pathshape.Compute(ctx, pathshape.FromSeq(func() iter.Seq2[string, int64] { return nil })); err == nil {
			t.Fatal("FromSeq returning nil iterator succeeded, want error")
		}
		if _, err := pathshape.Compute(ctx, pathshape.FromFS(nil)); err == nil {
			t.Fatal("FromFS(nil) succeeded, want error")
		}
	})

	t.Run("RulesPrefixAndConstants", func(t *testing.T) {
		if pathshape.AlgorithmVersion == "" || pathshape.EstimateVersion == "" || pathshape.ReasonFolderOverlap == "" {
			t.Fatalf("empty exported version/reason constant")
		}
		var nilRules *pathshape.Rules
		if nilRules.Prefix() != "" {
			t.Fatalf("nil Rules.Prefix() = %q, want empty", nilRules.Prefix())
		}
		s := pathshape.NewSampler(pathshape.InferenceSampleK)
		for _, k := range []string{"sub/a-01.txt", "sub/a-02.txt", "sub/a-03.txt"} {
			if err := s.Add(k, 10); err != nil {
				t.Fatal(err)
			}
		}
		rules, err := pathshape.Learn(ctx, s, "sub/")
		if err != nil {
			t.Fatal(err)
		}
		if rules.Prefix() != "sub/" {
			t.Fatalf("Rules.Prefix() = %q, want %q", rules.Prefix(), "sub/")
		}
	})
}
