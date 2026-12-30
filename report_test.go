// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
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
		{"many gaps", spell("part-%05d.bin", without(numbers(0, 119), 3, 9, 20, 53, 54, 55)...), "114 values in 00000..00119, 6 missing", "incomplete", 6, nil},
		{"mixed padding", append(spell("f-%d.txt", 1, 2, 3), spell("f-%02d.txt", 1, 2, 3)...), "6 spellings of 3 numbers in 01..3, none missing", "complete", 0, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, report := reportOf(t, c.keys, 10, TableOptions{Values: true})
			wantLines(t, report, "  "+c.line)
			if c.missing < 0 && strings.Contains(report, "missing") {
				t.Errorf("a gap is claimed:\n%s", report)
			}
			st := s.Top[0].Fields[0].Statistics
			if st.Range != c.status || (st.Missing == nil) != (c.missing < 0) || st.Missing != nil && *st.Missing != c.missing || !slices.Equal(st.MissingValues, c.gaps) {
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
	s.Top[0].Fields[0].Statistics.Numbers = 0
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
	if s.Top[0].Combinations != 1240 {
		t.Errorf("combinations = %d", s.Top[0].Combinations)
	}

	// A client that rebuilds the answer's rows without the count is told too.
	s.Top[0].Combinations = 0
	var out strings.Builder
	if err := WriteTable(&out, s, "ckpt", "fixture", TableOptions{}); err != nil {
		t.Fatal(err)
	}
	wantLines(t, out.String(), "1,203 of 1,240 possible combinations")

	for run := 4; run <= 40; run++ {
		keys = append(keys, fmt.Sprintf("run-031/step-%04d.ckpt", run))
	}
	if _, report := reportOf(t, keys, 10, TableOptions{Values: true}); strings.Contains(report, "possible") {
		t.Errorf("a full product is called partial:\n%s", report)
	}

	// Each ending is measured on its own.
	var pairs []string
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
	wantLines(t, report, "Outside the pattern: 3 files · 30 B · 3 names not compared (over 1,024 bytes, over 32 folders deep, or not a file name)")
}

// Files that merely have names of like shapes are no repeated folder: they
// count as outside, so that the answer abstains.
func TestUnrelatedFilesAreNoRepeatedFolder(t *testing.T) {
	var keys []string
	for _, folder := range []string{"alpha", "beta", "gamma"} {
		for _, ext := range []string{"docx", "pdf", "txt", "xls", "md"} {
			keys = append(keys, fmt.Sprintf("%s/unique_%s_%s_doc.%s", folder, folder, ext, ext))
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
				var out strings.Builder
				if err := WriteTable(&out, s, name, "fixture", TableOptions{Width: width, Values: values, View: ViewLayouts}); err != nil {
					t.Fatal(err)
				}
				report := out.String()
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
			for _, view := range []View{ViewAuto, ViewLayouts, ViewFolders} {
				options.Width, options.View = width, view
				for _, name := range []string{"all", "technical", "phase3"} {
					if err := WriteTable(&out, pinnedSummary(t, name), name, "fixture", options); err != nil {
						t.Fatal(err)
					}
				}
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
	for _, view := range []View{ViewLayouts, ViewFolders} {
		_, lines := writeReport(t, rows, TableOptions{View: view, UnknownSize: "—", ShowOutside: 2})
		if got := strings.Join(lines, "\n"); strings.Contains(got, "unknown") || !strings.Contains(got, "          5           —  a/") {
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
