// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/varveio/pathshape/internal/race"
)

// qcReport is the relative paths of one per-sample QC report: many file
// names, each once, as a sample folder of nf-core/sarek's Reports/ has.
func qcReport(n int) []string {
	rel := []string{"genome_results.txt", "qualimapReport.html", "css/agogo.css", "css/basic.css", "css/jquery.js", "css/doctools.js"}
	for i := 0; len(rel) < n; i++ {
		rel = append(rel, "images_qualimapReport/genome_"+word(i)+"_histogram.png")
	}
	return rel
}

// sarekReports is shaped like sarek/results-…/Reports/: eleven sample
// folders whose names do not fold into one field, each holding bamQC/ and a
// folder of its own name with the same 50 files, two more in seven of
// them and a note in one; two tumor and normal folders that repeat each
// other; and a MultiQC folder of its own.
func sarekReports() []Example {
	samples := []string{"1234N_1234N_M1", "1234N_1234N_M2", "1234N_1234N_M4", "1234N_1234N_M5", "1234N_1234N_M6", "1234N_1234N_M7", "9876T_9876T_M1", "9876T_9876T_M2", "9876T_9876T_M3", "9876T_9876T_M4", "9876T_9876T_M5"}
	var keys []Example
	for i, s := range samples {
		rel := qcReport(50)
		if i < 7 {
			rel = append(rel, "images_qualimapReport/genome_homopolymer_indels.png", "raw_data_qualimapReport/homopolymer_indels.txt")
		}
		for j, r := range rel {
			keys = append(keys, Example{Key: s + "/bamQC/" + s + "/" + r, Size: int64(1000 + 37*j + i)})
		}
		keys = append(keys, Example{Key: s + "/bamQC/", Size: 0})
	}
	keys = append(keys, Example{Key: "1234N_1234N_M4/notes.txt", Size: 9})
	for _, s := range []string{"1234N", "9876T"} {
		for j, r := range qcReport(40) {
			keys = append(keys, Example{Key: s + "/bamQC/" + s + ".recal/" + r, Size: int64(30000 + 101*j)})
		}
		keys = append(keys, Example{Key: s + "/MarkDuplicates/" + s + ".bam.metrics", Size: 3500})
	}
	for j := range 20 {
		keys = append(keys, Example{Key: fmt.Sprintf("MultiQC/multiqc_data/%c_stats.txt", 'a'+j), Size: 3000})
	}
	return keys
}

// checkFolderSummary audits a summary against the listing: every count is
// rematched by the production predicates and by an independent replay of
// their wire form, in which no two rows accept one file and each
// repeated-folder row's template gives its paths back.
func checkFolderSummary(t *testing.T, keys []Example, s Summary) {
	t.Helper()
	if err := auditFolderSummary(s, fromRows(keys)); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var wire Summary
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	wire.hidden = s.hidden // The rules that are not shown are not on the wire.
	checkEveryRecord(t, keys, wire)
}

func folderRows(s Summary) []Row {
	var rows []Row
	for _, row := range s.Top {
		if row.Rule.Folder != nil {
			rows = append(rows, row)
		}
	}
	return rows
}

// checkLeafAnswer checks that s, the answer of keys, is the one that the
// rows of file names alone give: the rules learned from keys less their
// repeated folders, counted over keys. Their rows, coverage, abstention,
// limits, candidates, largest files and descriptors are compared.
func checkLeafAnswer(t *testing.T, keys []Example, s Summary) {
	t.Helper()
	rules := learnAll(t, keys)
	leaves := *rules
	leaves.models, leaves.reasons, leaves.distinct = rules.leaves()
	leaves.baseline = nil
	want, err := leaves.Recount(t.Context(), fromRows(keys), int64(len(keys)))
	if err != nil {
		t.Fatal(err)
	}
	type answer struct {
		Top             []Row
		Matched         Measure
		Covered         Shares
		Outside         OutsideSummary
		Abstain, Capped bool
		Reasons         []string
		Distinct        int
		Largest         []Example
		Descriptors     Measure
		DescriptorFiles []NamedMeasure
	}
	of := func(s Summary) answer {
		return answer{s.Top, s.Matched, s.Covered, s.Outside, s.Abstain, s.Inference.Capped, s.Inference.Reasons, s.Distinct, s.Largest, s.Descriptors, s.DescriptorFiles}
	}
	if len(folderRows(s)) != 0 || !reflect.DeepEqual(of(want), of(s)) {
		t.Fatalf("want the answer of the rows of file names alone:\nwant %+v\ngot  %+v", of(want), of(s))
	}
}

// The sample folders of sarek's Reports/ repeat one report of 50 file names
// or more. Rows of file names give each name its own row, which no 15
// groups can sum up, so the summary abstained; one repeated-folder row per
// repeated structure sums the folder up.
func TestRepeatedFoldersSumUpSampleReports(t *testing.T) {
	keys := sarekReports()
	s, lines := writeReport(t, keys, TableOptions{})
	checkFolderSummary(t, keys, s)

	if s.Abstain {
		t.Fatalf("a folder of repeated sample reports abstains:\n%s", strings.Join(lines, "\n"))
	}
	rows := folderRows(s)
	if len(rows) != 2 {
		t.Fatalf("want two repeated-folder rows, got %d:\n%s", len(rows), strings.Join(lines, "\n"))
	}
	samples := rows[0]
	if samples.Template != "{1}/bamQC/{2}/{3}" || samples.Measure.Count != 11*50+7*2 {
		t.Fatalf("sample row %q holds %d files", samples.Template, samples.Measure.Count)
	}
	if f := samples.Fields; len(f) != 3 || f[0].Type != "VAR" || f[1].SameAsField != 1 || f[2].Type != "RELATIVE_PATH" ||
		f[0].Statistics.Distinct != 11 || f[2].Statistics.Distinct != 52 {
		t.Fatalf("sample row fields %+v", samples.Fields)
	}
	if pair := rows[1]; pair.Template != "{1}/{2}" || pair.Measure.Count != 2*41 || pair.Display() != "{1234N,9876T}/{82 paths}" {
		t.Fatalf("tumor and normal row %q (%s) holds %d files", pair.Template, pair.Display(), pair.Measure.Count)
	}
	if !slices.ContainsFunc(lines, func(line string) bool {
		return strings.HasPrefix(line, "        564  ") && strings.HasSuffix(line, "  {A=name · 11 values}/bamQC/{=A}/{52 paths}")
	}) {
		t.Fatalf("no line for the sample folders:\n%s", strings.Join(lines, "\n"))
	}

	// The note in one sample folder is no relative path that two of them
	// share, so it stays outside the row; so do the MultiQC files.
	if s.Outside.Measure.Count != 1+20+11 {
		t.Fatalf("outside %+v", s.Outside.Measure)
	}
}

// A repeated folder whose member names fold into a field (sample01 to
// sample11) still repeats more file names than 15 groups hold; it gets the
// same row, and its first field is the folded names.
func TestRepeatedFoldersWithFoldedNames(t *testing.T) {
	var keys []Example
	for i := range 11 {
		s := fmt.Sprintf("sample%02d", i+1)
		for j, r := range qcReport(53) {
			keys = append(keys, Example{Key: s + "/bamQC/" + s + "/" + r, Size: int64(1000 + j)})
		}
	}
	s, lines := writeReport(t, keys, TableOptions{})
	checkFolderSummary(t, keys, s)
	if s.Abstain || len(s.Top) != 1 || s.Top[0].Measure.Count != 11*53 || s.Top[0].Rule.Folder == nil {
		t.Fatalf("folded sample folders:\n%s", strings.Join(lines, "\n"))
	}
}

// Siblings that are not repeats of one another make no repeated-folder
// row.
func TestUnlikeSiblingsKeepTheirRows(t *testing.T) {
	cases := map[string][]Example{}

	// Two genome builds with different files.
	var genomes []Example
	for j, f := range []string{"genome.fa", "genome.fa.fai", "genome.dict", "bwa/genome.amb", "bwa/genome.ann", "bwa/genome.bwt", "bwa/genome.pac", "bwa/genome.sa"} {
		genomes = append(genomes, Example{Key: "GRCh38/" + f, Size: int64(100 + j)})
	}
	for j := range 9 {
		genomes = append(genomes, Example{Key: fmt.Sprintf("hg19/chromosomes/chr%d.fa.gz", j+1), Size: int64(200 + j)})
	}
	cases["genome builds"] = genomes

	// Two plate wells with disjoint files.
	var wells []Example
	for j := range 8 {
		wells = append(wells, Example{Key: fmt.Sprintf("plate-01_A1/image_%c.tif", 'a'+j), Size: 10})
		wells = append(wells, Example{Key: fmt.Sprintf("plate-01_A2/measure_%c.csv", 'a'+j), Size: 10})
	}
	cases["disjoint wells"] = wells

	// Aligner folders with similar files, which rows of file names already
	// describe in a few groups.
	var aligners []Example
	for _, a := range []string{"bowtie2", "bwa", "star"} {
		for i := range 12 {
			for _, ext := range []string{".bam", ".bam.bai", ".flagstat.txt", ".idxstats.txt", ".stats.txt"} {
				aligners = append(aligners, Example{Key: fmt.Sprintf("%s/sample%02d%s", a, i+1, ext), Size: int64(10 + i)})
			}
		}
	}
	cases["aligners"] = aligners

	// Run folders with a numbered checkpoint series and a config each.
	var runs []Example
	for r := range 30 {
		for step := range 20 {
			runs = append(runs, Example{Key: fmt.Sprintf("runs/run-%03d/checkpoints/step-%05d.safetensors", r+1, (step+1)*1000), Size: 5000})
		}
		runs = append(runs, Example{Key: fmt.Sprintf("runs/run-%03d/config.json", r+1), Size: 100})
		runs = append(runs, Example{Key: fmt.Sprintf("runs/run-%03d/metrics.csv", r+1), Size: 300})
	}
	cases["checkpoint runs"] = runs

	for name, keys := range cases {
		t.Run(name, func(t *testing.T) {
			s, err := Compute(context.Background(), fromRows(keys))
			if err != nil {
				t.Fatal(err)
			}
			checkFolderSummary(t, keys, s)
			checkLeafAnswer(t, keys, s)
		})
	}
}

// alpha-x and beta-y share 20 reports, half or more of each, and beta-y
// and gamma-z share 20 others, half or more of each: both pairs qualify
// alone, and alpha-x and gamma-z share nothing. One pair is a row, with
// the reports it shares, and the third folder is not put in it through
// beta-y.
func TestRepeatedFoldersDoNotChain(t *testing.T) {
	var keys []Example
	add := func(folder, prefix string, n int) {
		for j := range n {
			keys = append(keys, Example{Key: fmt.Sprintf("%s/%s_%c.txt", folder, prefix, 'a'+j), Size: 10})
		}
	}
	add("alpha-x", "left", 6)
	add("alpha-x", "middle", 20)
	add("beta-y", "middle", 20)
	add("beta-y", "right", 20)
	add("gamma-z", "right", 20)
	add("gamma-z", "far", 6)
	s, err := Compute(context.Background(), fromRows(keys))
	if err != nil {
		t.Fatal(err)
	}
	checkFolderSummary(t, keys, s)
	rows := folderRows(s)
	if len(rows) != 1 {
		t.Fatalf("want one repeated-folder row, got %v", templates(s.Top))
	}
	f := rows[0].Rule.Folder
	if !f.Open || len(f.Tails) != 20 || rows[0].Measure.Count != 40 || rows[0].Display() != "{alpha-x,beta-y}/{20 paths}" {
		t.Fatalf("want open alpha-x and beta-y with 20 shapes, 40 files; got open=%v display=%q shapes=%d files=%d exclude=%v", f.Open, rows[0].Display(), len(f.Tails), rows[0].Measure.Count, f.Exclude)
	}
	if _, _, ok := f.match("gamma-z/mid_01.txt"); ok {
		t.Fatalf("gamma-z should not match open folder rule")
	}
}

// A row of file names that holds a quarter of a repeated folder's bytes
// keeps its files, inside the folders and out, and the repeated-folder row
// holds the rest.
func TestRepeatedFolderKeepsAUsefulRowOfFileNames(t *testing.T) {
	var keys []Example
	for _, s := range []string{"amber", "basil", "cedar", "delta", "ember", "fjord"} {
		keys = append(keys, Example{Key: s + "/aligned.bam", Size: 9000})
		for j, r := range qcReport(30) {
			keys = append(keys, Example{Key: s + "/qc/" + r, Size: int64(700 + j)})
		}
	}
	s, lines := writeReport(t, keys, TableOptions{})
	checkFolderSummary(t, keys, s)
	var bam, folder *Row
	for i := range s.Top {
		switch {
		case s.Top[i].Rule.Folder != nil:
			folder = &s.Top[i]
		case strings.HasSuffix(s.Top[i].Template, "aligned.bam"):
			bam = &s.Top[i]
		}
	}
	if bam == nil || folder == nil || bam.Measure.Count != 6 || folder.Measure.Count != 6*30 {
		t.Fatalf("want the bam row and the folder row:\n%s", strings.Join(lines, "\n"))
	}
}

// A repeated-folder row repeats what lies past its largest member folder,
// not past its first file.
func TestRepeatsOfAFolderRow(t *testing.T) {
	if got := repeats(Row{Measure: Measure{Count: 20}}); got != 19 {
		t.Fatal(got)
	}
	if got := repeats(Row{Measure: Measure{Count: 20}, instance: 11}); got != 9 {
		t.Fatal(got)
	}
}

// word is a name of letters alone, different for each n, so that no two
// spell one shape.
func word(n int) string {
	b := []byte{'a', 'a', 'a', 'a'}
	for i := len(b) - 1; i >= 0; i-- {
		b[i] = byte('a' + n%26)
		n /= 26
	}
	return string(b)
}

// checkFolderCores asserts what a repeated-folder row publishes: every
// member folder has files whose relative shape is one that all members
// have and that the row supports, at least half of its files that the
// row may take: those whose shape the row supports.
func checkFolderCores(t *testing.T, keys []Example, s Summary) {
	t.Helper()
	for r, row := range s.Top {
		f := row.Rule.Folder
		if f == nil {
			continue
		}
		supported := map[string]bool{}
		for _, tail := range f.Tails {
			supported[tail] = true
		}
		shapes := map[string]map[string]int{}
		files := map[string]int{}
		for _, x := range keys {
			if _, ok := eligible(x.Key, x.Size); !ok || !strings.HasPrefix(x.Key, f.Parent) {
				continue
			}
			member, inside, ok := strings.Cut(x.Key[len(f.Parent):], "/")
			if !ok {
				continue
			}
			if f.Open {
				if _, _, matched := f.match(x.Key); !matched {
					continue
				}
			} else if !slices.Contains(f.Names, member) {
				continue
			}
			held := false
			for o, other := range s.Top {
				if o != r {
					if other.Rule.match(splitPath(x.Key), strings.Split(x.Key, "/")) {
						held = true
					}
				}
			}
			if held {
				continue
			}
			if shape, ok := tailShape(inside, member); ok && supported[shape] {
				files[member]++
				if shapes[member] == nil {
					shapes[member] = map[string]int{}
				}
				shapes[member][shape]++
			}
		}
		members := f.Names
		if f.Open {
			for m := range files {
				members = append(members, m)
			}
		}
		for _, member := range members {
			core := 0
			for shape, n := range shapes[member] {
				all := true
				for _, other := range members {
					all = all && shapes[other][shape] > 0
				}
				if all {
					core += n
				}
			}
			if 2*core < files[member] || core < 2 {
				t.Fatalf("%s: member %s has %d of its %d files in shapes every member shares", row.Template, member, core, files[member])
			}
		}
	}
}

