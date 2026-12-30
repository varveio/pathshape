// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// A line too wide loses whole components from its middle to one …,
// keeping its first component and its file name, and is cut at its end
// only when that is not enough.
func TestFitKeepsFirstAndLastComponents(t *testing.T) {
	title := "phase3/data/HG00096/sequence_read/SRR062634_1.filt.fastq.gz"
	if got := fit(title, 40); got != "phase3/data/…/SRR062634_1.filt.fastq.gz" {
		t.Errorf("fit = %q", got)
	}
	if got := fit(title, 20); got != "phase3/…/SRR062634_…" || cells(got) != 20 {
		t.Errorf("fit = %q", got)
	}
	if got := fit(title, len(title)); got != title {
		t.Errorf("a line that fits changed: %q", got)
	}
}

func TestFoldedFieldCardinalityIsPerSuffix(t *testing.T) {
	names := strings.Fields("amber azure beige black brown coral green ivory lilac ochre peach white")
	r, err := Compute(context.Background(), func(add func(string, int64) error) error {
		for i, name := range names {
			ext := ".bam"
			if i >= len(names)/2 {
				ext = ".bam.bai"
			}
			for _, n := range []string{"10", "11"} {
				if err := add(name+"/part-"+n+ext, 1); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	groups := tableGroups(r.Top)
	if len(groups) != 1 || len(groups[0].rows) != 2 {
		t.Fatalf("unexpected groups: %v", groups)
	}
	if got := groups[0].display(0); got != "per suffix: {name · 6 values}/part-{10,11}{.bam,.bam.bai}" {
		t.Fatalf("12 distinct directories across the group: %s", got)
	}

	// Each part is in 12 files of the group and 6 of each suffix, which
	// the lines name.
	var out strings.Builder
	if err := WriteTable(&out, r, "fixture", "fixture", TableOptions{Values: true}); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"         24        24 B  per suffix: {name · 6 values}/part-{10,11}{.bam,.bam.bai}\n",
		"\n                in the .bam files:\n",
		"\n                {10,11}            number  2 values in 10..11, none missing · 6 files each\n",
	} {
		if !strings.Contains(out.String(), line) {
			t.Fatalf("missing %q in %s", line, out.String())
		}
	}
}

func TestGroupRetainsMemberSpelling(t *testing.T) {
	dir := strings.Repeat("z", 104)
	r, err := Compute(context.Background(), func(add func(string, int64) error) error {
		for _, n := range []string{"10", "11", "12"} {
			for _, ext := range []string{".bam", ".bam.bai"} {
				if err := add(dir+"/.bam 777 files · 9 PB | part-"+n+ext, 1); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	groups := tableGroups(r.Top)
	if len(groups) != 1 || len(groups[0].rows) != 2 {
		t.Fatalf("unexpected groups: %v", groups)
	}
	if got := groups[0].display(0); got != "per suffix: "+dir+"/.bam 777 files · 9 PB | part-{10,11,12}{.bam,.bam.bai}" {
		t.Fatalf("group lost its template: %q", got)
	}
}

func TestFieldProfile(t *testing.T) {
	keys := []Example{{Key: "chrom11-run01.csv", Size: 1}, {Key: "chrom20-run01.csv", Size: 1}, {Key: "chrom20-run02.csv", Size: 1}}
	s, err := Compute(context.Background(), fromRows(keys))
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := WriteTable(&out, s, "chrom", "fixture", TableOptions{Values: true}); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"  chrom{11,20}-run{01,02}.csv\n", "\n                {11,20}  number  2 values in 11..20 · commonest 20 (2 files), 11 (1 file)\n"} {
		if !strings.Contains(out.String(), line) {
			t.Fatalf("missing %q in %s", line, out.String())
		}
	}
}

func TestWriteTableOneObservedPath(t *testing.T) {
	m := Measure{Count: 1, Size: 17}
	s := Summary{
		Total: m, Matched: m, Inference: Inference{SampleSize: new(int64(1))},
		Top: []Row{{Template: "part-{1}", Measure: m, Examples: []string{"part-11"}}},
	}

	var out strings.Builder
	if err := WriteTable(&out, s, "archive:", "fixture", TableOptions{}); err != nil {
		t.Fatal(err)
	}
	const want = "          1        17 B  part-11"
	if !slices.Contains(strings.Split(out.String(), "\n"), want) {
		t.Errorf("missing whole row %q in:\n%s", want, out.String())
	}
}

// The summary note's --values example: one line for each field that
// varies, named by its brace, and the files of each value where every
// value has as many.
func TestFieldLinesOfARegularLayout(t *testing.T) {
	var keys []Example
	for year := 2024; year <= 2026; year++ {
		for month := 1; month <= 12; month++ {
			for day := 1; day <= 28; day++ {
				for hour := range 24 {
					keys = append(keys, Example{Key: fmt.Sprintf("logs/%d/%02d/%02d/app-%02d.log.gz", year, month, day, hour), Size: 1})
				}
			}
		}
	}
	_, lines := writeReport(t, keys, TableOptions{Values: true})

	at := slices.Index(lines, "     24,192    23.6 KiB  logs/{2024,2025,2026}/{01..12}/{01..28}/app-{00..23}.log.gz")
	want := []string{
		"                {2024,2025,2026}  year    3 values in 2024..2026, none missing · 8,064 files each",
		"                {01..12}          number  12 values in 01..12, none missing · 2,016 files each",
		"                {01..28}          number  28 values in 01..28, none missing · 864 files each",
		"                {00..23}          number  24 values in 00..23, none missing · 1,008 files each",
	}
	if at < 0 || len(lines) < at+5 || !slices.Equal(lines[at+1:at+5], want) {
		t.Fatalf("want the row and under it:\n%s\nin:\n%s", strings.Join(want, "\n"), strings.Join(lines, "\n"))
	}
}

// The full report prints every group and fits no line, and a forced view is printed
// whatever the layouts hold.
func TestFullAndForcedViews(t *testing.T) {
	high, err := Compute(context.Background(), tsvScan("1000G_2504_high_coverage"))
	if err != nil {
		t.Fatal(err)
	}
	release, err := Compute(context.Background(), tsvScan("release"))
	if err != nil {
		t.Fatal(err)
	}
	report := func(s Summary, options TableOptions) string {
		var out strings.Builder
		if err := WriteTable(&out, s, "fixture:", "fixture", options); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}

	all := report(high, TableOptions{Width: 80, Full: true})
	if !strings.Contains(all, "\n  9 patterns hold ") || strings.Contains(all, "smaller patterns") || strings.Contains(all, "…") || strings.Contains(all, "{#}") {
		t.Errorf("the full report does not print every group whole:\n%s", all)
	}
	// The folders of an abstained answer follow its layouts in the full
	// report, each once: those with a line of what they leave out are not in
	// the table.
	smallest := "\n          1       256 B  2010_11/\n"
	if got := report(release, TableOptions{Width: 80, Full: true}); !strings.Contains(got, "  PATTERN (largest first)\n") || !strings.Contains(got, "  FOLDER besides those above\n") || !strings.Contains(got, smallest) || strings.Count(got, "\n  20130502/ · ") != 1 || strings.Contains(got, "  20130502/\n") || strings.Contains(got, "smaller folder") {
		t.Errorf("the full report does not show the patterns and every folder where auto shows the folders:\n%s", got)
	}
	if got := report(release, TableOptions{Width: 80, Full: true, View: ViewFolders}); !strings.Contains(got, "  FOLDER\n") || strings.Contains(got, "PATTERN") || strings.Contains(got, "…") || !strings.Contains(got, smallest) || strings.Contains(got, "smaller folder") {
		t.Errorf("the full folders view does not print every folder whole:\n%s", got)
	}

	// release abstains, and its branches are measured against one family
	// at most, not against the layouts the outside line counts.
	if !release.Abstain || len(release.UncoveredBranches) == 0 {
		t.Fatalf("release no longer abstains with branches: %+v", release.UncoveredBranches)
	}
	if got := report(release, TableOptions{View: ViewLayouts}); !strings.Contains(got, "  PATTERN (largest first)\n") || strings.Contains(got, "largest share in") {
		t.Errorf("forced patterns are not printed, or name branches of an abstained answer:\n%s", got)
	}
	if got := report(high, TableOptions{View: ViewFolders}); !strings.Contains(got, "  FOLDER\n") || strings.Contains(got, "PATTERN") {
		t.Errorf("forced folders are not printed:\n%s", got)
	}
}

// A size above 100 PiB, or a share of a size of several EiB, is compared
// with its threshold without overflowing.
func TestThresholdsOfHugeSizes(t *testing.T) {
	const pib, eib = int64(1) << 50, int64(1) << 60
	report := func(s Summary, view View) string {
		var out strings.Builder
		if err := WriteTable(&out, s, "fixture:", "fixture", TableOptions{View: view}); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}

	// One file of 120 PiB is less than 1% of the files and 60% of the
	// bytes: a group and a folder of its own.
	huge := Measure{Count: 1, Size: 120 * pib}
	rest := Measure{Count: 999, Size: 80 * pib}
	s := Summary{
		Total:   plus(huge, rest),
		Matched: plus(huge, rest),
		Top: []Row{
			{Template: "huge/{1}.bin", Measure: huge, Examples: []string{"huge/a.bin"}},
			{Template: "rest/part-{1}.bin", Measure: rest, Examples: []string{"rest/part-1.bin"}},
		},
		Folders: []NamedMeasure{{Name: "huge", Measure: huge}, {Name: "rest", Measure: rest}},
	}
	if got := report(s, ViewLayouts); !strings.Contains(got, "  huge/a.bin\n") || strings.Contains(got, "smaller") {
		t.Errorf("a pattern of 60%% of the bytes is not selected:\n%s", got)
	}
	if got := report(s, ViewFolders); !strings.Contains(got, "  huge/\n") || strings.Contains(got, "smaller") {
		t.Errorf("a folder of 60%% of the bytes is not listed:\n%s", got)
	}

	// A layout of 2 EiB is a third of 6 EiB, and a file of 4 EiB two
	// thirds of it.
	row := Measure{Count: 1000, Size: 2 * eib}
	file := Measure{Count: 1, Size: 4 * eib}
	s = Summary{
		Total:   plus(row, file),
		Matched: row,
		Top:     []Row{{Template: "rest/part-{1}.bin", Measure: row, Examples: []string{"rest/part-1.bin"}}},
		Outside: OutsideSummary{Measure: file},
		Largest: []Example{{Key: "dump.tar", Size: file.Size}},
	}
	got := report(s, ViewAuto)
	if !strings.Contains(got, "\n  1 pattern holds 1,000 files (>99%) · 2.0 EiB (33%)\n") || !strings.Contains(got, "\n  One file is 67% of the bytes: dump.tar (4.0 EiB)\n") {
		t.Errorf("a pattern of a third of the bytes or a file of two thirds is missed:\n%s", got)
	}
}

// A group under 1% of the files and of the bytes goes to the rest, with a
// total that is no multiple of 100: 1 file of 150 is less than 1%, so 1%
// of 150 rounds up to 2. The rest counts it.
func TestAGroupUnderOnePercentGoesToTheRest(t *testing.T) {
	small := Measure{Count: 1, Size: 1}
	big := Measure{Count: 149, Size: 149}
	s := Summary{
		Total:   plus(small, big),
		Matched: plus(small, big),
		Top: []Row{
			{Template: "big/part-{1}.bin", Measure: big, Examples: []string{"big/part-1.bin"}},
			{Template: "small/{1}.bin", Measure: small, Examples: []string{"small/a.bin"}},
		},
	}
	var out strings.Builder
	if err := WriteTable(&out, s, "fixture:", "fixture", TableOptions{View: ViewLayouts}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if strings.Contains(got, "small/a.bin") || !strings.Contains(got, "big/part-1.bin") {
		t.Errorf("a group of 1 file of 150 has a line of its own:\n%s", got)
	}
	if !strings.Contains(got, "+ 1 smaller pattern · 1 file · 1 B ·") {
		t.Errorf("the rest does not count the group of 1 file:\n%s", got)
	}
}

// Where the patterns do not sum TARGET up, the three printed above the
// folders are the largest, whatever their place in the answer, and a
// pattern under 1% is printed when it is among them.
func TestTheFallbackPrintsTheLargestPatterns(t *testing.T) {
	row := func(name string, files, size int64) Row {
		return Row{Template: name + "/f-{1}.bin", Measure: Measure{Count: files, Size: size}, Examples: []string{name + "/f-1.bin"}}
	}
	s := Summary{
		Abstain: true,
		Total:   Measure{Count: 1000, Size: 100000},
		Matched: Measure{Count: 33, Size: 5330},
		Top:     []Row{row("a", 6, 60), row("b", 6, 60), row("c", 6, 60), row("tiny", 5, 150), row("d", 10, 5000)},
	}
	var out strings.Builder
	if err := WriteTable(&out, s, "fixture:", "fixture", TableOptions{}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	d, tiny, a := strings.Index(got, "d/f-{"), strings.Index(got, "tiny/f-{"), strings.Index(got, "a/f-{")
	if d < 0 || tiny < d || a < tiny || strings.Contains(got, "b/f-{") || strings.Contains(got, "c/f-{") {
		t.Errorf("the three largest patterns are not printed largest first:\n%s", got)
	}
	if !strings.Contains(got, "+ 2 smaller patterns · 12 files · 120 B ·") {
		t.Errorf("the rest does not count the two smallest patterns:\n%s", got)
	}
}

// The suggested command is never cut nor left out: one wider than the terminal
// has a line of its own.
func TestNextIsAlwaysWhole(t *testing.T) {
	var keys []Example
	for n := range 40 {
		keys = append(keys, Example{Key: fmt.Sprintf("runs/run-%03d.bin", n), Size: 10})
	}
	long := strings.Repeat("a", 40) + " " + strings.Repeat("b", 40)
	keys = append(keys, Example{Key: long + "/x.txt", Size: 50}, Example{Key: long + "/y.csv", Size: 60})
	command := "pathshape 'archive/runs/" + long + "/'"
	options := TableOptions{Width: 80, FolderCommand: func(string) string { return command }}

	_, lines := writeReport(t, keys, options)
	at := slices.Index(lines, "  Next:")
	if at < 0 || at+1 >= len(lines) || lines[at+1] != "    "+command {
		t.Errorf("a command wider than the terminal is not printed whole on its own line:\n%s", strings.Join(lines, "\n"))
	}
	options.Full = true
	if _, lines := writeReport(t, keys, options); !slices.Contains(lines, "  Next: "+command) {
		t.Errorf("the full report does not print the command whole:\n%s", strings.Join(lines, "\n"))
	}
}

// A field printed as its one value, outside braces, has no line of values;
// the numbered field beside it keeps its line.
func TestFieldLinesSkipLiteralValues(t *testing.T) {
	var keys []Example
	for n := range 40 {
		keys = append(keys, Example{Key: fmt.Sprintf("day=2026-11-24/part-%03d.csv", n), Size: 1})
	}
	_, lines := writeReport(t, keys, TableOptions{Values: true})

	var details []string
	for _, line := range lines {
		if strings.HasPrefix(line, strings.Repeat(" ", 16)) && !strings.Contains(line, "e.g. ") {
			details = append(details, strings.TrimSpace(line))
		}
	}
	if len(details) != 1 || !strings.HasPrefix(details[0], "{000..039}") {
		t.Errorf("want one line, for the part number, under the pattern; got %q in:\n%s", details, strings.Join(lines, "\n"))
	}
}

// A share or a size is rounded from its integers, not from a float that
// loses the bytes past its 53 bits.
func TestSharesAndSizesRoundExactly(t *testing.T) {
	const k, eib = int64(1) << 54, int64(1) << 60
	shares := []struct {
		n, d int64
		want string
	}{
		{505000000000000001, 1000000000000000000, "51%"},
		{101*k + 1, 200 * k, "51%"},
		{101 * k, 200 * k, "51%"},
		{101*k - 1, 200 * k, "50%"},
	}
	for _, c := range shares {
		if got := share(c.n, c.d); got != c.want {
			t.Errorf("share(%d, %d) = %s, want %s", c.n, c.d, got, c.want)
		}
	}

	sizes := []struct {
		n    int64
		want string
	}{
		{5*eib/4 - 1, "1.2 EiB"},
		{5 * eib / 4, "1.3 EiB"},
	}
	for _, c := range sizes {
		if got := sizeText(c.n); got != c.want {
			t.Errorf("sizeText(%d) = %s, want %s", c.n, got, c.want)
		}
	}
}

// Every value has as many files only where the files of the row divide
// into them: five values of 2^60 files among 23 in 7×2^60 files do not,
// though 23×2^60 wraps to 7×2^60.
func TestEvenValuesDoNotOverflow(t *testing.T) {
	const each = int64(1) << 60
	st := &FieldStatistics{Distinct: 23}
	for n := range 5 {
		st.Top = append(st.Top, ValueFrequency{Value: fmt.Sprint(n), Paths: each})
	}
	detail, values := fieldDetail(Evidence{Statistics: st}, 7*each)
	if strings.Contains(strings.Join(detail, ""), "files each") || len(values) != 5 {
		t.Errorf("fieldDetail = %q, %q; want the commonest values", detail, values)
	}
}

// The reviewers' 1000 Genomes inventory at 80 columns: each suffix
// group keeps its sum on its line and gives the files and the size of each
// ending under it, as main printed them, and the layouts line says how
// many names the rows were learned from, though no sample was capped.
func TestSuffixGroupKeepsEachEndingsFigures(t *testing.T) {
	r, err := Compute(context.Background(), tsvScan("1000G_2504_high_coverage"))
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := WriteTable(&out, r, "1000G", "fixture", TableOptions{Width: 80}); err != nil {
		t.Fatal(err)
	}

	got := out.String()
	for _, line := range []string{
		"\n      5,008    37.6 TiB  per suffix: data/ERR{#}/\n                           {HG,NA}{#}.final{.cram,.cram.crai}\n",
		"\n                .cram 2,504 files · 37.6 TiB | .cram.crai 2,504 files · 3.2 GiB\n",
		"\n  9 patterns hold 6,624 files (99%) · 49.2 TiB (>99%) · from 6,659 sampled names\n",
	} {
		if !strings.Contains(got, line) {
			t.Errorf("missing %q in:\n%s", line, got)
		}
	}
	if r.Inference.Capped {
		t.Errorf("the fixture was capped: %v", r.Inference.Reasons)
	}
}

// Where the two endings do not fit on one line, each has its own.
func TestSuffixGroupMembersWrap(t *testing.T) {
	g := group{
		rows: []Row{
			{Measure: Measure{Count: 2504, Size: 16_489_616_613 * 2504}},
			{Measure: Measure{Count: 2504, Size: 1_389_776 * 2504}},
		},
		suffixes: []string{".cram", ".cram.crai"},
	}
	p := page{width: 60}
	p.members(g, false)
	want := []string{"                .cram 2,504 files · 37.6 TiB", "                .cram.crai 2,504 files · 3.2 GiB"}
	if !slices.Equal(p.lines, want) {
		t.Errorf("members = %q, want %q", p.lines, want)
	}
}

// report1000G is the report of the reviewers' 1000 Genomes inventory with
// options, and its lines.
func report1000G(t *testing.T, options TableOptions) (string, []string) {
	t.Helper()
	r, err := Compute(context.Background(), tsvScan("1000G_2504_high_coverage"))
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := WriteTable(&out, r, "1000G_2504_high_coverage", "2026-11-24 03:10 UTC", options); err != nil {
		t.Fatal(err)
	}
	return out.String(), strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
}

// Rule (a): the coverage line counts every layout of the answer, those
// folded into one line included, in files and in bytes.
func TestCoverageCountsEveryLayout(t *testing.T) {
	for _, width := range []int{60, 80} {
		got, _ := report1000G(t, TableOptions{Width: width})
		if !strings.Contains(got, "\n  9 patterns hold 6,624 files (99%) · 49.2 TiB (>99%)") {
			t.Errorf("at %d columns, no coverage of all 9 patterns:\n%s", width, got)
		}
	}
}

// Rule (b): the line that folds the small layouts says how many, their
// files and their bytes, and the flag that shows them.
func TestFoldedLayoutsLineNamesItsFigures(t *testing.T) {
	for width, want := range map[int]string{
		60: "\n  + 6 smaller patterns · 176 files · 76.1 GiB\n    --full shows them\n",
		80: "\n  + 6 smaller patterns · 176 files · 76.1 GiB · --full shows them\n",
	} {
		if got, _ := report1000G(t, TableOptions{Width: width}); !strings.Contains(got, want) {
			t.Errorf("at %d columns, missing %q in:\n%s", width, want, got)
		}
	}
}

// Rule (c): the full report prints every figure of
// this inventory, and its values the fields of every ending.
func TestFullPrintsEveryFigure(t *testing.T) {
	got, _ := report1000G(t, TableOptions{Width: 80, Full: true, Values: true})
	for _, want := range []string{
		"\n  9 patterns hold 6,624 files (99%) · 49.2 TiB (>99%) · from 6,659 sampled names\n",
		"\n                .cram 2,504 files · 37.6 TiB | .cram.crai 2,504 files · 3.2 GiB\n",
		"\n                .cram 698 files · 10.1 TiB | .cram.crai 698 files · 916.5 MiB\n",
		"\n                .gz 22 files · 1.5 TiB | .gz.tbi 22 files · 2.9 MiB\n",
		"\n         22    55.1 GiB  working/",
		"\n                .gz 22 files · 20.3 GiB | .gz.tbi 22 files · 2.6 MiB\n",
		"\n         22   354.1 MiB  working/",
		"\n         22   342.7 MiB  working/",
		"\n         22     8.3 MiB  working/",
		"\n                .gz 22 files · 0 B | .gz.tbi 22 files · 0 B\n",
		"\n  Outside all 9 patterns: 35 files · 80.3 GiB\n",
		"\n  Outside, e.g. 1000G_2504_high_coverage.sequence.index (947.8 KiB), additional_698_related/1000G_698_related_high_coverage.sequence.index (286.1 KiB), additional_698_related/20130606_g1k_3202_samples_ped_population.txt (95.2 KiB), additional_698_related/20200526_1000G_2504plus698_high_cov_data_reuse_README.txt (2.3 KiB), working/20201028_3202_phased/1000G_2020Oct26_NYGC_Phasing_README.pdf (15.8 KiB), working/20201028_3202_phased/1000G_NYGC_phasing_CHANGE_LOG.pdf (30.2 KiB), working/20201028_3202_phased/CCDG_14151_B01_GRM_WGS_2020-08-05_chrX.filtered.eagle2-phased.v2.vcf.gz (0 B), working/20201028_3202_raw_GT_with_annot/20201028_CCDG_14151_B01_GRM_WGS_2020-08-05_chrX.recalibrated_variants.vcf.gz (56.5 GiB)\n",
		"\n                         e.g. data/ERR3239276/NA06985.final.cram\n",
		"\n                in the .cram.crai files:\n",
		"\n                Field 1 · COUNTER · 22 values in 1..22, none missing · commonest 1 (1 file), 10 (1 file), 11 (1 file), 12 (1 file), 13 (1 file)\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the full report is missing %q in:\n%s", want, got)
		}
	}
}

// Rule (d): at 60 and 80 columns no line is wider than the terminal, no
// number is cut, and a phrase that does not fit starts a line of its own.
func TestNoNumberIsCut(t *testing.T) {
	cut := regexp.MustCompile(`[0-9]…`)
	for _, width := range []int{60, 80} {
		got, lines := report1000G(t, TableOptions{Width: width})
		for _, line := range lines {
			if cells(line) > width || cut.MatchString(line) {
				t.Errorf("at %d columns, line %q", width, line)
			}
		}
		for _, want := range []string{"6,659 files", "from 6,659 sampled names", "--full shows them", "--values shows", "inventory of 2026-11-24 03:10 UTC"} {
			if !strings.Contains(got, want) {
				t.Errorf("at %d columns, %q is cut in:\n%s", width, want, got)
			}
		}
	}

	if got := fit("working/chr{1..22}.vcf", 15); got != "working/chr{…" {
		t.Errorf("fit = %q, want the cut before the number", got)
	}
}

func TestFullReportNamesLargestRepeatedFamilyShare(t *testing.T) {
	s, err := Compute(context.Background(), tsvScan("release"))
	if err != nil {
		t.Fatal(err)
	}

	var out strings.Builder
	if err := WriteTable(&out, s, "release", "fixture", TableOptions{Full: true}); err != nil {
		t.Fatal(err)
	}
	const want = "  Largest repeated family (36% of scope): 20130502/supporting/genotype_likelihoods/shapeit2/ALL.chr{1..22}.phase3_bc_union.20130502.biallelic_svm_snps_indelsAF0.005_svs.gl.vcf.gz"
	if !slices.Contains(strings.Split(out.String(), "\n"), want) {
		t.Fatalf("full report missing %q", want)
	}
}

func TestFullReportShowsCappedImmediateFolders(t *testing.T) {
	var keys []Example
	for i := range 42 {
		keys = append(keys, Example{Key: fmt.Sprintf("folder-%02d/README", i), Size: 100})
	}
	options := TableOptions{Full: true, View: ViewFolders, FolderSizes: "varve du archive:runs"}
	s, lines := writeReport(t, keys, options)
	if !s.FoldersCapped || len(s.Folders) != 32 {
		t.Fatalf("fixture yielded %d folders, capped = %t", len(s.Folders), s.FoldersCapped)
	}

	var folders int
	for _, line := range lines {
		if strings.HasSuffix(line, "/") {
			folders++
		}
	}
	if folders != 32 || !slices.Contains(lines, "          1       100 B  folder-31/") {
		t.Errorf("full report printed %d immediate folders, want 32 including folder-31/", folders)
	}
	if !slices.Contains(lines, "  More than 32 folders here. To list them by size: varve du archive:runs") {
		t.Error("full report missing the folder cap notice")
	}
}

func TestFullFieldReportNamesEvenTopValues(t *testing.T) {
	var keys []Example
	for i := range 8 {
		sample := 3 + 7*i
		for _, chromosome := range []int{11, 20, 22} {
			keys = append(keys, Example{Key: fmt.Sprintf("sample-%04d/sample-%04d.chrom%d.vcf.gz", sample, sample, chromosome), Size: 100})
		}
	}
	_, lines := writeReport(t, keys, TableOptions{Full: true, Values: true, Width: 60})

	const want = " · commonest 0003 (3 files), 0010 (3 files), 0017 (3 files), 0024 (3 files), 0031 (3 files)"
	if !slices.ContainsFunc(lines, func(line string) bool { return strings.HasSuffix(line, want) }) {
		t.Fatalf("full field report missing %q in:\n%s", want, strings.Join(lines, "\n"))
	}
}

func TestComputeNumbersSuffixGroups(t *testing.T) {
	var keys []Example
	for _, n := range []string{"01", "02", "03", "04", "05", "06"} {
		keys = append(keys,
			Example{Key: "reads/sample-" + n + ".bam", Size: 900},
			Example{Key: "reads/sample-" + n + ".bam.bai", Size: 90},
			Example{Key: "logs/run-" + n + ".txt", Size: 10},
		)
	}
	s, err := Compute(context.Background(), fromRows(keys))
	if err != nil {
		t.Fatal(err)
	}

	groups := map[string]int{}
	for _, row := range s.Top {
		groups[row.Template] = row.Group
	}
	want := map[string]int{"reads/sample-{1}.bam": 1, "reads/sample-{1}.bam.bai": 1, "logs/run-{1}.txt": 2}
	if !maps.Equal(groups, want) {
		t.Fatalf("groups = %v, want %v", groups, want)
	}
}

func TestFullFieldReportIncludesLiteralField(t *testing.T) {
	var rows []Example
	for i := 1; i <= 6; i++ {
		rows = append(rows, Example{Key: fmt.Sprintf("day=2026-11-24/run-%02d.txt", i), Size: 15})
	}
	_, lines := writeReport(t, rows, TableOptions{Full: true, Values: true})

	const want = "                Field 1 · DATE_ISO · 1 date, 2026-11-24 · commonest 2026-11-24 (6 files)"
	if !slices.Contains(lines, want) {
		t.Fatalf("full report lacks literal field profile %q:\n%s", want, strings.Join(lines, "\n"))
	}
}

func TestFullEmptyReportIncludesSampleAndGroupCounts(t *testing.T) {
	for _, fields := range []bool{false, true} {
		_, lines := writeReport(t, nil, TableOptions{Full: true, Values: fields})
		body := strings.Join(lines[1:], "\n")
		const want = "  0 names sampled · 0 pattern groups shown\n  No files here.\n"
		if body != want {
			t.Errorf("Values=%v: full empty report body = %q, want %q", fields, body, want)
		}
	}
}

func TestFullReportIncludesEveryBranchCommand(t *testing.T) {
	s, err := Compute(context.Background(), tsvScan("release"))
	if err != nil {
		t.Fatal(err)
	}
	options := TableOptions{
		Full: true,
		FolderCommand: func(name string) string {
			return "pathshape release/" + name + "/"
		},
	}
	var out strings.Builder
	if err := WriteTable(&out, s, "release", "fixture", options); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"20130502", "20100804"} {
		if want := options.FolderCommand(name); !strings.Contains(out.String(), want) {
			t.Errorf("full report lacks branch command %q", want)
		}
	}
}

func TestFullReportExplainsCoverageAndRanges(t *testing.T) {
	r := Summary{
		Total:     Measure{Count: 8},
		Matched:   Measure{Count: 6},
		Inference: Inference{Reasons: []string{"ambiguous_title"}},
	}
	options := TableOptions{Full: true}
	var out strings.Builder
	if err := WriteTable(&out, r, "archive:", "fixture", options); err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{
		"Some patterns would print as the same line. Only the one with the most files is shown",
		"0 B of 0 B",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("full report lacks %q:\n%s", want, out.String())
		}
	}

	r.Total.Unsized = r.Total.Count
	out.Reset()
	if err := WriteTable(&out, r, "archive:", "fixture", options); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "an unknown share of logical bytes") {
		t.Errorf("full report lacks unknown byte share:\n%s", out.String())
	}
}

func TestAbstainingReleaseExplainsDisplayedRanges(t *testing.T) {
	s, err := Compute(context.Background(), tsvScan("release"))
	if err != nil {
		t.Fatal(err)
	}
	if !s.Abstain {
		t.Fatal("release fixture did not abstain")
	}

	for _, tc := range []struct {
		name    string
		options TableOptions
	}{
		{"all", TableOptions{Full: true}},
		{"patterns", TableOptions{View: ViewLayouts}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			if err := WriteTable(&out, s, "release", "fixture", tc.options); err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(out.String(), "\n")
			if !slices.Contains(lines, "  Ranges show the smallest and largest values seen. A name with letters in place of a numeric range, such as chrX among chr1 to chr22, is in another row or outside the rows.") {
				t.Error("release report lacks the range legend")
			}
			if tc.options.Full && !strings.Contains(out.String(), "{1..22}") {
				t.Error("full release report lacks the chromosome range")
			}
		})
	}
}

func TestAbstainingLayoutsExplainSharedLetters(t *testing.T) {
	s := Summary{
		Abstain: true,
		Total:   Measure{Count: 8},
		Top: []Row{{
			Template: "{1}/{2}.txt",
			Measure:  Measure{Count: 3},
			Fields:   []Evidence{{Position: 1, Type: "COUNTER"}, {Position: 2, Type: "COUNTER", SameAsField: 1}},
		}},
	}
	var out strings.Builder
	if err := WriteTable(&out, s, "archive:", "fixture", TableOptions{Full: true}); err != nil {
		t.Fatal(err)
	}

	const want = "  Key: {A=…} and {=A} = the same text in both places"
	if !slices.Contains(strings.Split(out.String(), "\n"), want) {
		t.Errorf("abstaining pattern report lacks the shared-letter legend:\n%s", out.String())
	}
}

// A field line says of the gaps in its range that there are none, which they
// are where they are few, how many otherwise, or that they were not checked;
// and nothing where the answer makes no claim.
func TestFieldLineSaysWhatIsMissing(t *testing.T) {
	missing := func(n int64) *int64 { return &n }
	for _, c := range []struct {
		st   FieldStatistics
		want string
	}{
		{FieldStatistics{Distinct: 40, Range: "complete", Missing: missing(0)}, "40 values in 0000..0039, none missing"},
		{FieldStatistics{Distinct: 33, Range: "incomplete", Missing: missing(7)}, "33 values in 0000..0039, 7 missing"},
		{FieldStatistics{Distinct: 38, Range: "incomplete", Missing: missing(2), MissingValues: []string{"0007", "0030"}}, "38 values in 0000..0039, 2 missing: 0007, 0030"},
		{FieldStatistics{MoreThan: 256, Range: "incomplete", Missing: missing(12_345)}, "more than 256 values in 0000..0039, 12,345 missing"},
		{FieldStatistics{MoreThan: 256, Range: "unchecked"}, "more than 256 values in 0000..0039, not checked for gaps"},
		{FieldStatistics{Distinct: 3}, "3 values in 0000..0039"},
		{FieldStatistics{Distinct: 60, Numbers: 40, Range: "complete", Missing: missing(0)}, "60 spellings of 40 numbers in 0000..0039, none missing"},
	} {
		st := c.st
		detail, _ := fieldDetail(Evidence{Statistics: &st, Complete: true, Min: "0000", Max: "0039"}, 0)
		if got := strings.Join(detail, ""); got != c.want {
			t.Errorf("%+v: %q, want %q", c.st, got, c.want)
		}
	}
}

func TestFitDisplayWidthAndCombiningMarks(t *testing.T) {
	// Combining acute accent (U+0301) has width 0 and must stay attached to its
	// base rune when fit truncates.
	combining := "a/e\u0301e\u0301e\u0301e\u0301"
	if got := cells(combining); got != 6 {
		t.Fatalf("cells(%q) = %d, want 6", combining, got)
	}
	if got := fit(combining, 6); got != combining {
		t.Fatalf("fit(%q, 6) = %q, want unchanged", combining, got)
	}
	if got := fit(combining, 5); got != "a/e\u0301e\u0301…" || cells(got) != 5 {
		t.Fatalf("fit(%q, 5) = %q (cells=%d), want %q", combining, got, cells(got), "a/e\u0301e\u0301…")
	}

	// East Asian Wide (CJK) and Fullwidth runes take 2 columns each; fit must
	// never overflow room columns.
	wide := "日本語ファイル"
	if got := cells(wide); got != 14 {
		t.Fatalf("cells(%q) = %d, want 14", wide, got)
	}
	if got := fit(wide, 6); got != "日本…" || cells(got) > 6 {
		t.Fatalf("fit(%q, 6) = %q (cells=%d), want %q", wide, got, cells(got), "日本…")
	}
	if got := fit(wide, 5); got != "日本…" || cells(got) != 5 {
		t.Fatalf("fit(%q, 5) = %q (cells=%d), want %q", wide, got, cells(got), "日本…")
	}
	if got := fit("ＡＢＣＤ", 5); got != "ＡＢ…" || cells(got) != 5 {
		t.Fatalf("fit(fullwidth, 5) = %q (cells=%d)", got, cells(got))
	}
	if got := fit(wide, 1); got != "…" || cells(got) != 1 {
		t.Fatalf("fit(wide, 1) = %q (cells=%d), want ellipsis", got, cells(got))
	}
	// Leading zero-width mark with room == 1 or followed by a wide rune that
	// does not fit must emit plain ellipsis rather than attaching the mark to ….
	if got := fit("\u0301abcdef", 1); got != "…" {
		t.Fatalf("fit(leading-mark, 1) = %q, want ellipsis", got)
	}
	if got := fit("\u0301日本", 2); got != "…" {
		t.Fatalf("fit(leading-mark+wide, 2) = %q, want ellipsis", got)
	}

	// Trailing ZWJ (Cf) is dropped before ellipsis, and combining marks inside
	// a number still move the cut back before the number.
	if got := fit("👨\u200d👩", 3); got != "👨…" || cells(got) != 3 {
		t.Fatalf("fit(zwj, 3) = %q (cells=%d), want %q", got, cells(got), "👨…")
	}
	if got := fit("ab1\u0301234", 4); got != "ab…" {
		t.Fatalf("fit(number-with-mark, 4) = %q, want %q", got, "ab…")
	}

	// Unicode East Asian wide/neutral cell widths.
	if got := fit("a/🟠🟠🟠🟠", 6); cells(got) > 6 || got != "a/🟠…" {
		t.Fatalf("fit(orange-circle, 6) = %q (cells=%d)", got, cells(got))
	}
	if cell('🟠') != 2 || cell('🌡') != 1 || cell(-1) != 1 {
		t.Fatalf("unexpected cell widths: orange=%d therm=%d neg=%d", cell('🟠'), cell('🌡'), cell(-1))
	}

	// compact() measures braces in characters per summary-patterns.md, so a
	// 10-rune CJK brace stays unshortened even though it spans 17 columns.
	if got := compact("dir/{データ,ファイル,一}.txt", 1); got != "dir/{データ,ファイル,一}.txt" {
		t.Fatalf("compact shortened 10-rune brace: %q", got)
	}

	// Middle-component elision also measures display columns, not runes.
	cjkPath := "データ/中間フォルダ/最終ファイル.csv"
	for _, room := range []int{10, 16, 22, 30} {
		got := fit(cjkPath, room)
		if cells(got) > room {
			t.Errorf("fit(%q, %d) = %q exceeds %d cells (%d)", cjkPath, room, got, room, cells(got))
		}
	}
}

func TestGenericSidecarFolding(t *testing.T) {
	t.Run("non-genomics sidecar pairs fold and render", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			dir     string
			baseExt string
			sideExt string
			want    string
		}{
			{"video subtitles", "clips", ".mp4", ".mp4.srt", "per suffix: clips/part-{01..06}{.mp4,.mp4.srt}"},
			{"parquet checksum", "tables", ".parquet", ".parquet.crc", "per suffix: tables/part-{01..06}{.parquet,.parquet.crc}"},
			{"tarball md5", "archives", ".tar.gz", ".tar.gz.md5", "per suffix: archives/part-{01..06}.tar{.gz,.gz.md5}"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var rows []Example
				for i := 1; i <= 6; i++ {
					rows = append(rows,
						Example{Key: fmt.Sprintf("%s/part-%02d%s", tc.dir, i, tc.baseExt), Size: 1000},
						Example{Key: fmt.Sprintf("%s/part-%02d%s", tc.dir, i, tc.sideExt), Size: 10},
					)
				}
				s, err := Compute(context.Background(), fromRows(rows))
				if err != nil {
					t.Fatal(err)
				}
				groups := tableGroups(s.Top)
				if len(groups) != 1 || len(groups[0].rows) != 2 {
					t.Fatalf("groups = %d (rows=%d), want 1 group of 2", len(groups), len(s.Top))
				}
				if got := groups[0].display(0); got != tc.want {
					t.Fatalf("display = %q, want %q", got, tc.want)
				}
			})
		}
	})

	t.Run("reverse rank order keeps base header", func(t *testing.T) {
		rows := []Row{
			{Template: "clips/part-{1}.mp4.srt", Measure: Measure{Count: 10, Size: 5000}},
			{Template: "clips/part-{1}.mp4", Measure: Measure{Count: 10, Size: 1000}},
		}
		groups := rowGroups(rows)
		if len(groups) != 1 || len(groups[0]) != 2 {
			t.Fatalf("groups = %v, want single 2-row group", groups)
		}
		header, labels := groupFolded(rows)
		if header != "clips/part-{1}{suffix}" || !slices.Equal(labels, []string{".mp4.srt", ".mp4"}) {
			t.Fatalf("groupFolded = (%q, %v)", header, labels)
		}
	})

	t.Run("standalone sidecar does not strip", func(t *testing.T) {
		rows := []Row{
			{Template: "clips/part-{1}.mp4.srt", Measure: Measure{Count: 10, Size: 100}},
			{Template: "clips/part-{1}.mkv", Measure: Measure{Count: 10, Size: 5000}},
		}
		groups := rowGroups(rows)
		if len(groups) != 2 {
			t.Fatalf("groups = %v, want 2 separate groups without base .mp4", groups)
		}
	})

	t.Run("primary file with own sidecar stays its own base", func(t *testing.T) {
		rows := []Row{
			{Template: "a/part-{1}.bam", Measure: Measure{Count: 10, Size: 5000}},
			{Template: "a/part-{1}.bam.cram", Measure: Measure{Count: 10, Size: 2000}},
			{Template: "a/part-{1}.bam.bai", Measure: Measure{Count: 10, Size: 200}},
			{Template: "a/part-{1}.bam.cram.crai", Measure: Measure{Count: 10, Size: 100}},
			{Template: "a/part-{1}.bam.bas", Measure: Measure{Count: 10, Size: 10}},
		}
		groups := rowGroups(rows)
		if len(groups) != 2 {
			t.Fatalf("groups = %v, want 2 groups (.bam family and .bam.cram family)", groups)
		}
		var g0, g1 []Row
		for _, idx := range groups[0] {
			g0 = append(g0, rows[idx])
		}
		for _, idx := range groups[1] {
			g1 = append(g1, rows[idx])
		}
		h0, l0 := groupFolded(g0)
		h1, l1 := groupFolded(g1)
		if h0 != "a/part-{1}{suffix}" || !slices.Equal(l0, []string{".bam", ".bam.bai", ".bam.bas"}) {
			t.Fatalf("group 0 = (%q, %v)", h0, l0)
		}
		if h1 != "a/part-{1}.bam{suffix}" || !slices.Equal(l1, []string{".cram", ".cram.crai"}) {
			t.Fatalf("group 1 = (%q, %v)", h1, l1)
		}
	})

	t.Run("overflow group of sidecars computes valid common stem", func(t *testing.T) {
		rows := []Row{
			{Template: "a/part-{1}.a", Measure: Measure{Count: 10, Size: 100}},
			{Template: "a/part-{1}.b", Measure: Measure{Count: 10, Size: 100}},
			{Template: "a/part-{1}.c", Measure: Measure{Count: 10, Size: 100}},
			{Template: "a/part-{1}.d", Measure: Measure{Count: 10, Size: 100}},
			{Template: "a/part-{1}.a.idx", Measure: Measure{Count: 10, Size: 10}},
			{Template: "a/part-{1}.b.idx", Measure: Measure{Count: 10, Size: 10}},
		}
		groups := rowGroups(rows)
		if len(groups) != 2 || len(groups[1]) != 2 {
			t.Fatalf("groups = %v, want 2 groups with 2 overflow sidecars", groups)
		}
		overflow := []Row{rows[groups[1][0]], rows[groups[1][1]]}
		header, labels := groupFolded(overflow)
		if header != "a/part-{1}{suffix}" || !slices.Equal(labels, []string{".a.idx", ".b.idx"}) {
			t.Fatalf("overflow groupFolded = (%q, %v)", header, labels)
		}
		for i, r := range overflow {
			if strings.Replace(header, "{suffix}", labels[i], 1) != r.Display() {
				t.Fatalf("member %d mismatch: %q + %q != %q", i, header, labels[i], r.Display())
			}
		}
	})

	t.Run("unrelated rows return empty from groupFolded", func(t *testing.T) {
		rows := []Row{
			{Template: "a/foo.txt", Measure: Measure{Count: 10}},
			{Template: "b/bar.csv", Measure: Measure{Count: 10}},
		}
		if h, l := groupFolded(rows); h != "" || l != nil {
			t.Fatalf("groupFolded(unrelated) = (%q, %v), want empty", h, l)
		}
	})

	t.Run("duplicate display rows do not collide in rowGroups", func(t *testing.T) {
		rows := []Row{
			{Template: "a/part-{1}.txt", Measure: Measure{Count: 10}},
			{Template: "a/part-{1}.txt", Measure: Measure{Count: 5}},
		}
		if groups := rowGroups(rows); len(groups) != 2 {
			t.Fatalf("duplicate displays merged into %v, want 2 separate groups", groups)
		}
	})

	t.Run("literal suffix directory stays safe", func(t *testing.T) {
		g := group{title: "a/{suffix}/part-{1}{suffix}", suffixes: []string{".mp4", ".mp4.srt"}}
		if got := g.display(0); got != "per suffix: a/{suffix}/part-{1}{.mp4,.mp4.srt}" {
			t.Fatalf("literal {suffix} corrupted: %q", got)
		}
	})

	t.Run("widenSiblingFields widens long and compressed parquet sidecars", func(t *testing.T) {
		var sample sampleHeap
		for _, key := range []string{
			"run-01/part-01.parquet",
			"run-01/part-02.parquet",
			"run-02/part-01.parquet",
			"run-02/part-02.parquet",
			"run-01/part-01.parquet.checksums",
			"run-01/part-02.parquet.checksums",
			"run-01/chunk-01.snappy.parquet",
			"run-01/chunk-02.snappy.parquet",
			"run-02/chunk-01.snappy.parquet",
			"run-02/chunk-02.snappy.parquet",
			"run-01/chunk-01.snappy.parquet.gz",
			"run-01/chunk-02.snappy.parquet.gz",
		} {
			sample = append(sample, sampleItem{x: Example{Key: key, Size: 10}})
		}
		models, _ := discoverRefusing(sample, map[string]bool{}, nil)
		for _, m := range models {
			m.row.Rule = m.predicate()
		}
		widenSiblingFields(models)
		seenChecksum, seenGz := false, false
		for _, m := range models {
			leaf := m.path[len(m.path)-1].Shape
			if strings.HasSuffix(leaf, ".checksums") {
				seenChecksum = true
				if m.row.Rule.Fixed[0] != "" {
					t.Errorf("sidecar %q kept fixed dir guard %q after widening", leaf, m.row.Rule.Fixed[0])
				}
			}
			if strings.HasSuffix(leaf, ".snappy.parquet.gz") {
				seenGz = true
				if m.row.Rule.Fixed[0] != "" {
					t.Errorf("sidecar %q kept fixed dir guard %q after widening", leaf, m.row.Rule.Fixed[0])
				}
			}
		}
		if !seenChecksum || !seenGz {
			t.Fatalf("expected both .checksums (%v) and .snappy.parquet.gz (%v) models", seenChecksum, seenGz)
		}
	})

	t.Run("publishRows never exceeds TemplateMaxRows when sidecar bases are evicted", func(t *testing.T) {
		var rows []Example
		// 4 sidecar families paired with 4 matching-stem bases of lower size.
		// All 4 sidecars join group 0 (hitting the 4-member cap) while their 4
		// bases overflow to group 15 and are evicted by selectGroups. Recomputing
		// rowGroups(r.Top) post-eviction would shatter group 0 into 4 separate
		// groups (18 > TemplateMaxRows).
		for _, ext := range []string{".aa", ".bbb", ".cccc", ".ddddd"} {
			for i := 1; i <= 40; i++ {
				rows = append(rows,
					Example{Key: fmt.Sprintf("shared/item-%02d%s.idx", i, ext), Size: 50000},
					Example{Key: fmt.Sprintf("shared/item-%02d%s", i, ext), Size: 1},
				)
			}
		}
		// 14 distinct root leaf patterns with Count=200 (> 4*40 combined base group)
		// so they outrank the base group while the high-size sidecar group still wins.
		for _, prefix := range []string{
			"alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf",
			"hotel", "india", "juliet", "kilo", "lima", "mike", "november",
		} {
			for i := 1; i <= 200; i++ {
				rows = append(rows, Example{Key: fmt.Sprintf("%s-%03d.dat", prefix, i), Size: 300})
			}
		}
		s, err := Compute(context.Background(), fromRows(rows))
		if err != nil {
			t.Fatal(err)
		}
		maxGroup := 0
		for _, row := range s.Top {
			if row.Group > maxGroup {
				maxGroup = row.Group
			}
		}
		if maxGroup > TemplateMaxRows {
			t.Fatalf("published max Row.Group = %d, exceeds TemplateMaxRows (%d)", maxGroup, TemplateMaxRows)
		}
		// Without publishRows keeping selectGroups's assignments, rowGroups(s.Top)
		// shatters the orphaned sidecars past TemplateMaxRows.
		if got := len(rowGroups(s.Top)); got <= TemplateMaxRows {
			t.Fatalf("expected post-eviction rowGroups(s.Top) to exceed %d (proving bases were evicted), got %d: %v", TemplateMaxRows, got, rowTitles(s))
		}
		verifyOracle(t, rows)
	})

	t.Run("checksum sidecar folds with compressed archive", func(t *testing.T) {
		var rows []Example
		for i := 1; i <= 8; i++ {
			base := fmt.Sprintf("releases/app-%02d.tar.gz", i)
			rows = append(rows,
				Example{Key: base, Size: 1000},
				Example{Key: base + ".sha256", Size: 64},
			)
		}
		s := checkedSummary(t, rows)
		if s.Outside.Measure.Count != 0 {
			t.Fatalf("loose count = %d, want 0", s.Outside.Measure.Count)
		}
		groups := rowGroups(s.Top)
		if len(groups) != 1 || len(groups[0]) != 2 {
			t.Fatalf("got %d groups (%v), want 1 group of 2 rows", len(groups), rowTitles(s))
		}
		header, labels := groupFolded(s.Top)
		if header != "releases/app-{01..08}.tar{suffix}" || !slices.Equal(labels, []string{".gz", ".gz.sha256"}) {
			t.Fatalf("groupFolded = (%q, %v), want (%q, [.gz .gz.sha256])", header, labels, "releases/app-{01..08}.tar{suffix}")
		}
		verifyOracle(t, rows)
	})

	t.Run("legacy unfoldable group renders each row with its own measure", func(t *testing.T) {
		rows := []Row{
			{Template: "crawl/wet/part-{1}.warc.wet.gz", Group: 1, Measure: Measure{Count: 3, Size: 300}},
			{Template: "crawl/wat/part-{1}.warc.wat.gz", Group: 1, Measure: Measure{Count: 3, Size: 200}},
			{Template: "crawl/warc/part-{1}.warc.gz", Group: 1, Measure: Measure{Count: 3, Size: 100}},
		}
		groups := tableGroups(rows)
		if len(groups) != 3 {
			t.Fatalf("got %d groups, want 3 separate rows", len(groups))
		}
		for i, want := range rows {
			if groups[i].measure != want.Measure || groups[i].title != want.Display() {
				t.Errorf("group %d = (%q, %+v), want (%q, %+v)", i, groups[i].title, groups[i].measure, want.Display(), want.Measure)
			}
		}
	})
}

