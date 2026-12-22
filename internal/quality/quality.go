// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

// Package quality scores the layouts pathshape reports against layouts that a
// person labeled, so that a change to discovery can be judged by more than
// whether its output moved. It uses the public API alone.
package quality

import (
	"context"
	"fmt"
	"hash/fnv"

	"github.com/varveio/pathshape"
)

// File is one file of a labeled listing. Want names the pattern that a person
// would put it in, and is empty for a file that belongs to none.
type File struct {
	Path string
	Size int64
	Want string
}

// Case is a listing with its labels.
type Case struct {
	Name  string
	Files []File
}

// Score is how well the rows of a summary match a case's labels.
//
// Precision and Recall are B-cubed over row membership (not template
// specificity): for each file, the share of its row that has its label, and
// the share of its label that is in its row, averaged over the files. Joining
// unlike files lowers Precision and splitting like files lowers Recall. A file
// in no row, or of no label, counts as a group of its own, so abstaining on a
// listing of unrelated files scores 1, while putting an unlabeled file into a
// pattern row scores 0. A summary that abstains shows no rows.
type Score struct {
	Precision, Recall float64
	Rows              int
	Files, Bytes      float64 // shares in the rows
	Abstained         bool
}

// F1 is the harmonic mean of Precision and Recall.
func (s Score) F1() float64 {
	if s.Precision+s.Recall == 0 {
		return 0
	}
	return 2 * s.Precision * s.Recall / (s.Precision + s.Recall)
}

// Evaluate summarizes files and scores the result.
func Evaluate(ctx context.Context, files []File) (Score, error) {
	entries := make([]pathshape.Entry, len(files))
	for i, f := range files {
		entries[i] = pathshape.Entry{Path: f.Path, Size: f.Size}
	}
	summary, err := pathshape.Compute(ctx, pathshape.FromSlice(entries))
	if err != nil {
		return Score{}, err
	}
	score := Score{Abstained: summary.Abstain}
	matcher := summary.Matcher()
	row := func(f File) int {
		if summary.Abstain {
			return -1
		}
		return matcher.MatchRow(f.Path, f.Size)
	}
	if !summary.Abstain {
		score.Rows = len(summary.Top)
	}

	type cell struct {
		row  int
		want string
	}
	both, rows, labels := map[cell]int{}, map[int]int{}, map[string]int{}
	var inRows int
	var bytesInRows, bytes int64
	for _, f := range files {
		r := row(f)
		both[cell{r, f.Want}]++
		rows[r]++
		labels[f.Want]++
		if f.Size > 0 {
			bytes += f.Size
		}
		if r >= 0 {
			inRows++
			if f.Size > 0 {
				bytesInRows += f.Size
			}
		}
	}
	for c, n := range both {
		// Together is how many files a file of this cell shares both its row
		// and its label with, itself among them.
		together, inRow, inLabel := n, rows[c.row], labels[c.want]
		if c.row < 0 {
			together, inRow = 1, 1
		}
		if c.want == "" {
			inLabel = 1
			if c.row < 0 {
				together = 1
			} else {
				together = 0
			}
		}
		score.Precision += float64(n) * float64(together) / float64(inRow)
		score.Recall += float64(n) * float64(together) / float64(inLabel)
	}
	if n := float64(len(files)); n > 0 {
		score.Precision /= n
		score.Recall /= n
		score.Files = float64(inRows) / n
	}
	if bytes > 0 {
		score.Bytes = float64(bytesInRows) / float64(bytes)
	}
	return score, nil
}

// Thinned is files less about one in ten, chosen by name and seed. A layout
// that is really there survives it, so a score that falls shows a result that
// rests on chance.
func Thinned(files []File, seed int) []File {
	var kept []File
	for _, f := range files {
		h := fnv.New32a()
		fmt.Fprintf(h, "%d/%s", seed, f.Path)
		if h.Sum32()%10 != 0 {
			kept = append(kept, f)
		}
	}
	return kept
}
