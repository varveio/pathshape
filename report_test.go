// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/varveio/pathshape/internal/termtext"
)

// reportOf is the answer of keys, each of size bytes, and its report.
func reportOf(t *testing.T, keys []string, size int64, options TableOptions) (Summary, string) {
	t.Helper()
	var rows []Example
	for _, key := range keys {
		rows = append(rows, Example{Key: key, Size: size})
	}
	s, lines := writeReport(t, rows, options)
	return s, strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n"
}

func wantLines(t *testing.T, report string, lines ...string) {
	t.Helper()
	for _, line := range lines {
		if !strings.Contains(report, line) {
			t.Errorf("no %q in:\n%s", line, report)
		}
	}
}

func spell(format string, values ...any) []string {
	var keys []string
	for _, v := range values {
		keys = append(keys, fmt.Sprintf(format, v))
	}
	return keys
}

func numbers(from, to int) []any {
	var values []any
	for n := from; n <= to; n++ {
		values = append(values, n)
	}
	return values
}

// Gaps are claimed of a sequence only, counted in days for dates, and named
// where they are few. The field's line and the answer's JSON say the same.
func TestGapsAreClaimedOfSequencesOnly(t *testing.T) {
	var daily, weekdays, runs []any
	for day := time.Date(2024, 2, 20, 0, 0, 0, 0, time.UTC); day.Before(time.Date(2024, 3, 15, 0, 0, 0, 0, time.UTC)); day = day.AddDate(0, 0, 1) {
		daily = append(daily, day.Format("20060102"))
	}
	for day := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC); day.Year() == 2024; day = day.AddDate(0, 0, 1) {
		if day.Weekday() != time.Saturday && day.Weekday() != time.Sunday {
			weekdays = append(weekdays, day.Format("2006-01-02"))
		}
	}
	for _, run := range []string{"062634", "068120", "071003", "079999", "081241"} {
		runs = append(runs, run)
	}
	without := func(values []any, skip ...any) []any {
		return slices.DeleteFunc(slices.Clone(values), func(v any) bool { return slices.Contains(skip, v) })
	}
	for _, c := range []struct {
		name    string
		keys    []string
		line    string
		status  string
		missing int64 // -1 for no claim
		gaps    []string
	}{
		{"two chromosomes", spell("chrom%d.vcf", 11, 11, 20)[1:], "2 values in 11..20", "", -1, nil},
		{"run ids", spell("run-%s.csv", runs...), "5 values in 062634..081241", "", -1, nil},
		{"weekly days", spell("2024-05/%02d.gz", 1, 8, 15, 22), "4 values in 01..22", "", -1, nil},
		{"a few of many", spell("part-%03d.bin", 1, 3, 9, 14, 25, 36, 47, 52, 60, 71, 85, 93, 100), "13 values in 001..100", "", -1, nil},
		{"working days", spell("rates/%s.csv", weekdays...), "more than 256 dates in 2024-01-01..2024-12-31", "", -1, nil},
		{"days over a leap day", spell("backup/db-%s.dump", daily...), "24 dates in 20240220..20240314, none missing", "complete", 0, nil},
		{"no leap day", spell("backup/db-%s.dump", without(daily, "20240229")...), "23 dates in 20240220..20240314, 1 missing: 20240229", "incomplete", 1, []string{"20240229"}},
		{"one gap", spell("part-%05d.bin", without(numbers(0, 119), 53)...), "119 values in 00000..00119, 1 missing: 00053", "incomplete", 1, []string{"00053"}},
		{"many gaps", spell("part-%05d.bin", without(numbers(0, 119), 3, 9, 20, 53, 54, 55)...), "114 values in 00000..00119, 6 missing, e.g. 00003, 00009, 00020, 00053, 00054", "incomplete", 6, []string{"00003", "00009", "00020", "00053", "00054"}},
		{"mixed padding", append(spell("f-%d.txt", 1, 2, 3), spell("f-%02d.txt", 1, 2, 3)...), "6 spellings of 3 numbers in 01..3, none missing", "complete", 0, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, report := reportOf(t, c.keys, 10, TableOptions{Values: true})
			wantLines(t, report, "  "+c.line)
			if c.missing < 0 && strings.Contains(report, "missing") {
				t.Errorf("a gap is claimed:\n%s", report)
			}
			st := s.Top[0].Fields[0].Statistics
			if st.Range != c.status || (st.Missing == nil) != (c.missing < 0) || st.Missing != nil && *st.Missing != c.missing || !slices.Equal(st.MissingExamples, c.gaps) {
				t.Errorf("statistics %+v", st)
			}
			data, err := json.Marshal(st)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(string(data), "missing"); got != (c.missing >= 0) {
				t.Errorf("JSON %s", data)
			}
			var rows []Example
			for _, key := range c.keys {
				rows = append(rows, Example{Key: key, Size: 10})
			}
			verifyOracle(t, rows)
		})
	}
}

// A summary built without the count of numbers behind the spellings says it all
// the same.
func TestMixedPaddingWithoutItsCount(t *testing.T) {
	s, _ := reportOf(t, append(spell("f-%d.txt", 1, 2, 3), spell("f-%02d.txt", 1, 2, 3)...), 10, TableOptions{})
	s.Top[0].Fields[0].Statistics.DistinctNumbers = 0
	var out strings.Builder
	if err := WriteTable(&out, s, "f", "fixture", TableOptions{Values: true}); err != nil {
		t.Fatal(err)
	}
	wantLines(t, out.String(), "f-{01..3 · 6 spellings}.txt\n", "6 spellings of 3 numbers in 01..3, none missing")
}

// A pattern of several fields that is no full product of their values says how
// many of the combinations are there.
func TestPartialProductsSaySo(t *testing.T) {
	var keys []string
	for run := 1; run <= 31; run++ {
		for step := 1; step <= 40; step++ {
			if run < 31 || step <= 3 {
				keys = append(keys, fmt.Sprintf("run-%03d/step-%04d.ckpt", run, step))
			}
		}
	}
	s, report := reportOf(t, keys, 10, TableOptions{Width: 80})
	wantLines(t, report, "\n                         1,203 of 1,240 possible combinations\n")
	if row := s.Top[0]; row.Combinations != 1203 || row.PossibleCombinations != 1240 {
		t.Errorf("%d of %d combinations", row.Combinations, row.PossibleCombinations)
	}

	// Pairs of unrelated numbers are no product with holes. The answer and the
	// lines of the fields still say how many there are.
	var pairs []string
	for i := 1; i <= 6; i++ {
		pairs = append(pairs, fmt.Sprintf("run-%02d/step-%02d.bin", i, 2*i))
	}
	s, report = reportOf(t, pairs, 10, TableOptions{})
	if strings.Contains(report, "possible") || s.Top[0].Combinations != 6 || s.Top[0].PossibleCombinations != 36 {
		t.Errorf("%d of %d combinations:\n%s", s.Top[0].Combinations, s.Top[0].PossibleCombinations, report)
	}
	_, report = reportOf(t, pairs, 10, TableOptions{Values: true})
	wantLines(t, report, "6 of 36 possible combinations")

	for run := 4; run <= 40; run++ {
		keys = append(keys, fmt.Sprintf("run-031/step-%04d.ckpt", run))
	}
	if _, report := reportOf(t, keys, 10, TableOptions{Values: true}); strings.Contains(report, "possible") {
		t.Errorf("a full product is called partial:\n%s", report)
	}

	// Each ending is measured on its own.
	pairs = nil
	for _, sample := range []string{"001", "002", "003"} {
		for lane := 1; lane <= 6; lane++ {
			key := fmt.Sprintf("s%s/lane-%d.bam", sample, lane)
			pairs = append(pairs, key)
			if sample != "003" || lane != 6 {
				pairs = append(pairs, key+".bai")
			}
		}
	}
	_, report = reportOf(t, pairs, 10, TableOptions{})
	wantLines(t, report, ".bam 18 files · 180 B | .bam.bai 17 files of 18 possible · 170 B")
}

