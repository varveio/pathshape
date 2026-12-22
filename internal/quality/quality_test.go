// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package quality

import (
	"bufio"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// tolerance is how far a score may fall below the recorded one.
const tolerance = 0.005

// record is one line of testdata/scores.tsv: a case's F1, and its F1 less a
// tenth of its files, the worse of two draws.
type record struct{ f1, thinned float64 }

func readRecords(t *testing.T, path string) map[string]record {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	records := map[string]record{}
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		if strings.HasPrefix(lines.Text(), "#") {
			continue
		}
		fields := strings.Split(lines.Text(), "\t")
		if len(fields) != 3 {
			t.Fatalf("%s: %q has %d fields, want 3", path, lines.Text(), len(fields))
		}
		f1, err1 := strconv.ParseFloat(fields[1], 64)
		thinned, err2 := strconv.ParseFloat(fields[2], 64)
		if err1 != nil || err2 != nil {
			t.Fatalf("%s: %q", path, lines.Text())
		}
		if _, dup := records[fields[0]]; dup {
			t.Fatalf("%s: duplicate case %q", path, fields[0])
		}
		records[fields[0]] = record{f1, thinned}
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	return records
}

// TestQuality scores every case and fails where a score falls below the one
// recorded in testdata/scores.tsv. Set PATHSHAPE_UPDATE_QUALITY=1 to record the
// scores after reading them, and run with -v to print them.
func TestQuality(t *testing.T) {
	if testing.Short() {
		t.Skip("scores every listing three times")
	}
	path := filepath.Join("testdata", "scores.tsv")
	update := os.Getenv("PATHSHAPE_UPDATE_QUALITY") != ""
	var records map[string]record
	if !update {
		records = readRecords(t, path)
	}

	var table, tsv strings.Builder
	tsv.WriteString("# case\tF1\tF1 of the worse of two draws of nine files in ten\n")
	fmt.Fprintf(&table, "%-32s %7s %6s %6s %6s %7s %5s %6s %6s\n", "case", "files", "F1", "prec", "recall", "thinned", "rows", "files%", "bytes%")
	var sum, sumThinned float64
	cases := Cases()
	for _, c := range cases {
		s, err := Evaluate(t.Context(), c.Files)
		if err != nil {
			t.Fatal(c.Name, err)
		}
		thinned := math.Inf(1)
		for seed := range 2 {
			less, err := Evaluate(t.Context(), Thinned(c.Files, seed))
			if err != nil {
				t.Fatal(c.Name, err)
			}
			thinned = min(thinned, less.F1())
		}
		rows := strconv.Itoa(s.Rows)
		if s.Abstained {
			rows = "none"
		}
		fmt.Fprintf(&table, "%-32s %7d %6.3f %6.3f %6.3f %7.3f %5s %6.1f %6.1f\n", c.Name, len(c.Files), s.F1(), s.Precision, s.Recall, thinned, rows, 100*s.Files, 100*s.Bytes)
		fmt.Fprintf(&tsv, "%s\t%.3f\t%.3f\n", c.Name, s.F1(), thinned)
		sum += s.F1()
		sumThinned += thinned
		if update {
			continue
		}
		want, ok := records[c.Name]
		if !ok {
			t.Errorf("%s has no recorded score", c.Name)
		} else if s.F1() < want.f1-tolerance || thinned < want.thinned-tolerance {
			t.Errorf("%s: F1 %.3f, thinned %.3f; recorded %.3f and %.3f", c.Name, s.F1(), thinned, want.f1, want.thinned)
		}
		delete(records, c.Name)
	}
	for name := range records {
		t.Errorf("%s records %s, which is no case", path, name)
	}
	fmt.Fprintf(&table, "%-32s %7s %6.3f %6s %6s %7.3f\n", "mean", "", sum/float64(len(cases)), "", "", sumThinned/float64(len(cases)))
	t.Logf("\n%s", table.String())
	if update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(tsv.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCasesAreFixedAndWellFormed(t *testing.T) {
	names := map[string]bool{}
	again := Cases()
	for i, c := range Cases() {
		if names[c.Name] {
			t.Errorf("two cases named %s", c.Name)
		}
		names[c.Name] = true
		paths, labels := map[string]bool{}, map[string]bool{}
		for j, f := range c.Files {
			if f != again[i].Files[j] {
				t.Fatalf("%s: file %d differs between calls", c.Name, j)
			}
			if f.Path == "" || strings.HasPrefix(f.Path, "/") || strings.Contains(f.Path, "//") {
				t.Errorf("%s: path %q", c.Name, f.Path)
			}
			paths[f.Path] = true
			labels[f.Want] = true
		}
		// A default table has at most 15 groups, so a case with more labels could
		// not score 1 without suffix grouping.
		if delete(labels, ""); len(labels) > 15 || len(paths) != len(c.Files) {
			t.Errorf("%s: %d labels, %d paths of %d files", c.Name, len(labels), len(paths), len(c.Files))
		}
	}
}

// TestScore checks the measure on listings whose rows are certain.
func TestScore(t *testing.T) {
	numbered := func(want, format string, n int) []File {
		var files []File
		for i := range n {
			files = append(files, File{Path: fmt.Sprintf(format, i), Size: 1, Want: want})
		}
		return files
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	score := func(files ...[]File) Score {
		t.Helper()
		var all []File
		for _, f := range files {
			all = append(all, f...)
		}
		s, err := Evaluate(t.Context(), all)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}

	if s := score(numbered("a", "a/f-%03d.txt", 30), numbered("b", "b/g-%03d.csv", 10)); s.Rows != 2 || !near(s.F1(), 1) || !near(s.Files, 1) {
		t.Errorf("two rows as labeled: %+v", s)
	}
	// One row that two labels share: each file finds half of the row its own.
	joined := append(numbered("low", "a/f-%03d.txt", 20)[:10], numbered("high", "a/f-%03d.txt", 20)[10:]...)
	if s := score(joined); s.Rows != 1 || !near(s.Precision, 0.5) || !near(s.Recall, 1) {
		t.Errorf("a false join: %+v", s)
	}
	// Two rows of one label: each file finds half of its label in its row.
	if s := score(numbered("x", "a/f-%03d.txt", 10), numbered("x", "b/g-%03d.csv", 10)); s.Rows != 2 || !near(s.Precision, 1) || !near(s.Recall, 0.5) {
		t.Errorf("a split: %+v", s)
	}
	unrelated := func(want string) []File {
		var files []File
		for _, w := range plain[:20] {
			files = append(files, File{Path: w + "/" + w + "." + w[:3], Size: 1, Want: want})
		}
		return files
	}
	if s := score(unrelated("")); !s.Abstained || !near(s.F1(), 1) {
		t.Errorf("abstaining on unrelated files: %+v", s)
	}
	if s := score(unrelated("x")); !s.Abstained || !near(s.Precision, 1) || !near(s.Recall, 0.05) {
		t.Errorf("abstaining on one kind of file: %+v", s)
	}
}
