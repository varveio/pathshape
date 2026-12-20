// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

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