// ownedSummaries summarizes every scope of files as a builder does in one
// read: each file feeds the Sampler of its owner, the deepest of the
// scopes above it, on one of lanes lanes; the lanes are merged, each
// owner's Sampler is folded into the scope above it, and every scope is
// learned and summarized. Scopes are "" and folder prefixes.
func ownedSummaries(t *testing.T, files []file, scopes []string, limit, lanes int, seed uint64) (map[string]Summary, map[string]bool) {
	t.Helper()
	registered := map[string]bool{}
	for _, scope := range scopes {
		registered[scope] = true
	}
	owner := func(key string) string {
		for i := len(key) - 1; i >= 0; i-- {
			if key[i] == '/' && registered[key[:i+1]] {
				return key[:i+1]
			}
		}
		return ""
	}
	parent := func(scope string) string { return owner(strings.TrimSuffix(scope, "/")) }
	random := rand.New(rand.NewPCG(seed, 2))
	samplers := map[string][]*Sampler{}
	for _, scope := range scopes {
		for range lanes {
			samplers[scope] = append(samplers[scope], NewSampler(limit))
		}
	}
	for _, f := range files {
		if err := samplers[owner(f.key)][random.IntN(lanes)].Add(f.key, f.size); err != nil {
			t.Fatal(err)
		}
	}
	merged := map[string]*Sampler{}
	for _, scope := range scopes {
		merged[scope] = samplers[scope][0]
		for _, lane := range samplers[scope][1:] {
			if err := merged[scope].Merge(lane); err != nil {
				t.Fatal(err)
			}
		}
	}

	// The deepest first, so that each scope holds its subtree when it is
	// folded into the one above it.
	byDepth := slices.Clone(scopes)
	slices.SortFunc(byDepth, func(a, b string) int { return strings.Count(b, "/") - strings.Count(a, "/") })
	for _, scope := range byDepth {
		if scope != "" {
			if err := merged[parent(scope)].Merge(merged[scope]); err != nil {
				t.Fatal(err)
			}
		}
	}

	summaries := map[string]Summary{}
	exact := map[string]bool{}
	for _, scope := range scopes {
		rules, err := Learn(context.Background(), merged[scope], scope)
		if err != nil {
			t.Fatal(err)
		}
		if summaries[scope], err = rules.Summarize(context.Background(), merged[scope]); err != nil {
			t.Fatal(err)
		}
		exact[scope] = merged[scope].complete()
	}
	return summaries, exact
}