// Names with braces have patterns like any others, in which the names' own
// braces are escaped, and a name that is compared with no pattern is counted.
func TestBracesInNamesAreKept(t *testing.T) {
	keys := spell("item-{%02d}.bin", numbers(1, 15)...)
	s, report := reportOf(t, keys, 10, TableOptions{})
	wantLines(t, report, `  item-\{{01..15}\}.bin`+"\n", "  1 pattern holds 15 files (100%)", `  Key: \{ and \} = braces in the names themselves`)
	if s.Top[0].Template != `item-\{{1}\}.bin` || s.Outside.Measure.Count != 0 {
		t.Errorf("template %q, outside %+v", s.Top[0].Template, s.Outside)
	}
	var rows []Example
	for _, key := range keys {
		rows = append(rows, Example{Key: key, Size: 10})
	}
	verifyOracle(t, rows)
	checkEveryRecord(t, rows, s)

	keys = append(keys, strings.Repeat("x", TemplateKeyBytes+1), strings.Repeat("d/", templateDepthLimit)+"deep", "nul\x00")
	s, report = reportOf(t, keys, 10, TableOptions{})
	if s.Outside.Skipped != 3 || s.Outside.Unnamed != 0 || s.Total.Count != 18 {
		t.Errorf("outside %+v", s.Outside)
	}
	wantLines(t, report, "Outside the pattern: 3 files · 30 B · 3 names not compared (over 1,024 bytes, over 31 folders deep, or not a file name)")
}

// Files that merely have names of like shapes are no repeated folder: they
// count as outside, so that the answer abstains.
func TestUnrelatedFilesAreNoRepeatedFolder(t *testing.T) {
	var keys []string
	for _, folder := range []string{"alpha", "beta", "gamma"} {
		for _, ext := range []string{"docx", "pdf", "txt", "xls", "md"} {
			keys = append(keys, fmt.Sprintf("%s/unique_%s_%s_doc.%s", folder, word(len(keys)*7919), ext, ext))
		}
	}
	keys = append(keys, spell("small/f%d.tmp", 1, 2, 3, 4)...)
	s, report := reportOf(t, keys, 10, TableOptions{})
	if !s.Abstain || s.Matched.Count != 4 || strings.Contains(report, "paths}") {
		t.Errorf("abstain %t, %d files matched:\n%s", s.Abstain, s.Matched.Count, report)
	}

	// The same names in each folder do repeat.
	keys = nil
	for _, folder := range []string{"alpha", "beta", "gamma"} {
		for i := range 20 {
			keys = append(keys, fmt.Sprintf("%s/%s.%s", folder, word(i), word(100+i)))
		}
	}
	s, report = reportOf(t, keys, 10, TableOptions{})
	wantLines(t, report, "  {alpha,beta,gamma}/{20 paths}\n", "{N paths} = N different paths inside those folders")
	if s.Abstain || s.Matched.Count != 60 {
		t.Errorf("abstain %t, %d files matched", s.Abstain, s.Matched.Count)
	}
}

// patternRows are the patterns of a report's table as printed, each put back
// together from its lines.
func patternRows(report string) []string {
	var rows []string
	in := false
	for _, line := range strings.Split(report, "\n") {
		switch {
		case strings.Contains(line, "  PATTERN"):
			in = true
		case !in || strings.HasPrefix(line, "  Outside") || strings.HasPrefix(line, "  + ") || strings.Contains(line, "FOLDER"):
			in = false
		case len(line) > patternIndent && strings.TrimSpace(line[:patternIndent]) != "" && line[10] >= '0' && line[10] <= '9':
			rows = append(rows, line[patternIndent:])
		case strings.HasPrefix(line, strings.Repeat(" ", patternIndent+2)) && len(rows) > 0:
			rows[len(rows)-1] += strings.TrimSpace(line)
		}
	}
	return rows
}

// At any width no pattern is cut, no two rows print alike, a letter that a
// field repeats is defined in the row, and no line but a command is wider than
// the terminal.
func TestNarrowReportsKeepPatternsWhole(t *testing.T) {
	inputs, err := filepath.Glob("testdata/inputs/*.json.gz")
	if err != nil || len(inputs) == 0 {
		t.Fatal(err, inputs)
	}
	for _, input := range inputs {
		name := strings.TrimSuffix(filepath.Base(input), ".json.gz")
		if name == "ml" {
			continue // It has no pattern.
		}
		s := pinnedSummary(t, name)
		for _, values := range []bool{false, true} {
			for _, width := range []int{40, 60, 80, 100} {
				report := patternsReport(s, TableOptions{Width: width, Values: values})
				for _, line := range strings.Split(report, "\n") {
					if cells(line) > width {
						t.Errorf("%s at %d: %d columns: %s", name, width, cells(line), line)
					}
				}
				if values && strings.Contains(report, "shows ranges") {
					t.Errorf("%s at %d suggests an option that is on", name, width)
				}
				if width < 60 {
					continue
				}
				rows := patternRows(report)
				if len(rows) == 0 {
					t.Fatalf("%s at %d: no rows in\n%s", name, width, report)
				}
				seen := map[string]bool{}
				for _, row := range rows {
					if seen[row] {
						t.Errorf("%s at %d prints twice: %s", name, width, row)
					}
					seen[row] = true
					if strings.Contains(row, "…") {
						t.Errorf("%s at %d cuts %s", name, width, row)
					}
					for letter := 'A'; letter <= 'Z'; letter++ {
						if strings.Contains(row, fmt.Sprintf("{=%c}", letter)) && !strings.Contains(row, fmt.Sprintf("{%c=", letter)) {
							t.Errorf("%s at %d refers to %c, which is not defined: %s", name, width, letter, row)
						}
					}
				}
			}
		}
	}
}

