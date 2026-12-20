// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape_test

import (
	"context"
	"errors"
	"io/fs"
	"iter"
	"testing"
	"testing/fstest"

	"github.com/varveio/pathshape"
)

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
		entries := []pathshape.Example{
			{Key: "logs/2026-01-01.log", Size: 100},
			{Key: "logs/2026-01-02.log", Size: 200},
			{Key: "logs/2026-01-03.log", Size: 300},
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
		entries := []pathshape.Example{
			{Key: "img/frame-001.png", Size: 10},
			{Key: "img/frame-002.png", Size: 20},
			{Key: "img/frame-003.png", Size: 30},
		}
		seq := func() iter.Seq2[string, int64] {
			return func(yield func(string, int64) bool) {
				for _, e := range entries {
					if !yield(e.Key, e.Size) {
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