// pinnedFiles reads a pinned inventory, sorted by key, and the folders
// at its first two levels.
func pinnedFiles(t *testing.T, name string) ([]file, []string) {
	t.Helper()
	var files []file
	folders := map[string]bool{"": true}
	if err := tsvScan(name)(func(key string, size int64) error {
		files = append(files, file{key, size})
		parts := strings.Split(key, "/")
		for depth := 1; depth < len(parts) && depth <= 2; depth++ {
			folders[strings.Join(parts[:depth], "/")+"/"] = true
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(files, func(a, b file) int { return strings.Compare(a.key, b.key) })
	return files, slices.Sorted(maps.Keys(folders))
}

func scopeScan(files []file, scope string) Scan {
	return func(add func(string, int64) error) error {
		for _, f := range files {
			if key, ok := strings.CutPrefix(f.key, scope); ok {
				if err := add(key, f.size); err != nil {
					return err
				}
			}
		}
		return nil
	}
}

func encode(t *testing.T, s Summary) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A scope whose files all fit in its sample, nested or not, summarizes as
// Compute does; every other is a labeled estimate; and neither depends on
// how its files were split among owners and lanes.
func TestSummarizeFromSample(t *testing.T) {
	for _, name := range []string{"1000G_2504_high_coverage", "data", "release", "bids", "cmip6"} {
		files, scopes := pinnedFiles(t, name)
		computed := map[string]string{}
		for _, limit := range []int{512, 4096, InferenceSampleK} {
			got, exact := ownedSummaries(t, files, scopes, limit, 1, 1)
			again, _ := ownedSummaries(t, files, scopes, limit, 3, 2)
			counts := [2]int{}
			for _, scope := range scopes {
				summary := encode(t, got[scope])
				if again := encode(t, again[scope]); again != summary {
					t.Fatalf("%s:%s at %d: the summary depends on the partition:\n%s\n%s", name, scope, limit, summary, again)
				}
				if !exact[scope] {
					counts[1]++
					checkEstimate(t, got[scope], summary)
					continue
				}
				counts[0]++
				if _, ok := computed[scope]; !ok {
					want, err := Compute(context.Background(), scopeScan(files, scope))
					if err != nil {
						t.Fatal(err)
					}
					computed[scope] = encode(t, want)
				}
				if want := computed[scope]; summary != want {
					t.Fatalf("%s:%s at %d: differs from Compute:\n%s\n%s", name, scope, limit, summary, want)
				}
			}
			if limit == InferenceSampleK && counts[1] > 0 {
				t.Fatalf("%s: %d estimates within the largest sample", name, counts[1])
			}
			t.Logf("%s, limit %d: %d exact, %d estimated", name, limit, counts[0], counts[1])
		}
	}
}

// checkEstimate fails unless s is a labeled estimate of file shares (and byte
// shares when sizes are complete and eligible files hold bytes), at most 1 in
// all, with rows of file names grouped on what they show, and whose JSON,
// encoded, has only what a sample can prove.
func checkEstimate(t *testing.T, s Summary, encoded string) {
	t.Helper()
	if s.Inference.Method != "sample_estimate" || s.Inference.Estimate == nil || s.Version != estimateVersion {
		t.Fatalf("unlabeled estimate: %+v (version %q)", s.Inference, s.Version)
	}
	hasBytes := s.Inference.Estimate.CoveredBytes != nil
	if s.Total.Sizeless() || s.Total.Partial() || s.Total.Size <= 0 {
		if hasBytes {
			t.Fatalf("covered_byte_share=%v on total %+v", *s.Inference.Estimate.CoveredBytes, s.Total)
		}
	}
	if hasBytes {
		if cb := *s.Inference.Estimate.CoveredBytes; cb < 0 || cb > 1 {
			t.Fatalf("covered_byte_share %v out of [0, 1]", cb)
		}
	}
	var sum, sumBytes float64
	for _, row := range s.Top {
		if row.Share == nil || *row.Share < 0 || *row.Share > 1 || row.Measure != (Measure{}) || row.Rule.Folder != nil {
			t.Fatalf("row %s: share %v, measure %v, folder %v", row.Template, row.Share, row.Measure, row.Rule.Folder)
		}
		if hasBytes {
			if row.ByteShare == nil || *row.ByteShare < 0 || *row.ByteShare > 1 {
				t.Fatalf("row %s: invalid byte share %v", row.Template, row.ByteShare)
			}
			sumBytes += *row.ByteShare
		} else if row.ByteShare != nil {
			t.Fatalf("row %s: unexpected byte share %v when CoveredBytes is nil", row.Template, *row.ByteShare)
		}
		sum += *row.Share
	}
	if covered := s.Inference.Estimate.Covered; covered < 0 || covered > 1 || sum > 1+1e-9 || math.Abs(sum-covered) > 1e-9 {
		t.Fatalf("covered %v, rows %v", covered, sum)
	}
	if hasBytes {
		if cb := *s.Inference.Estimate.CoveredBytes; cb < 0 || cb > 1 || sumBytes > 1+1e-9 || math.Abs(sumBytes-cb) > 1e-9 {
			t.Fatalf("covered_byte_share %v, rows %v", cb, sumBytes)
		}
	}
	// Grouping reads a row's files and what it shows, and nothing else.
	regrouped := slices.Clone(s.Top)
	for i := range regrouped {
		regrouped[i].Measure.Count = max(1, int64(math.Round(*regrouped[i].Share*float64(s.Total.Count))))
	}
	numberGroups(regrouped)
	for i := range regrouped {
		if regrouped[i].Group != s.Top[i].Group {
			t.Fatalf("row %s is in group %d and shows as one of group %d", s.Top[i].Template, s.Top[i].Group, regrouped[i].Group)
		}
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(encoded), &decoded); err != nil {
		t.Fatal(err)
	}
	keys := func(v any) []string { return slices.Sorted(maps.Keys(v.(map[string]any))) }
	if got := keys(decoded); !slices.Equal(got, []string{"algorithm_version", "descriptive_totals", "distinct", "inference", "largest_files", "scope_mode", "top"}) {
		t.Fatalf("estimate gives %v", got)
	}
	estKeys := []string{"covered_file_share", "eligible_file_count", "largest_file_count", "uniform_sample_size"}
	rowKeys := []string{"estimated_file_share", "examples", "fields", "group", "rule", "template"}
	if hasBytes {
		estKeys = []string{"covered_byte_share", "covered_file_share", "eligible_file_count", "largest_file_count", "uniform_sample_size"}
		rowKeys = []string{"estimated_byte_share", "estimated_file_share", "examples", "fields", "group", "rule", "template"}
	}
	if got := keys(decoded["inference"].(map[string]any)["estimate"]); !slices.Equal(got, estKeys) {
		t.Fatalf("estimate metadata gives %v, want %v", got, estKeys)
	}
	for _, row := range decoded["top"].([]any) {
		if got := keys(row); !slices.Equal(got, rowKeys) {
			t.Fatalf("estimated row gives %v, want %v", got, rowKeys)
		}
		for _, field := range row.(map[string]any)["fields"].([]any) {
			if got := keys(field); !slices.Equal(got, []string{"name", "position", "type"}) {
				t.Fatalf("estimated field gives %v", got)
			}
		}
	}
}

// Summarize leaves its rules as they were: a second summary is the first.
func TestSummarizeTwice(t *testing.T) {
	files, _ := pinnedFiles(t, "1000G_2504_high_coverage")
	for _, limit := range []int{4096, InferenceSampleK} {
		s := NewSampler(limit)
		feed(t, s, files)
		rules, err := Learn(context.Background(), s, "")
		if err != nil {
			t.Fatal(err)
		}
		first, err := rules.Summarize(context.Background(), s)
		if err != nil {
			t.Fatal(err)
		}
		second, err := rules.Summarize(context.Background(), s)
		if err != nil || encode(t, first) != encode(t, second) {
			t.Fatalf("limit %d: second summary differs (%v)", limit, err)
		}
	}
}

// A sample of 4,096 of about 100,000 files estimates the share of files
// of a layout that holds most of them within three standard errors of its
// counted share.
func TestEstimatedShareOfDominantLayout(t *testing.T) {
	random := rand.New(rand.NewPCG(7, 7))
	var files []file
	words := []string{"alpha", "beta", "gamma", "delta", "notes", "draft"}
	for i := range 120000 {
		switch {
		case random.Float64() < 0.7:
			files = append(files, file{fmt.Sprintf("runs/r%03d/part-%06d.parquet", i%500, i), 1<<20 + random.Int64N(1<<20)})
		case random.Float64() < 0.5:
			files = append(files, file{fmt.Sprintf("misc/%s %s %c.txt", words[random.IntN(6)], words[random.IntN(6)], 'a'+random.IntN(26)), random.Int64N(1 << 12)})
		default:
			files = append(files, file{fmt.Sprintf("img/%s/%x.png", words[random.IntN(6)], random.Uint64()), random.Int64N(1 << 16)})
		}
	}
	slices.SortFunc(files, func(a, b file) int { return strings.Compare(a.key, b.key) })
	files = slices.CompactFunc(files, func(a, b file) bool { return a.key == b.key })

	s := NewSampler(4096)
	feed(t, s, files)
	rules, err := Learn(context.Background(), s, "")
	if err != nil {
		t.Fatal(err)
	}
	estimate, err := rules.Summarize(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	counted, err := Compute(context.Background(), scopeScan(files, ""))
	if err != nil {
		t.Fatal(err)
	}
	if estimate.Total != counted.Total {
		t.Fatalf("totals %v, counted %v", estimate.Total, counted.Total)
	}
	const template = "runs/r{1}/part-{2}.parquet"
	row := slices.IndexFunc(estimate.Top, func(r Row) bool { return r.Template == template })
	want := slices.IndexFunc(counted.Top, func(r Row) bool { return r.Template == template })
	if row < 0 || want < 0 {
		t.Fatalf("no row %s: %s", template, encode(t, estimate))
	}
	share := *estimate.Top[row].Share
	counted0 := float64(counted.Top[want].Measure.Count) / float64(counted.Total.Count)
	tolerance := 3 * math.Sqrt(counted0*(1-counted0)/4096)
	if math.Abs(share-counted0) > tolerance {
		t.Fatalf("estimated share %.4f of files, counted %.4f, tolerance %.4f", share, counted0, tolerance)
	}
	checkEstimate(t, estimate, encode(t, estimate))
	t.Logf("estimated share %.4f of files, counted %.4f, tolerance %.4f", share, counted0, tolerance)
}

// A file that holds more than half of the bytes has a line of its own,
// after the line of what is outside, and a smaller largest file has none.
func TestDominantFileHasItsOwnLine(t *testing.T) {
	var keys []Example
	for n := range 10 {
		keys = append(keys, Example{Key: fmt.Sprintf("runs/run-%03d.bin", n), Size: 30})
	}
	keys = append(keys, Example{Key: "full_dump.tar", Size: 400})
	_, lines := writeReport(t, keys, TableOptions{})

	want := "  One file is 57% of the bytes: full_dump.tar (400 B)"
	at := slices.Index(lines, want)
	if at < 1 || lines[at-1] != "  Outside the pattern: 1 file · 400 B" {
		t.Fatalf("no dominant-file line after the outside line:\n%s", strings.Join(lines, "\n"))
	}

	keys[len(keys)-1].Size = 300
	_, lines = writeReport(t, keys, TableOptions{})
	if slices.ContainsFunc(lines, func(line string) bool { return strings.HasPrefix(line, "  One file is") }) {
		t.Fatalf("a file of half the bytes or less has a dominant-file line:\n%s", strings.Join(lines, "\n"))
	}

	keys[len(keys)-1].Size = 400
	_, lines = writeReport(t, keys, TableOptions{Truncated: true})
	if slices.ContainsFunc(lines, func(line string) bool { return strings.HasPrefix(line, "  One file is") }) {
		t.Fatalf("a truncated listing has a dominant-file line:\n%s", strings.Join(lines, "\n"))
	}
}

// The inventory of example-wide in acceptance/scenarios/summary.txtar: one
// family of twenty one-byte files is left out by the 15-group limit, and
// the outside line counts its files once.
func TestCappedFamilyIsCountedOutside(t *testing.T) {
	var keys []Example
	for _, name := range []string{"amber", "basil", "cedar", "delta", "ember", "fjord", "grove", "heron", "iris", "juniper", "kelp", "lagoon"} {
		for n := range 20 {
			keys = append(keys, Example{Key: fmt.Sprintf("main/%s/%s-%04d.dat", name, name, n), Size: 1})
		}
	}
	for _, name := range []string{"maple", "nectar", "onyx"} {
		for n := range 6 {
			keys = append(keys, Example{Key: fmt.Sprintf("main/%s/%s-%04d.dat", name, name, n), Size: 200})
		}
	}
	for n := range 4 {
		keys = append(keys, Example{Key: fmt.Sprintf("big/part-%04d.bin", n), Size: 250})
	}
	keys = append(keys, Example{Key: "vault/keys.kdbx", Size: 300}, Example{Key: "vault/ledger.sqlite", Size: 500}, Example{Key: "vault/notes.txt", Size: 100})
	r, lines := writeReport(t, keys, TableOptions{})

	if len(r.Omitted) != 1 || r.Outside.Measure.Count != 23 || r.Outside.Measure.Size != 920 || r.Matched.Count+r.Outside.Measure.Count != r.Total.Count {
		t.Fatalf("omitted %v, outside %+v, covered %+v, total %+v", r.Omitted, r.Outside.Measure, r.Matched, r.Total)
	}
	if !slices.Contains(lines, "  Outside all 15 patterns: 23 files · 920 B · largest share in vault/ (900 B)") {
		t.Fatalf("the outside line does not count the family left out:\n%s", strings.Join(lines, "\n"))
	}
}

// A folder of one file is not offered to be summarized alone; one of two is.
func TestOneFileFolderHasNoAdvice(t *testing.T) {
	var keys []Example
	for n := range 40 {
		keys = append(keys, Example{Key: fmt.Sprintf("runs/run-%03d.bin", n), Size: 10})
	}
	keys = append(keys, Example{Key: "solo/huge.bin", Size: 100}, Example{Key: "pair/a.txt", Size: 50}, Example{Key: "pair/b.csv", Size: 60})
	options := TableOptions{FolderCommand: func(name string) string { return "pathshape archive/" + name + "/" }}
	r, lines := writeReport(t, keys, options)

	if len(r.UncoveredBranches) != 2 {
		t.Fatalf("want hints for solo/ and pair/, have %+v", r.UncoveredBranches)
	}
	report := strings.Join(lines, "\n")
	if strings.Contains(report, "solo/") {
		t.Fatalf("a one-file folder is offered:\n%s", report)
	}
	if !strings.Contains(report, "\n  Outside the pattern: 3 files · 210 B · largest share in pair/ (110 B)\n") || !slices.Contains(lines, "  Next: pathshape archive/pair/") {
		t.Fatalf("a two-file folder is not offered:\n%s", report)
	}
}

// Exercise the public row and suffix titles with exact, independently known
// sets. The same folder and leaf capture also exercise the equality rendering.
func TestSparseRangeParity(t *testing.T) {
	cases := [][]int{{11, 20}, {1, 2}, {1, 2, 3}, {1, 2, 3, 4}, {1, 2, 4, 8, 16, 32}}
	var capped []int
	for i := range distinctCap + 1 {
		capped = append(capped, 2*i)
	}
	cases = append(cases, capped)
	bare := regexp.MustCompile(`\{(?:[A-Z]=)?[0-9]+\.\.[0-9]+\}`)
	for _, values := range cases {
		t.Run(fmt.Sprintf("%d_%d", len(values), values[0]), func(t *testing.T) {
			var input []Example
			for _, n := range values {
				for _, ext := range []string{".bam", ".bam.bai"} {
					input = append(input, Example{Key: fmt.Sprintf("sample-%02d/chrom%02d%s", n, n, ext), Size: 1})
				}
			}
			r, err := Compute(context.Background(), fromRows(input))
			if err != nil || len(r.Top) != 2 || len(rowGroups(r.Top)) != 1 {
				t.Fatal(err, r.Top)
			}
			for _, row := range r.Top {
				folded, _ := row.FoldedTitle()
				for _, title := range []string{row.Display(), folded} {
					if bare.MatchString(title) || !strings.Contains(title, "chrom{=A}") {
						t.Fatal(title)
					}
					if values[0] == 11 && !strings.Contains(title, "{A=11,20}") {
						t.Fatal(title)
					}
				}
				if values[0] == 11 {
					f := row.Fields[1]
					f.SameAsField = 0
					if fieldDisplay(f) != "{11,20}" || f.Statistics.Distinct != 2 {
						t.Fatal(f)
					}
				}
			}
		})
	}
}

// An older producer may omit the statistics or their vocabulary. An endpoint
// pair alone is insufficient evidence for displaying an unqualified range.
func TestRangeWithoutVocabulary(t *testing.T) {
	for _, field := range []Evidence{
		{Type: "COUNTER", Min: "11", Max: "20"},
		{Type: "YEAR", Min: "2001", Max: "2011"},
		{Type: "DATE_COMPACT", Min: "20250301", Max: "20250628"},
		{Type: "DATE_ISO", Min: "2025-03-01", Max: "2025-06-28"},
		{Type: "ISO_TIMESTAMP", Min: "2025-03-01T00:00:00Z", Max: "2025-06-28T00:00:00Z"},
		{Type: "LOCAL_TIMESTAMP", Min: "20250301-000000", Max: "20250628-000000"},
	} {
		field.Complete = true
		for _, st := range []*FieldStatistics{nil, {}, {Distinct: 4}} {
			field.Statistics = st
			if got := fieldDisplay(field); strings.Contains(got, "..") && !strings.Contains(got, " · ") {
				t.Fatalf("%s %+v: %s", field.Type, st, got)
			}
		}
	}
}

func TestSiblingCountersRecount(t *testing.T) {
	var input []Example
	for i := 1; i <= 12; i++ {
		for _, step := range []string{"000500", "001000"} {
			input = append(input, Example{Key: fmt.Sprintf("model/run_%d/ckpt-%s.pt", i, step), Size: int64(i)})
		}
	}
	for i := 1; i <= 4; i++ {
		for _, s := range []string{"A", "B", "C"} {
			input = append(input, Example{Key: "sensor-" + s + "-" + strconv.Itoa(i) + ".csv", Size: 1})
		}
		input = append(input, Example{Key: fmt.Sprintf("counter-%d.csv", i), Size: 1})
	}
	stray := Example{Key: "model/run_3 (old)/ckpt-000500.pt", Size: 555}
	input = append(input, stray)
	r, err := Compute(t.Context(), fromRows(input))
	if err != nil {
		t.Fatal(err)
	}
	if err = r.AuditBucket(fromRows(input)); err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{"model/run_{1..12}/ckpt-{000500,001000}.pt": 156, "sensor-{A,B,C}-{1,2,3,4}.csv": 12, "counter-{1,2,3,4}.csv": 4}
	for _, row := range r.Top {
		if row.Measure.Size != want[row.Display()] {
			t.Fatal(row.Display(), row.Measure)
		}
		delete(want, row.Display())
	}
	if len(want) > 0 || r.Outside.Measure.Count != 1 || !slices.ContainsFunc(r.Outside.Sample, func(x Example) bool { return x.Key == stray.Key && x.Size == 555 }) {
		t.Fatal(want, r.Outside)
	}
}

func TestCalendarRangeSpelling(t *testing.T) {
	for _, dashed := range []bool{true, false} {
		for _, skip := range []bool{true, false} {
			var input []Example
			dates := []string{"2025-02-26", "2025-02-27", "2025-02-28", "2025-03-01", "2025-03-02", "2025-03-03"}
			for i, d := range dates {
				if skip && i == 2 {
					continue
				}
				if !dashed {
					d = strings.ReplaceAll(d, "-", "")
				}
				input = append(input, Example{Key: "app-" + d + ".log", Size: 1})
			}
			r, err := Compute(context.Background(), fromRows(input))
			if err != nil || len(r.Top) != 1 {
				t.Fatal(err, r.Top)
			}
			want := "app-{2025-02-26..2025-03-03"
			if !dashed {
				want = "app-{20250226..20250303"
			}
			// Days in a row need no count beside them.
			if len(input) < 6 {
				want += fmt.Sprintf(" · %d values", len(input))
			}
			if got := r.Top[0].Display(); got != want+"}.log" {
				t.Fatal(got)
			}
		}
	}
}

func TestAbstentionCountsOnlyDisplayedFamilyForGuidance(t *testing.T) {
	for _, size := range []int64{10, 200} {
		input := []Example{{Key: "primary/a", Size: 100}}
		for i := range 4 {
			input = append(input, Example{Key: fmt.Sprintf("primary/item-%03d.bin", i), Size: size})
		}
		for _, name := range []string{"one", "two", "three", "four", "five", "six", "seven", "eight"} {
			input = append(input, Example{Key: "other/" + name, Size: 50})
		}
		r, err := Compute(context.Background(), fromRows(input))
		if err != nil || !r.Abstain {
			t.Fatal(err, r)
		}
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		var wire Summary
		if err = json.Unmarshal(data, &wire); err != nil {
			t.Fatal(err)
		}
		wire.hidden = r.hidden // The rules that are not shown are not on the wire.
		if err = wire.AuditBucket(fromRows(input)); err != nil {
			t.Fatal(err)
		}
		if err = r.AuditBucket(fromRows(input)); err != nil {
			t.Fatal(err)
		}
		shown := int64(0)
		if size == 200 {
			shown = 800
		}
		if len(r.UncoveredBranches) != 2 || r.UncoveredBranches[0].Name != "other" || r.UncoveredBranches[1].Name != "primary" || r.UncoveredBranches[1].Covered.Size != shown {
			t.Fatal(r.UncoveredBranches)
		}
	}
}

func makeUnreadable(t *testing.T, dir string) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("chmod 0000 does not deny directory reads on Windows or as root")
	}
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
}

// writeReport computes the summary of keys and renders it as the CLI does.
func writeReport(t *testing.T, keys []Example, options TableOptions) (Summary, []string) {
	t.Helper()
	r, err := Compute(context.Background(), fromRows(keys))
	if err != nil {
		t.Fatal(err)
	}

	var out strings.Builder
	if err := WriteTable(&out, r, "archive:runs", "fixture", options); err != nil {
		t.Fatal(err)
	}
	return r, strings.Split(out.String(), "\n")
}

func TestEmptyFirstComponentGetsGuidance(t *testing.T) {
	options := TableOptions{FolderCommand: func(name string) string { return "pathshape archive/runs" + name + "/" }}
	r, lines := writeReport(t, []Example{{Key: "/README", Size: 100}, {Key: "/notes.txt", Size: 50}}, options)

	if len(r.UncoveredBranches) != 1 || r.UncoveredBranches[0].Name != "" || r.UncoveredBranches[0].UnexplainedBytes != 150 {
		t.Fatalf("uncovered branches = %+v", r.UncoveredBranches)
	}
	for _, want := range []string{"          2       150 B  /", "  Next: pathshape archive/runs/"} {
		if !slices.Contains(lines, want) {
			t.Fatalf("missing %q in:\n%s", want, strings.Join(lines, "\n"))
		}
	}
}

func TestFolderMarkerCountsInItsFolder(t *testing.T) {
	r, lines := writeReport(t, []Example{{Key: "foo/README", Size: 100}, {Key: "foo/", Size: 0}}, TableOptions{})

	if len(r.Folders) != 1 || r.Folders[0].Name != "foo" || r.Folders[0].Measure.Count != 2 {
		t.Fatalf("immediate folders = %+v", r.Folders)
	}
	if len(r.UncoveredBranches) != 1 || r.UncoveredBranches[0].Total != r.Folders[0].Measure {
		t.Fatalf("guidance %+v disagrees with folder %+v", r.UncoveredBranches, r.Folders[0].Measure)
	}
	for _, want := range []string{"          2       100 B  foo/"} {
		if !slices.Contains(lines, want) {
			t.Fatalf("missing %q in:\n%s", want, strings.Join(lines, "\n"))
		}
	}
	if slices.ContainsFunc(r.Outside.Sample, func(x Example) bool { return x.Key == "foo/" }) {
		t.Fatalf("folder marker among outside examples: %+v", r.Outside.Sample)
	}
}

// A truncated listing bounds every count and size it adds up: in a line
// with at least before it, in a cell with ≥.
func TestTruncatedReportPrintsBounds(t *testing.T) {
	_, lines := writeReport(t, []Example{{Key: "README", Size: 100}, {Key: "logs/a.txt", Size: 5}, {Key: "logs/b.txt", Size: 7}}, TableOptions{Truncated: true})

	for _, want := range []string{
		"archive:runs  at least 3 files · at least 112 B · inventory of fixture",
		"         ≥2       ≥12 B  logs/",
		"  at least 1 file directly in this folder · at least 100 B",
	} {
		if !slices.Contains(lines, want) {
			t.Errorf("missing %q in:\n%s", want, strings.Join(lines, "\n"))
		}
	}
}

func TestUnreadFolderPreservesDirectFileFigures(t *testing.T) {
	root := t.TempDir()
	locked := filepath.Join(root, "locked")
	if err := os.Mkdir(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "data"), []byte("123456"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locked, "hidden"), []byte("1234567"), 0o600); err != nil {
		t.Fatal(err)
	}
	makeUnreadable(t, locked)

	var keys []Example
	var unread int
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrPermission) && path == locked {
			unread++
			return nil
		}
		if err != nil || entry.IsDir() {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		key, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		keys = append(keys, Example{Key: filepath.ToSlash(key), Size: info.Size()})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if unread != 1 {
		t.Fatalf("unread entries = %d, want 1", unread)
	}

	_, lines := writeReport(t, keys, TableOptions{Filesystem: true, Incomplete: true})
	if want := "  1 file directly in this folder · 6 B"; !slices.Contains(lines, want) {
		t.Errorf("missing %q in:\n%s", want, strings.Join(lines, "\n"))
	}
	for _, line := range lines {
		if strings.HasPrefix(line, "  All ") && strings.Contains(line, "directly in this folder") {
			t.Errorf("unexpected direct-file claim %q", line)
		}
	}
}

func TestCompleteReportClaimsOneDirectFile(t *testing.T) {
	_, lines := writeReport(t, []Example{{Key: "data", Size: 6}}, TableOptions{Filesystem: true})

	if want := "  The only file is directly in this folder, in no folder under it."; !slices.Contains(lines, want) {
		t.Errorf("missing %q in:\n%s", want, strings.Join(lines, "\n"))
	}
}

// TestSourceLineFirst prints the source line a terminal is given first,
// and the header without the clause that says the same.
func TestSourceLineFirst(t *testing.T) {
	_, lines := writeReport(t, []Example{{Key: "data", Size: 6}}, TableOptions{Source: "Inventory as of fixture"})
	if len(lines) < 2 || lines[0] != "Inventory as of fixture" || lines[1] != "archive:runs  1 file · 6 B" {
		t.Errorf("report begins %q, want the source line, then the header without its clause", lines)
	}
}

// The chromosomes named by letters cannot match chrom{1..22}, and they
// are counted outside the rows.
func TestLetterSpellingsAreOutside(t *testing.T) {
	var keys []Example
	for n := 1; n <= 22; n++ {
		keys = append(keys, Example{Key: fmt.Sprintf("sample.chrom%d.bam", n), Size: 10})
	}
	for _, c := range []string{"X", "Y", "MT"} {
		keys = append(keys, Example{Key: "sample.chrom" + c + ".bam", Size: 10})
	}
	_, lines := writeReport(t, keys, TableOptions{})

	if !slices.Contains(lines, "         22       220 B  sample.chrom{1..22}.bam") {
		t.Fatalf("missing chrom{1..22} row in:\n%s", strings.Join(lines, "\n"))
	}
	if !slices.Contains(lines, "  Outside the pattern: 3 files · 30 B") {
		t.Errorf("chromX, chromY and chromMT are not the files outside:\n%s", strings.Join(lines, "\n"))
	}
}

func TestLargestFilesOmittedNamePathOrder(t *testing.T) {
	check := func(t *testing.T, got []Example, wantKeys []string) {
		t.Helper()
		if len(got) != len(wantKeys) {
			t.Fatalf("got %d largest files, want %d: %+v", len(got), len(wantKeys), got)
		}
		for i, want := range wantKeys {
			if got[i].Key != want {
				t.Fatalf("largest[%d].Key = %q, want %q (all=%+v)", i, got[i].Key, want, got)
			}
		}
	}

	// A >1024-byte key starting with "z" must not sort ahead of equal-sized
	// shorter keys "a.bin".."d.bin".
	longZ := "z/" + strings.Repeat("x", TemplateKeyBytes) + ".bin"
	rowsZ := []Example{
		{Key: "a.bin", Size: 1000},
		{Key: "b.bin", Size: 1000},
		{Key: "c.bin", Size: 1000},
		{Key: "d.bin", Size: 1000},
		{Key: longZ, Size: 1000},
	}

	t.Run("compute_long_after_short", func(t *testing.T) {
		sum, err := Compute(context.Background(), fromRows(rowsZ))
		if err != nil {
			t.Fatal(err)
		}
		check(t, sum.Largest, []string{"a.bin", "b.bin", "c.bin", "d.bin"})
	})

	t.Run("summarize_long_after_short", func(t *testing.T) {
		s := NewSampler(InferenceSampleK)
		for _, r := range rowsZ {
			if err := s.Add(r.Key, r.Size); err != nil {
				t.Fatal(err)
			}
		}
		rules, err := Learn(context.Background(), s, "")
		if err != nil {
			t.Fatal(err)
		}
		estSum, err := rules.Summarize(context.Background(), s)
		if err != nil {
			t.Fatal(err)
		}
		check(t, estSum.Largest, []string{"a.bin", "b.bin", "c.bin", "d.bin"})
	})

	t.Run("count_lanes_long_after_short", func(t *testing.T) {
		s := NewSampler(InferenceSampleK)
		for _, r := range rowsZ {
			if err := s.Add(r.Key, r.Size); err != nil {
				t.Fatal(err)
			}
		}
		rules, err := Learn(context.Background(), s, "")
		if err != nil {
			t.Fatal(err)
		}
		c := rules.Count(int64(len(rowsZ)))
		for _, r := range rowsZ {
			l := c.Lane()
			if err := l.Add(r.Key, r.Size); err != nil {
				t.Fatal(err)
			}
			if err := c.Fold(l); err != nil {
				t.Fatal(err)
			}
		}
		laneSum, err := c.Summary(context.Background(), scopeOf(t, exampleFiles(rowsZ), ""))
		if err != nil {
			t.Fatal(err)
		}
		check(t, laneSum.Largest, []string{"a.bin", "b.bin", "c.bin", "d.bin"})
	})

	t.Run("compute_long_before_short_preserves_digest", func(t *testing.T) {
		longA := "a/" + strings.Repeat("x", TemplateKeyBytes) + ".bin"
		rowsA := []Example{
			{Key: "b.bin", Size: 1000},
			{Key: "c.bin", Size: 1000},
			{Key: "d.bin", Size: 1000},
			{Key: "e.bin", Size: 1000},
			{Key: longA, Size: 1000},
		}
		sumA, err := Compute(context.Background(), fromRows(rowsA))
		if err != nil {
			t.Fatal(err)
		}
		want := []Example{
			{omitted: digest(longA), Key: "", Size: 1000},
			{Key: "b.bin", Size: 1000},
			{Key: "c.bin", Size: 1000},
			{Key: "d.bin", Size: 1000},
		}
		if !slices.Equal(sumA.Largest, want) {
			t.Fatalf("published Largest = %+v, want %+v", sumA.Largest, want)
		}
	})

	t.Run("scoped_estimate_omitted_both_branches", func(t *testing.T) {
		// Both long keys sort ahead of b.bin..d.bin so both reach Rules.largest:
		// - longSampler (>storedKeyBytes) is omitted by Sampler (exercises prefix strip on orderKey)
		// - longEstimate (>TemplateKeyBytes, <=storedKeyBytes) is kept named by Sampler and omitted by Rules.largest
		longSampler := "s/0/" + strings.Repeat("y", storedKeyBytes) + ".bin"
		longEstimate := "s/a/" + strings.Repeat("x", TemplateKeyBytes) + ".bin"
		scopedRows := []Example{
			{Key: longSampler, Size: 1000},
			{Key: longEstimate, Size: 1000},
			{Key: "s/b.bin", Size: 1000},
			{Key: "s/c.bin", Size: 1000},
			{Key: "s/d.bin", Size: 1000},
		}
		scopedSampler := NewSampler(2) // incomplete sample forces estimate path
		for _, r := range scopedRows {
			if err := scopedSampler.Add(r.Key, r.Size); err != nil {
				t.Fatal(err)
			}
		}
		scopedRules, err := Learn(context.Background(), scopedSampler, "s/")
		if err != nil {
			t.Fatal(err)
		}
		scopedEst, err := scopedRules.Summarize(context.Background(), scopedSampler)
		if err != nil {
			t.Fatal(err)
		}
		if scopedEst.Inference.Estimate == nil {
			t.Fatalf("expected estimate summary, got complete summary: %+v", scopedEst.Inference)
		}
		want := []Example{
			// Sampler digests full key before stripping scope prefix;
			// Rules.largest digests the relative key when omitting a named entry.
			{omitted: digest(longSampler), Key: "", Size: 1000},
			{omitted: digest(strings.TrimPrefix(longEstimate, "s/")), Key: "", Size: 1000},
			{Key: "b.bin", Size: 1000},
			{Key: "c.bin", Size: 1000},
		}
		if !slices.Equal(scopedEst.Largest, want) {
			t.Fatalf("scoped estimate Largest = %+v, want %+v", scopedEst.Largest, want)
		}
	})

	t.Run("scoped_estimate_out_of_scope_omitted_rejected", func(t *testing.T) {
		s := NewSampler(InferenceSampleK)
		if err := s.Add("abc/ok.bin", 10); err != nil {
			t.Fatal(err)
		}
		rules, err := Learn(context.Background(), s, "abc/")
		if err != nil {
			t.Fatal(err)
		}

		// Long out-of-scope omitted key (> storedKeyBytes).
		longBad := NewSampler(2)
		if err := longBad.Add("other/"+strings.Repeat("x", storedKeyBytes)+".bin", 5000); err != nil {
			t.Fatal(err)
		}
		if _, err := rules.largest(longBad); err == nil {
			t.Fatal("expected long out-of-scope omitted orderKey to return an error")
		}

		// Short out-of-scope omitted orderKey (shorter than r.prefix, not a prefix of r.prefix).
		shortBad := NewSampler(2)
		shortBad.largest = []largestEntry{{
			example:  Example{Size: 5000, omitted: digest("x/foo")},
			orderKey: "x/",
		}}
		if _, err := rules.largest(shortBad); err == nil {
			t.Fatal("expected short out-of-scope omitted orderKey to return an error")
		}

		// Empty key (why=="unnamed", orderKey=="") must be rejected under non-empty scope.
		emptyBad := NewSampler(2)
		if err := emptyBad.Add("", 5000); err != nil {
			t.Fatal(err)
		}
		if _, err := rules.largest(emptyBad); err == nil {
			t.Fatal("expected empty omitted key under non-empty scope to return an error")
		}

		// Untruncated folder marker that is a prefix of r.prefix ("a/" under "a/b/")
		// must be rejected rather than misclassified as truncated inside r.prefix.
		nestedS := NewSampler(InferenceSampleK)
		if err := nestedS.Add("a/b/ok.bin", 10); err != nil {
			t.Fatal(err)
		}
		nestedRules, err := Learn(context.Background(), nestedS, "a/b/")
		if err != nil {
			t.Fatal(err)
		}
		parentMarker := NewSampler(2)
		if err := parentMarker.Add("a/", 0); err != nil {
			t.Fatal(err)
		}
		if _, err := nestedRules.largest(parentMarker); err == nil {
			t.Fatal("expected untruncated parent folder marker 'a/' under scope 'a/b/' to return an error")
		}

		// A key genuinely truncated inside a >storedKeyBytes scope prefix is allowed.
		deepPrefix := strings.Repeat("d/", storedKeyBytes/2+2)
		deepRules := &Rules{prefix: deepPrefix}
		deepSampler := NewSampler(2)
		if err := deepSampler.Add(deepPrefix+"file.bin", 5000); err != nil {
			t.Fatal(err)
		}
		gotDeep, err := deepRules.largest(deepSampler)
		if err != nil {
			t.Fatalf("expected truncated in-scope key to succeed, got: %v", err)
		}
		if len(gotDeep) != 1 || gotDeep[0].Key != "" || gotDeep[0].Size != 5000 {
			t.Fatalf("deep largest = %+v, want single omitted 5000B entry", gotDeep)
		}
	})

	t.Run("sampler_merge_partition_invariance_omitted_orderKey", func(t *testing.T) {
		// Partitioning >storedKeyBytes equal-sized files across merged Samplers
		// must produce the exact same largestEntry slice (including orderKey).
		files := []Example{
			{Key: "a/" + strings.Repeat("p", storedKeyBytes) + ".bin", Size: 9000},
			{Key: "b/" + strings.Repeat("q", storedKeyBytes) + ".bin", Size: 9000},
			{Key: "c.bin", Size: 9000},
			{Key: "d.bin", Size: 9000},
			{Key: "z/" + strings.Repeat("r", storedKeyBytes) + ".bin", Size: 9000},
		}
		whole := NewSampler(16)
		for _, f := range files {
			if err := whole.Add(f.Key, f.Size); err != nil {
				t.Fatal(err)
			}
		}
		left, right := NewSampler(16), NewSampler(16)
		for i, f := range files {
			if i%2 == 0 {
				if err := left.Add(f.Key, f.Size); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := right.Add(f.Key, f.Size); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := left.Merge(right); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(left.largest, whole.largest) {
			t.Fatalf("merged largest = %+v, want %+v", left.largest, whole.largest)
		}
	})
}

func TestWriteTableEstimateAndPartialAndForcedFolders(t *testing.T) {
	ctx := context.Background()

	t.Run("incomplete_estimate_renders_shares_not_empty_folder", func(t *testing.T) {
		s := NewSampler(16)
		for i := range 50 {
			if err := s.Add(fmt.Sprintf("runs/part-%06d.csv", i), 1024); err != nil {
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
		if est.Inference.Estimate == nil {
			t.Fatal("expected incomplete sample estimate")
		}
		for _, tc := range []struct {
			name string
			opts TableOptions
		}{
			{name: "default", opts: TableOptions{}},
			{name: "all", opts: TableOptions{Full: true}},
			{name: "fields", opts: TableOptions{Values: true}},
			{name: "folders", opts: TableOptions{View: ViewFolders}},
			{name: "patterns", opts: TableOptions{View: ViewLayouts}},
		} {
			var out strings.Builder
			if err := WriteTable(&out, est, "parts.tsv", "", tc.opts); err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			got := out.String()
			if strings.Contains(got, "No pattern repeats here") || strings.Contains(got, "directly in this folder") {
				t.Fatalf("%s: misleading estimate table:\n%s", tc.name, got)
			}
			if !strings.Contains(got, "sample_estimate") || !strings.Contains(got, "~100%") || !strings.Contains(got, "runs/part-") || !strings.Contains(got, "FILES%") || !strings.Contains(got, "BYTES%") {
				t.Fatalf("%s: estimate table missing file/byte shares or pattern:\n%s", tc.name, got)
			}
		}

		// Sizeless estimate falls back cleanly to single SHARE column without BYTES%.
		sizeless := NewSampler(16)
		for i := range 50 {
			if err := sizeless.Add(fmt.Sprintf("runs/part-%06d.csv", i), UnknownLength); err != nil {
				t.Fatal(err)
			}
		}
		sRules, err := Learn(ctx, sizeless, "")
		if err != nil {
			t.Fatal(err)
		}
		sEst, err := sRules.Summarize(ctx, sizeless)
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		if err := WriteTable(&out, sEst, "parts.txt", "", TableOptions{}); err != nil {
			t.Fatal(err)
		}
		got := out.String()
		if !strings.Contains(got, "SHARE  PATTERN") || strings.Contains(got, "BYTES%") || strings.Contains(got, "of bytes") {
			t.Fatalf("sizeless estimate table should fall back to SHARE column:\n%s", got)
		}

		// Narrow width (80 and 100 columns) wraps the estimate header cleanly
		// so byte coverage is never truncated off the line.
		for _, w := range []int{80, 100} {
			var narrow strings.Builder
			if err := WriteTable(&narrow, est, "parts.tsv", "", TableOptions{Width: w}); err != nil {
				t.Fatalf("width %d: %v", w, err)
			}
			gotNarrow := narrow.String()
			if !strings.Contains(gotNarrow, "~100% of files") || !strings.Contains(gotNarrow, "~100% of bytes") {
				t.Fatalf("width %d: estimate header truncated file or byte share:\n%s", w, gotNarrow)
			}
		}

		// Sizeless estimate with >10 patterns folds sub-1% patterns cleanly
		// into the footer without mentioning bytes.
		sizelessMany := NewSampler(256)
		for i := range 900 {
			if err := sizelessMany.Add(fmt.Sprintf("main/item-%05d.log", i), UnknownLength); err != nil {
				t.Fatal(err)
			}
		}
		smallDirs := []string{"aa", "bb", "cc", "dd", "ee", "ff", "gg", "hh", "ii", "jj", "kk", "ll"}
		for idx, dir := range smallDirs {
			for i := range 5 {
				if err := sizelessMany.Add(fmt.Sprintf("%s/%s-%04d.e%02d", dir, dir, i, idx), UnknownLength); err != nil {
					t.Fatal(err)
				}
			}
		}
		smRules, err := Learn(ctx, sizelessMany, "")
		if err != nil {
			t.Fatal(err)
		}
		smEst, err := smRules.Summarize(ctx, sizelessMany)
		if err != nil {
			t.Fatal(err)
		}
		var smOut strings.Builder
		if err := WriteTable(&smOut, smEst, "sizeless-many.txt", "", TableOptions{Width: 80}); err != nil {
			t.Fatal(err)
		}
		if gotSM := smOut.String(); !strings.Contains(gotSM, "smaller pattern") || !strings.Contains(gotSM, "--full shows them") || strings.Contains(gotSM, "BYTES%") || strings.Contains(gotSM, "of bytes") {
			t.Fatalf("sizeless folded estimate table unexpected:\n%s", gotSM)
		}
	})

	t.Run("partial_bytes_outside_never_claim_100_percent", func(t *testing.T) {
		entries := []Entry{
			{Path: "data/part-0001.csv", Size: 100},
			{Path: "data/part-0002.csv", Size: 100},
			{Path: "data/part-0003.csv", Size: 100},
			{Path: "data/part-0004.csv", Size: 100},
			{Path: "README.md", Size: UnknownLength},
		}
		sum, err := Compute(ctx, FromSlice(entries))
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		if err := WriteTable(&out, sum, "mixed", "", TableOptions{}); err != nil {
			t.Fatal(err)
		}
		got := out.String()
		if strings.Contains(got, "400 B (100%)") {
			t.Fatalf("table falsely claimed 100%% of bytes when an outside file is unsized:\n%s", got)
		}
		if !strings.Contains(got, "1 unsized file") {
			t.Fatalf("expected unsized file count in table:\n%s", got)
		}
		raw, err := json.Marshal(sum.Total)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"unsized_files":1`) {
			t.Fatalf("expected unsized_files in Measure JSON, got %s", raw)
		}
	})

	t.Run("forced_folders_view_uses_neutral_heading", func(t *testing.T) {
		var entries []Entry
		for i := 1; i <= 10; i++ {
			entries = append(entries, Entry{Path: fmt.Sprintf("runs/part-%04d.csv", i), Size: 100})
		}
		sum, err := Compute(ctx, FromSlice(entries))
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		if err := WriteTable(&out, sum, "runs", "", TableOptions{View: ViewFolders}); err != nil {
			t.Fatal(err)
		}
		got := out.String()
		if strings.Contains(got, "No pattern sums this up") {
			t.Fatalf("forced ViewFolders falsely said no pattern sums this up:\n%s", got)
		}
		if !strings.Contains(got, "1 pattern holds 100% of the files") {
			t.Fatalf("unexpected forced folders heading:\n%s", got)
		}
	})
}

func TestDatePartitionRangesAndWrappedLegend(t *testing.T) {
	ctx := context.Background()

	t.Run("iso_date_partition_shows_range", func(t *testing.T) {
		var rows []Example
		for d := 1; d <= 10; d++ {
			rows = append(rows, Example{Key: fmt.Sprintf("events/dt=2026-09-%02d/part-0001.parquet", d), Size: 100})
		}
		sum, err := Compute(ctx, fromRows(rows))
		if err != nil {
			t.Fatal(err)
		}
		if len(sum.Top) != 1 {
			t.Fatalf("top=%d, want 1", len(sum.Top))
		}
		if got := sum.Top[0].Display(); got != "events/dt={2026-09-01..2026-09-10}/part-0001.parquet" {
			t.Fatalf("display=%q", got)
		}
		if got := sum.Top[0].Fields[0].Type; got != "DATE_ISO" {
			t.Fatalf("field type=%q, want DATE_ISO", got)
		}
		verifyOracle(t, rows)
	})

	t.Run("compact_date_partition_shows_range", func(t *testing.T) {
		var rows []Example
		for d := 1; d <= 8; d++ {
			rows = append(rows, Example{Key: fmt.Sprintf("events/dt=202609%02d/part-0001.parquet", d), Size: 100})
		}
		sum, err := Compute(ctx, fromRows(rows))
		if err != nil {
			t.Fatal(err)
		}
		if len(sum.Top) != 1 {
			t.Fatalf("top=%d, want 1", len(sum.Top))
		}
		if got := sum.Top[0].Display(); got != "events/dt={20260901..20260908}/part-0001.parquet" {
			t.Fatalf("display=%q", got)
		}
		if got := sum.Top[0].Fields[0].Type; got != "DATE_COMPACT" {
			t.Fatalf("field type=%q, want DATE_COMPACT", got)
		}
		verifyOracle(t, rows)
	})

	t.Run("mixed_date_and_non_date_partition_widens_to_values", func(t *testing.T) {
		var rows []Example
		for d := 1; d <= 6; d++ {
			rows = append(rows, Example{Key: fmt.Sprintf("events/dt=2026-09-%02d/part-0001.parquet", d), Size: 100})
		}
		rows = append(rows, Example{Key: "events/dt=latest/part-0001.parquet", Size: 100})
		sum, err := Compute(ctx, fromRows(rows))
		if err != nil {
			t.Fatal(err)
		}
		if len(sum.Top) != 1 {
			t.Fatalf("top=%d, want 1", len(sum.Top))
		}
		if got := sum.Top[0].Display(); got != "events/dt={7 values}/part-0001.parquet" {
			t.Fatalf("display=%q", got)
		}
		if got := sum.Top[0].Fields[0].Type; got != "VAR" {
			t.Fatalf("field type=%q, want VAR", got)
		}
		verifyOracle(t, rows)
	})

	t.Run("numeric_partition_shows_complete_and_incomplete_ranges", func(t *testing.T) {
		var complete []Example
		for h := 0; h < 24; h++ {
			complete = append(complete, Example{Key: fmt.Sprintf("events/hour=%02d/part-0001.parquet", h), Size: 100})
		}
		sum, err := Compute(ctx, fromRows(complete))
		if err != nil {
			t.Fatal(err)
		}
		if len(sum.Top) != 1 {
			t.Fatalf("top=%d, want 1", len(sum.Top))
		}
		if got := sum.Top[0].Display(); got != "events/hour={00..23}/part-0001.parquet" {
			t.Fatalf("complete display=%q", got)
		}
		f := sum.Top[0].Fields[0]
		if f.Type != "COUNTER" || f.Statistics == nil || f.Statistics.Range != "complete" || f.Statistics.Missing == nil || *f.Statistics.Missing != 0 {
			t.Fatalf("complete field=%+v stats=%+v", f, f.Statistics)
		}
		verifyOracle(t, complete)

		var withGap []Example
		for h := 0; h < 24; h++ {
			if h == 13 {
				continue
			}
			withGap = append(withGap, Example{Key: fmt.Sprintf("events/hour=%02d/part-0001.parquet", h), Size: 100})
		}
		sumGap, err := Compute(ctx, fromRows(withGap))
		if err != nil {
			t.Fatal(err)
		}
		if got := sumGap.Top[0].Display(); got != "events/hour={00..23 · 23 values}/part-0001.parquet" {
			t.Fatalf("gap display=%q", got)
		}
		fg := sumGap.Top[0].Fields[0]
		if fg.Type != "COUNTER" || fg.Statistics == nil || fg.Statistics.Range != "incomplete" || fg.Statistics.Missing == nil || *fg.Statistics.Missing != 1 {
			t.Fatalf("gap field=%+v stats=%+v", fg, fg.Statistics)
		}
		verifyOracle(t, withGap)

		mixed := append(slices.Clone(complete), Example{Key: "events/hour=unknown/part-0001.parquet", Size: 100})
		sumMixed, err := Compute(ctx, fromRows(mixed))
		if err != nil {
			t.Fatal(err)
		}
		if got := sumMixed.Top[0].Display(); got != "events/hour={25 values}/part-0001.parquet" {
			t.Fatalf("mixed display=%q", got)
		}
		if got := sumMixed.Top[0].Fields[0].Type; got != "VAR" {
			t.Fatalf("mixed field type=%q, want VAR", got)
		}
		verifyOracle(t, mixed)
	})

	t.Run("replayed_header_labels_learned_sample_size", func(t *testing.T) {
		var rows []Example
		for i := 1; i <= 8; i++ {
			rows = append(rows, Example{Key: fmt.Sprintf("runs/part-%04d.parquet", i), Size: 100})
		}
		sum, err := Compute(ctx, fromRows(rows))
		if err != nil {
			t.Fatal(err)
		}
		var normal, replayed strings.Builder
		if err := WriteTable(&normal, sum, "runs", "", TableOptions{}); err != nil {
			t.Fatal(err)
		}
		if err := WriteTable(&replayed, sum, "runs", "", TableOptions{Replayed: true}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(normal.String(), "· from 8 sampled names") {
			t.Fatalf("normal header unexpected:\n%s", normal.String())
		}
		if !strings.Contains(replayed.String(), "· rules learned from 8 sampled names") {
			t.Fatalf("replayed header unexpected:\n%s", replayed.String())
		}
	})

	t.Run("legend_wraps_without_truncation_at_narrow_widths", func(t *testing.T) {
		rows := []Example{
			{Key: "logs/part-0001.log", Size: 100},
			{Key: "logs/part-0002.log", Size: 100},
			{Key: "logs/part-0003.log", Size: 100},
		}
		for i := 4; i <= 8; i++ {
			rows = append(rows, Example{Key: fmt.Sprintf("logs/part-%04d.log", i), Size: 100})
		}
		for i := 1; i <= 20; i++ {
			rows = append(rows, Example{Key: fmt.Sprintf("misc/unique-file-%c.dat", 'a'+i), Size: 500})
		}
		sum, err := Compute(ctx, fromRows(rows))
		if err != nil {
			t.Fatal(err)
		}
		if !sum.Abstain || len(sum.Top) == 0 {
			t.Fatalf("precondition failed: want abstaining summary with patterns, got abstain=%v top=%d", sum.Abstain, len(sum.Top))
		}
		for _, w := range []int{80, 120, 160} {
			var out strings.Builder
			if err := WriteTable(&out, sum, "mixed", "", TableOptions{View: ViewLayouts, Width: w}); err != nil {
				t.Fatal(err)
			}
			got := out.String()
			if strings.Contains(got, "…") {
				t.Fatalf("width %d truncated legend line:\n%s", w, got)
			}
			if !strings.Contains(got, "outside the rows.") {
				t.Fatalf("width %d dropped end of legend:\n%s", w, got)
			}
			for _, line := range strings.Split(strings.TrimSuffix(got, "\n"), "\n") {
				if cells(line) > w {
					t.Fatalf("width %d exceeded (%d cells): %q", w, cells(line), line)
				}
			}
		}
	})
}

func TestFullFoldersViewIncludesNotableBranchBeyondCap(t *testing.T) {
	var keys []Example
	for i := range 42 {
		keys = append(keys, Example{Key: fmt.Sprintf("a%02d/readme.txt", i), Size: 100})
	}
	keys = append(keys, Example{Key: "zzzz/huge.bin", Size: 100 * 1024 * 1024})
	s, lines := writeReport(t, keys, TableOptions{Full: true, View: ViewFolders})
	if !s.FoldersCapped {
		t.Fatalf("expected FoldersCapped=true")
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "zzzz/") {
		t.Fatalf("the full folders view omitted notable branch zzzz/:\n%s", joined)
	}
	if !strings.Contains(joined, "FOLDER (32 of more than 32)") {
		t.Fatalf("expected heading with 32 folders, got:\n%s", joined)
	}
}

func TestShowOutsideAndDescriptors(t *testing.T) {
	var keys []Example
	for i := 1; i <= 100; i++ {
		keys = append(keys, Example{Key: fmt.Sprintf("data/part-%04d.parquet", i), Size: 1024})
	}
	// 6 distinct descriptor basenames at root (outside patterns).
	descNames := []string{"COPYING", "LICENSE", "README.md", "dataset_config.yaml", "dataset_description.json", "manifest.json"}
	for i, name := range descNames {
		keys = append(keys, Example{Key: name, Size: int64(100 + i)})
	}
	// 12 distinct shallow root outliers (unique stems/extensions so no pattern forms).
	shallowNames := []string{
		"alpha.yaml", "bravo.json", "charlie.txt", "delta.csv",
		"echo.toml", "foxtrot.xml", "golf.ini", "hotel.cfg",
		"india.tsv", "juliet.md", "kilo.log", "lima.sql",
	}
	for i, name := range shallowNames {
		keys = append(keys, Example{Key: name, Size: int64(200 + i)})
	}
	// 20 distinct deep large outliers so looseSampleSize (32) has 16 shallow + 16 big.
	deepNames := []string{
		"amber.tar", "basil.zip", "cedar.gz", "dusk.bz2", "ember.xz",
		"fjord.zst", "grove.bin", "haven.dat", "ivory.img", "jasper.iso",
		"kelp.raw", "larch.h5", "maple.nc", "noble.tif", "olive.bam",
		"pearl.cram", "quartz.vcf", "ridge.fgb", "slate.pdf", "topaz.db",
	}
	for i, name := range deepNames {
		keys = append(keys, Example{Key: "deep/sub/" + name, Size: int64(10_000_000 - i*1000)})
	}

	s, err := Compute(context.Background(), fromRows(keys))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Outside.Sample) != looseSampleSize {
		t.Fatalf("len(Outside.Sample) = %d, want %d", len(s.Outside.Sample), looseSampleSize)
	}
	if len(s.DescriptorFiles) != len(descNames) {
		t.Fatalf("len(DescriptorFiles) = %d, want %d", len(s.DescriptorFiles), len(descNames))
	}

	render := func(opts TableOptions) string {
		var out strings.Builder
		if err := WriteTable(&out, s, "bucket", "", opts); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}

	// Default output stays compact without outside examples or descriptor line.
	def := render(TableOptions{})
	if strings.Contains(def, "Outside, e.g.") || strings.Contains(def, "README, LICENSE") {
		t.Fatalf("default report unexpectedly printed outside or descriptor details:\n%s", def)
	}

	// ShowOutside > 0 prints requested count even without All, keeping the largest remaining entry.
	show12 := render(TableOptions{ShowOutside: 12})
	if strings.Contains(show12, "README, LICENSE") {
		t.Fatalf("ShowOutside without All should not print descriptor summary line:\n%s", show12)
	}
	var outsideLine string
	for _, line := range strings.Split(show12, "\n") {
		if strings.HasPrefix(line, "  Outside, e.g. ") {
			outsideLine = line
			break
		}
	}
	if outsideLine == "" {
		t.Fatalf("ShowOutside=12 missing Outside, e.g. line:\n%s", show12)
	}
	items := strings.Split(strings.TrimPrefix(outsideLine, "  Outside, e.g. "), ", ")
	if len(items) != 12 {
		t.Fatalf("ShowOutside=12 listed %d items, want 12: %q", len(items), outsideLine)
	}
	if !strings.Contains(outsideLine, "README.md") || !strings.Contains(outsideLine, "deep/sub/amber.tar") {
		t.Fatalf("ShowOutside=12 missing README.md or largest outlier: %q", outsideLine)
	}

	// ShowOutside=1 prints only the first entry.
	show1 := render(TableOptions{ShowOutside: 1})
	if !strings.Contains(show1, "  Outside, e.g. COPYING (100 B)\n") {
		t.Fatalf("ShowOutside=1 unexpected:\n%s", show1)
	}

	// ShowOutside above retained sample prints all retained entries cleanly.
	showAllRetained := render(TableOptions{ShowOutside: 100})
	var allRetainedLine string
	for _, line := range strings.Split(showAllRetained, "\n") {
		if strings.HasPrefix(line, "  Outside, e.g. ") {
			allRetainedLine = line
			break
		}
	}
	if allRetainedLine == "" {
		t.Fatalf("ShowOutside=100 missing outside line:\n%s", showAllRetained)
	}
	if got := strings.Split(strings.TrimPrefix(allRetainedLine, "  Outside, e.g. "), ", "); len(got) != looseSampleSize {
		t.Fatalf("ShowOutside=100 listed %d items, want %d", len(got), looseSampleSize)
	}

	// ShowOutside respects terminal width by wrapping onto continuation lines.
	wrapped := render(TableOptions{ShowOutside: 12, Width: 80})
	for _, line := range strings.Split(strings.TrimSuffix(wrapped, "\n"), "\n") {
		if cells(line) > 80 {
			t.Fatalf("ShowOutside wrapped line exceeded 80 cells (%d): %q", cells(line), line)
		}
	}
	if !strings.Contains(wrapped, "deep/sub/amber.tar") || !strings.Contains(wrapped, "\n    ") {
		t.Fatalf("ShowOutside at width 80 did not wrap cleanly:\n%s", wrapped)
	}

	// All shows 8 outside examples and up to 5 descriptor files.
	allOut := render(TableOptions{Full: true})
	var allOutside, allDesc string
	for _, line := range strings.Split(allOut, "\n") {
		if strings.HasPrefix(line, "  Outside, e.g. ") {
			allOutside = line
		}
		if strings.HasPrefix(line, "  README, LICENSE") {
			allDesc = line
		}
	}
	if got := strings.Split(strings.TrimPrefix(allOutside, "  Outside, e.g. "), ", "); len(got) != allOutsideLimit {
		t.Fatalf("All=true listed %d outside items, want %d: %q", len(got), allOutsideLimit, allOutside)
	}
	if !strings.Contains(allOutside, "deep/sub/amber.tar") {
		t.Fatalf("All=true missing largest outlier: %q", allOutside)
	}
	_, descExamples, hasDescEx := strings.Cut(allDesc, " · e.g. ")
	if !hasDescEx {
		t.Fatalf("All=true missing descriptor examples: %q", allDesc)
	}
	if got := strings.Split(descExamples, ", "); len(got) != allDescriptorLimit {
		t.Fatalf("All=true listed %d descriptor examples, want %d: %q", len(got), allDescriptorLimit, allDesc)
	}

	// All + ShowOutside overrides All's default of 8.
	allShow15 := render(TableOptions{Full: true, ShowOutside: 15})
	var allShow15Line string
	for _, line := range strings.Split(allShow15, "\n") {
		if strings.HasPrefix(line, "  Outside, e.g. ") {
			allShow15Line = line
			break
		}
	}
	if allShow15Line == "" {
		t.Fatalf("All+ShowOutside=15 missing outside line:\n%s", allShow15)
	}
	if got := strings.Split(strings.TrimPrefix(allShow15Line, "  Outside, e.g. "), ", "); len(got) != 15 {
		t.Fatalf("All+ShowOutside=15 listed %d items, want 15", len(got))
	}

	// Folders view (forced or abstaining) also honors ShowOutside.
	foldersOut := render(TableOptions{View: ViewFolders, ShowOutside: 5})
	if !strings.Contains(foldersOut, "  Outside, e.g. ") || !strings.Contains(foldersOut, "deep/sub/amber.tar") {
		t.Fatalf("ViewFolders with ShowOutside=5 missing outside line:\n%s", foldersOut)
	}

	// Hostile control sequences in outside names and empty descriptor Nearest are handled safely.
	synthetic := Summary{
		Total:       Measure{Count: 3, Size: 300},
		Outside:     OutsideSummary{Measure: Measure{Count: 3, Size: 300}, Sample: []Example{{Key: "bad\x1b[31m.txt", Size: 100}}},
		Descriptors: Measure{Count: 2, Size: 200},
		DescriptorFiles: []NamedMeasure{
			{Name: "LICENSE", Nearest: "", Kind: "descriptor", Measure: Measure{Count: 1, Size: 100}},
			{Name: "README.md", Nearest: "docs/README.md", Kind: "descriptor", Measure: Measure{Count: 1, Size: 100}},
		},
	}
	var synthOut strings.Builder
	if err := WriteTable(&synthOut, synthetic, "hostile", "", TableOptions{Full: true}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(synthOut.String(), "\x1b") {
		t.Fatalf("un-escaped ANSI escape in outside output: %q", synthOut.String())
	}
	if !strings.Contains(synthOut.String(), " · e.g. docs/README.md\n") {
		t.Fatalf("descriptor line did not skip empty Nearest:\n%s", synthOut.String())
	}
}