// Four sample folders share their assets; two of them share alignment
// reports and two others variant reports. Once the asset rows keep their
// files, sample01 and sample03 share nothing, so no row may join them.
func TestFolderRowCoreHoldsForThePublishedRule(t *testing.T) {
	var keys []Example
	add := func(member, folder string, from, n int) {
		for i := range n {
			keys = append(keys, Example{Key: member + "/" + folder + "/" + word(from+i) + ".txt", Size: 10})
		}
	}
	for _, m := range []string{"sample01", "sample02", "sample03", "sample04"} {
		add(m, "assets", 0, 30)
	}
	add("sample01", "alignment", 100, 9)
	add("sample02", "alignment", 100, 9)
	add("sample02", "variants", 200, 9)
	add("sample03", "variants", 200, 9)
	add("sample04", "other", 300, 40)
	slices.SortFunc(keys, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
	s, err := Compute(context.Background(), fromRows(keys))
	if err != nil {
		t.Fatal(err)
	}
	checkFolderSummary(t, keys, s)
	checkFolderCores(t, keys, s)
}

// An empty component inside the member folders is a component of its
// own, never a copy of the member's name, and fifteen of them in a row
// leave the template within its fields.
func TestEmptyComponentIsNotTheMemberName(t *testing.T) {
	for name, inner := range map[string]string{"one": "qc//", "fifteen": "qc" + strings.Repeat("/", 16)} {
		t.Run(name, func(t *testing.T) {
			var keys []Example
			for _, member := range []string{"replicate_beta", "run-alpha"} {
				for _, f := range []string{"alpha.txt", "bravo.json", "charlie.csv", "delta.tsv", "echo.html", "foxtrot.png"} {
					keys = append(keys, Example{Key: member + "/" + inner + f, Size: 10})
				}
			}
			s, err := Compute(context.Background(), fromRows(keys))
			if err != nil {
				t.Fatal(err)
			}
			checkFolderSummary(t, keys, s)
		})
	}
}

// The files of a repeated-folder row are at many depths. Where the
// row is left out, its examples go to the outside, and they are the same
// whichever order the listing offers the files in: a shallower file
// offered last still displaces a deeper one.
func TestFolderRowExamplesDoNotDependOnOrder(t *testing.T) {
	var keys []string
	for _, member := range []string{"replicate_beta", "run-alpha"} {
		for i := range 8 {
			keys = append(keys, member+"/aardvark/deep/"+word(i)+".dat")
		}
		keys = append(keys, member+"/z-report.txt")
	}
	f := &FolderRule{Names: []string{"replicate_beta", "run-alpha"}}
	for _, k := range keys {
		member, inside, _ := strings.Cut(k, "/")
		shape, _ := tailShape(inside, member)
		if !slices.Contains(f.Tails, shape) {
			f.Tails = append(f.Tails, shape)
		}
	}
	bag := func(keys []string) []string {
		var g tally
		for _, k := range keys {
			member, tail, ok := f.match(k)
			if !ok {
				t.Fatalf("rule does not accept %q", k)
			}
			g.addFolder(f, k, member, tail, Example{Key: k, Size: 2}, Measure{Count: 1, Size: 2}, 1)
		}
		return keyList(g.bag.list())
	}
	reports := slices.Clone(keys)
	slices.SortStableFunc(reports, func(a, b string) int {
		return compareBool(strings.HasSuffix(b, "z-report.txt"), strings.HasSuffix(a, "z-report.txt"))
	})
	if sorted, first := bag(keys), bag(reports); !slices.Equal(sorted, first) {
		t.Fatalf("examples depend on the order:\nsorted %v\nfirst  %v", sorted, first)
	}
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

func keyList(xs []Example) []string {
	var out []string
	for _, x := range xs {
		out = append(out, x.Key)
	}
	return out
}

// skewedSnapshots is one reference folder of 60,000 relative shapes and
// 500 snapshot folders of the same ten files, all of them in the
// reference too.
func skewedSnapshots() []Example {
	var keys []Example
	meta := []string{"manifest.json", "index.html", "README.md", "LICENSE", "config.yaml", "checksums.txt", "schema.json", "notes.txt", "VERSION", "CHANGES.md"}
	for _, m := range meta {
		keys = append(keys, Example{Key: "reference/" + m, Size: 10})
	}
	for i := range 60000 {
		keys = append(keys, Example{Key: "reference/" + word(i) + ".dat", Size: 10})
	}
	for i := range 500 {
		for _, m := range meta {
			keys = append(keys, Example{Key: "snapshot-" + word(1000+i) + "/" + m, Size: 10})
		}
	}
	slices.SortFunc(keys, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
	return keys
}

// The search for repeated folders is bounded by its work, member
// checks included, so that a skewed listing that fits the sample does not
// make the summary slow. Unbounded, the search here compares the
// reference's 60,000 shapes with each snapshot, about 30 million visits,
// a second on a laptop; bounded, a few hundredths.
func TestFolderSearchIsBounded(t *testing.T) {
	if race.Enabled {
		t.Skip("timing under the race detector")
	}
	keys := skewedSnapshots()
	items := make(sampleHeap, len(keys))
	for i, x := range keys {
		items[i] = sampleItem{x: x}
	}
	reasons := map[string]bool{}
	leaves, distinct, _, _ := discoverRules(context.Background(), items, reasons)
	start := time.Now()
	withFolders(&folderWork{ctx: context.Background()}, items, leaves, distinct, reasons, nil)
	if took := time.Since(start); took > 400*time.Millisecond {
		t.Fatalf("the search for repeated folders took %v", took)
	}
}

// The search for repeated folders ends when its context does.
func TestFolderSearchStopsWithItsContext(t *testing.T) {
	if race.Enabled {
		t.Skip("timing under the race detector")
	}
	keys := skewedSnapshots()
	items := make(sampleHeap, len(keys))
	for i, x := range keys {
		items[i] = sampleItem{x: x}
	}
	reasons := map[string]bool{}
	leaves, distinct, _, _ := discoverRules(context.Background(), items, reasons)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	models, _ := withFolders(&folderWork{ctx: ctx}, items, leaves, distinct, reasons, nil)
	if took := time.Since(start); took > 200*time.Millisecond {
		t.Fatalf("a stopped search took %v", took)
	}
	if len(models) != len(leaves) {
		t.Fatal("a stopped search still added repeated folders")
	}
	if _, err := Compute(ctx, fromRows(keys)); !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped compute: %v", err)
	}
}

// methylseqLike is shaped like work/methylseq/: fourteen large series, a
// task folder layout of four .command files in 58 task folders, which is
// one group of four rows, and a MultiQC plot folder that repeats 28 plots
// as pdf, png and svg; with loose notes, the rows of file names just pass
// the bar.
func methylseqLike() []Example {
	var keys []Example
	for k := range 14 {
		for i := range 140 {
			keys = append(keys, Example{Key: fmt.Sprintf("%s/%s_%04d.%s", word(10+k), word(10+k), i+1, word(40+k)), Size: 1000})
		}
	}
	for i := range 58 {
		task := fmt.Sprintf("%02x/%030x", i*4, i*977+12345)
		for _, ext := range []string{"run", "log", "err", "sh"} {
			keys = append(keys, Example{Key: task + "/.command." + ext, Size: 100})
		}
	}
	for _, format := range []string{"pdf", "png", "svg"} {
		for p := range 28 {
			keys = append(keys, Example{Key: "qc/multiqc_plots/" + format + "/" + word(500+p) + "_plot." + format, Size: 100})
		}
	}
	for i := range 1900 {
		keys = append(keys, Example{Key: "notes/" + word(2000+i) + "/" + word(9000+i) + "." + word(5000+i), Size: 10})
	}
	slices.SortFunc(keys, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
	return keys
}

// A repeated-folder row that takes a group's place must not turn an
// answer that the rows of file names give into an abstention.
func TestFolderRowDoesNotTurnAnAnswerIntoAbstention(t *testing.T) {
	keys := methylseqLike()
	s, lines := writeReport(t, keys, TableOptions{})
	checkFolderSummary(t, keys, s)
	if s.Abstain {
		t.Fatalf("a repeated-folder row turned the answer into an abstention:\n%s", strings.Join(lines, "\n"))
	}
}

// Three sample folders each export four reports as .json, .tsv, .csv
// and .txt; the rows of file names describe all of them in four suffix
// groups, which an answer shows, so no repeated-folder row replaces them.
func TestSuffixGroupsThatFitKeepTheirRows(t *testing.T) {
	var keys []Example
	for _, sample := range []string{"sample01", "sample02", "sample03"} {
		for _, report := range []string{"coverage", "mapping", "quality", "inserts"} {
			for _, ext := range []string{".json", ".tsv", ".csv", ".txt"} {
				keys = append(keys, Example{Key: sample + "/" + report + ext, Size: 10})
			}
		}
	}
	slices.SortFunc(keys, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
	s, err := Compute(context.Background(), fromRows(keys))
	if err != nil {
		t.Fatal(err)
	}
	checkFolderSummary(t, keys, s)
	checkLeafAnswer(t, keys, s)
}

func templates(rows []Row) []string {
	var out []string
	for _, row := range rows {
		out = append(out, row.Display())
	}
	return out
}

// Member folders that share a key= prefix keep it in the template, and
// their field is named by the key.
func TestKeyValueMembersKeepTheirKey(t *testing.T) {
	var keys []Example
	for _, day := range []string{"day=2026-11-24", "day=2026-11-25"} {
		for i := range 16 {
			keys = append(keys, Example{Key: day + "/" + word(i) + "_report." + word(100+i), Size: 10})
		}
	}
	s, err := Compute(context.Background(), fromRows(keys))
	if err != nil {
		t.Fatal(err)
	}
	checkFolderSummary(t, keys, s)
	rows := folderRows(s)
	if len(rows) != 1 || rows[0].Template != "day={1}/{2}" {
		t.Fatalf("want one row day={1}/{2}, got %v", templates(s.Top))
	}
	if name := rows[0].Fields[0].Name; name == nil || *name != "day" {
		t.Fatalf("field 1 name %v", name)
	}
}

// Two repeated folders with one template are no silent loss: the
// summary says that layouts could not be told apart (ambiguous_title).
func TestFolderTitleCollisionIsAmbiguous(t *testing.T) {
	keys := collidingFolders()
	s, err := Compute(context.Background(), fromRows(keys))
	if err != nil {
		t.Fatal(err)
	}
	checkFolderSummary(t, keys, s)
	if !slices.Contains(s.Inference.Reasons, "ambiguous_title") {
		t.Fatalf("two repeated folders of one template, reasons %v, rows %v", s.Inference.Reasons, templates(s.Top))
	}
}

// Two repeated folders of one template that both rank below the rows an
// answer shows leave no row of the answer ambiguous: it has no repeated
// folder and says nothing of their template.
func TestFolderTitleCollisionLeftOutIsNotAmbiguous(t *testing.T) {
	var keys []Example
	for k := range TemplateMaxRows {
		for i := range 200 {
			keys = append(keys, Example{Key: fmt.Sprintf("%s%d.csv", strings.Repeat("v-", k+1), i), Size: 1000})
		}
	}
	keys = append(keys, collidingFolders()...)
	s, err := Compute(context.Background(), fromRows(keys))
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(s.Inference.Reasons, "ambiguous_title") {
		t.Fatalf("reasons %v, rows %v", s.Inference.Reasons, templates(s.Top))
	}
	checkLeafAnswer(t, keys, s)
}

// collidingFolders holds two repeated folders of one template.
func collidingFolders() []Example {
	var keys []Example
	for _, member := range []string{"lane-a", "lane-b"} {
		for i := range 60 {
			keys = append(keys, Example{Key: member + "/" + word(i) + "." + word(300+i), Size: 10})
		}
	}
	for _, member := range []string{"pool-c", "pool-d", "pool-e"} {
		for i := range 59 {
			keys = append(keys, Example{Key: member + "/" + word(1000+i) + "." + word(1300+i), Size: 10})
		}
	}
	return keys
}

// publicListing has a repeated folder whose relative paths each spell the
// member's name, 258 of them, under an empty component (qc//), beside
// key=value folders that repeat 16 reports.
func publicListing() []Example {
	var keys []Example
	for _, member := range []string{"run-alpha", "run-beta"} {
		for i := range 129 {
			keys = append(keys, Example{Key: "runs/" + member + "/qc//" + member + "." + word(i) + ".log", Size: 10})
		}
	}
	for _, day := range []string{"day=2026-11-24", "day=2026-11-25"} {
		for i := range 16 {
			keys = append(keys, Example{Key: "days/" + day + "/" + word(i) + "_report." + word(100+i), Size: 10})
		}
	}
	slices.SortFunc(keys, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
	return keys
}

// A relative path field counts its literal tails up to the cap of 256,
// keeps an empty component as its own, and prints as {>256 paths}; a
// key=value member keeps its key.
func TestRelativePathFieldThroughTheTable(t *testing.T) {
	keys := publicListing()
	s, lines := writeReport(t, keys, TableOptions{})
	checkFolderSummary(t, keys, s)
	got := map[string]Row{}
	for _, row := range folderRows(s) {
		got[row.Template] = row
	}
	runs, days := got["runs/{1}/qc/{2}"], got["days/day={1}/{2}"]
	if runs.Rule == nil || days.Rule == nil {
		t.Fatalf("rows %v", templates(s.Top))
	}
	if f := runs.Fields[1]; f.Type != "RELATIVE_PATH" || f.Statistics.MoreThan != distinctCap || runs.Measure.Count != 258 {
		t.Fatalf("runs field %+v", f)
	}
	if f := days.Fields[0]; f.Name == nil || *f.Name != "day" || days.Fields[1].Type != "RELATIVE_PATH" || days.Fields[1].Statistics.Distinct != 16 {
		t.Fatalf("days fields %+v", days.Fields)
	}
	for _, want := range []string{"runs/{run-alpha,run-beta}/qc/{>256 paths}", "days/day={2026-11-24,2026-11-25}/{16 paths}"} {
		if !slices.ContainsFunc(lines, func(line string) bool { return strings.HasSuffix(line, "  "+want) }) {
			t.Fatalf("no line %q:\n%s", want, strings.Join(lines, "\n"))
		}
	}
}

// The check of the core once useful groups keep their files is
// charged to the search before it runs: with the budget left short of
// it, the cluster is not admitted and the search stops.
func TestFolderAdmissionIsBounded(t *testing.T) {
	var keys []Example
	for _, member := range []string{"replicate_beta", "run-alpha"} {
		for i := range 300 {
			keys = append(keys, Example{Key: "zz/" + member + "/report-" + word(300+i) + ".txt", Size: 1})
		}
	}
	items := make(sampleHeap, len(keys))
	for i, x := range keys {
		items[i] = sampleItem{x: x}
	}
	leaves, _, _, _ := discoverRules(context.Background(), items, map[string]bool{})
	search := func() (*folderSearch, []*sibling) {
		s := &folderSearch{folderWork: &folderWork{ctx: context.Background()}, items: items, leaves: leaves, owner: make([]int32, len(items))}
		for i := range s.owner {
			s.owner[i] = -1
		}
		for mi, m := range leaves {
			for _, it := range m.items {
				s.owner[it] = int32(mi)
			}
		}
		var members []*sibling
		for k, name := range []string{"replicate_beta", "run-alpha"} {
			m := &sibling{name: name, lo: 300 * k, hi: 300 * (k + 1)}
			m.read(items, len("zz/"))
			members = append(members, m)
		}
		return s, members
	}

	s, members := search()
	if s.admit(members, "zz/", members, len("zz/")) == nil {
		t.Fatal("the run folders make no repeated-folder row; the fixture shows nothing")
	}

	// Leave the budget what admission charged before the check, and less
	// than the check.
	s, members = search()
	s.done = folderWorkLimit - 4*600 - 1
	if m := s.admit(members, "zz/", members, len("zz/")); m != nil || s.done != folderWorkLimit {
		t.Fatal("admission checked the core past the budget left to it")
	}
}

// The wire oracle reads a relative path with a newline in it.
func TestRelativePathWithANewline(t *testing.T) {
	var keys []Example
	for _, member := range []string{"replicate_beta", "run-alpha"} {
		for i := range 15 {
			keys = append(keys, Example{Key: member + "/report-" + word(i) + ".txt", Size: 10})
		}
		keys = append(keys, Example{Key: member + "/line\nbreak.txt", Size: 10})
	}
	slices.SortFunc(keys, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
	s, err := Compute(context.Background(), fromRows(keys))
	if err != nil {
		t.Fatal(err)
	}
	if rows := folderRows(s); len(rows) != 1 || rows[0].Measure.Count != 32 {
		t.Fatalf("want one row of the 32 files, got %v", templates(s.Top))
	}
	checkFolderSummary(t, keys, s)
}

// overlapListing is a listing in which a repeated folder whose shape the
// sample learned overlaps a row of file names on a file the sample
// missed: no two rows that an answer shows may accept it.
func overlapListing() []Example {
	stems := []string{"summary", "coverage", "quality", "inserts", "duplicates", "gc", "mapping", "counts", "reads", "lengths"}
	var keys []Example
	for _, member := range []string{"sample=patient01", "control-x", "case-y"} {
		for _, stem := range stems {
			keys = append(keys, Example{Key: member + "/qc/" + stem + ".txt", Size: 2})
		}
	}
	keys = append(keys,
		Example{Key: "control-x/qc/histogram-00001.json", Size: 2},
		Example{Key: "case-y/qc/histogram-00001.json", Size: 2},
		Example{Key: "sample=other1/qc/histogram-00002.json", Size: 2},
		Example{Key: "sample=other2/qc/histogram-00003.json", Size: 2},
		Example{Key: "sample=patient01/qc/histogram-00001.json", Size: 1},
	)
	for i := range 100000 {
		keys = append(keys, Example{Key: fmt.Sprintf("audit-%06d.log", i), Size: 1})
	}
	slices.SortFunc(keys, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
	return keys
}

// summaryAndReads computes the summary of keys and returns it with the
// number of times the listing was read.
func summaryAndReads(t *testing.T, keys []Example) (Summary, int) {
	t.Helper()
	reads := 0
	s, err := Compute(context.Background(), func(add func(string, int64) error) error {
		reads++
		return fromRows(keys)(add)
	})
	if err != nil {
		t.Fatal(err)
	}
	return s, reads
}

// checkAnswerWithoutFolders checks that the summary of keys has, after two
// reads, no repeated-folder row, and that the listing less the file named
// has one: the one file is what the answer turns on.
func checkAnswerWithoutFolders(t *testing.T, keys []Example, overlapping string) Summary {
	t.Helper()
	s, reads := summaryAndReads(t, keys)
	if reads != 2 {
		t.Fatalf("the listing was read %d times, want 2", reads)
	}
	checkFolderSummary(t, keys, s)
	checkLeafAnswer(t, keys, s)
	rest := slices.DeleteFunc(slices.Clone(keys), func(x Example) bool { return x.Key == overlapping })
	if len(rest) != len(keys)-1 {
		t.Fatalf("the listing has no %q", overlapping)
	}
	if beside, reads := summaryAndReads(t, rest); len(folderRows(beside)) == 0 || reads != 2 {
		t.Fatalf("the listing less %q: %d reads, rows %v; the fixture no longer has the overlap", overlapping, reads, templates(beside.Top))
	}
	return s
}

// An overlap that the sample did not hold is found by the count. The
// answer is then the one without repeated folders, which the same count
// gives: the listing is read twice, as where there is no overlap, so no
// read that two passes finish runs out of time for a third, and nothing
// in the answer depends on how long a pass takes.
func TestOverlapOutsideTheSampleIsSettledInTwoReads(t *testing.T) {
	checkAnswerWithoutFolders(t, overlapListing(), "sample=patient01/qc/histogram-00001.json")
}

// A repeated-folder row that the answer leaves takes no place in the
// ranking. Twelve rows rank ahead of the 20 plain files by their files,
// so with the row among them, though unpublished, plain would fall to
// the tail that is ranked by files and bytes together, and a row of two
// large files would take its place.
func TestFolderRowLeftOutTakesNoRank(t *testing.T) {
	keys := overlapListing()
	for i, x := range keys {
		if x.Key == "case-y/qc/histogram-00001.json" || x.Key == "sample=other1/qc/histogram-00002.json" {
			keys[i].Size = 3
		}
	}
	for _, stem := range []string{"trim", "filter", "align", "sort", "index", "merge", "report", "count", "dedupe", "classify"} {
		for i := range 64 {
			keys = append(keys, Example{Key: fmt.Sprintf("process-%s-%05d.dat", stem, i+1), Size: 1})
		}
	}
	for i := range 20 {
		keys = append(keys, Example{Key: fmt.Sprintf("plain-%05d.csv", i+1), Size: 1})
	}
	for i, stem := range []string{"reads", "genome", "coding", "segments"} {
		for n := range 2 {
			keys = append(keys, Example{Key: fmt.Sprintf("%s-%05d.bam", stem, n+1), Size: int64(2000 + 1000*i)})
		}
	}
	slices.SortFunc(keys, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
	s := checkAnswerWithoutFolders(t, keys, "sample=patient01/qc/histogram-00001.json")
	if !slices.ContainsFunc(s.Top, func(row Row) bool { return row.Template == "plain-{1}.csv" && row.Measure.Count == 20 }) {
		t.Fatalf("the 20 plain files have no row: %v", templates(s.Top))
	}
}

// The rows of file names that a repeated-folder row replaced come back
// with their files where the answer leaves it: an answer that the rows
// of file names alone show is not turned into an abstention.
func TestFolderRowLeftOutGivesItsFilesBack(t *testing.T) {
	keys := overlapListing()
	for i, x := range keys {
		if strings.HasPrefix(x.Key, "sample=patient01/qc/") && strings.HasSuffix(x.Key, ".txt") {
			keys[i].Size = 5000
		}
	}
	keys = append(keys, Example{Key: "archive.tar", Size: 330000}, Example{Key: "README.md", Size: 10})
	slices.SortFunc(keys, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
	s := checkAnswerWithoutFolders(t, keys, "sample=patient01/qc/histogram-00001.json")
	if s.Abstain || len(s.DescriptorFiles) != 1 {
		t.Fatalf("abstain %v, covered %d of %d bytes, descriptors %v", s.Abstain, s.Matched.Size, s.Total.Size, s.DescriptorFiles)
	}
}

// An overlap among the sample's own files is settled before the count:
// the sample is learned again without that repeated folder, in memory,
// and the other repeated folder keeps its row. One row of file names
// holds index/genome.fa.0123 under every folder of run-alpha, the shared
// references/ and the 20 that run-alpha alone has, so the repeated
// folders of runs/ would share references/index/genome.fa.0123 with it.
func TestOverlapInTheSampleIsSettledBeforeTheCount(t *testing.T) {
	var keys []Example
	for _, member := range []string{"replicate_beta", "run-alpha"} {
		for i := range 40 {
			keys = append(keys, Example{Key: "runs/" + member + "/report-" + word(i) + ".txt", Size: 10})
		}
		keys = append(keys, Example{Key: "runs/" + member + "/references/index/genome.fa.0123", Size: 10})
	}
	for i := range 20 {
		keys = append(keys,
			Example{Key: "runs/run-alpha/" + word(400+i) + "/index/genome.fa.0123", Size: 10},
			Example{Key: "misc/" + word(300+i) + "/notes.md", Size: 10})
	}
	for _, member := range []string{"x-one", "y_two"} {
		for i := range 16 {
			keys = append(keys, Example{Key: "other/" + member + "/" + word(100+i) + ".csv", Size: 10})
		}
	}
	slices.SortFunc(keys, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
	s, reads := summaryAndReads(t, keys)
	if reads != 2 {
		t.Fatalf("the listing was read %d times, want 2", reads)
	}
	checkFolderSummary(t, keys, s)
	want := []string{"other/{1}/{2}", "runs/run-alpha/{1}/index/genome.fa.0123", "misc/{1}/notes.md"}
	var got []string
	for _, row := range s.Top {
		got = append(got, row.Template)
	}
	if !slices.Equal(got, want) || s.Top[1].Measure.Count != 21 {
		t.Fatalf("want %v with the 21 genome files in one row, got %v", want, templates(s.Top))
	}
}

// A row of file names that a repeated-folder row replaced does not hide
// an overlap. The rows 1/reads-{n}.fastq and 2/reads-{n}.fastq are
// replaced, and they accept the reads under 1/ and 2/ before the row
// {1}/reads-{2}.fastq does, which stays for the reads under deadbeef01/
// and deadbeef02/ and accepts all ten. So the repeated-folder row would
// share the eight reads with a row beside it, whichever row of file names
// accepts a file first, and the answer is the one without it. (Those
// three rows of file names accept the eight reads between them with or
// without repeated folders; that is theirs to settle, and not checked
// here.)
func TestReplacedRowDoesNotHideAnOverlap(t *testing.T) {
	var keys []Example
	for _, member := range []string{"1", "2"} {
		for i := range 40 {
			keys = append(keys, Example{Key: member + "/quality-" + word(i) + ".txt", Size: 1})
		}
		for n := range 4 {
			keys = append(keys, Example{Key: fmt.Sprintf("%s/reads-%05d.fastq", member, n+1), Size: 1})
		}
	}
	keys = append(keys,
		Example{Key: "deadbeef01/reads-00001.fastq", Size: 1},
		Example{Key: "deadbeef02/reads-00002.fastq", Size: 1})
	slices.SortFunc(keys, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
	s, reads := summaryAndReads(t, keys)
	if reads != 2 {
		t.Fatalf("the listing was read %d times, want 2", reads)
	}
	checkLeafAnswer(t, keys, s)
}

// The check of the names in repeated folders, which a row of file names
// beside them must not accept, is made whatever work the search left.
// Here the search admits runs/, whose row holds 24,000 files, and spends
// the rest of the work on the 512 snapshots, of two kinds so that no
// majority of them is alike; the answer keeps runs/, and a count gives its
// rows what the check of the sample gave them.
func TestSampleCheckIsMadePastTheBudget(t *testing.T) {
	var keys []Example
	for _, member := range []string{"replicate_beta", "run-alpha"} {
		for i := range 12000 {
			keys = append(keys, Example{Key: "runs/" + member + "/quality-" + word(i) + ".txt", Size: 1})
		}
	}
	for n := range 512 {
		for i := range 80 {
			keys = append(keys, Example{Key: fmt.Sprintf("snapshots/snapshot-%04d/quality-%s.txt", n, word(n%2*80+i)), Size: 1})
		}
		// Give each snapshot one distinct literal shape so the 512 snapshots do
		// not collapse into one identical signature group and still exhaust the
		// folder work budget.
		keys = append(keys, Example{Key: fmt.Sprintf("snapshots/snapshot-%04d/extra-%s.bin", n, word(n)), Size: 1})
	}
	slices.SortFunc(keys, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
	items := make(sampleHeap, len(keys))
	for i, x := range keys {
		items[i] = sampleItem{x: x}
	}
	reasons := map[string]bool{}
	leaves, distinct, _, _ := discoverRules(context.Background(), items, reasons)
	work := &folderWork{ctx: context.Background()}
	models, _ := withFolders(work, items, leaves, distinct, reasons, nil)
	held := 0
	for _, m := range models {
		if m.folder != nil {
			held += len(m.items)
		}
	}
	if held != 24000 || work.done+held <= folderWorkLimit {
		t.Fatalf("the rows hold %d files and the search left %d units; the fixture no longer runs short", held, folderWorkLimit-work.done)
	}

	s, reads := summaryAndReads(t, keys)
	if reads != 2 || len(folderRows(s)) == 0 {
		t.Fatalf("%d reads, rows %v", reads, templates(s.Top))
	}
	checkFolderSummary(t, keys, s)
	checkDiscoveryIsCount(t, keys)
}

// Where a repeated-folder row leaves the answer short of the bytes
// bar and the rows of file names alone clear it, the answer is theirs.
func TestFolderRowDoesNotFailTheBytesBar(t *testing.T) {
	var keys []Example
	for k := range 14 {
		for i := range 80 {
			keys = append(keys, Example{Key: fmt.Sprintf("%s-%05d.%s", word(10+k), i+1, word(60+k)), Size: 1})
		}
	}
	for _, member := range []string{"replicate_beta", "run-alpha"} {
		for i := range 30 {
			keys = append(keys, Example{Key: member + "/report-" + word(200+i) + ".txt", Size: 1})
		}
	}
	keys = append(keys,
		Example{Key: "aligned-00001.bam", Size: 45},
		Example{Key: "aligned-00002.bam", Size: 45},
		Example{Key: "archive.tar", Size: 3500},
	)
	slices.SortFunc(keys, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
	checkShownAsWithoutFolders(t, keys)
}

// checkShownAsWithoutFolders checks, for a listing that the rows of file
// names alone show and that repeated-folder rows in their places would
// not, that the answer, after two reads, shows and has no repeated-folder
// row.
func checkShownAsWithoutFolders(t *testing.T, keys []Example) {
	t.Helper()
	s, reads := summaryAndReads(t, keys)
	if reads != 2 {
		t.Fatalf("the listing was read %d times, want 2", reads)
	}
	checkFolderSummary(t, keys, s)
	if s.Abstain {
		t.Fatalf("repeated folders turn an answer into an abstention: covered %d of %d bytes in %v", s.Matched.Size, s.Total.Size, templates(s.Top))
	}
	checkLeafAnswer(t, keys, s)
}

// Two repeated-folder rows each take the place of a group of two large
// files. Giving either place back leaves the answer short of the bytes
// bar, 1,190 of the 1,200 KiB, and giving both back clears it, as the
// rows of file names alone do: the answer is theirs, whatever number of
// places it takes.
func TestTwoFolderRowsDoNotFailTheBytesBar(t *testing.T) {
	const kib = 1024
	var keys []Example
	for k := range 13 {
		for i := range 80 {
			keys = append(keys, Example{Key: fmt.Sprintf("%s-%05d.tsv", word(10+k), i+1), Size: kib})
		}
	}
	for _, member := range []string{"replicate_beta", "run-alpha"} {
		for i := range 30 {
			keys = append(keys,
				Example{Key: "alignmentQC/" + member + "/" + word(200+i) + ".txt", Size: kib},
				Example{Key: "variantQC/" + member + "/" + word(300+i) + ".svg", Size: kib})
		}
	}
	for _, stem := range []string{"aligned", "sorted"} {
		for n := range 2 {
			keys = append(keys, Example{Key: fmt.Sprintf("%s-%05d.bam", stem, n+1), Size: 45 * kib})
		}
	}
	keys = append(keys, Example{Key: "archive.tar", Size: 3460 * kib})
	slices.SortFunc(keys, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
	checkShownAsWithoutFolders(t, keys)

	// Without the archive the rows of repeated folders clear the bar, so
	// the fixture turns on the bar alone.
	rest := slices.DeleteFunc(slices.Clone(keys), func(x Example) bool { return x.Key == "archive.tar" })
	if s, _ := summaryAndReads(t, rest); len(folderRows(s)) != 2 || s.Abstain {
		t.Fatalf("without the archive: abstained %v, rows %v", s.Abstain, templates(s.Top))
	}
}

// Where the answer with a repeated folder and the baseline both abstain,
// the repeated-folder row stands.
// The rows of the hex folders' reports hold the one-digit folders'
// reports too, as a count gives them, so each repeats over four folders:
// thirteen reports keep the repeated folder repeating more than they do.
func TestAbstainingBaselineKeepsTheFolderAnswer(t *testing.T) {
	const kib = 1024
	var keys []Example
	for _, run := range []string{"1", "2", "9b7e021f", "c88f4b2a"} {
		for n := range 4 {
			keys = append(keys, Example{Key: fmt.Sprintf("%s/reads-%05d.fastq", run, n+1), Size: kib})
		}
		for _, report := range []string{"alignment", "coverage", "depth", "duplication", "flags", "fragments", "gc", "histogram", "inserts", "mapping", "quality", "variants", "yield"} {
			keys = append(keys, Example{Key: run + "/" + report + ".txt", Size: kib})
		}
	}
	keys = append(keys, Example{Key: "cohort.bam", Size: 1024 * kib})
	slices.SortFunc(keys, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
	s, reads := summaryAndReads(t, keys)
	if reads != 2 {
		t.Fatalf("the listing was read %d times, want 2", reads)
	}
	checkFolderSummary(t, keys, s)
	rows := folderRows(s)
	if len(s.Top) != 1 || len(rows) != 1 || rows[0].Measure.Count != 68 || rows[0].Measure.Size != 68*kib {
		t.Fatalf("want the one repeated-folder row of 68 files, got %v", templates(s.Top))
	}
	if !s.Abstain || s.Outside.Measure.Count != 1 || s.Outside.Measure.Size != 1024*kib {
		t.Fatalf("abstained %v, outside %+v; want cohort.bam alone outside an answer that abstains", s.Abstain, s.Outside.Measure)
	}
}

// The recount keeps a folder's matched files from the first file a row
// matches there: a folder directly under the path in which no row matches
// keeps nothing, in either of the two answers.
func TestRecountKeepsNothingForAFolderNoRowMatchesIn(t *testing.T) {
	l := lane(0)
	l.matched = map[string]*routeMeasures{}
	for i := range 100 {
		key := fmt.Sprintf("dataset-%s/%s.parquet", word(i), word(i))
		l.count(key, "", true, Example{Key: key, Size: 1}, Measure{Count: 1, Size: 1}, nil, "dataset-"+word(i), true)
	}
	if len(l.matched) != 0 || l.loose.m.Count != 100 {
		t.Fatalf("%d folders kept for %d files outside the rows, want none for 100", len(l.matched), l.loose.m.Count)
	}
}

// reportsWithAnEmptyMember is six objects under reports// and the same
// six under reports/live/: a member folder whose name is empty.
func reportsWithAnEmptyMember() []Example {
	var keys []Example
	for _, member := range []string{"", "live"} {
		for _, name := range []string{".env", "manifest.json", "counts.tsv", "quality.txt", "index.html", "plot.svg"} {
			keys = append(keys, Example{Key: "reports/" + member + "/" + name, Size: 1})
		}
	}
	return keys
}

// A member folder with an empty name gives its field a value of width 0.
// The values "" and "live" have no one width, whichever is read first,
// and the whole answer is the same in both orders.
func TestEmptyMemberNameHasNoFixedWidthInEitherOrder(t *testing.T) {
	keys := reportsWithAnEmptyMember()
	var answers []string
	for _, order := range []string{"empty member first", "empty member last"} {
		s, err := Compute(context.Background(), fromRows(keys))
		if err != nil {
			t.Fatal(err)
		}
		checkFolderSummary(t, keys, s)
		rows := folderRows(s)
		if len(rows) != 1 || rows[0].Template != "reports/{1}/{2}" || rows[0].Measure.Count != 12 {
			t.Fatalf("%s: want reports/{1}/{2} of the 12 files, got %v", order, templates(s.Top))
		}
		member := rows[0].Fields[0].Statistics
		if member.Width != 0 || member.Distinct != 2 {
			t.Errorf("%s: member field has fixed width %d over %d values, want none over 2", order, member.Width, member.Distinct)
		}
		if path := rows[0].Fields[1].Statistics; path.Width != 0 || path.Distinct != 6 {
			t.Errorf("%s: relative path field has fixed width %d over %d values, want none over 6", order, path.Width, path.Distinct)
		}
		data, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		answers = append(answers, string(data))
		slices.Reverse(keys)
	}
	if answers[0] != answers[1] {
		t.Fatalf("the answer depends on the order read:\n%s\n%s", answers[0], answers[1])
	}
}

// A file of unknown size in a repeated-folder row is one of its files and
// none of its bytes. The figures are written out here: the audits add a
// size as it is given.
func TestFolderRowCountsAFileOfUnknownSize(t *testing.T) {
	keys := reportsWithAnEmptyMember()
	for i, x := range keys {
		if x.Key == "reports/live/counts.tsv" {
			keys[i].Size = UnknownLength
		}
	}
	s, err := Compute(context.Background(), fromRows(keys))
	if err != nil {
		t.Fatal(err)
	}
	rows := folderRows(s)
	if len(rows) != 1 {
		t.Fatalf("want one repeated-folder row, got %v", templates(s.Top))
	}
	want := Measure{Count: 12, Size: 11, Unsized: 1}
	if !measuresEqual(rows[0].Measure, want) || !measuresEqual(s.Matched, want) || !measuresEqual(s.Total, want) {
		t.Fatalf("row %+v, covered %+v, total %+v; want %+v each", rows[0].Measure, s.Matched, s.Total, want)
	}
	if s.Outside.Measure.Count != 0 || s.Outside.Measure.Size != 0 || s.Outside.Measure.Unsized != 0 {
		t.Fatalf("outside %+v, want nothing", s.Outside.Measure)
	}
}

// The names a repeated-folder row may take under a member are those whose
// form two members or more share. sample01 to sample03 share 16 reports
// once the 20 asset rows, which sample04 to sample06 have too, keep their
// files, and each has 26 files of its own: the 16 are all that the row
// may take under each, so the row stays, with the 48.
func TestFolderRowCoreIsMeasuredOverWhatTheRowMayTake(t *testing.T) {
	var keys []Example
	add := func(member string, from, n int) {
		for i := range n {
			keys = append(keys, Example{Key: member + "/" + word(from+i) + ".txt", Size: 10})
		}
	}
	for m, member := range []string{"sample01", "sample02", "sample03"} {
		add(member, 0, 20)
		add(member, 100, 16)
		add(member, 1000+100*m, 26)
	}
	for m, member := range []string{"sample04", "sample05", "sample06"} {
		add(member, 0, 20)
		add(member, 2000+100*m, 60)
	}
	slices.SortFunc(keys, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
	s, err := Compute(context.Background(), fromRows(keys))
	if err != nil {
		t.Fatal(err)
	}
	checkFolderSummary(t, keys, s)
	checkFolderCores(t, keys, s)
	rows := folderRows(s)
	if len(rows) != 1 || rows[0].Measure.Count != 48 || !rows[0].Rule.Folder.Open || rows[0].Display() != "{sample01,sample02,sample03}/{16 paths}" || len(rows[0].Rule.Folder.Tails) != 16 {
		t.Fatalf("want one row of the 48 reports under sample01 to sample03, got %v", templates(s.Top))
	}
}

// A nested repeated-folder row whose members are unequal confirms its
// folder only by what it repeats past its largest member: 36 files, 16
// repeats, fewer than half.
func TestNestedFolderRowConfirmsByItsRepeats(t *testing.T) {
	var keys []Example
	for _, member := range []string{"replicate_beta", "run-alpha"} {
		for i := range 16 {
			keys = append(keys, Example{Key: "reports/" + member + "/qc/" + word(i) + "-00001.tsv", Size: 10})
		}
	}
	for i := range 4 {
		keys = append(keys, Example{Key: "reports/replicate_beta/qc/" + word(i) + "-00002.tsv", Size: 10})
	}
	for i := range 20 {
		keys = append(keys, Example{Key: word(500+i) + "." + word(700+i), Size: 10})
	}
	slices.SortFunc(keys, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
	s, lines := writeReport(t, keys, TableOptions{})
	checkFolderSummary(t, keys, s)
	if rows := folderRows(s); len(rows) != 1 || rows[0].Measure.Count != 36 {
		t.Fatalf("want the nested row of 36 files:\n%s", strings.Join(lines, "\n"))
	}
	confirmed, ok := s.FolderLayouts["reports"]
	if !s.Abstain || !ok || confirmed {
		t.Fatalf("reports/ pattern confirmed %v (known %v, abstained %v):\n%s", confirmed, ok, s.Abstain, strings.Join(lines, "\n"))
	}
}

// A row of file names that holds names outside a repeated folder's
// members, but fewer than inside them, does not keep its names from the
// repeated-folder row: the row leaves the answer and the repeated folder
// takes its names. S0 to S3 each hold the same 195 names and anchor.txt;
// S4 holds one more name of each of the 65 rows that the one-digit
// numbers make, which would otherwise take the names from the repeated
// folder, more rows than an answer shows.
func TestFolderRowDisplacesRowsMostlyInside(t *testing.T) {
	keys := displacingFolders()
	s, err := Compute(context.Background(), fromRows(keys))
	if err != nil {
		t.Fatal(err)
	}
	checkFolderSummary(t, keys, s)
	checkRows(t, s, "784 {S0,S1,S2,S3}/{196 paths}")
	if s.Abstain || s.Outside.Measure.Count != 65 {
		t.Fatalf("abstain %v, outside %+v", s.Abstain, s.Outside.Measure)
	}
	checkDiscoveryIsCount(t, keys)
}

// displacingFolders is S0 to S3, each with 195 names of 65 stems and
// anchor.txt, and S4 with one more name of each stem, in key order.
func displacingFolders() []Example {
	var stems []string
	for _, a := range "abc" {
		for b := 'a'; b <= 'z' && len(stems) < 65; b++ {
			stems = append(stems, "p"+string(a)+string(b)+"R")
		}
	}
	var keys []Example
	for s := range 4 {
		for _, stem := range stems {
			for r := 1; r <= 3; r++ {
				keys = append(keys, Example{Key: fmt.Sprintf("S%d/%s%d.dat", s, stem, r), Size: 100})
			}
		}
		keys = append(keys, Example{Key: fmt.Sprintf("S%d/anchor.txt", s), Size: 100})
	}
	for _, stem := range stems {
		keys = append(keys, Example{Key: "S4/" + stem + "4.dat", Size: 100})
	}
	slices.SortFunc(keys, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
	return keys
}

// A repeated folder that displaces groups of rows of file names is kept
// only where it holds more than the first and the groups an answer would
// show beside it: fourteen of them beside the first, fifteen where there
// is none, the largest first; a tie keeps the first.
func TestDisplacingCountsTheGroupsAnAnswerShows(t *testing.T) {
	ones := func(n int) []int {
		g := make([]int, n)
		for i := range g {
			g[i] = 1
		}
		return g
	}
	for _, c := range []struct {
		taken, held int
		kept        bool
		groups      []int
		want        bool
	}{
		{10, 4, true, []int{3, 3}, false},
		{11, 4, true, []int{3, 3}, true},
		{14, 0, true, ones(15), false},
		{15, 0, true, ones(15), true},
		{15, 0, false, ones(15), false},
		{16, 0, false, ones(15), true},
		{23, 0, true, append(ones(13), 10, 1), false},
		{24, 0, true, append(ones(13), 10, 1), true},
	} {
		if got := displacing(c.taken, c.held, c.kept, c.groups); got != c.want {
			t.Errorf("displacing(%d, %d, %v, %v) = %v", c.taken, c.held, c.kept, c.groups, got)
		}
	}
}

// Admission weighs a cluster once for both of its rules, and charges the
// work of each. Where the work left allows both, the rule that displaces
// groups is the answer; where it allows the first rule but not the one
// that displaces groups, the first is the answer and the search stops.
func TestDisplacingAdmissionIsBounded(t *testing.T) {
	keys := displacingFolders()
	items := make(sampleHeap, len(keys))
	for i, x := range keys {
		items[i] = sampleItem{x: x}
	}
	leaves, _, _, _ := discoverRules(context.Background(), items, map[string]bool{})
	search := func() (*folderSearch, []*sibling) {
		s := &folderSearch{folderWork: &folderWork{ctx: context.Background()}, items: items, leaves: leaves, owner: make([]int32, len(items))}
		for i := range s.owner {
			s.owner[i] = -1
		}
		for mi, m := range leaves {
			for _, it := range m.items {
				s.owner[it] = int32(mi)
			}
		}
		var members []*sibling
		for i := 0; i < len(keys); {
			name, _, _ := strings.Cut(keys[i].Key, "/")
			m := &sibling{name: name, lo: i}
			for i < len(keys) && strings.HasPrefix(keys[i].Key, name+"/") {
				i++
			}
			m.hi = i
			m.read(items, 0)
			if name != "S4" {
				members = append(members, m)
			}
		}
		return s, members
	}

	s, members := search()
	if m := s.admit(members, "", members, 0); m == nil || len(m.folder.Tails) != 196 || len(m.displaced) == 0 {
		t.Fatal("the folders make no repeated-folder row that displaces groups")
	}
	// Weighing charges four units a file; each rule charges two a
	// relative path of each member.
	files, paths := 0, 0
	for _, m := range members {
		files += m.hi - m.lo
		paths += len(m.tails)
	}
	first := 4*files + 2*paths

	s, members = search()
	s.done = folderWorkLimit - first - 2*paths
	if m := s.admit(members, "", members, 0); m == nil || len(m.folder.Tails) != 196 {
		t.Fatal("admission charged more than one weighing and two rules")
	}

	s, members = search()
	s.done = folderWorkLimit - first
	if m := s.admit(members, "", members, 0); m == nil || len(m.folder.Tails) == 196 || s.done != folderWorkLimit {
		t.Fatal("admission went past the work left, or dropped the first rule")
	}
}

// A row of file names that holds none of a cluster's shared names is no
// group of it: the repeated-folder row that displaces the groups of
// S0 to S3 takes none of zz_*.log, which keeps its row, inside S0 and
// outside in S4.
func TestDisplacingKeepsRowsWithoutSharedNames(t *testing.T) {
	var keys []Example
	add := func(format string, args ...any) {
		keys = append(keys, Example{Key: fmt.Sprintf(format, args...), Size: 100})
	}
	for s := range 4 {
		for i := range 30 {
			for r := 1; r <= 3; r++ {
				add("S%d/p%c%cR%d.dat", s, 'a'+i/26, 'a'+i%26, r)
			}
		}
		add("S%d/anchor.txt", s)
	}
	for i := range 30 {
		add("S4/p%c%cR4.dat", 'a'+i/26, 'a'+i%26)
	}
	for n := 1; n <= 20; n++ {
		add("S0/zz_%03d.log", n)
	}
	for n := 21; n <= 25; n++ {
		add("S4/zz_%03d.log", n)
	}
	slices.SortFunc(keys, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
	s, err := Compute(context.Background(), fromRows(keys))
	if err != nil {
		t.Fatal(err)
	}
	checkFolderSummary(t, keys, s)
	checkRows(t, s, "25 {S0,S4}/zz_{001..025}.log", "364 {S0,S1,S2,S3}/{91 paths}")
	if s.Outside.Measure.Count != 30 {
		t.Fatalf("outside %+v", s.Outside.Measure)
	}
}

// checkedSummary computes the summary of in and replays every published rule
// independently, so a file that two rules claim or a rule that miscounts
// fails the test.
func checkedSummary(t *testing.T, in []Example) Summary {
	t.Helper()
	s, err := Compute(context.Background(), fromRows(in))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AuditBucket(fromRows(in)); err != nil {
		t.Fatal(err)
	}
	checkEveryRecord(t, in, s)
	checkDiscoveryIsCount(t, in)
	return s
}

// rowTitles lists each row as its file count and its displayed layout.
func rowTitles(s Summary) []string {
	var titles []string
	for _, row := range s.Top {
		titles = append(titles, fmt.Sprintf("%d %s", row.Measure.Count, row.Display()))
	}
	slices.Sort(titles)
	return titles
}

func checkRows(t *testing.T, s Summary, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := rowTitles(s); !slices.Equal(got, want) {
		t.Fatalf("rows\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// filesUnder puts each of names in each of folders.
func filesUnder(folders []string, names ...string) []Example {
	var in []Example
	for _, folder := range folders {
		for _, name := range names {
			in = append(in, Example{Key: folder + "/" + name, Size: 10})
		}
	}
	return in
}

// Pipelines write one results folder per commit, such as
// results-68b9930a74962f3c42eee71f51e6dd2646269199/. The commit is a field
// of the folder name, so the commits' trees form one layout.
func TestCommitFoldersShareOneLayout(t *testing.T) {
	var in []Example
	for _, commit := range []string{"686c054c33ec1606aa05d2347460994dfa2cd618", "76e2382b6d443db4dc2396e6831d1243256d80b0", "f47e8ed0680096be2e361d4b3b63bab697e497a1"} {
		for _, aligner := range []string{"bowtie2", "bwa", "star"} {
			in = append(in, Example{Key: "results-" + commit + "/" + aligner + "/merged_library/INPUT_TKO_REP2.mLb.clN.sorted.bam", Size: 30})
		}
	}
	in = append(in, Example{Key: "results-dev/bwa/merged_library/INPUT_TKO_REP2.mLb.clN.sorted.bam", Size: 30})
	s := checkedSummary(t, in)
	if len(s.Top) != 1 || s.Top[0].Template != "results-{1}/{2}/merged_library/INPUT_TKO_REP2.mLb.clN.sorted.bam" || s.Top[0].Measure.Count != 9 || s.Top[0].Fields[0].Type != "HEX_ID" {
		t.Fatal(rowTitles(s))
	}
	verifyOracle(t, in)
}

// A commit or a hex-looking word beside dated folders leaves their dates
// counters.
func TestHexBesideDecimalFolders(t *testing.T) {
	in := filesUnder([]string{"backup-20260101", "backup-20260102", "backup-a1b2c3d4", "backup-68b9930a74962f3c42eee71f51e6dd2646269199"}, "out.bin")
	s := checkedSummary(t, in)
	checkRows(t, s, "2 backup-{20260101,20260102}/out.bin")
	if s.Top[0].Fields[0].Type != "COUNTER" {
		t.Fatal(s.Top[0].Fields)
	}
	verifyOracle(t, in)
}

// A word with hex letters and digits, such as cafe1234, keeps its letters
// literal.
func TestHexLettersStayLiteralInFolders(t *testing.T) {
	in := filesUnder([]string{"batch-cafe1234", "batch-cafe1235", "batch-face1234", "batch-face1235"}, "out.bin")
	s := checkedSummary(t, in)
	checkRows(t, s, "2 batch-cafe{1234,1235}/out.bin", "2 batch-face{1234,1235}/out.bin")
	verifyOracle(t, in)
}

// Two families of commit folders each learn their own layout, beside a
// literal folder.
func TestCommitFolderFamilies(t *testing.T) {
	var folders []string
	for _, family := range []string{"results-", "results-test-"} {
		for _, commit := range []string{"686c054c33ec1606aa05d2347460994dfa2cd618", "76e2382b6d443db4dc2396e6831d1243256d80b0", strings.Repeat("0123456789abcdef", 4)} {
			folders = append(folders, family+commit)
		}
	}
	in := filesUnder(append(folders, "results-dev"), "out.bin", "log.txt")
	s := checkedSummary(t, in)
	checkRows(t, s, "3 results-{hex}/out.bin", "3 results-{hex}/log.txt", "3 results-test-{hex}/out.bin", "3 results-test-{hex}/log.txt")
	verifyOracle(t, in)
}

// Commit folders that start with a digit pin their single digits and the
// others do not, so the two rules learned overlap. Each folder is counted
// once, by the rule that pins it.
func TestCommitFoldersPinAlike(t *testing.T) {
	h := func(c string, n int) string { return c + strings.Repeat("a", 37) + fmt.Sprint(n) }
	in := filesUnder([]string{h("a", 12) + ".5.x", h("b", 12) + ".6.x", h("c", 12) + ".7.x", h("1", 12) + ".5.x", h("1", 13) + ".5.x"}, "out.bin")
	s := checkedSummary(t, in)
	checkRows(t, s, "3 {hex}.5.x/out.bin", "2 {hex}.{6,7}.x/out.bin")
	verifyOracle(t, in)
}

// A cache that moved from numbered child folders to digest folders learns
// a rule that pins the number and a broader one. The pinned rule keeps its
// files, whichever rule ranks first, and each row counts what it claims.
func TestNumberedAndDigestFoldersUnderCommits(t *testing.T) {
	commits := []string{"686c054c33ec1606aa05d2347460994dfa2cd618", "76e2382b6d443db4dc2396e6831d1243256d80b0", "f47e8ed0680096be2e361d4b3b63bab697e497a1", "e3952161090602b2b96dd729f604f8558e9b6e32", "68b9930a74962f3c42eee71f51e6dd2646269199"}
	children := []string{"1", "1", "a82c0e17", "6fb9e302", "c9f01ad4"}
	var in []Example
	for i, commit := range commits {
		in = append(in, Example{Key: "results-" + commit + "/" + children[i] + "/out.bin", Size: 10})
	}
	s := checkedSummary(t, in)
	checkRows(t, s, "2 results-{hex}/1/out.bin", "3 results-{hex}/{hex}/out.bin")
	verifyOracle(t, in)

	in = in[:4]
	in[0].Size, in[1].Size = 100, 100
	s = checkedSummary(t, in)
	checkRows(t, s, "2 results-{hex}/1/out.bin", "2 results-{hex}/{hex}/out.bin")
	verifyOracle(t, in)
}

// The same overlap arises under any folded parent, such as numbered runs,
// dates, partitions or UUIDs.
func TestNumberedAndDigestFoldersUnderRuns(t *testing.T) {
	children := []string{"1", "1", "a82c0e17", "6fb9e302", "c9f01ad4"}
	for _, tc := range []struct {
		parents []string
		want    []string
	}{
		{[]string{"run-11", "run-12", "run-13", "run-14", "run-15"}, []string{"2 run-{11,12}/1/out.bin", "3 run-{13,14,15}/{hex}/out.bin"}},
		{[]string{"year=2021", "year=2022", "year=2023", "year=2024", "year=2025"}, []string{"2 year={2021,2022}/1/out.bin", "3 year={2023,2024,2025}/{hex}/out.bin"}},
	} {
		var in []Example
		for i, parent := range tc.parents {
			in = append(in, Example{Key: parent + "/" + children[i] + "/out.bin", Size: 10})
		}
		s := checkedSummary(t, in)
		checkRows(t, s, tc.want...)
		verifyOracle(t, in)
	}
}

// Two learned rules that pin different captures of one path, here the
// folder 1 and the version 5, tie on every count. The tie is broken by the
// pinned values, so the recount, the audit and the replay give the shared
// file to the same row whatever order they read the rules in.
func TestRulesThatPinDifferentCaptures(t *testing.T) {
	h := []string{"686c054c33ec1606aa05d2347460994dfa2cd618", "76e2382b6d443db4dc2396e6831d1243256d80b0", "f47e8ed0680096be2e361d4b3b63bab697e497a1", "e3952161090602b2b96dd729f604f8558e9b6e32"}
	in := []Example{
		{Key: "1/" + h[2] + ".5.x/out-11.bin", Size: 10},
		{Key: "1/" + h[2] + ".5.x/out-12.bin", Size: 10},
		{Key: "1/" + h[3] + ".6.x/out-13.bin", Size: 10},
		{Key: "1/" + h[0] + ".5.x/out-11.bin", Size: 10},
		{Key: "1/" + h[1] + ".5.x/out-11.bin", Size: 10},
		{Key: "a82c0e17/" + h[0] + ".5.x/out-12.bin", Size: 100},
		{Key: "6fb9e302/" + h[1] + ".5.x/out-14.bin", Size: 100},
	}
	s := checkedSummary(t, in)
	var rows []string
	for _, row := range s.Top {
		rows = append(rows, fmt.Sprintf("%d %d %s", row.Measure.Count, row.Measure.Size, row.Display()))
	}
	want := []string{"3 210 {hex}/{hex}.5.x/out-{12,14}.bin", "3 30 1/{hex}.5.x/out-11.bin", "1 10 1/" + h[3] + ".6.x/out-13.bin"}
	if !slices.Equal(rows, want) {
		t.Fatalf("rows\n%s", strings.Join(rows, "\n"))
	}
	verifyOracle(t, in)
}

// Paths claim a file in a total order: fewer free captures first, then
// more pinned ones, then fewer captures of ids, then the lesser path, the
// lesser pinned values and the lesser predicate. Each case is decided by
// one of them, the ones before it equal and the ones after it, where they
// differ, the other way. Any order of the same predicates gives the same
// paths in the same order.
func TestClaimOrder(t *testing.T) {
	pinned := func(fixed ...string) *Predicate {
		return &Predicate{Segments: []SegmentRule{{Shape: mark + "q"}, {Shape: mark + "g." + mark + "q.x"}, {Shape: "out-" + mark + "q.bin"}}, Fixed: fixed}
	}
	ids := []SegmentRule{{Shape: "d"}, {Shape: idMark + ".dat", IDWidths: "4"}}
	scan := []SegmentRule{{Shape: "d"}, {Shape: mark + "q.dat"}}
	other := []SegmentRule{{Shape: "e"}, {Shape: mark + "q.dat"}}
	deeper := []SegmentRule{{Shape: "e"}, {Shape: mark + "q"}, {Shape: mark + "q.dat"}}
	cases := []struct {
		predicates []*Predicate
		// want is each claim's predicate and path, as index.alternative.
		want []string
	}{
		{[]*Predicate{pinned("1", "", "", ""), pinned("", "", "5", ""), pinned("1", "", "5", ""), pinned("", "", "", ""), pinned("", "", "5", "11")}, []string{"4.0", "2.0", "1.0", "0.0", "3.0"}},
		{[]*Predicate{{Segments: ids, Fixed: []string{""}}, {Segments: scan, Fixed: []string{""}}}, []string{"1.0", "0.0"}},
		{[]*Predicate{{Segments: ids, Alternatives: [][]SegmentRule{scan}, Fixed: []string{""}}}, []string{"0.1", "0.0"}},
		// Free: the path of one free capture claims before the one of two,
		// though that one is pinned twice.
		{[]*Predicate{{Segments: deeper, Fixed: []string{"", "", "7", "8"}}, {Segments: scan, Fixed: []string{""}}}, []string{"1.0", "0.0"}},
		// Pinned: the path pinned once claims before the lesser path.
		{[]*Predicate{{Segments: scan, Fixed: []string{""}}, {Segments: deeper, Fixed: []string{"7", ""}}}, []string{"1.0", "0.0"}},
		// Path: the lesser path claims before the lesser pinned value.
		{[]*Predicate{{Segments: other, Fixed: []string{"1"}}, {Segments: scan, Fixed: []string{"2"}}}, []string{"1.0", "0.0"}},
		// Pinned values: two predicates share a path, and the lesser value
		// claims it before the predicate that has another path.
		{[]*Predicate{
			{Segments: scan, Alternatives: [][]SegmentRule{{{Shape: "d"}, {Shape: mark + "q.bin"}}}, Fixed: []string{"2"}},
			{Segments: scan, Fixed: []string{"1"}},
		}, []string{"0.1", "1.0", "0.0"}},
		// Predicate: two predicates share a path, and the one whose other
		// path is the lesser claims it first.
		{[]*Predicate{
			{Segments: scan, Alternatives: [][]SegmentRule{{{Shape: "d"}, {Shape: mark + "q.csv"}}}, Fixed: []string{""}},
			{Segments: scan, Alternatives: [][]SegmentRule{{{Shape: "d"}, {Shape: mark + "q.bin"}}}, Fixed: []string{""}},
		}, []string{"1.1", "0.1", "1.0", "0.0"}},
	}
	for _, c := range cases {
		order := func(ps []*Predicate) []string {
			var out []string
			for _, cl := range claimOrder(ps) {
				out = append(out, fmt.Sprintf("%d.%d", slices.Index(c.predicates, ps[cl.index]), cl.alternative))
			}
			return out
		}
		for shift := range c.predicates {
			for _, reverse := range []bool{false, true} {
				ps := append(slices.Clone(c.predicates[shift:]), c.predicates[:shift]...)
				if reverse {
					slices.Reverse(ps)
				}
				if got := order(ps); !slices.Equal(got, c.want) {
					t.Fatalf("shift %d reverse %v: %q, want %q", shift, reverse, got, c.want)
				}
			}
		}
	}
}

// A bare commit folder beside numbered build folders leaves their single
// digits pinned, so each build keeps its own layout.
func TestNumberedFoldersBesideABareCommit(t *testing.T) {
	var in []Example
	for i, folder := range []string{"1", "2"} {
		for n := 1; n <= 3; n++ {
			in = append(in, Example{Key: fmt.Sprintf("%s/part-%d.dat", folder, 3*i+n), Size: 10})
		}
	}
	in = append(in, Example{Key: "686c054c33ec1606aa05d2347460994dfa2cd618/index.json", Size: 10})
	s := checkedSummary(t, in)
	checkRows(t, s, "3 1/part-{1,2,3}.dat", "3 2/part-{4,5,6}.dat")
	verifyOracle(t, in)
}

// Commit folders beside dated folders of the same title share one row: the
// counts are exact, and the field is typed as the commits' (a known limit).
func TestCommitFoldersBesideADatedFamily(t *testing.T) {
	in := filesUnder([]string{"backup-20260101", "backup-20260102", "backup-686c054c33ec1606aa05d2347460994dfa2cd618", "backup-76e2382b6d443db4dc2396e6831d1243256d80b0"}, "out.bin")
	s := checkedSummary(t, in)
	if len(s.Top) != 1 || s.Top[0].Measure.Count != 4 || s.Top[0].Fields[0].Type != "HEX_ID" {
		t.Fatal(rowTitles(s), s.Top[0].Fields)
	}
	verifyOracle(t, in)
}

// Commit folders are pooled, and the one-digit counters that differ
// between two commits take three values or more among them, so the
// counters vary and the six files are one row.
func TestCommitFoldersWithDisjointShards(t *testing.T) {
	var in []Example
	for n := 1; n <= 6; n++ {
		commit := "686c054c33ec1606aa05d2347460994dfa2cd618"
		if n > 3 {
			commit = "76e2382b6d443db4dc2396e6831d1243256d80b0"
		}
		in = append(in, Example{Key: fmt.Sprintf("results-%s/part-%d.dat", commit, n), Size: 10})
	}
	s := checkedSummary(t, in)
	checkRows(t, s, "6 results-{hex}/part-{1..6}.dat")
	verifyOracle(t, in)
}

// A folder that appears in one commit only joins the pooled folder names
// once, which keeps them from forming a category, so every file counts
// outside (a known limit).
func TestCommitFoldersWithAnExtraFolder(t *testing.T) {
	commit := "results-686c054c33ec1606aa05d2347460994dfa2cd618"
	in := filesUnder([]string{commit + "/bowtie2", commit + "/bwa", commit + "/star"}, "out.bin", "log.txt")
	in = append(in, Example{Key: "results-76e2382b6d443db4dc2396e6831d1243256d80b0/debug/trace.log", Size: 10})
	s := checkedSummary(t, in)
	checkRows(t, s)
	verifyOracle(t, in)
}

func TestPlateCoordinatesNotSplitAsHexShards(t *testing.T) {
	var in []Example
	for row := 'A'; row <= 'H'; row++ {
		for col := 1; col <= 12; col++ {
			in = append(in, Example{Key: fmt.Sprintf("plate/%c%02d/img.tif", row, col), Size: 100})
		}
	}
	s := checkedSummary(t, in)
	var want []string
	for row := 'A'; row <= 'H'; row++ {
		want = append(want, fmt.Sprintf("12 plate/%c{01..12}/img.tif", row))
	}
	checkRows(t, s, want...)
	verifyOracle(t, in)

	// A single digit-only control folder beside the plate does not turn A01..F12
	// into hex shards because no non-counter hex-letter sibling is present.
	withDigit := append(slices.Clone(in), Example{Key: "plate/001/img.tif", Size: 100})
	s2 := checkedSummary(t, withDigit)
	checkRows(t, s2, want...)
	if s2.Outside.Measure.Count != 1 {
		t.Fatalf("loose count = %d, want 1", s2.Outside.Measure.Count)
	}
	verifyOracle(t, withDigit)
}

func TestShortHexRouteDisjointFromSiblingHexShard(t *testing.T) {
	// Real 3-char hex shards (including a01, b02 alongside digit-only 000, 001
	// and non-counter hex c3d, fff) beside 4-char letter+digits folders (a001..a006).
	// The a{counter} rule carries HexMask so a01 matches only the hex shard.
	var in []Example
	for _, shard := range []string{"000", "001", "a01", "b02", "c3d", "fff"} {
		in = append(in, Example{Key: fmt.Sprintf("store/%s/obj.bin", shard), Size: 100})
	}
	for i := 1; i <= 6; i++ {
		in = append(in, Example{Key: fmt.Sprintf("store/a%03d/obj.bin", i), Size: 100})
	}
	s := checkedSummary(t, in)
	if s.Outside.Measure.Count != 0 {
		t.Fatalf("unexpected loose count %d in %v", s.Outside.Measure.Count, rowTitles(s))
	}
	checkRows(t, s,
		"6 store/a{001..006}/obj.bin",
		"6 store/{hex}/obj.bin",
	)
	verifyOracle(t, in)

	// Verify the serialized Rules roundtrip preserves HexMask disjointness.
	ctx := context.Background()
	sampler := NewSampler(1024)
	for _, x := range in {
		sampler.Add(x.Key, x.Size)
	}
	rules, err := Learn(ctx, sampler, "")
	if err != nil {
		t.Fatal(err)
	}
	recounted, err := roundTrip(t, rules).Recount(ctx, fromRows(in), int64(len(in)))
	if err != nil {
		t.Fatal(err)
	}
	checkRows(t, recounted,
		"6 store/a{001..006}/obj.bin",
		"6 store/{hex}/obj.bin",
	)
}

func TestShortHexRouteExhaustive(t *testing.T) {
	const hexChars = "0123456789abcdef"
	var buf [4]byte
	var check func(width, pos int)
	check = func(width, pos int) {
		if pos == width {
			s := string(buf[:width])
			seg := folderSegment(s)
			route := routeShape(seg.scan.shape)
			if scannedShortHex(s) {
				if !shortHexRoute(route) {
					t.Fatalf("scannedShortHex(%q)=true but shortHexRoute(%q)=false", s, route)
				}
			} else {
				if seg.scan.shape != s {
					t.Fatalf("scannedShortHex(%q)=false but folderSegment shape=%q", s, seg.scan.shape)
				}
				if shortHexRoute(route) {
					t.Fatalf("scannedShortHex(%q)=false but shortHexRoute(%q)=true", s, route)
				}
			}
			return
		}
		for i := range len(hexChars) {
			buf[pos] = hexChars[i]
			check(width, pos+1)
		}
	}
	for width := 1; width <= 4; width++ {
		check(width, 0)
	}
	// Spot-check uppercase letter+digits names as well.
	for _, s := range []string{"A01", "F12", "A001", "AB01", "FE99"} {
		route := routeShape(folderSegment(s).scan.shape)
		if !scannedShortHex(s) || !shortHexRoute(route) {
			t.Fatalf("uppercase %q: scanned=%v route=%q shortHexRoute=%v", s, scannedShortHex(s), route, shortHexRoute(route))
		}
	}
}

// naiveClustersBudgeted is the ungrouped reference clustering algorithm with
// the original seed and extend budget charges, used to verify that signature
// grouping never gets less far than the ungrouped code under any finite budget.
func naiveClustersBudgeted(candidates []*sibling, limit int) [][]*sibling {
	work := &folderWork{ctx: context.Background(), limit: limit}
	byTail := map[string][]int{}
	for i, k := range candidates {
		for t := range k.tails {
			byTail[t] = append(byTail[t], i)
		}
	}
	files := func(k *sibling) int { return k.hi - k.lo }

	assigned := make([]bool, len(candidates))
	var out [][]*sibling
	for i, seed := range candidates {
		if assigned[i] {
			continue
		}
		cost := len(seed.tails)
		for t := range seed.tails {
			cost += len(byTail[t])
		}
		if !work.affordAt(workStageSeed, cost) {
			return out
		}
		overlap := map[int]int{}
		for t := range seed.tails {
			for _, o := range byTail[t] {
				if o != i && !assigned[o] {
					overlap[o] += candidates[o].tails[t]
				}
			}
		}
		var others []int
		for o, n := range overlap {
			if 2*n >= files(candidates[o]) {
				others = append(others, o)
			}
		}
		if len(others) == 0 {
			continue
		}
		slices.Sort(others)

		core := map[string]bool{}
		for t := range seed.tails {
			core[t] = true
		}
		members := []*sibling{seed}
		for _, o := range others {
			c := candidates[o]
			if !work.affordAt(workStageExtend, len(c.tails)*(len(members)+1)) {
				return out
			}
			next := make([]int, len(members))
			in := 0
			var common []string
			for t, n := range c.tails {
				if !core[t] {
					continue
				}
				common = append(common, t)
				in += n
				for j, m := range members {
					next[j] += m.tails[t]
				}
			}
			ok := 2*in >= files(c) && in >= 2
			for j, m := range members {
				ok = ok && 2*next[j] >= files(m) && next[j] >= 2
			}
			if !ok {
				continue
			}
			core = make(map[string]bool, len(common))
			for _, t := range common {
				core[t] = true
			}
			members = append(members, c)
		}
		if len(members) < 2 || len(core) < 2 {
			continue
		}
		assigned[i] = true
		for _, m := range members[1:] {
			assigned[slices.Index(candidates, m)] = true
		}
		out = append(out, members)
	}
	return out
}

func naiveClusters(candidates []*sibling) [][]*sibling {
	return naiveClustersBudgeted(candidates, -1)
}

func clusterNames(cs [][]*sibling) [][]string {
	out := make([][]string, len(cs))
	for i, c := range cs {
		names := make([]string, len(c))
		for j, s := range c {
			names[j] = s.name
		}
		out[i] = names
	}
	return out
}

func assertClustersEqual(t *testing.T, got, want [][]*sibling) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("clusters differ:\n got %v\nwant %v", clusterNames(got), clusterNames(want))
	}
	for i := range want {
		if !slices.Equal(got[i], want[i]) {
			t.Fatalf("cluster %d differs:\n got %v\nwant %v", i, clusterNames(got), clusterNames(want))
		}
	}
}

func runClustersUnbounded(candidates []*sibling) [][]*sibling {
	fs := &folderSearch{folderWork: &folderWork{ctx: context.Background(), limit: -1}}
	return fs.clusters(candidates)
}

func TestClustersMatchesNaiveDeterministic(t *testing.T) {
	cases := []struct {
		name       string
		candidates []*sibling
		wantNames  [][]string // optional explicit expectation in addition to naiveClusters
	}{
		{
			// Counterexample where seeding a group only once loses [c a]:
			// a fails because d shrinks core to {A}; b then claims d; c retries and pairs with a.
			name: "failed_seed_group_retries_after_assignment",
			candidates: []*sibling{
				{name: "a", lo: 10, hi: 14, tails: map[string]int{"A": 2, "B": 2}},
				{name: "b", lo: 20, hi: 24, tails: map[string]int{"X": 2, "Y": 2}},
				{name: "c", lo: 30, hi: 34, tails: map[string]int{"A": 2, "B": 2}},
				{name: "d", lo: 40, hi: 44, tails: map[string]int{"A": 2, "X": 1, "Y": 1}},
			},
			wantNames: [][]string{{"b", "d"}, {"c", "a"}},
		},
		{
			// A sibling with one distinct tail (len(tails) == 1) that still satisfies
			// 2*sumTails >= files && sumTails >= 2 must remain in byTail because it
			// joins and shrinks an earlier seed's core to size 1.
			name: "single_tail_sibling_shrinks_core_to_one",
			candidates: []*sibling{
				{name: "a", lo: 0, hi: 4, tails: map[string]int{"A": 2, "B": 2}},
				{name: "b", lo: 4, hi: 8, tails: map[string]int{"A": 4}},
				{name: "c", lo: 8, hi: 12, tails: map[string]int{"A": 2, "B": 2}},
			},
			wantNames: [][]string{},
		},
		{
			name: "empty_tails_and_precheck_failed_in_byTail",
			candidates: []*sibling{
				{name: "empty1", lo: 100, hi: 105, tails: map[string]int{}},
				{name: "empty2", lo: 105, hi: 110, tails: map[string]int{}},
				// Fails 2*sumTails >= files (2*2 < 6) while sharing tails with valid siblings.
				{name: "low_cov", lo: 110, hi: 116, tails: map[string]int{"A": 1, "B": 1}},
				// Fails sumTails >= 2 while sharing a tail.
				{name: "one_tail", lo: 116, hi: 117, tails: map[string]int{"A": 1}},
				{name: "ok1", lo: 200, hi: 204, tails: map[string]int{"A": 2, "B": 2}},
				{name: "ok2", lo: 300, hi: 304, tails: map[string]int{"A": 2, "B": 2}},
			},
			wantNames: [][]string{{"ok1", "ok2"}},
		},
		{
			// Multiple interleaved copies across groups with varying lo offsets.
			name: "interleaved_identical_groups_varying_lo",
			candidates: []*sibling{
				{name: "s0", lo: 5, hi: 10, tails: map[string]int{"A": 2, "B": 2, "C": 1}},
				{name: "s1", lo: 100, hi: 104, tails: map[string]int{"A": 2, "B": 2}},
				{name: "s2", lo: 200, hi: 205, tails: map[string]int{"A": 2, "B": 2, "C": 1}},
				{name: "s3", lo: 300, hi: 304, tails: map[string]int{"X": 2, "Y": 2}},
				{name: "s4", lo: 400, hi: 404, tails: map[string]int{"A": 2, "B": 2}},
				{name: "s5", lo: 500, hi: 504, tails: map[string]int{"X": 2, "Y": 2}},
			},
			wantNames: [][]string{{"s0", "s1", "s2", "s4"}, {"s3", "s5"}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := naiveClusters(tc.candidates)
			got := runClustersUnbounded(tc.candidates)
			assertClustersEqual(t, got, want)
			if tc.wantNames != nil {
				gotNames := clusterNames(got)
				if len(gotNames) != len(tc.wantNames) {
					t.Fatalf("got %v, want explicit %v", gotNames, tc.wantNames)
				}
				for i := range tc.wantNames {
					if !slices.Equal(gotNames[i], tc.wantNames[i]) {
						t.Fatalf("cluster %d: got %v, want explicit %v", i, gotNames, tc.wantNames)
					}
				}
			}
		})
	}
}

func TestClustersMatchesNaiveRandom(t *testing.T) {
	shapes := []string{"A", "B", "C", "D"}
	rng := rand.New(rand.NewPCG(20261219, 42))

	for trial := range 300 {
		// Build 3-6 base templates, deriving some as subsets/supersets so
		// core shrinking and multi-seed interference occur frequently.
		numTemplates := 3 + rng.IntN(4)
		templates := make([]map[string]int, numTemplates)
		for ti := range numTemplates {
			m := map[string]int{}
			if ti > 0 && rng.IntN(2) == 0 {
				// Copy an earlier template and mutate one shape.
				for k, v := range templates[rng.IntN(ti)] {
					m[k] = v
				}
				sh := shapes[rng.IntN(len(shapes))]
				if _, ok := m[sh]; ok && rng.IntN(2) == 0 {
					delete(m, sh)
				} else {
					m[sh] = 1 + rng.IntN(3)
				}
			} else {
				for _, sh := range shapes {
					if rng.IntN(2) == 0 {
						m[sh] = 1 + rng.IntN(3)
					}
				}
			}
			templates[ti] = m
		}

		n := 2 + rng.IntN(16)
		candidates := make([]*sibling, n)
		offset := rng.IntN(50)
		for i := range n {
			base := templates[rng.IntN(numTemplates)]
			tails := make(map[string]int, len(base))
			sum := 0
			for k, v := range base {
				tails[k] = v
				sum += v
			}
			invalid := rng.IntN(4)
			lo := offset
			hi := lo + sum + invalid
			offset = hi + rng.IntN(7)
			candidates[i] = &sibling{
				name:  fmt.Sprintf("s%02d", i),
				lo:    lo,
				hi:    hi,
				tails: tails,
			}
		}

		t.Run(fmt.Sprint(trial), func(t *testing.T) {
			want := naiveClusters(candidates)
			got := runClustersUnbounded(candidates)
			assertClustersEqual(t, got, want)

			// Finite budget trial: grouped clusters must always return a prefix of
			// the unbounded result and get at least as far as the ungrouped code on
			// the exact same budget.
			budget := 1 + rng.IntN(64)
			limited := &folderSearch{folderWork: &folderWork{ctx: context.Background(), limit: budget}}
			gotLimited := limited.clusters(candidates)
			naiveLimited := naiveClustersBudgeted(candidates, budget)
			if len(gotLimited) > len(want) {
				t.Fatalf("budget %d: limited returned %d clusters > unbounded %d", budget, len(gotLimited), len(want))
			}
			assertClustersEqual(t, gotLimited, want[:len(gotLimited)])
			if len(gotLimited) < len(naiveLimited) {
				t.Fatalf("budget %d: grouped got %d clusters < ungrouped %d (grouped=%v ungrouped=%v)",
					budget, len(gotLimited), len(naiveLimited), clusterNames(gotLimited), clusterNames(naiveLimited))
			}
		})
	}
}

func FuzzClustersMatchesNaive(f *testing.F) {
	// Seed with a failed seed group retried after another cluster assigns, a
	// single-tail core shrink, and precheck-failed / empty-tail siblings.
	// Format: 5 bytes per sibling = [countA, countB, countX, countY, invalid] (each mod 4).
	f.Add([]byte{
		2, 2, 0, 0, 0,
		0, 0, 2, 2, 0,
		2, 2, 0, 0, 0,
		2, 0, 1, 1, 0,
	})
	f.Add([]byte{
		2, 2, 0, 0, 0,
		4, 0, 0, 0, 0,
		2, 2, 0, 0, 0,
	})
	f.Add([]byte{
		0, 0, 0, 0, 3,
		1, 1, 0, 0, 4,
		2, 2, 0, 0, 0,
		2, 2, 0, 0, 0,
	})

	shapes := []string{"A", "B", "X", "Y"}
	f.Fuzz(func(t *testing.T, data []byte) {
		n := min(len(data)/5, 16)
		if n < 2 {
			return
		}
		candidates := make([]*sibling, n)
		offset := 0
		for i := range n {
			b := data[i*5 : i*5+5]
			tails := map[string]int{}
			sum := 0
			for j, sh := range shapes {
				if c := int(b[j] % 4); c > 0 {
					tails[sh] = c
					sum += c
				}
			}
			invalid := int(b[4] % 4)
			candidates[i] = &sibling{
				name:  fmt.Sprintf("f%02d", i),
				lo:    offset,
				hi:    offset + sum + invalid,
				tails: tails,
			}
			offset += sum + invalid + 1
		}
		want := naiveClusters(candidates)
		got := runClustersUnbounded(candidates)
		assertClustersEqual(t, got, want)
	})
}

// TestIdenticalSiblingsClusterWithinTheBudget verifies that large sets of
// identical repeated folders stay well within folderWorkLimit and scale
// linearly with sampled files rather than quadratically in siblings.
func TestIdenticalSiblingsClusterWithinTheBudget(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		siblings int
		shapes   int
	}{
		{512, 32},
		{450, 40},
		{316, 80},
	}

	for _, tc := range cases {
		t.Run(fmt.Sprintf("%dx%d", tc.siblings, tc.shapes), func(t *testing.T) {
			files := tc.siblings * tc.shapes
			keys := make([]Example, 0, files)
			for s := range tc.siblings {
				for f := range tc.shapes {
					keys = append(keys, Example{
						Key:  fmt.Sprintf("runs/sample_%s/report_%s.txt", word(s), word(f)),
						Size: int64(100 + f),
					})
				}
			}
			slices.SortFunc(keys, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })

			s := NewSampler(InferenceSampleK)
			for _, x := range keys {
				if err := s.Add(x.Key, x.Size); err != nil {
					t.Fatal(err)
				}
			}
			rules, stats, err := learnWithWork(ctx, s, "", 0, false)
			if err != nil {
				t.Fatalf("learnWithWork: %v", err)
			}
			sum, err := rules.Recount(ctx, fromRows(keys), int64(len(keys)))
			if err != nil {
				t.Fatalf("Recount: %v", err)
			}
			if len(folderRows(sum)) != 1 {
				t.Fatalf("expected 1 repeated-folder row, got %d (%v); work=%+v", len(folderRows(sum)), templates(sum.Top), stats)
			}
			if stats.Exhausted {
				t.Fatalf("identical %dx%d exhausted folderWorkLimit: %+v", tc.siblings, tc.shapes, stats)
			}
			// Read (1*files) + seed (2*shapes) + weigh (4*files) + fit (<=4*files).
			maxWork := 10*files + 4*tc.shapes
			if stats.Done > maxWork {
				t.Fatalf("work.Done=%d exceeded linear bound %d (files=%d shapes=%d)", stats.Done, maxWork, files, tc.shapes)
			}
		})
	}
}

func TestNoFilesInPartialSummary(t *testing.T) {
	for _, options := range []TableOptions{{Incomplete: true}, {Truncated: true, All: true}} {
		_, lines := writeReport(t, nil, options)
		if !slices.Contains(lines, "  No files observed.") || slices.Contains(lines, "  No files here.") {
			t.Errorf("partial report:\n%s", strings.Join(lines, "\n"))
		}
	}
}

func TestEmptyFolderHasNoPattern(t *testing.T) {
	s, err := ComputeFilesystem(t.Context(), entryScan([]fsEntry{
		{Key: []byte("empty/"), Kind: fsKindDir, AllocatedBytes: new(int64(4096))},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !s.Abstain || len(s.Folders) != 1 || s.FolderLayouts["empty"] {
		t.Errorf("abstained %v, folders %v, layouts %v", s.Abstain, s.Folders, s.FolderLayouts)
	}
}

// TestEmptyFilesSumUp shows the pattern of files that are all empty: the
// files alone decide where they hold no bytes, though their folders' own
// blocks do.
func TestEmptyFilesSumUp(t *testing.T) {
	var entries []fsEntry
	for i := 1; i <= 3; i++ {
		entries = append(entries, fsEntry{Key: fmt.Appendf(nil, "set-%d/", i), Kind: fsKindDir, AllocatedBytes: new(int64(4096))})
		for j := 1; j <= 30; j++ {
			entries = append(entries, fsEntry{Key: fmt.Appendf(nil, "set-%d/part-%d.csv", i, j), Kind: fsKindFile, Size: new(int64(0)), AllocatedBytes: new(int64(0)), Links: new(uint32(1))})
		}
	}
	s, err := ComputeFilesystem(t.Context(), entryScan(entries))
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := WriteTable(&out, s, "fixture:", "fixture", TableOptions{Width: 200}); err != nil {
		t.Fatal(err)
	}
	if report := out.String(); s.Abstain || s.Matched.Count != 90 || !strings.Contains(report, "PATTERN") || strings.Contains(report, "sums this") {
		t.Errorf("abstained %v, matched %+v, report:\n%s\nwant the pattern of the 90 files shown", s.Abstain, s.Matched, report)
	}
}

// A single object named a/ counts both directly and in a/. Subtracting
// both figures from the total would hide the last folder's file.
func TestCappedFolderWithSoleObject(t *testing.T) {
	files := []file{{"a/", 0}}
	for i := range folderCap {
		files = append(files, file{fmt.Sprintf("d%02d/item", i), 4096})
	}
	sample := NewSampler(InferenceSampleK)
	feed(t, sample, files)
	rules, err := Learn(t.Context(), sample, "")
	if err != nil {
		t.Fatal(err)
	}
	s, err := rules.Summarize(t.Context(), sample)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := WriteTable(&out, s, "archive:", "now", TableOptions{View: ViewFolders, All: true}); err != nil {
		t.Fatal(err)
	}
	report := out.String()
	if !slices.Contains(s.Inference.Reasons, "folder_overlap") || !strings.Contains(report, "  a/\n") ||
		!strings.Contains(report, "overlap") || strings.Contains(report, "directly in this folder") {
		t.Errorf("caps %v, report:\n%s", s.Inference.Reasons, report)
	}
}

// Both large folders count the same inode. Even a positive difference
// between the parent and their sum would understate the other folders.
func TestCappedFoldersWithSharedFiles(t *testing.T) {
	var entries []fsEntry
	for i := range folderCap + 1 {
		file := fsEntry{Key: fmt.Appendf(nil, "d%02d/item", i), Kind: fsKindFile, Size: new(int64(10)), AllocatedBytes: new(int64(4096)), Links: new(uint32(1))}
		if i < 2 {
			file.Key = fmt.Appendf(nil, "d%02d/README", i)
			file.Device, file.Inode, file.Links = new(uint64(1)), new(uint64(9)), new(uint32(2))
			file.AllocatedBytes = new(int64(16384))
		}
		entries = append(entries, file)
	}
	s, err := ComputeFilesystem(t.Context(), entryScan(entries))
	if err != nil {
		t.Fatal(err)
	}
	report := folderView(t, s)
	if !slices.Contains(s.Inference.Reasons, "folder_overlap") || !strings.Contains(report, "  d01/") ||
		!strings.Contains(report, "overlap") || strings.Contains(report, "+ other folders") {
		t.Errorf("caps %v, report:\n%s", s.Inference.Reasons, report)
	}

	// A file linked into the root and one folder counts in direct and in
	// that folder.
	rooted := slices.Clone(entries)
	rooted[0].Key = []byte("README")
	if s, err = ComputeFilesystem(t.Context(), entryScan(rooted)); err != nil || !slices.Contains(s.Inference.Reasons, "folder_overlap") {
		t.Errorf("root and folder: caps %v, error %v", s.Inference.Reasons, err)
	}

	// Below the cap, keep the direct figure but do not sum the two
	// folders hidden after the first 16. They have one inode in common.
	small := slices.Clone(entries[:18])
	small[0].AllocatedBytes, small[1].AllocatedBytes = new(int64(1)), new(int64(1))
	small = append(small, fsEntry{Key: []byte("file"), Kind: fsKindFile, Links: new(uint32(1)), AllocatedBytes: new(int64(4096))})
	s, err = ComputeFilesystem(t.Context(), entryScan(small))
	if err != nil {
		t.Fatal(err)
	}
	if got := folderView(t, s); !strings.Contains(got, "+ 2 smaller folders\n  1 file directly in this folder · 4.0 KiB") {
		t.Errorf("uncapped report:\n%s", got)
	}
}

// The direct measure holds files alone. The remainder includes the
// current directory's own blocks even when every child folder is empty.
func TestCappedFoldersWithDirectoryBlocks(t *testing.T) {
	entries := []fsEntry{
		{Kind: fsKindDir, AllocatedBytes: new(int64(4096))},
		{Key: []byte("file"), Kind: fsKindFile, Links: new(uint32(1)), AllocatedBytes: new(int64(4096))},
	}
	for i := range folderCap + 1 {
		entries = append(entries, fsEntry{Key: fmt.Appendf(nil, "d%02d/", i), Kind: fsKindDir, AllocatedBytes: new(int64(4096))})
	}
	s, err := ComputeFilesystem(t.Context(), entryScan(entries))
	if err != nil {
		t.Fatal(err)
	}
	report := folderView(t, s)
	if !strings.Contains(report, "+ other folders and entries · 0 files · 136.0 KiB") || !strings.Contains(report, "1 file directly in this folder · 4.0 KiB") {
		t.Errorf("report:\n%s", report)
	}
}

// Non-file entries add blocks without adding files. Two names of the
// same symlink in different children can inflate their sum even when
// every regular file has one name.
func TestFolderOverlapOfSymlinkBlocks(t *testing.T) {
	link := func(key string) fsEntry {
		return fsEntry{
			Key: []byte(key), Kind: fsKindSymlink, LinkTarget: []byte("target"),
			Links: new(uint32(2)), Device: new(uint64(1)), Inode: new(uint64(7)), AllocatedBytes: new(int64(4096)),
		}
	}
	entries := []fsEntry{{Kind: fsKindDir, AllocatedBytes: new(int64(4096))}}
	for i := range folderCap + 1 {
		entries = append(entries, fsEntry{Key: fmt.Appendf(nil, "d%02d/item", i), Kind: fsKindFile, Links: new(uint32(1)), Size: new(int64(1)), AllocatedBytes: new(int64(4096))})
	}
	report := func(rows []fsEntry, first, second string, all bool) string {
		t.Helper()
		s, err := ComputeFilesystem(t.Context(), entryScan(append(rows, link(first), link(second))))
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		if err := WriteTable(&out, s, "disk:", "now", TableOptions{View: ViewFolders, All: all}); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}

	// With the cap, subtracting both children would lose the root's
	// own blocks. Two links under the same child still count once there.
	capped := report(entries, "d00/link", "d01/link", true)
	if !strings.Contains(capped, "overlap") || strings.Contains(capped, "+ other folders") {
		t.Errorf("capped report:\n%s", capped)
	}
	// direct counts files alone, so a link in the root and one in a child
	// count the blocks once, in the child.
	if root := report(entries, "link", "d00/link", true); strings.Contains(root, "overlap") {
		t.Errorf("root and child:\n%s", root)
	}
	same := report(entries, "d00/link", "d00/sub/link", true)
	if strings.Contains(same, "overlap") || !strings.Contains(same, "+ other folders and entries · 1 file · 8.0 KiB") {
		t.Errorf("same child:\n%s", same)
	}

	// After the 16 named folders the last two hold the symlink alone.
	hidden := report(entries[:17], "x/link", "y/link", false)
	if !strings.Contains(hidden, "overlap") || !strings.Contains(hidden, "+ 2 smaller folders\n") {
		t.Errorf("uncapped report:\n%s", hidden)
	}
}

// With no folder row printed there is no count for the overlap note to
// qualify, and the smaller folders give no total that counts a file twice.
func TestFolderOverlapWithoutFolderRows(t *testing.T) {
	s := Summary{Total: Measure{Count: 300, Size: 300}, Direct: Measure{Count: 101, Size: 101}}
	s.Inference.Reasons = []string{folderOverlap}
	for i := range 200 {
		s.Folders = append(s.Folders, NamedMeasure{Name: fmt.Sprintf("d%03d", i), Measure: Measure{Count: 1, Size: 1}})
	}
	var out strings.Builder
	if err := WriteTable(&out, s, "home:", "now", TableOptions{View: ViewFolders}); err != nil {
		t.Fatal(err)
	}
	report := out.String()
	if strings.Contains(report, "overlap") || !strings.Contains(report, "  + 200 smaller folders\n") {
		t.Errorf("report:\n%s", report)
	}
}

// A folder whose name a summary cannot show is named nowhere, so the
// object at its own key that direct counts overlaps no folder listed.
func TestCappedFoldersWithAnUnnamedMarker(t *testing.T) {
	rows := []Example{{Key: "\xff/", Size: 0}}
	for i := range folderCap + 1 {
		rows = append(rows, Example{Key: fmt.Sprintf("d%02d/item", i), Size: 10})
	}
	s, err := Compute(t.Context(), fromRows(rows))
	if err != nil {
		t.Fatal(err)
	}
	if !s.FoldersCapped || slices.Contains(s.Inference.Reasons, folderOverlap) {
		t.Fatalf("capped %v, reasons %v", s.FoldersCapped, s.Inference.Reasons)
	}
}

// Forty folders named by ids repeat one another's sixteen reports beside
// a folder marker: one repeated-folder row, decided after the search for
// repeated folders, owns every report once, and the folders, capped, set
// folder_overlap for the marker that direct counts too. Rules learned
// from a sample count alike on any split among lanes.
func TestOverlapBesideARepeatedFolder(t *testing.T) {
	reports := strings.Fields("coverage/depth.tsv coverage/histogram.png flagstat.txt idxstats.txt insert_size.pdf logs/run.log logs/stderr.txt metrics.json qc/adapter.png qc/a.html qc/b.zip qc/c.txt qc/d.json qc/e.pdf qc/f.log qc/g.tsv")
	files := []file{{"marker/", 0}}
	for i := range folderCap + 8 {
		for _, r := range reports {
			files = append(files, file{fmt.Sprintf("case_%s/%s", word(500+i), r), 10})
		}
	}
	files = sortedFiles(files)
	var rows []Example
	for _, f := range files {
		rows = append(rows, Example{Key: f.key, Size: f.size})
	}
	s, err := Compute(t.Context(), fromRows(rows))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Top) != 1 || s.Top[0].Rule.Folder == nil || s.Top[0].Measure.Count != int64(len(files)-1) ||
		!s.FoldersCapped || !slices.Contains(s.Inference.Reasons, folderOverlap) {
		t.Fatalf("rows %v, capped %v, reasons %v", templates(s.Top), s.FoldersCapped, s.Inference.Reasons)
	}
	if err := auditFolderSummary(s, fromRows(rows)); err != nil {
		t.Fatal(err)
	}

	sampler := NewSampler(InferenceSampleK)
	feed(t, sampler, files)
	rules, err := Learn(t.Context(), sampler, "")
	if err != nil {
		t.Fatal(err)
	}
	one := countOnLanes(t, rules, files, 1, 0)
	if len(one.Top) != 1 || one.Top[0].Measure != s.Top[0].Measure || !slices.Contains(one.Inference.Reasons, folderOverlap) {
		t.Fatalf("count: rows %v, reasons %v", templates(one.Top), one.Inference.Reasons)
	}
	want := everything(t, one)
	for seed, lanes := range []int{2, 3, 5} {
		if got := everything(t, countOnLanes(t, rules, files, lanes, uint64(seed))); got != want {
			t.Fatalf("on %d lanes:\n%s\n%s", lanes, got, want)
		}
	}
}

func TestFiveFoldersGetGuidanceInOrder(t *testing.T) {
	// Unrelated names in each folder form no family, so every folder is unexplained.
	keys := []Example{
		{Key: "alpha/kestrel.dat", Size: 1000},
		{Key: "alpha/marmot.log", Size: 1000},
		{Key: "bravo/otter.csv", Size: 900},
		{Key: "bravo/heron.bin", Size: 900},
		{Key: "charlie/badger.txt", Size: 800},
		{Key: "charlie/lynx.json", Size: 800},
		{Key: "delta/osprey.gz", Size: 700},
		{Key: "delta/vole.xml", Size: 700},
		{Key: "echo/wren.tar", Size: 600},
		{Key: "echo/stoat.yaml", Size: 600},
	}
	_, lines := writeReport(t, keys, TableOptions{All: true})

	var got []string
	for _, line := range lines {
		if strings.HasSuffix(line, "covered") {
			got = append(got, line)
		}
	}
	want := []string{
		"  alpha/ · 2 files · 2.0 KiB · 2.0 KiB unexplained · 0% covered",
		"  bravo/ · 2 files · 1.8 KiB · 1.8 KiB unexplained · 0% covered",
		"  charlie/ · 2 files · 1.6 KiB · 1.6 KiB unexplained · 0% covered",
		"  delta/ · 2 files · 1.4 KiB · 1.4 KiB unexplained · 0% covered",
		"  echo/ · 2 files · 1.2 KiB · 1.2 KiB unexplained · 0% covered",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("guidance lines = %q, want %q in:\n%s", got, want, strings.Join(lines, "\n"))
	}
}

func TestVisibleFolderCapsAndFairWorkBudget(t *testing.T) {
	ctx := t.Context()

	// 1a. Exceeding folderSiblingLimit (512) with 1,024 identical 20-report
	// folders now generalizes cleanly into 1 open FolderRule with 100% coverage
	// (no sibling drop at 513 and no shatter at 683).
	reports := make([]string, 20)
	for j := range reports {
		reports[j] = fmt.Sprintf("report_%c.csv", 'a'+j)
	}
	rows := make([]Example, 0, 1024*20)
	for i := range 1024 {
		for _, r := range reports {
			rows = append(rows, Example{Key: fmt.Sprintf("runs/s%04d/%s", i, r), Size: 100})
		}
	}
	sum, err := Compute(ctx, fromRows(rows))
	if err != nil {
		t.Fatal(err)
	}
	if sum.Abstain || len(sum.Top) != 1 || sum.Top[0].Measure.Count != 1024*20 || sum.Outside.Measure.Count != 0 {
		t.Fatalf("1024 identical folders: abstain=%v top=%d count=%d outside=%d", sum.Abstain, len(sum.Top), sum.Top[0].Measure.Count, sum.Outside.Measure.Count)
	}
	if sum.Top[0].Rule.Folder == nil || !sum.Top[0].Rule.Folder.Open {
		t.Fatalf("expected open FolderRule for 1024 identical folders, got %+v", sum.Top[0].Rule.Folder)
	}

	// 1b. Saved open FolderRule replays cleanly on a growing dataset when new
	// identical sibling folders appear while keeping excluded partial siblings outside.
	var baseRows []Example
	for _, name := range []string{"alice", "bob", "carol", "dave", "eve", "frank"} {
		for _, r := range reports[:12] {
			baseRows = append(baseRows, Example{Key: fmt.Sprintf("samples/%s/%s", name, r), Size: 100})
		}
	}
	baseRows = append(baseRows, Example{Key: "samples/stray/report_a.csv", Size: 100})
	baseSampler := NewSampler(InferenceSampleK)
	for _, r := range baseRows {
		if err := baseSampler.Add(r.Key, r.Size); err != nil {
			t.Fatal(err)
		}
	}
	learned, err := Learn(ctx, baseSampler, "")
	if err != nil {
		t.Fatal(err)
	}
	rawRules, err := json.Marshal(learned)
	if err != nil {
		t.Fatal(err)
	}
	var reloaded Rules
	if err := json.Unmarshal(rawRules, &reloaded); err != nil {
		t.Fatal(err)
	}
	grownRows := slices.Clone(baseRows)
	for _, r := range reports[:12] {
		grownRows = append(grownRows, Example{Key: "samples/grace/" + r, Size: 100})
	}
	grownSum, err := reloaded.Recount(ctx, fromRows(grownRows), UnknownCount)
	if err != nil {
		t.Fatal(err)
	}
	if len(grownSum.Top) != 1 || grownSum.Top[0].Rule.Folder == nil || !grownSum.Top[0].Rule.Folder.Open {
		t.Fatalf("expected 1 open FolderRule, got top=%d", len(grownSum.Top))
	}
	if grownSum.Top[0].Measure.Count != 7*12 || grownSum.Outside.Measure.Count != 1 {
		t.Fatalf("growing dataset replay: covered=%d outside=%d, want 84 and 1", grownSum.Top[0].Measure.Count, grownSum.Outside.Measure.Count)
	}

	// 1c. Exceeding folderSiblingLimit (512) with 600 distinct heterogeneous
	// 6-file folders still surfaces folder_sibling_limit in Inference.Reasons.
	var heteroRows []Example
	for i := range 600 {
		for j := range 6 {
			heteroRows = append(heteroRows, Example{
				Key:  fmt.Sprintf("misc/%s/%s_%d.dat", word(100+i), word(2000+i*6+j), j),
				Size: 100,
			})
		}
	}
	heteroSum, err := Compute(ctx, fromRows(heteroRows))
	if err != nil {
		t.Fatal(err)
	}
	if !heteroSum.Inference.Capped || !slices.Contains(heteroSum.Inference.Reasons, "folder_sibling_limit") {
		t.Fatalf("expected folder_sibling_limit cap on 600 heterogeneous folders, got capped=%v reasons=%v", heteroSum.Inference.Capped, heteroSum.Inference.Reasons)
	}

	// 2. A pathological heterogeneous subtree under aaa/ must not starve a
	// repeated-folder subtree under zzz/ when work budget is bounded.
	var fairRows []Example
	for i := range 140 {
		for j := range 20 {
			fairRows = append(fairRows, Example{
				Key:  fmt.Sprintf("aaa/%s/%s_%s.dat", word(10+i), word(500+i*20+j), word(2500+j)),
				Size: 10,
			})
		}
	}
	for i := range 30 {
		for _, r := range reports {
			fairRows = append(fairRows, Example{Key: fmt.Sprintf("zzz/run_%s/%s", word(100+i), r), Size: 100})
		}
	}
	s := NewSampler(InferenceSampleK)
	for _, r := range fairRows {
		if err := s.Add(r.Key, r.Size); err != nil {
			t.Fatal(err)
		}
	}
	rules, stats, err := learnWithWork(ctx, s, "", 22000, false)
	if err != nil {
		t.Fatal(err)
	}
	fairSum, err := rules.Recount(ctx, fromRows(fairRows), UnknownCount)
	if err != nil {
		t.Fatal(err)
	}
	foundZZZ := false
	for _, row := range fairSum.Top {
		if row.Rule != nil && row.Rule.Folder != nil && row.Rule.Folder.Parent == "zzz/" {
			foundZZZ = true
		}
	}
	if !foundZZZ || !stats.Exhausted || !slices.Contains(fairSum.Inference.Reasons, "folder_work_limit") {
		t.Fatalf("fair budget failed: foundZZZ=%v work=%+v reasons=%v top=%v", foundZZZ, stats, fairSum.Inference.Reasons, templates(fairSum.Top))
	}
}

// reportFolders is folders under parent, named by prefix and a word, that
// each hold the same 24 reports in a folder named for prefix, less those that
// missing names.
func reportFolders(parent, prefix string, folders int, missing func(folder, report int) bool) []Example {
	var in []Example
	for i := range folders {
		for r := range 24 {
			if missing != nil && missing(i, r) {
				continue
			}
			in = append(in, Example{Key: parent + prefix + word(i) + "/qc-" + prefix + "/report-" + word(r) + ".txt", Size: 10})
		}
	}
	return in
}

// scattered leaves out about one report in every, never the same ones of
// two folders beside each other.
func scattered(every int) func(int, int) bool {
	return func(folder, report int) bool { return (folder*7919+report*104729)%(every*97)%every == 0 }
}

func folderFiles(s Summary, parent string) int64 {
	var n int64
	for _, row := range folderRows(s) {
		if row.Rule.Folder.Parent == parent {
			n += row.Measure.Count
		}
	}
	return n
}

// Files missing here and there leave no report in every folder, and the
// folders are still one repeated folder.
func TestRepeatedFoldersWithScatteredFilesMissing(t *testing.T) {
	for _, every := range []int{100, 20, 10} {
		for _, folders := range []int{20, 200, 1000} {
			t.Run(fmt.Sprintf("%d_folders_1_in_%d", folders, every), func(t *testing.T) {
				keys := reportFolders("data/", "a", folders, scattered(every))
				if len(keys) == folders*24 {
					t.Fatal("the fixture leaves out no file")
				}
				slices.SortFunc(keys, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
				s, err := Compute(t.Context(), fromRows(keys))
				if err != nil {
					t.Fatal(err)
				}
				if len(s.Top) != 1 || folderFiles(s, "data/") != int64(len(keys)) {
					t.Fatalf("%d of %d files in rows %v", folderFiles(s, "data/"), len(keys), templates(s.Top))
				}
				checkFolderSummary(t, keys, s)
				checkDiscoveryIsCount(t, keys)
			})
		}
	}
}

// A sample holds some of the files of each folder, so that whole folders
// look like folders with files missing. The answer does not change where a
// listing outgrows the sample.
func TestRepeatedFoldersPastTheSample(t *testing.T) {
	const whole = InferenceSampleK / 24
	for _, folders := range []int{whole, whole + 1, whole + 70, 4000, 12000} {
		t.Run(fmt.Sprintf("%d_folders", folders), func(t *testing.T) {
			keys := reportFolders("data/", "a", folders, nil)
			s, err := Compute(t.Context(), fromRows(keys))
			if err != nil {
				t.Fatal(err)
			}
			if len(s.Top) != 1 || folderFiles(s, "data/") != int64(len(keys)) {
				t.Fatalf("%d of %d files in rows %v, reasons %v", folderFiles(s, "data/"), len(keys), templates(s.Top), s.Inference.Reasons)
			}
			if err := auditFolderSummary(s, fromRows(keys)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A majority core takes in only the folders that hold it. Those of another
// kind beside them keep a row of their own, folders under an unlike sibling
// are still looked at, and no core is made of two kinds in equal number.
func TestMajorityCoreKeepsUnlikeFoldersApart(t *testing.T) {
	compute := func(t *testing.T, keys []Example) Summary {
		t.Helper()
		slices.SortFunc(keys, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
		s, err := Compute(t.Context(), fromRows(keys))
		if err != nil {
			t.Fatal(err)
		}
		checkFolderSummary(t, keys, s)
		return s
	}
	many := reportFolders("data/", "a", 300, scattered(20))

	t.Run("another_kind", func(t *testing.T) {
		few := reportFolders("data/", "b", 40, nil)
		s := compute(t, slices.Concat(many, few))
		if rows := folderRows(s); len(rows) != 2 || rows[0].Measure.Count != int64(len(many)) || rows[1].Measure.Count != int64(len(few)) {
			t.Fatalf("rows %v", templates(s.Top))
		}
	})
	t.Run("below_an_unlike_folder", func(t *testing.T) {
		inside := reportFolders("data/archive/", "b", 40, nil)
		s := compute(t, slices.Concat(many, inside))
		if folderFiles(s, "data/") != int64(len(many)) || folderFiles(s, "data/archive/") != int64(len(inside)) {
			t.Fatalf("rows %v", templates(s.Top))
		}
	})
	t.Run("equal_kinds", func(t *testing.T) {
		s := compute(t, slices.Concat(reportFolders("data/", "a", 200, scattered(20)), reportFolders("data/", "b", 200, scattered(20))))
		for _, row := range folderRows(s) {
			if row.Measure.Count > 200*24 {
				t.Fatalf("one row of both kinds: %v", templates(s.Top))
			}
		}
	})
}