// Rows are in the order that the head of the table names, and the patterns left
// out are smaller than each one printed.
func TestRowsAreLargestFirst(t *testing.T) {
	row := func(name string, files, size int64) Row {
		return Row{Template: name + "/f-{1}.bin", Measure: Measure{Count: files, Size: size}, Examples: []string{name + "/f-1.bin"}}
	}
	report := func(rows ...Row) string {
		s := Summary{Top: rows}
		for _, r := range rows {
			s.Total = plus(s.Total, r.Measure)
		}
		s.Matched = s.Total
		var out strings.Builder
		if err := WriteTable(&out, s, "fixture:", "fixture", TableOptions{}); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	const tib = int64(1) << 40
	rows := []Row{row("many", 500_000, 17*tib/10), row("few", 40_000, 559*tib/10), row("tiny", 5, tib/1000), row("mid", 1000, 21*tib/10)}
	got := report(rows...)
	wantLines(t, got, "PATTERN (largest first)", "  + 1 smaller pattern · 5 files · 1.0 GiB · --full shows them\n")
	if order := strings.Join(patternRows(got), " "); order != "few/f-{1}.bin mid/f-{1}.bin many/f-{1}.bin" {
		t.Errorf("rows in the order %s:\n%s", order, got)
	}

	// Without sizes, the most files come first and the head says so.
	for i := range rows {
		rows[i].Measure = Measure{Count: rows[i].Measure.Count, Unsized: rows[i].Measure.Count}
	}
	got = report(rows...)
	wantLines(t, got, "PATTERN (most files first)", "  + 2 smaller patterns · 1,005 files · unknown · --full shows them\n")
	if order := strings.Join(patternRows(got), " "); order != "many/f-{1}.bin few/f-{1}.bin" {
		t.Errorf("rows in the order %s:\n%s", order, got)
	}

	// A counted answer lists and numbers its rows in the same order.
	var files []Example
	for i := range 40 {
		files = append(files, Example{Key: fmt.Sprintf("logs/%03d.txt", i), Size: 1})
	}
	for i := range 5 {
		files = append(files, Example{Key: fmt.Sprintf("disks/%d.img", i), Size: 1000}, Example{Key: fmt.Sprintf("disks/%d.img.sum", i), Size: 1})
	}
	s, err := Compute(context.Background(), fromRows(files))
	if err != nil {
		t.Fatal(err)
	}
	if got := templates(s.Top); !slices.Equal(got, []string{"disks/{0..4}.img", "disks/{0..4}.img.sum", "logs/{000..039}.txt"}) || s.Top[0].Group != 1 || s.Top[1].Group != 1 || s.Top[2].Group != 2 {
		t.Errorf("rows %v", got)
	}
}

// Every option that a report names is the caller's, and so is the word for a
// size that is not known.
func TestReportNamesTheCallersOptions(t *testing.T) {
	report := func(options TableOptions) string {
		var out strings.Builder
		for _, width := range []int{0, 60, 80} {
			options.Width = width
			for _, name := range []string{"all", "technical", "phase3"} {
				s := pinnedSummary(t, name)
				if err := WriteTable(&out, s, name, "fixture", options); err != nil {
					t.Fatal(err)
				}
				out.WriteString(patternsReport(s, options) + foldersReport(s, options))
			}
		}
		return out.String()
	}
	flag := regexp.MustCompile(`--[a-z-]+`)
	used := func(report string) []string {
		found := map[string]bool{}
		for _, name := range flag.FindAllString(report, -1) {
			found[name] = true
		}
		return slices.Sorted(maps.Keys(found))
	}
	if got := used(report(TableOptions{})); !slices.Equal(got, []string{"--full", "--values"}) {
		t.Errorf("options by default: %v", got)
	}
	if got := used(report(TableOptions{Names: OptionNames{Values: "--show-values", Full: "--everything"}})); !slices.Equal(got, []string{"--everything", "--show-values"}) {
		t.Errorf("options of the caller: %v", got)
	}

	var rows []Example
	for i := range 5 {
		rows = append(rows, Example{Key: fmt.Sprintf("a/%d.txt", i), Size: UnknownLength})
	}
	rows = append(rows, Example{Key: "b.bin", Size: UnknownLength}, Example{Key: "c.md", Size: UnknownLength})
	s, _ := writeReport(t, rows, TableOptions{})
	options := TableOptions{UnknownSize: "—", ShowOutside: 2}
	for _, got := range []string{patternsReport(s, options), foldersReport(s, options)} {
		if strings.Contains(got, "unknown") || !strings.Contains(got, "          5           —  a/") {
			t.Errorf("unknown sizes:\n%s", got)
		}
	}
}

// The full report of an answer that abstains lists each folder once.
func TestFullReportListsEachFolderOnce(t *testing.T) {
	s := func() Summary {
		s, err := Compute(context.Background(), tsvScan("release"))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}()
	var out strings.Builder
	if err := WriteTable(&out, s, "release", "fixture", TableOptions{Full: true}); err != nil {
		t.Fatal(err)
	}
	for _, f := range s.Folders {
		n := 0
		for _, line := range strings.Split(out.String(), "\n") {
			if strings.HasPrefix(line, "  "+f.Name+"/ · ") || strings.HasSuffix(line, "  "+f.Name+"/") || strings.HasSuffix(line, "  "+f.Name+"/  · has a pattern") {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%s/ is listed %d times:\n%s", f.Name, n, out.String())
		}
	}
}

// The notation of the patterns is explained where it is used, and only there.
func TestKeyExplainsOnlyWhatIsPrinted(t *testing.T) {
	var ids []string
	for i := range 8 {
		ids = append(ids, fmt.Sprintf("o/%016x.blob", uint64(i+1)*0x9e3779b97f4a7c15))
	}
	for _, c := range []struct {
		keys []string
		key  string
	}{
		{spell("run-%03d.csv", numbers(1, 9)...), ""},
		{ids, "  Key: {hex} = a hexadecimal ID\n"},
		{append(spell("s-%02d.bam", numbers(1, 9)...), spell("s-%02d.bam.bai", numbers(1, 9)...)...), "  Key: per suffix = files that differ only in their ending, counted together\n"},
		{spell("s%[1]d/x_s%[1]d.txt", numbers(10, 19)...), "  Key: {A=…} and {=A} = the same text in both places\n"},
	} {
		_, report := reportOf(t, c.keys, 10, TableOptions{})
		at := strings.Index(report, "  Key: ")
		if at < 0 {
			at = len(report)
		}
		if got := report[at:]; got != c.key {
			t.Errorf("key %q, want %q, in:\n%s", got, c.key, report)
		}
	}
}

// A listing may name a file more than once. Every entry counts as a file, and
// what a report says of combinations, gaps and shared paths is of the names.
func TestRepeatedNamesCompleteNothing(t *testing.T) {
	keys := []string{"run-01/step-10.bin", "run-01/step-10.bin", "run-01/step-11.bin", "run-02/step-12.bin"}
	_, report := reportOf(t, keys, 10, TableOptions{Values: true})
	wantLines(t, report, "  4  ", "3 of 6 possible combinations\n")

	// As many entries as combinations, but one of them twice and one missing.
	keys = []string{"run-01/step-10.bin", "run-01/step-10.bin", "run-01/step-11.bin", "run-02/step-10.bin"}
	_, report = reportOf(t, keys, 10, TableOptions{})
	wantLines(t, report, "3 of 4 possible combinations\n")

	// A full grid with repeated names is full.
	keys = append(keys, "run-02/step-11.bin")
	if _, report = reportOf(t, keys, 10, TableOptions{Values: true}); strings.Contains(report, "possible") {
		t.Errorf("a full grid is called partial:\n%s", report)
	}

	var pairs []string
	for sample := range 3 {
		for lane := range 6 {
			key := fmt.Sprintf("s%03d/lane-%d.bam", sample+1, lane+1)
			pairs = append(pairs, key)
			if sample < 2 || lane < 5 {
				pairs = append(pairs, key+".bai", key+".bai")
			}
		}
	}
	_, report = reportOf(t, pairs, 10, TableOptions{})
	wantLines(t, report, ".bam.bai 34 files (17 of 18 possible) · 340 B")
}

// Listing a name twice does not make its folder repeat another.
func TestRepeatedNamesAreNoRepeatedFolder(t *testing.T) {
	var keys []string
	for f, folder := range []string{"alpha", "beta", "gamma"} {
		for i := range 12 {
			key := fmt.Sprintf("%s/report-%d.%c", folder, 1000+100*f+i, 'a'+i)
			keys = append(keys, key, key)
		}
	}
	if _, report := reportOf(t, keys, 10, TableOptions{}); strings.Contains(report, "paths}") {
		t.Errorf("unrelated files are a repeated folder:\n%s", report)
	}
}

// A repeated folder needs files that another folder has too: the same path, or
// the same path but for the folder's own name in it. How many paths there are
// does not matter, nor whether the listing was sampled.
func TestRepeatedFoldersRestOnSharedFiles(t *testing.T) {
	folders := []string{"alpha", "beta", "gamma"}
	exts := strings.Fields("docx pdf txt xls md jpg gif png zip dat tex csv mp3 ppt exe jar rar iso")
	listing := func(n int, name func(f int, folder, ext string, i int) string) []string {
		var keys []string
		for f, folder := range folders {
			for i, ext := range exts[:n] {
				keys = append(keys, folder+"/"+name(f, folder, ext, i))
			}
		}
		return keys
	}
	tidy := func(_ int, folder, ext string, _ int) string { return folder + "." + ext }
	inside := func(_ int, folder, ext string, _ int) string {
		return "unique_" + folder + "_" + ext + "_doc." + ext
	}
	messy := func(f int, _, ext string, i int) string {
		return "unique_" + word(7919*(100*f+i)) + "_" + ext + "_doc." + ext
	}
	numbered := func(f int, _, ext string, i int) string { return fmt.Sprintf("report-%d.%s", 1000+100*f+i, ext) }

	for _, n := range []int{5, 15, 16, 18} {
		for _, name := range []func(int, string, string, int) string{tidy, inside} {
			s, report := reportOf(t, listing(n, name), 10, TableOptions{})
			wantLines(t, report, fmt.Sprintf("  {alpha,beta,gamma}/{%d paths}\n", 3*n))
			if s.Top[0].PossibleCombinations != 0 {
				t.Errorf("%d of %d combinations of folders and files named after them", s.Top[0].Combinations, s.Top[0].PossibleCombinations)
			}
			if s.Abstain || s.Matched.Count != int64(3*n) {
				t.Errorf("%d endings: abstain %t, %d files matched", n, s.Abstain, s.Matched.Count)
			}
		}
		for _, name := range []func(int, string, string, int) string{messy, numbered} {
			if _, report := reportOf(t, listing(n, name), 10, TableOptions{}); strings.Contains(report, "paths}") {
				t.Errorf("%d endings: unrelated files are a repeated folder:\n%s", n, report)
			}
		}
	}

	sampled := func(keys []string, limit int) (Summary, string) {
		t.Helper()
		sampler := NewSampler(limit)
		for _, key := range keys {
			if err := sampler.Add(key, 10); err != nil {
				t.Fatal(err)
			}
		}
		rules, err := Learn(t.Context(), sampler, "")
		if err != nil {
			t.Fatal(err)
		}
		s, err := rules.Recount(t.Context(), FromPaths(keys), int64(len(keys)))
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		if err := WriteTable(&out, s, "fixture:", "", TableOptions{}); err != nil {
			t.Fatal(err)
		}
		return s, out.String()
	}
	if _, report := sampled(listing(15, numbered), 40); strings.Contains(report, "paths}") {
		t.Errorf("a sample makes unrelated files a repeated folder:\n%s", report)
	}
	// Folders that do repeat still do when a sample left files out.
	if _, report := sampled(listing(15, tidy), 40); !strings.Contains(report, "paths}") {
		t.Errorf("a sample loses the repeated folder:\n%s", report)
	}
}

// What an answer of another version says of gaps and combinations was worked
// out by other rules, so a table of it repeats none of it.
func TestAnswersOfOtherVersionsClaimNoGaps(t *testing.T) {
	var days []string
	for _, day := range []string{"20261231", "20270101"} {
		days = append(days, "db-"+day+".dump")
	}
	s, _ := reportOf(t, days, 10, TableOptions{})
	s.Version = "sample-frozen-19"
	for _, field := range []Evidence{
		{Type: "DATE_COMPACT", Min: "20261231", Max: "20270101"},
		{Type: "COUNTER", Min: "20261231235959", Max: "20270101000000"},
	} {
		field.Complete, field.Multiple = true, true
		field.Statistics = &FieldStatistics{Timestamp: field.Type == "COUNTER", Range: "incomplete", Distinct: 2, Missing: new(int64(8869)), IntegerSpan: "8871"}
		s.Top[0].Fields = []Evidence{field}
		for _, full := range []bool{false, true} {
			var out strings.Builder
			if err := WriteTable(&out, s, "db", "fixture", TableOptions{Values: true, Full: full}); err != nil {
				t.Fatal(err)
			}
			wantLines(t, out.String(), field.Min+".."+field.Max)
			if strings.Contains(out.String(), "missing") {
				t.Errorf("a gap between two days:\n%s", out.String())
			}
		}
	}

	var keys []string
	for i := range 11 {
		keys = append(keys, fmt.Sprintf("run-%02d/step-%02d.bin", i/4, i%4))
	}
	s, report := reportOf(t, keys, 10, TableOptions{Values: true})
	wantLines(t, report, "11 of 12 possible combinations", "none missing")
	s.Version = "sample-frozen-19"
	var out strings.Builder
	if err := WriteTable(&out, s, "runs", "fixture", TableOptions{Values: true}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "possible") || strings.Contains(out.String(), "missing") {
		t.Errorf("an old answer claims:\n%s", out.String())
	}
}

// No two names print alike, and a pattern tells each character of a name from
// its own notation.
func TestNamesPrintUnambiguously(t *testing.T) {
	names := []string{"a\nb", `a\u{A}b`, `a\\u{A}b`, `a\b`, `a\\b`, "a{b", `a\{b`, "a}b", "a b", "a b ", `a b\u{20}`, "a\u202eb", "a\ufffdb"}
	seen := map[string]string{}
	for _, name := range names {
		_, report := reportOf(t, []string{name + "/x", "z/y"}, 1, TableOptions{Full: true})
		at := strings.Index(report, "FOLDER")
		if at < 0 {
			t.Fatalf("no folders in:\n%s", report)
		}
		line := strings.Split(report[at:], "\n")[1]
		if other, ok := seen[line]; ok {
			t.Errorf("%q and %q both print %q", name, other, line)
		}
		seen[line] = name
	}

	// A stored template that is not escaped is still safe to print.
	stored := Summary{Total: Measure{Count: 1}, Top: []Row{{Template: "a\x1b[2J{1}.csv", Measure: Measure{Count: 2}, Fields: []Evidence{{Type: "COUNTER", Complete: true, Min: "\x1b[2J", Max: "9", Statistics: &FieldStatistics{Distinct: 9, Range: "incomplete", MissingExamples: []string{"\x1b"}, Missing: new(int64(1))}}}}}}
	if report := patternsReport(stored, TableOptions{Values: true}); strings.Contains(report, "\x1b") {
		t.Errorf("an escape reaches the terminal:\n%q", report)
	}

	var keys []string
	for _, value := range []string{`a\`, `b\`} {
		for i := 1; i <= 10; i++ {
			keys = append(keys, fmt.Sprintf("t=%s/part-%d.csv", value, i))
		}
	}
	_, report := reportOf(t, keys, 10, TableOptions{})
	wantLines(t, report, `  t={a\\,b\\}/part-{1..10}.csv`+"\n")

	// Values that look like the notation of repeated text are not listed.
	for i, key := range keys {
		keys[i] = strings.NewReplacer(`t=a\`, "t==A", `t=b\`, "t==B").Replace(key)
	}
	if _, report = reportOf(t, keys, 10, TableOptions{}); strings.Contains(report, "same text") {
		t.Errorf("nothing is the same in both places:\n%s", report)
	}
}

// An escape whose code is the number of a field is no field.
func TestEscapesAreNoFields(t *testing.T) {
	var keys []string
	for i := range 3 {
		for j := range 10 {
			keys = append(keys, fmt.Sprintf("a\x01b-%d-%02d-\x02.bin", i+1, j))
		}
	}
	const want = `a\u{1}b-{1,2,3}-{00..09}-\u{2}.bin`
	s, report := reportOf(t, keys, 10, TableOptions{Values: true})
	wantLines(t, report, "  "+want+"\n", `e.g. a\u{1}b-1-00-\u{2}.bin`)
	var out strings.Builder
	if err := WriteExplain(&out, s, "x"); err != nil {
		t.Fatal(err)
	}
	wantLines(t, out.String(), want)
	if s.Top[0].Template != `a\u{1}b-{1}-{2}-\u{2}.bin` || s.Top[0].Display() != want {
		t.Errorf("%s, displayed %s", s.Top[0].Template, s.Top[0].Display())
	}

	_, report = reportOf(t, spell(`f\%02d.dat`, numbers(1, 30)...), 10, TableOptions{})
	wantLines(t, report, `  f\\{01..30}.dat`+"\n")
}

// FuzzDisplay reads a row's display back into its literals and fields, whatever
// the literals hold: the characters whose codes are the numbers of the row's
// fields first of all.
func FuzzDisplay(f *testing.F) {
	f.Add("a", "b", "c")
	f.Add("\x01{1}", `\u{2}\`, "}\xff{3")
	f.Add("{", `\`, "\u202e {suffix}")
	written := regexp.MustCompile(`(?s)\\(?:[ux]\{[0-9A-F]+\}|.)|\{[^{}]*\}|.`)
	f.Fuzz(func(t *testing.T, a, b, c string) {
		const fields = 12
		codes := ""
		for n := range fields {
			codes += string(rune(n + 1))
		}
		var row Row
		var want []string
		var template strings.Builder
		literal := func(s string) {
			template.WriteString(termtext.Name(s))
			want = append(want, termtext.Name(s))
		}
		for n := range fields {
			literal([]string{a, b, c}[n%3] + codes)
			fmt.Fprintf(&template, "{%d}", n+1)
			field := Evidence{Position: n, Type: "COUNTER", Complete: true, Multiple: true, Min: strconv.Itoa(100 * n), Max: strconv.Itoa(100*n + 99)}
			field.Statistics = &FieldStatistics{Distinct: 100, Range: "complete", Missing: new(int64)}
			shown := fmt.Sprintf("{%d..%d}", 100*n, 100*n+99)
			switch n {
			case 3:
				shown = "{A=300..399}"
			case 7:
				field.SameAsField, shown = 4, "{=A}"
			}
			row.Fields = append(row.Fields, field)
			want = append(want, shown)
		}
		literal(c + codes + a)
		row.Template = template.String()

		var got []string
		text := ""
		for _, token := range written.FindAllString(row.Display(), -1) {
			if token[0] == '{' {
				got = append(got, text, token)
				text = ""
				continue
			}
			text += token
		}
		if got = append(got, text); !slices.Equal(got, want) {
			t.Errorf("%s\nis displayed as %s", row.Template, row.Display())
		}
	})
}

// Dates are dates in a folder's name as in a file's.
func TestDatesInFolderNames(t *testing.T) {
	days := []any{"20240226", "20240227", "20240228", "20240301", "20240302", "20240303"}
	for _, format := range []string{"f-%s.bin", "dir-%s/x.csv", "%s/x.csv", "dt=%s/x.csv", "dir-%s/%[1]s.csv"} {
		s, report := reportOf(t, spell(format, days...), 10, TableOptions{Values: true})
		wantLines(t, report, "6 dates in 20240226..20240303, 1 missing: 20240229")
		if f := s.Top[0].Fields[0]; f.Type != "DATE_COMPACT" || f.Statistics.IntegerSpan != "7" {
			t.Errorf("%s: field %+v of span %s", format, f, f.Statistics.IntegerSpan)
		}
		var rows []Example
		for _, key := range spell(format, days...) {
			rows = append(rows, Example{Key: key, Size: 10})
		}
		verifyOracle(t, rows)
	}
	s, _ := reportOf(t, spell("dir-%s/x.csv", append(days, "20241301")...), 10, TableOptions{})
	if f := s.Top[0].Fields[0]; f.Type != "COUNTER" {
		t.Errorf("a number that is no date is one: %+v", f)
	}
}

// Every gap claimed is named or shown by example, and four values can have one.
func TestGapsAreNamed(t *testing.T) {
	for _, c := range []struct {
		values []any
		line   string
	}{
		{[]any{1, 2, 4, 5}, "4 values in 1..5, 1 missing: 3 ·"},
		{[]any{1, 2, 4}, "3 values in 1..4 ·"},
		{[]any{1, 3, 5, 7}, "4 values in 1..7 ·"},
		{slices.DeleteFunc(numbers(1, 40), func(v any) bool { return slices.Contains([]any{3, 5, 7, 9, 11, 13}, v) }), "34 values in 1..40, 6 missing, e.g. 3, 5, 7, 9, 11 ·"},
	} {
		_, report := reportOf(t, spell("f-%d.bin", c.values...), 10, TableOptions{Values: true})
		wantLines(t, report, "  "+c.line)
	}
}

// A path is compared up to 31 folders deep, and the report says so.
func TestDepthLimitIsStatedAsItIs(t *testing.T) {
	deep := func(folders int) string { return strings.Repeat("d/", folders) + "f" }
	s, report := reportOf(t, append(spell("f-%d.bin", numbers(1, 9)...), deep(31), deep(32)), 10, TableOptions{})
	if s.Outside.Skipped != 1 {
		t.Errorf("%d names skipped", s.Outside.Skipped)
	}
	wantLines(t, report, "over 31 folders deep")
}

// No line of a narrow report loses a figure.
func TestNarrowReportsKeepFigures(t *testing.T) {
	var grid, reads []string
	for run := range 256 {
		for step := range 2 {
			if run > 0 || step > 0 {
				grid = append(grid, fmt.Sprintf("run-%03d/step-%02d.bin", run, step+10))
			}
		}
	}
	for i := range 60 {
		for _, ending := range []string{"", ".crai"} {
			reads = append(reads, fmt.Sprintf("genomes/s%02d/reads.cram%s", i, ending))
		}
	}
	for _, width := range []int{40, 50, 60} {
		_, report := reportOf(t, grid, 4096, TableOptions{Width: width, Values: true})
		words := strings.Join(strings.Fields(report), " ")
		wantLines(t, words, "511 of 512 possible combinations", "511 files (100%)", "2.0 MiB (100%)", "from 511 sampled names")
		_, report = reportOf(t, reads, 4096, TableOptions{Width: width})
		words = strings.Join(strings.Fields(report), " ")
		wantLines(t, words, ".cram 60 files", ".cram.crai 60 files")
		if n := strings.Count(words, "240.0 KiB"); n != 2 {
			t.Errorf("%d of 2 sizes at %d columns:\n%s", n, width, report)
		}
	}
}

// The listing of testdata/sampler/main.json has names with braces, which the
// release that wrote it compared with no pattern. This one finds theirs.
func TestSamplerListingWithBraces(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "sampler", "main.json"))
	if err != nil {
		t.Fatal(err)
	}
	var prev goldenRecord
	if err := json.Unmarshal(data, &prev); err != nil {
		t.Fatal(err)
	}
	var old struct {
		Top []struct {
			Measure struct {
				Files int64 `json:"file_count"`
			} `json:"measure"`
		} `json:"top"`
	}
	if err := json.Unmarshal(prev.Compute, &old); err != nil {
		t.Fatal(err)
	}
	var files int64
	for _, row := range old.Top {
		files += row.Measure.Files
	}
	s, err := Compute(t.Context(), fromRows(goldenListing()))
	if err != nil {
		t.Fatal(err)
	}
	if files != 399 || s.Matched.Count != 466 || len(s.Top) != 2 || s.Top[0].Template != "set-{1}/part-{2}.csv" || s.Top[0].Measure.Count != 399 || s.Top[1].Template != `set-{1}/\{part\}-{2}.csv` || s.Top[1].Measure.Count != 67 {
		t.Errorf("%d files in the patterns before, %d now, in %q", files, s.Matched.Count, templates(s.Top))
	}
}

// NextPrefix is the folder that holds the most of what the report leaves out,
// among those whose own answer would show a pattern that this one does not.
func TestNextPrefixHasMoreToFind(t *testing.T) {
	next := func(prefix string) string { return "look " + prefix }
	listing := func(folders map[string][]string, sizes map[string]int64) []Example {
		var rows []Example
		for folder, names := range folders {
			for _, name := range names {
				rows = append(rows, Example{Key: folder + "/" + name, Size: sizes[folder]})
			}
		}
		slices.SortFunc(rows, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
		return rows
	}
	// The names of n patterns of 3 files each.
	kinds := func(first, n int) []string {
		var names []string
		for i := first; i < first+n; i++ {
			for j := range 3 {
				names = append(names, fmt.Sprintf("%s-%d.dat", word(i), j+1))
			}
		}
		return names
	}
	unrelated := []string{"alpha.cfg", "bravo.ini", "charlie.toml", "delta.yaml", "echo.json", "foxtrot.xml", "golf.txt", "hotel.md"}
	for _, c := range []struct {
		name    string
		folders map[string][]string
		sizes   map[string]int64
		abstain bool
		want    string
	}{
		{"the largest has unrelated files", map[string][]string{"big": unrelated[:3], "runs": spell("run-%03d.bin", numbers(1, 40)...)},
			map[string]int64{"big": 1000, "runs": 300}, false, ""},
		{"the patterns are printed already", map[string][]string{"big": unrelated, "small": spell("run-%d.bin", 1, 2, 3)},
			map[string]int64{"big": 1000, "small": 10}, true, ""},
		{"patterns are left out", map[string][]string{"big": unrelated, "many": kinds(0, 6), "more": kinds(6, 4), "misc": {"x.a", "y.b", "z.c", "u.d", "v.e", "w.f", "q.g", "r.h", "s.i", "t.j", "k.l", "l.m", "m.n", "n.o", "o.p", "p.q", "aa.r", "bb.s", "cc.t", "dd.u", "ee.v", "ff.w", "gg.x", "hh.y", "ii.z"}},
			map[string]int64{"big": 1000, "many": 50, "more": 20, "misc": 1}, true, "many/"},
	} {
		s, lines := writeReport(t, listing(c.folders, c.sizes), TableOptions{NextCommand: next, Width: 80})
		report := strings.Join(lines, "\n")
		if s.Abstain != c.abstain || s.NextPrefix != c.want {
			t.Errorf("%s: abstain %t, next %q, want %q:\n%s", c.name, s.Abstain, s.NextPrefix, c.want, report)
		}
		if got := strings.Contains(report, "Next:"); got != (c.want != "") || got && !strings.Contains(report, "\n  Next: look "+c.want+"\n") {
			t.Errorf("%s: %s", c.name, report)
		}
	}
}

func TestNoHeader(t *testing.T) {
	heads := []string{"FILES", "SIZE", "PATTERN", "FOLDER", "SHARE", "BYTES%"}
	check := func(report func(TableOptions) string) {
		t.Helper()
		with, without := strings.Split(report(TableOptions{}), "\n"), strings.Split(report(TableOptions{NoHeader: true}), "\n")
		kept := slices.DeleteFunc(slices.Clone(with), func(line string) bool {
			return slices.ContainsFunc(heads, func(head string) bool { return strings.Contains(line, head) })
		})
		if len(kept) == len(with) || !slices.Equal(kept, without) {
			t.Errorf("with heads:\n%s\nwithout:\n%s", strings.Join(with, "\n"), strings.Join(without, "\n"))
		}
	}
	for _, name := range []string{"release", "1000G_2504_high_coverage"} {
		s, err := Compute(t.Context(), tsvScan(name))
		if err != nil {
			t.Fatal(err)
		}
		check(func(options TableOptions) string {
			var out strings.Builder
			for _, full := range []bool{false, true} {
				options.Full = full
				if err := WriteTable(&out, s, "fixture:", "fixture", options); err != nil {
					t.Fatal(err)
				}
			}
			return out.String()
		})
	}
	for _, size := range []int64{10, UnknownLength} {
		sampler := NewSampler(16)
		for i := range 50 {
			if err := sampler.Add(fmt.Sprintf("part-%03d.csv", i), size); err != nil {
				t.Fatal(err)
			}
		}
		rules, err := Learn(t.Context(), sampler, "")
		if err != nil {
			t.Fatal(err)
		}
		s, err := rules.Summarize(t.Context(), sampler)
		if err != nil {
			t.Fatal(err)
		}
		check(func(options TableOptions) string {
			var out strings.Builder
			if err := WriteTable(&out, s, "fixture:", "fixture", options); err != nil {
				t.Fatal(err)
			}
			return out.String()
		})
	}
}

// The line of more folders than the answer lists ends in the caller's command,
// whole at every width, or suggests none.
func TestMoreFoldersThanListed(t *testing.T) {
	var keys []string
	for i := range 42 {
		keys = append(keys, fmt.Sprintf("folder-%02d/%s.%s", i, word(i), word(100+i)))
	}
	const command = "usage 'an archive/of runs' --by-size"
	for _, width := range []int{0, 30, 40, 60, 80} {
		_, report := reportOf(t, keys, 100, TableOptions{Width: width, FolderSizes: command})
		words := strings.Join(strings.Fields(report), " ")
		wantLines(t, words, "More than 32 folders here. To list them by size: "+command)
		if !strings.Contains(report, " "+command+"\n") {
			t.Errorf("the command is broken at %d columns:\n%s", width, report)
		}
		_, report = reportOf(t, keys, 100, TableOptions{Width: width})
		if !strings.Contains(report, "More than 32 folders here.\n") || strings.Contains(report, "To list") {
			t.Errorf("a command is suggested that the caller did not give:\n%s", report)
		}
	}
}

// docs/json.md gives an expression that reads the fields out of a template,
// whatever the names around them hold.
func TestDocumentedExpressionReadsTemplates(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("docs", "json.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(doc), "In Go, `")
	expression, _, closed := strings.Cut(rest, "`")
	if !ok || !closed {
		t.Fatal("docs/json.md has no expression")
	}
	fields := regexp.MustCompile(expression)
	for _, prefix := range []string{"plain-", "{1}-", `a\{2}-`, "a\n{3}-", `u{41}\-`, `\\u-`, "x{FF}-", "a\x01b\x02-"} {
		var keys []string
		for i := range 12 {
			keys = append(keys, fmt.Sprintf("%s%02d_%03d.bin", prefix, i, 7*i))
		}
		s, _ := reportOf(t, keys, 1, TableOptions{})
		if len(s.Top) != 1 {
			t.Fatalf("%q: %d patterns", prefix, len(s.Top))
		}
		var got []string
		for _, match := range fields.FindAllStringSubmatch(s.Top[0].Template, -1) {
			if match[1] != "" {
				got = append(got, match[1])
			}
		}
		if !slices.Equal(got, []string{"1", "2"}) {
			t.Errorf("%q: fields %q of %s", prefix, got, s.Top[0].Template)
		}
	}
}

// A file is shared where its path, with its folder's name taken out wherever
// that is, recurs in another folder.
func TestRepeatedFoldersNamedAnywhere(t *testing.T) {
	samples := strings.Fields("alpha beta gamma delta omega sigma kappa theta")
	each := func(folders []string, files ...string) []string {
		var keys []string
		for _, folder := range folders {
			for _, file := range files {
				keys = append(keys, folder+"/"+strings.ReplaceAll(file, "*", folder))
			}
		}
		return keys
	}
	var numbered []string
	for i, folder := range samples[:4] {
		for j, ext := range strings.Fields("pdf doc jpg xls txt zip") {
			numbered = append(numbered, fmt.Sprintf("%s/%s-%d.%s", folder, folder, 1000+(i*6+j)*7919%9000, ext))
		}
	}
	for _, c := range []struct {
		name   string
		keys   []string
		repeat bool
	}{
		{"modality first", each(samples, "T1_*.nii", "T2_*.nii", "FLAIR_*.nii", "SWI_*.nii", "DWI_*.nii", "ASL_*.nii"), true},
		{"sample first", each(samples[:5], "*.bam", "*.bai", "*.bed", "*.vcf", "*.sam"), true},
		{"sample last", each(samples[:3], "sample_*.bam", "sample_*.bai", "sample_*.bed", "sample_*.vcf", "sample_*.sam"), true},
		{"sample inside", each(samples[:5], "reads_*_R1.fq", "reads_*_R2.fq", "reads_*_qc.fq", "reads_*_log.fq", "reads_*_trim.fq"), true},
		{"sample in a folder's name", each(samples, "star_*/Log.out", "star_*/Aligned.bam", "star_*/SJ.tab", "star_*/Unmapped.fq", "star_*/Reads.tab"), true},
		{"a number of its own in each name", numbered, false},
	} {
		s, report := reportOf(t, c.keys, 10, TableOptions{})
		if c.repeat && (s.Abstain || s.Matched.Count != int64(len(c.keys))) {
			t.Errorf("%s: %d of %d files in patterns:\n%s", c.name, s.Matched.Count, len(c.keys), report)
		}
		if !c.repeat && strings.Contains(report, "paths}") {
			t.Errorf("%s: unrelated files are a repeated folder:\n%s", c.name, report)
		}
	}
}

// A report on working days does not call their weekends missing.
func TestWeekendsAreNoGaps(t *testing.T) {
	days := func(from string, n int, keep func(time.Time) bool) []string {
		first, err := time.Parse(time.DateOnly, from)
		if err != nil {
			t.Fatal(err)
		}
		var keys []string
		for i := range n {
			if day := first.AddDate(0, 0, i); keep(day) {
				keys = append(keys, "db-"+day.Format("20060102")+".dump")
			}
		}
		return keys
	}
	working := func(d time.Time) bool { return d.Weekday() != time.Saturday && d.Weekday() != time.Sunday }
	for _, c := range []struct {
		name string
		keys []string
		want string
	}{
		{"two weeks", days("2024-01-01", 12, working), "10 dates in 20240101..20240112 ·"},
		{"8 of 10 days", days("2024-01-03", 10, working), "8 dates in 20240103..20240112 ·"},
		{"9 of 11 days", days("2024-01-02", 11, working), "9 dates in 20240102..20240112 ·"},
		{"before 1970", days("1969-12-29", 12, working), "10 dates in 19691229..19700109 ·"},
		{"a working day is missing", days("2024-01-01", 12, func(d time.Time) bool { return d.Day() != 3 }), "11 dates in 20240101..20240112, 1 missing: 20240103 ·"},
		{"a weekend day is missing", days("2024-01-01", 12, func(d time.Time) bool { return d.Day() != 7 }), "11 dates in 20240101..20240112, 1 missing: 20240107 ·"},
		{"one week", days("2024-01-01", 5, working), "5 dates in 20240101..20240105, none missing ·"},
	} {
		if _, report := reportOf(t, c.keys, 10, TableOptions{Values: true}); !strings.Contains(report, c.want) {
			t.Errorf("%s: no %q in:\n%s", c.name, c.want, report)
		}
	}
}

// oldAnswer is an answer as another version stored it.
func oldAnswer(t *testing.T, version string) Summary {
	t.Helper()
	s, _ := reportOf(t, []string{"dir-20261231/x", "dir-20270101/x", "dir-20270102/x"}, 10, TableOptions{})
	s.Version = version
	missing := int64(8869)
	f := &s.Top[0].Fields[0]
	f.Type = "COUNTER"
	f.Statistics.IntegerSpan, f.Statistics.Range, f.Statistics.Missing = "8872", "incomplete", &missing
	s.Top[0].PossibleCombinations = 30
	return s
}

// Every way to write an answer leaves out what another version said of gaps and
// combinations, and says that it does.
func TestEveryWriterChecksTheVersion(t *testing.T) {
	for _, c := range []struct{ version, why string }{
		{"sample-frozen-19", "made by an older version of the pattern finder (sample-frozen-19, this one is " + countVersion + ")"},
		{"sample-frozen-1000", "made by another version of the pattern finder (sample-frozen-1000, "},
		{"", "version is unknown"},
	} {
		s := oldAnswer(t, c.version)
		var out strings.Builder
		if err := WriteExplain(&out, s, "fixture"); err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		written := map[string]string{"explain": out.String(), "json": string(data)}
		for _, options := range []TableOptions{{}, {Values: true}, {Full: true}, {Width: 40}} {
			out.Reset()
			if err := WriteTable(&out, s, "fixture", "", options); err != nil {
				t.Fatal(err)
			}
			written[fmt.Sprintf("table %+v", options)] = strings.Join(strings.Fields(out.String()), " ")
		}
		for name, text := range written {
			for _, claim := range []string{"8869", "8,869", "8872", "incomplete", "possible", "possible_combinations"} {
				if strings.Contains(text, claim) {
					t.Errorf("%s of version %q repeats %q:\n%s", name, c.version, claim, text)
				}
			}
			if name == "json" {
				if !strings.Contains(text, `"claims_omitted":true`) {
					t.Errorf("the JSON of version %q does not say so: %s", c.version, text)
				}
			} else if !strings.Contains(text, "Gaps and combinations are left out") || !strings.Contains(text, c.why) {
				t.Errorf("%s of version %q does not say so:\n%s", name, c.version, text)
			}
		}
		if *s.Top[0].Fields[0].Statistics.Missing != 8869 || s.Top[0].PossibleCombinations != 30 {
			t.Error("a writer changed its caller's answer")
		}
	}

	restored, err := RestoreSummary("sample-frozen-19", oldAnswer(t, ""))
	if err != nil || restored.Version != "sample-frozen-19" {
		t.Errorf("version %q: %v", restored.Version, err)
	}
	if _, err := RestoreSummary("", restored); err == nil {
		t.Error("an answer is restored without its version")
	}

	s, report := reportOf(t, []string{"p-1", "p-2", "p-4", "p-5"}, 10, TableOptions{})
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(report, "left out") || strings.Contains(string(data), "claims_omitted") || !strings.Contains(string(data), `"incomplete"`) {
		t.Errorf("an answer of this version:\n%s\n%s", report, data)
	}
}

// Next goes down to where the report leaves something to find.
func TestNextGoesDown(t *testing.T) {
	var deep []string
	for f := range 10 {
		for k := range 30 {
			for i := range 3 {
				deep = append(deep, fmt.Sprintf("%s/%s-%d.dat", word(f), word(100+f*30+k), i+1))
			}
		}
	}
	under := func(prefix string, keys []string, more ...string) []string {
		var out []string
		for _, key := range keys {
			out = append(out, prefix+key)
		}
		return append(out, more...)
	}
	var home []string
	for f := range 10 {
		for i := range 12 {
			home = append(home, fmt.Sprintf("%s/%s.%s", word(f), word(500+f*12+i), word(900+f*12+i)))
		}
	}
	for k := range 9 {
		for i := range 5 {
			home = append(home, fmt.Sprintf("runs/%s-%d.bin", word(1500+k), i))
		}
	}
	for _, c := range []struct {
		name string
		keys []string
		want string
	}{
		{"alone", deep, word(0) + "/"},
		{"one folder down", under("big/", deep), "big/" + word(0) + "/"},
		{"beside a few files", under("big/", deep, "README", "z/notes.txt"), "big/" + word(0) + "/"},
		{"one top folder", under("home/", home), "home/runs/"},
		{"absolute", under("/data/proj/", deep), "/data/proj/" + word(0) + "/"},
		{"an empty component", under("a//", deep), "a//" + word(0) + "/"},
	} {
		_, report := reportOf(t, c.keys, 10, TableOptions{NextCommand: func(prefix string) string { return "look " + prefix }})
		if !strings.Contains(report, "\n  Next: look "+c.want+"\n") {
			t.Errorf("%s: no look at %s:\n%s", c.name, c.want, report)
		}

		// A count on lanes against stored rules says the same.
		sampler := NewSampler(InferenceSampleK)
		for _, key := range c.keys {
			if err := sampler.Add(key, 10); err != nil {
				t.Fatal(err)
			}
		}
		learned, err := Learn(t.Context(), sampler, "")
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(learned)
		if err != nil {
			t.Fatal(err)
		}
		var rules Rules
		if err := json.Unmarshal(data, &rules); err != nil {
			t.Fatal(err)
		}
		count := rules.Count(UnknownCount)
		lanes := []*CountLane{count.Lane(), count.Lane(), count.Lane()}
		var tally ScopeTally
		for i, key := range c.keys {
			if err := errors.Join(lanes[i%3].Add(key, 10), tally.Add(key, 10)); err != nil {
				t.Fatal(err)
			}
		}
		s, err := count.Summary(t.Context(), tally.Figures())
		if err != nil || s.NextPrefix != c.want {
			t.Errorf("%s: next %q on lanes, want %q (%v)", c.name, s.NextPrefix, c.want, err)
		}
	}
	// A first folder with an empty name can be the one to look at.
	loose := make([]string, 0, 40)
	for i := range 40 {
		loose = append(loose, fmt.Sprintf("other/%s.%s", word(2000+i), word(3000+i)))
	}
	var kinds []string
	for k := range 9 {
		for i := range 5 {
			kinds = append(kinds, fmt.Sprintf("/%s-%d.bin", word(1500+k), i))
		}
	}
	s, report := reportOf(t, append(loose, kinds...), 10, TableOptions{NextCommand: func(prefix string) string { return "look " + prefix }})
	if s.NextPrefix != "/" || !strings.Contains(report, "\n  Next: look /\n") {
		t.Errorf("next %q:\n%s", s.NextPrefix, report)
	}
}

// A line that is too wide breaks between its phrases, and never between a
// number and its unit.
func TestLinesBreakBetweenPhrases(t *testing.T) {
	var keys []string
	for i := range 3000 {
		keys = append(keys, fmt.Sprintf("part-%05d.csv", i))
	}
	_, report := reportOf(t, keys, 299, TableOptions{Width: 40, Values: true})
	wantLines(t, report, "more than 256 values\n")
	for _, width := range []int{30, 34, 40, 46, 52} {
		_, report := reportOf(t, keys, 299, TableOptions{Width: width, Values: true})
		for _, line := range strings.Split(report, "\n") {
			fields := strings.Fields(line)
			if len(fields) > 0 && slices.Contains([]string{"B", "KiB", "MiB", "files", "file", "values"}, fields[0]) {
				t.Errorf("a number and its unit are apart at %d columns:\n%s", width, report)
			}
		}
	}
}

// An estimate reads the dates of folder names as a count does.
func TestEstimatesReadDatesInFolderNames(t *testing.T) {
	sampler := NewSampler(64)
	first := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range 200 {
		if err := sampler.Add("dir-"+first.AddDate(0, 0, i).Format("20060102")+"/x.csv", 10); err != nil {
			t.Fatal(err)
		}
	}
	rules, err := Learn(t.Context(), sampler, "")
	if err != nil {
		t.Fatal(err)
	}
	s, err := rules.Summarize(t.Context(), sampler)
	if err != nil {
		t.Fatal(err)
	}
	if s.Inference.Estimate == nil || len(s.Top) != 1 || s.Top[0].Fields[0].Type != "DATE_COMPACT" {
		t.Errorf("%+v", s.Top)
	}
}

// A grid too large to check says so.
func TestLargeGridsSayTheyAreUnchecked(t *testing.T) {
	grid := func(leave int) []string {
		var keys []string
		for a := range 100 {
			for b := range 100 {
				for c := range 10 {
					if len(keys) != leave || leave < 0 {
						keys = append(keys, fmt.Sprintf("run-%03d/step-%03d/rank-%02d.bin", a, b, c))
					} else {
						leave = -1
					}
				}
			}
		}
		return keys
	}
	s, report := reportOf(t, grid(500), 10, TableOptions{})
	wantLines(t, report, "at most 99,999 of 100,000 possible combinations")
	if row := s.Top[0]; row.Combinations != 0 || row.PossibleCombinations != 100000 {
		t.Errorf("%d of %d", row.Combinations, row.PossibleCombinations)
	}
	_, report = reportOf(t, grid(-1), 10, TableOptions{})
	wantLines(t, report, "100,000 possible combinations, too many to check")
}
