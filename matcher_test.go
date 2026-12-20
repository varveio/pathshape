// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import (
	"context"
	"fmt"
	"sync"
	"testing"
)

func TestSummaryMatcherExactPartitionAndConcurrency(t *testing.T) {
	ctx := context.Background()

	// Build a dataset with:
	// - repeated folder family (6 folders x 12 reports = 72 files)
	// - sidecar suffix group (20 .cram + 20 .cram.crai = 40 files in 1 group)
	// - 18 additional smaller leaf families so >TemplateMaxRows forces omitted (hidden) rules
	// - literal outside files
	var entries []Entry
	for s := range 6 {
		for r := range 12 {
			entries = append(entries, Entry{
				Path: fmt.Sprintf("samples/sample_%c/report_%02d.csv", 'a'+s, r+1),
				Size: 100,
			})
		}
	}
	for i := 1; i <= 20; i++ {
		entries = append(entries, Entry{Path: fmt.Sprintf("align/HG%05d.final.cram", i), Size: 500})
		entries = append(entries, Entry{Path: fmt.Sprintf("align/HG%05d.final.cram.crai", i), Size: 50})
	}
	for fam := range 18 {
		for i := 1; i <= 4; i++ {
			entries = append(entries, Entry{
				Path: fmt.Sprintf("extra/fam_%c/item-%02d.dat", 'a'+fam, i),
				Size: 20,
			})
		}
	}
	entries = append(entries,
		Entry{Path: "README.md", Size: 42},
		Entry{Path: "notes/misc.txt", Size: 17},
	)

	sum, err := Compute(ctx, FromSlice(entries))
	if err != nil {
		t.Fatal(err)
	}
	m := sum.Matcher()
	if m.Groups() == 0 {
		t.Fatal("expected non-empty groups")
	}

	rowCounts := make([]int64, len(sum.Top))
	rowBytes := make([]int64, len(sum.Top))
	var outsideCount, outsideBytes int64
	groupCounts := make([]int64, m.Groups()+1)

	for _, e := range entries {
		row := m.MatchRow(e.Path, e.Size)
		grp := m.MatchGroup(e.Path, e.Size)
		if row < 0 {
			if grp != 0 {
				t.Fatalf("%s: row=-1 but group=%d", e.Path, grp)
			}
			outsideCount++
			outsideBytes += e.Size
		} else {
			if grp != sum.Top[row].Group {
				t.Fatalf("%s: group=%d, want %d", e.Path, grp, sum.Top[row].Group)
			}
			rowCounts[row]++
			rowBytes[row] += e.Size
		}
		groupCounts[grp]++
	}

	for i, row := range sum.Top {
		if rowCounts[i] != row.Measure.Count || rowBytes[i] != row.Measure.Size {
			t.Fatalf("row %d (%s): matcher=(%d, %d), summary=(%d, %d)",
				i, row.Display(), rowCounts[i], rowBytes[i], row.Measure.Count, row.Measure.Size)
		}
	}
	if outsideCount != sum.Outside.Measure.Count || outsideBytes != sum.Outside.Measure.Size {
		t.Fatalf("outside: matcher=(%d, %d), summary=(%d, %d)",
			outsideCount, outsideBytes, sum.Outside.Measure.Count, sum.Outside.Measure.Size)
	}

	// Verify concurrent MatchGroup calls are race-free.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, e := range entries {
				_ = m.MatchGroup(e.Path, e.Size)
			}
		}()
	}
	wg.Wait()
}
