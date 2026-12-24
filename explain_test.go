// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestWriteExplain(t *testing.T) {
	ctx := context.Background()

	t.Run("summarized_open_folder_and_leaf", func(t *testing.T) {
		var rows []Example
		for _, name := range []string{"alice", "bob", "carol", "dave"} {
			for j := range 8 {
				rows = append(rows, Example{Key: fmt.Sprintf("runs/%s/report_%c.csv", name, 'a'+j), Size: 100})
			}
		}
		rows = append(rows, Example{Key: "runs/stray/report_a.csv", Size: 50})
		for d := 1; d <= 6; d++ {
			rows = append(rows, Example{Key: fmt.Sprintf("events/dt=2026-09-%02d/part-0001.parquet", d), Size: 200})
		}
		sum, err := Compute(ctx, fromRows(rows))
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		if err := WriteExplain(&out, sum, "demo.tsv"); err != nil {
			t.Fatal(err)
		}
		got := out.String()
		for _, want := range []string{
			"Explain: demo.tsv",
			"Algorithm: " + AlgorithmVersion,
			"Decision: summarized",
			"repeated-folder (open sibling matching (1 excluded), 8 tails)",
			"DATE_ISO, key=dt",
			"Outside: 1 file",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("explain output missing %q:\n%s", want, got)
			}
		}
	})

	t.Run("abstained_and_capped", func(t *testing.T) {
		var rows []Example
		for i := range 600 {
			for j := range 6 {
				rows = append(rows, Example{Key: fmt.Sprintf("misc/%s/%s_%d.dat", word(100+i), word(2000+i*6+j), j), Size: 100})
			}
		}
		sum, err := Compute(ctx, fromRows(rows))
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		if err := WriteExplain(&out, sum, "hetero.tsv"); err != nil {
			t.Fatal(err)
		}
		got := out.String()
		for _, want := range []string{
			"folder_sibling_limit",
			"Decision: abstained",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("explain output missing %q:\n%s", want, got)
			}
		}
	})

	t.Run("incomplete_estimate", func(t *testing.T) {
		s := NewSampler(16)
		for i := range 40 {
			if err := s.Add(fmt.Sprintf("logs/part-%04d.log", i), 100); err != nil {
				t.Fatal(err)
			}
		}
		rules, err := Learn(ctx, s, "")
		if err != nil {
			t.Fatal(err)
		}
		est, err := rules.Summarize(ctx, s)
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		if err := WriteExplain(&out, est, "logs.tsv"); err != nil {
			t.Fatal(err)
		}
		got := out.String()
		for _, want := range []string{
			"method=sample_estimate",
			"sample_limit",
			"Decision: estimated from incomplete sample",
			"est_byte_coverage=",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("explain estimate missing %q:\n%s", want, got)
			}
		}
	})
}
