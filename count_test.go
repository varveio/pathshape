// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// everything encodes a summary with the figures its JSON leaves out.
func everything(t *testing.T, s Summary) string {
	t.Helper()
	data, err := json.Marshal(struct {
		S                       Summary
		Direct, Matched, Others Measure
		DirectUnsized, Entries  int64
		Omitted                 []Row
		Hidden                  []*Predicate
	}{s, s.Direct, s.Matched, s.Others, s.Direct.Unsized, s.EntriesRead, s.Omitted, s.hidden})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// scopeOf is the figures of the scope prefix of files, as a figures build
// gives them to a count.
func scopeOf(t *testing.T, files []file, prefix string) ScopeFigures {
	t.Helper()
	var tally ScopeTally
	for _, f := range files {
		if key, ok := strings.CutPrefix(f.key, prefix); ok {
			if err := tally.Add(key, f.size); err != nil {
				t.Fatal(err)
			}
		}
	}
	return tally.Figures()
}

// countOnLanes counts files, in key order, against rules on lanes lanes at
// once, each batch of up to 50 files going to a lane drawn at random.
func countOnLanes(t *testing.T, rules *Rules, files []file, lanes int, seed uint64) Summary {
	t.Helper()
	count := rules.Count(int64(len(files)))
	random := rand.New(rand.NewPCG(seed, 3))
	batches := make([][][]file, lanes)
	for start := 0; start < len(files); {
		end := min(len(files), start+1+random.IntN(50))
		i := random.IntN(lanes)
		batches[i] = append(batches[i], files[start:end])
		start = end
	}
	// A lane folds after each batch, a fresh one taking its place, or
	// at the end, as the seed draws.
	var wg sync.WaitGroup
	for i, mine := range batches {
		folds := (uint64(i)+seed)%2 == 1
		wg.Go(func() {
			lane := count.Lane()
			for _, batch := range mine {
				for _, f := range batch {
					if err := lane.Add(f.key, f.size); err != nil {
						t.Error(err)
						return
					}
				}
				if folds {
					if err := count.Fold(lane); err != nil {
						t.Error(err)
						return
					}
					lane = count.Lane()
				}
			}
		})
	}
	wg.Wait()
	summary, err := count.Summary(context.Background(), scopeOf(t, files, rules.prefix))
	if err != nil {
		t.Fatal(err)
	}
	return summary
}

// A count on lanes, of any number and with the files dealt among them in
// batches at random, is the count of one lane in key order: on the pinned
// inventories, a scope below the root with awkward keys, and rules with
// repeated folders.
func TestCountOnLanesIsRecount(t *testing.T) {
	type scope struct {
		name, prefix string
		files        []file
	}
	var scopes []scope
	for _, name := range []string{"1000G_2504_high_coverage", "data", "release", "bids", "cmip6"} {
		files, prefixes := pinnedFiles(t, name)
		for _, prefix := range prefixes {
			if strings.Count(prefix, "/") <= 1 {
				scopes = append(scopes, scope{name, prefix, files})
			}
		}
	}
	prefix, awkward := awkwardScope()
	scopes = append(scopes, scope{"awkward", prefix, awkward})
	var sarek, samples []file
	for _, x := range sarekReports() {
		sarek = append(sarek, file{x.Key, x.Size})
	}
	for _, name := range []string{"amber", "basil", "cedar", "delta", "ember", "fjord"} {
		samples = append(samples, file{name + "/aligned.bam", 9000})
		for j, r := range qcReport(30) {
			samples = append(samples, file{name + "/qc/" + r, int64(700 + j)})
		}
	}
	scopes = append(scopes, scope{"sarek", "", sortedFiles(sarek)}, scope{"samples", "", sortedFiles(samples)})
	for _, f := range layoutFixtures {
		scopes = append(scopes, scope{"layout " + f.name, "", fixtureFiles(t, f.name)})
	}

	ctx := context.Background()
	for _, sc := range scopes {
		var files []file
		for _, f := range sc.files {
			if strings.HasPrefix(f.key, sc.prefix) {
				files = append(files, f)
			}
		}
		for _, limit := range []int{512, InferenceSampleK} {
			s := NewSampler(limit)
			feed(t, s, files)
			rules, err := Learn(ctx, s, sc.prefix)
			if err != nil {
				t.Fatal(err)
			}
			one, err := rules.Recount(ctx, func(add func(string, int64) error) error {
				for _, f := range files {
					if err := add(f.key, f.size); err != nil {
						return err
					}
				}
				return nil
			}, int64(len(files)))
			if err != nil {
				t.Fatal(err)
			}
			want := everything(t, one)
			for seed, lanes := range []int{1, 2, 3, 5, 8} {
				if got := everything(t, countOnLanes(t, rules, files, lanes, uint64(seed))); got != want {
					t.Fatalf("%s:%s at %d on %d lanes:\n%s\n%s", sc.name, sc.prefix, limit, lanes, got, want)
				}
			}
		}
	}
}

// Rules learned on the first 5,000 of a range of files count the grown
// range of 10,000 as Compute does, on one lane and on several: the bound
// of a count is the files of the listing counted, not those the rules were
// learned from, which would prove a gap in a continuous range.
func TestCountOfAGrownListing(t *testing.T) {
	var grown []file
	for i := range 10000 {
		grown = append(grown, file{fmt.Sprintf("runs/part-%06d.csv", i), 100})
	}
	s := NewSampler(InferenceSampleK)
	feed(t, s, grown[:5000])
	rules, err := Learn(context.Background(), s, "runs/")
	if err != nil {
		t.Fatal(err)
	}
	counted, err := Compute(context.Background(), scopeScan(grown, "runs/"))
	if err != nil {
		t.Fatal(err)
	}
	if got := counted.Top[0].Fields[0].Statistics.Range; got != "complete" {
		t.Fatalf("Compute says the range is %s", got)
	}
	// What the rows learned from 5,000 names say of how they were learned
	// differs; every figure is the same.
	same := func(s Summary) string {
		s.Inference.SampleSize, s.Distinct = nil, 0
		return everything(t, s)
	}
	for seed, lanes := range []int{1, 4} {
		if got := countOnLanes(t, rules, grown, lanes, uint64(seed)); same(got) != same(counted) {
			t.Fatalf("on %d lanes:\n%s\n%s", lanes, same(got), same(counted))
		}
	}
}

// A count keeps the files of each row under the first 4,096 immediate
// folders by name and no more, whatever the folders of the scope: the
// summary says its folders are capped, names the first 32, and hints at no
// branch it kept no routes of, here the large folder past the others.
func TestCountKeepsFoldersBounded(t *testing.T) {
	var files []file
	for i := range countedFolders + 1000 {
		files = append(files, file{fmt.Sprintf("item-%05d/data.bin", i), 10})
	}
	files = append(files, file{"zz-big/one.iso", 1 << 30})
	s := NewSampler(InferenceSampleK)
	feed(t, s, files)
	rules, err := Learn(context.Background(), s, "")
	if err != nil {
		t.Fatal(err)
	}
	count := rules.Count(int64(len(files)))
	lane := count.Lane()
	for _, f := range files {
		if err := lane.Add(f.key, f.size); err != nil {
			t.Fatal(err)
		}
	}
	if len(lane.state.matched) != countedFolders {
		t.Fatalf("a lane keeps %d folders", len(lane.state.matched))
	}
	summary, err := count.Summary(context.Background(), scopeOf(t, files, ""))
	if err != nil {
		t.Fatal(err)
	}
	if !summary.FoldersCapped || len(summary.Folders) != folderCap || len(summary.UncoveredBranches) != 0 {
		t.Fatalf("capped %v, %d folders, branches %v", summary.FoldersCapped, len(summary.Folders), summary.UncoveredBranches)
	}
}

// A count of a scope of more immediate folders than a summary names, far
// fewer than it keeps, says its folders are capped and names the first
// 32, as a read does: the cap is of the folders named.
func TestCountCapsTheFoldersItNames(t *testing.T) {
	var files []file
	for i := range folderCap + 1 {
		files = append(files, file{fmt.Sprintf("item-%05d/data.bin", i), 10})
	}
	s := NewSampler(InferenceSampleK)
	feed(t, s, files)
	rules, err := Learn(context.Background(), s, "")
	if err != nil {
		t.Fatal(err)
	}
	count := rules.Count(int64(len(files)))
	lane := count.Lane()
	for _, f := range files {
		if err := lane.Add(f.key, f.size); err != nil {
			t.Fatal(err)
		}
	}
	summary, err := count.Summary(context.Background(), scopeOf(t, files, ""))
	if err != nil {
		t.Fatal(err)
	}
	if !summary.FoldersCapped || len(summary.Folders) != folderCap || summary.Total.Count != int64(len(files)) {
		t.Fatalf("capped %v, %d folders, %d files", summary.FoldersCapped, len(summary.Folders), summary.Total.Count)
	}
}

// manyFolders is a scope of more immediate folders than a count keeps,
// each holding files files, in key order.
func manyFolders(folders, files int) []file {
	var many []file
	for i := range folders {
		for j := range files {
			many = append(many, file{fmt.Sprintf("item-%05d/part-%d.bin", i, j), int64(10 + j)})
		}
	}
	return many
}

// A count of a scope of more immediate folders than it keeps keeps the
// first 4,096 by name, on one lane and on several, and gives the same
// summary however its files are dealt among the lanes.
func TestCountKeepsTheFirstFoldersOnAnyLanes(t *testing.T) {
	files := manyFolders(countedFolders+1000, 3)
	s := NewSampler(InferenceSampleK)
	feed(t, s, files)
	rules, err := Learn(context.Background(), s, "")
	if err != nil {
		t.Fatal(err)
	}

	count := rules.Count(int64(len(files)))
	lane := count.Lane()
	for _, f := range files {
		if err := lane.Add(f.key, f.size); err != nil {
			t.Fatal(err)
		}
	}
	for i := range countedFolders + 1000 {
		name := fmt.Sprintf("item-%05d", i)
		if _, kept := lane.state.matched[name]; kept != (i < countedFolders) {
			t.Fatalf("a lane keeps %s: %v", name, kept)
		}
	}
	one, err := count.Summary(context.Background(), scopeOf(t, files, ""))
	if err != nil {
		t.Fatal(err)
	}
	want := everything(t, one)
	for seed, lanes := range []int{2, 3, 5, 8} {
		if got := everything(t, countOnLanes(t, rules, files, lanes, uint64(seed))); got != want {
			t.Fatalf("on %d lanes:\n%s\n%s", lanes, got, want)
		}
	}
}

// BenchmarkCountManyFolders counts, on one lane in key order, a scope of
// twice as many immediate folders as a count keeps, four files each.
func BenchmarkCountManyFolders(b *testing.B) {
	files := manyFolders(2*countedFolders, 4)
	s := NewSampler(InferenceSampleK)
	for _, f := range files {
		if err := s.Add(f.key, f.size); err != nil {
			b.Fatal(err)
		}
	}
	rules, err := Learn(context.Background(), s, "")
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		lane := rules.Count(int64(len(files))).Lane()
		for _, f := range files {
			if err := lane.Add(f.key, f.size); err != nil {
				b.Fatal(err)
			}
		}
	}
}

// UnknownCount (-1) lets a streaming caller recount or count across lanes
// without knowing the total file count upfront while keeping numeric range
// evidence bounded by rangeChunks.
func TestCountAndRecountUnbounded(t *testing.T) {
	ctx := context.Background()

	// Complete range of 5,000 sequential files: exceeds rangeChunkSize (4096),
	// so clamping scopeNames to 0 would falsely drop continuity, whereas
	// UnknownCount must match Compute and bounded Count(N).
	var seq []file
	for i := range 5000 {
		seq = append(seq, file{fmt.Sprintf("runs/part-%06d.csv", i), 100})
	}
	s := NewSampler(InferenceSampleK)
	feed(t, s, seq)
	rules, err := Learn(ctx, s, "runs/")
	if err != nil {
		t.Fatal(err)
	}
	wantSum, err := Compute(ctx, scopeScan(seq, "runs/"))
	if err != nil {
		t.Fatal(err)
	}
	if wantSum.Top[0].Fields[0].Statistics.Range != "complete" {
		t.Fatalf("precondition failed: want complete range, got %s", wantSum.Top[0].Fields[0].Statistics.Range)
	}

	recSum, err := rules.Recount(ctx, func(add func(string, int64) error) error {
		for _, f := range seq {
			if err := add(f.key, f.size); err != nil {
				return err
			}
		}
		return nil
	}, UnknownCount)
	if err != nil {
		t.Fatalf("Recount(UnknownCount): %v", err)
	}
	if got, want := everything(t, recSum), everything(t, wantSum); got != want {
		t.Fatalf("Recount(UnknownCount) != Compute:\n got %s\nwant %s", got, want)
	}

	// Parallel 4-lane Count(UnknownCount) matches Compute.
	c := rules.Count(UnknownCount)
	var wg sync.WaitGroup
	for laneIdx := range 4 {
		wg.Go(func() {
			lane := c.Lane()
			for i := laneIdx; i < len(seq); i += 4 {
				if err := lane.Add(seq[i].key, seq[i].size); err != nil {
					t.Error(err)
					return
				}
			}
			if err := c.Fold(lane); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	parSum, err := c.Summary(ctx, scopeOf(t, seq, "runs/"))
	if err != nil {
		t.Fatalf("Count(UnknownCount).Summary: %v", err)
	}
	if got, want := everything(t, parSum), everything(t, wantSum); got != want {
		t.Fatalf("Count(UnknownCount) != Compute:\n got %s\nwant %s", got, want)
	}

	// Sparse numbers fitting within rangeChunks (<= 1,024 distinct chunks) but
	// exceeding bounded scopeNames+rangeChunkSize keep chunk evidence under
	// UnknownCount (giving an exact Missing count), whereas bounded Compute
	// drops chunks and leaves Missing nil.
	var twoChunk []file
	for i := range 299 {
		twoChunk = append(twoChunk, file{fmt.Sprintf("runs/part-%07d.csv", i), 100})
	}
	twoChunk = append(twoChunk, file{"runs/part-1000000.csv", 100})
	twoChunkRec, err := rules.Recount(ctx, func(add func(string, int64) error) error {
		for _, f := range twoChunk {
			if err := add(f.key, f.size); err != nil {
				return err
			}
		}
		return nil
	}, UnknownCount)
	if err != nil {
		t.Fatalf("twoChunk Recount(UnknownCount): %v", err)
	}
	if st := twoChunkRec.Top[0].Fields[0].Statistics; st.Range != "incomplete" || st.Missing == nil || *st.Missing != 999701 {
		t.Fatalf("twoChunk Recount(UnknownCount): range=%q missing=%v, want incomplete/999701", st.Range, st.Missing)
	}

	// Sparse numbers exceeding rangeChunks (1,024 distinct chunks) still cap
	// memory cleanly; pigeonhole proves the range is incomplete while leaving
	// Missing nil because chunk tracking was dropped.
	var sparse []file
	for i := range rangeChunks + 50 {
		sparse = append(sparse, file{fmt.Sprintf("runs/part-%09d.csv", i*rangeChunkSize), 100})
	}
	sparseSum, err := rules.Recount(ctx, func(add func(string, int64) error) error {
		for _, f := range sparse {
			if err := add(f.key, f.size); err != nil {
				return err
			}
		}
		return nil
	}, UnknownCount)
	if err != nil {
		t.Fatalf("sparse Recount(UnknownCount): %v", err)
	}
	if st := sparseSum.Top[0].Fields[0].Statistics; st.Missing != nil || st.Range != "incomplete" {
		t.Fatalf("expected incomplete range with nil Missing past rangeChunks, got range=%q missing=%v", st.Range, st.Missing)
	}

	// MaxInt64 bound works cleanly without overflowing uint64 addition.
	maxC := rules.Count(math.MaxInt64)
	ml := maxC.Lane()
	for _, f := range seq {
		if err := ml.Add(f.key, f.size); err != nil {
			t.Fatal(err)
		}
	}
	if err := maxC.Fold(ml); err != nil {
		t.Fatal(err)
	}
	maxSum, err := maxC.Summary(ctx, scopeOf(t, seq, "runs/"))
	if err != nil {
		t.Fatalf("Count(MaxInt64): %v", err)
	}
	if got, want := everything(t, maxSum), everything(t, wantSum); got != want {
		t.Fatalf("Count(MaxInt64) != Compute")
	}

	// Non-negative bound 0 rejects any recorded file in both Count and Recount.
	zero := rules.Count(0)
	zl := zero.Lane()
	if err := zl.Add(seq[0].key, seq[0].size); err != nil {
		t.Fatal(err)
	}
	if _, err := zero.Summary(ctx, scopeOf(t, seq[:1], "runs/")); err == nil {
		t.Fatal("expected Count(0) to reject 1 recorded file")
	}
	if _, err := rules.Recount(ctx, func(add func(string, int64) error) error {
		return add(seq[0].key, seq[0].size)
	}, 0); err == nil {
		t.Fatal("expected Recount(0) to reject 1 recorded file")
	}

	// Negative bounds below UnknownCount fail in both Count and Recount.
	if _, err := rules.Recount(ctx, func(add func(string, int64) error) error { return nil }, -2); err == nil {
		t.Fatal("expected Recount(-2) to fail")
	}
	neg := rules.Count(-2)
	if _, err := neg.Summary(ctx, ScopeFigures{}); err == nil {
		t.Fatal("expected Count(-2).Summary to fail")
	}

	// Forgetting to feed ScopeTally when entries were recorded must fail loudly.
	missingScope := rules.Count(UnknownCount)
	missingLane := missingScope.Lane()
	if err := missingLane.Add(seq[0].key, seq[0].size); err != nil {
		t.Fatal(err)
	}
	if _, err := missingScope.Summary(ctx, ScopeFigures{}); err == nil {
		t.Fatal("expected Count.Summary with 0-file ScopeFigures after recording entries to fail")
	}
}

// Each name has one row, or none, in discovery and the same in a count,
// a count on lanes and a count by loaded rules, and its row's rule
// matches it (checkDiscoveryIsCount): ids beside years and numbers that
// the rule of ids would accept too, names of other widths, strays that
// two groups would fit, and codes a group leaves to the scan beside a
// word.
func TestOneOwnerPerName(t *testing.T) {
	ids := strings.Fields("x72k m49p q83z w25j h61t")
	fileIDs := strings.Fields("x7k2 m4p9 q8z3 w2j5 h6t1")
	var cases [][]string
	add := func(names ...string) { cases = append(cases, names) }

	// Ids with two files each, two years with one pinned file.
	var c []string
	for _, id := range append(slices.Clone(ids), "1234") {
		c = append(c, "d/"+id+"/part-001.dat", "d/"+id+"/part-002.dat")
	}
	add(append(c, "d/2024/part-001.dat", "d/2025/part-001.dat")...)

	// Years under one parent of a variable folder beside ids under all.
	c = nil
	for run := 1; run <= 5; run++ {
		for _, id := range append(slices.Clone(ids), "1234") {
			c = append(c, fmt.Sprintf("run-%02d/%s/part-001.dat", run, id))
		}
	}
	add(append(c, "run-01/2024/part-001.dat", "run-01/2025/part-001.dat")...)

	// The file form: years with one pinned number beside ids.
	c = nil
	for _, id := range append(slices.Clone(fileIDs), "1234") {
		c = append(c, id+"-01.dat", id+"-02.dat")
	}
	add(append(c, "2024-01.dat", "2025-01.dat")...)

	// Names of another width that a rule of ids of any width would take.
	c = nil
	for _, id := range ids {
		c = append(c, "d/"+id+"/a.dat")
	}
	add(append(slices.Clone(c), "d/run12/a.dat", "d/run34/a.dat")...)
	add(append(slices.Clone(c), "d/ax12bx34/a.dat", "d/ax56bx78/a.dat")...)
	c = nil
	for _, id := range fileIDs {
		c = append(c, id+".dat")
	}
	add(append(c, "fig12.dat", "fig34.dat")...)

	// Two groups that one stray would fit.
	c = nil
	for _, id := range fileIDs {
		c = append(c, "A_"+id+".dat")
	}
	for _, id := range strings.Fields("x72km m49pq q83zw w25jh h61tx") {
		c = append(c, id+"_b2c.dat")
	}
	add(append(c, "A_b2c.dat")...)

	// Codes of a key that the group of their width holds less than half
	// of, and a word.
	c = nil
	for _, name := range strings.Fields("x72k9p m49p8q q83z2w w25j7h h61t3x ua10m ua100m ua1000m logs") {
		c = append(c, "d/"+name+"/a.dat")
	}
	add(c...)

	for _, names := range cases {
		slices.Sort(names)
		checkDiscoveryIsCount(t, keysOf(names...))
	}
}

// usr_ ids, many of which the scan leaves literal, in a category of
// folder names, beside org_alpha: the family is one field, and owns its
// folders in a count too.
func TestIDFoldersBesideACategory(t *testing.T) {
	r := rand.New(rand.NewPCG(19, 20))
	var names []string
	for range 1000 {
		names = append(names, "usr_"+randomID(r, crockford, 10))
	}
	names = append(names, "org_alpha")
	in := idFolders(len(names), func(i int) string { return "d/" + names[i] }, "a.dat", "b.dat")
	s := checkedSummary(t, in)
	checkRows(t, s, "1000 d/usr_{name · >256 values}/a.dat", "1000 d/usr_{name · >256 values}/b.dat")
	if s.Outside.Measure.Count != 2 {
		t.Fatalf("%d files outside, want org_alpha's 2", s.Outside.Measure.Count)
	}
}

// Discovery and a count give each name one row in the pinned inventories,
// in randomly made folders of ids of several widths, words, years, hex
// names, numbers and strays, below a variable parent or not, and in
// randomly made repeated folders.
func TestOneOwnerPerNameEverywhere(t *testing.T) {
	for _, name := range []string{"1000G_2504_high_coverage", "data", "release", "bids", "cmip6"} {
		files, _ := pinnedFiles(t, name)
		var in []Example
		for _, f := range files {
			in = append(in, Example{Key: f.key, Size: f.size})
		}
		checkDiscoveryIsCount(t, in)
	}
	runs := 300
	if testing.Short() {
		runs = 30
	}
	check := func(name string, in []Example) *Rules {
		var rules *Rules
		t.Run(name, func(t *testing.T) {
			t.Cleanup(func() {
				if t.Failed() {
					t.Logf("the listing: %+v", in)
				}
			})
			rules = checkDiscoveryIsCount(t, in)
		})
		return rules
	}
	for seed := range uint64(runs) {
		check(fmt.Sprint(seed), randomFolder(rand.New(rand.NewPCG(seed, 21))))
	}
	// Some listings have repeated folders, some of whose answers leave
	// out rows of file names that hold names outside them, displaced or
	// past the rows a count keeps.
	folders, dropped, trimmed := 0, 0, 0
	for seed := range uint64(runs / 3) {
		var in []Example
		for _, f := range repeatedFolders(rand.New(rand.NewPCG(seed, 22)), crockford) {
			in = append(in, Example{Key: f.key, Size: f.size})
		}
		rules := check(fmt.Sprint("folders ", seed), in)
		if rules == nil || !slices.ContainsFunc(rules.models, func(m *model) bool { return m.folder != nil }) {
			continue
		}
		folders++
		if n := droppedRows(rules); n > 0 {
			dropped++
			if len(rules.models) == frozenRouteLimit {
				trimmed++
			}
		}
	}
	if folders == 0 || dropped == 0 || trimmed == 0 {
		t.Fatalf("%d listings have repeated folders, %d leave out rows of names outside them, %d at the rows a count keeps", folders, dropped, trimmed)
	}
}

// droppedRows is the rows of file names of the baseline that the answer
// with repeated folders leaves out though they hold names outside them.
func droppedRows(rules *Rules) int {
	inFolder := map[int32]bool{}
	for _, m := range rules.models {
		if m.folder != nil {
			for _, i := range m.items {
				inFolder[i] = true
			}
		}
	}
	n := 0
	for _, b := range rules.baseline {
		kept := slices.ContainsFunc(rules.models, func(m *model) bool { return m.folder == nil && slices.Equal(m.path, b.path) })
		if !kept && slices.ContainsFunc(b.items, func(i int32) bool { return !inFolder[i] }) {
			n++
		}
	}
	return n
}

// randomFolder makes a listing of one folder of mixed names, as folders
// holding a few kinds of file or as files.
func randomFolder(r *rand.Rand) []Example {
	alphabets := []string{crockford, "0123456789abcdef", "abcdefghijkmnpqrstuvwxyzABCDEFGHJKMNPQRSTUVWXYZ23456789"}
	var names []string
	for range 1 + r.IntN(3) {
		prefix := []string{"", "usr_", "run-", "A_"}[r.IntN(4)]
		width, alphabet := 3+r.IntN(9), alphabets[r.IntN(len(alphabets))]
		for range 3 + r.IntN(20) {
			names = append(names, prefix+randomID(r, alphabet, width))
		}
	}
	for range r.IntN(4) {
		names = append(names, []string{"logs", "tmp", "usr_admin", "org_alpha", "README", ".git"}[r.IntN(6)])
	}
	for range r.IntN(4) {
		names = append(names, fmt.Sprint(2018+r.IntN(8)))
	}
	for range r.IntN(4) {
		names = append(names, randomID(r, "0123456789abcdef", 8))
	}
	for range r.IntN(4) {
		names = append(names, fmt.Sprint(r.IntN(100000)))
	}
	for range r.IntN(3) {
		names = append(names, fmt.Sprintf("run%d", 10+r.IntN(90)))
	}
	kinds := []string{"a.dat", "b.dat", "part-001.csv", "part-002.csv", "notes.txt"}[:1+r.IntN(5)]
	parents := []string{"d/"}
	if r.IntN(3) == 0 {
		parents = []string{"run-01/", "run-02/", "run-03/"}
	}
	asFiles := r.IntN(3) == 0
	var keys []string
	for _, name := range names {
		parent := parents[r.IntN(len(parents))]
		if asFiles {
			keys = append(keys, parent+name+[]string{".dat", ".json"}[r.IntN(2)])
			continue
		}
		for _, k := range kinds {
			if r.IntN(4) > 0 {
				keys = append(keys, parent+name+"/"+k)
			}
		}
	}
	slices.Sort(keys)
	keys = slices.Compact(keys)
	return keysOf(keys...)
}

// Ids of two widths that each make a group are two rules, which a count
// keeps apart by width: their row holds both, one path an alternative.
func TestIDsOfTwoWidths(t *testing.T) {
	names := strings.Fields("h61t m49p q83z w25j x72k h61tx7 m49pq8 q83zw2 w25jx7 x72km4")
	in := idFolders(len(names), func(i int) string { return "d/" + names[i] }, photos()...)
	s := checkedSummary(t, in)
	checkRows(t, s, "90 d/{name · 10 values}/photo-{01..09}.jpg")
	// An id of a third width is in neither path.
	if s.Top[0].Rule.Matches("d/h61tx7q/photo-01.jpg", 100) {
		t.Fatal("the rule matches an id of seven characters")
	}
}

// Codes of a variable and a level, whose levels have several widths, are
// no ids: of each key of the scan, such as ua{n}m, the ids of one width
// hold less than half, and leave it to the scan.
func TestLevelCodesOfSeveralWidths(t *testing.T) {
	var names []string
	for _, v := range strings.Fields("ua va ta wa zg") {
		for _, level := range strings.Fields("10 50 100 500 1000 5000") {
			names = append(names, v+level+"m")
		}
	}
	in := idFolders(len(names), func(i int) string { return "mon/" + names[i] }, "a.nc", "b.nc")
	s := checkedSummary(t, in)
	if len(s.Top) != 10 || s.Outside.Measure.Count != 0 {
		t.Fatalf("rows %v and %d files outside, want each code and file its row", rowTitles(s), s.Outside.Measure.Count)
	}
}

// Discovery learns the same rules and rows from a listing every time,
// whatever order it visits a folder's groups in: each row is the tally of
// the names it owns. Years and ids of three widths are one row of four
// paths, and the ids of each width sort after the names of the paths
// before them.
func TestDiscoveryIsDeterministic(t *testing.T) {
	names := strings.Fields("2020 2021 2022 2023 2024 2025 a61t b49p c83z d25j e72k f61tx g49pq h83zw j25jx k72km m61tx7 n49pq8 q83zw2 w25jx7 x72km4")
	in := idFolders(len(names), func(i int) string { return "d/" + names[i] }, photos()...)
	first := learnedBytes(t, in)
	for range 40 {
		if got := learnedBytes(t, in); got != first {
			t.Fatalf("one listing learned two ways:\n%s\n%s", first, got)
		}
	}
}

// learnedBytes encodes what discovery learns from in, the rows and names
// of each rule included, and the summary that Compute gives.
func learnedBytes(t *testing.T, in []Example) string {
	t.Helper()
	rules := learnAll(t, in)
	type learned struct {
		Row   Row
		Items []int32
	}
	var rows []learned
	for _, m := range slices.Concat(rules.models, rules.baseline) {
		rows = append(rows, learned{m.row, m.items})
	}
	sum, err := Compute(context.Background(), fromRows(in))
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(struct {
		Rules   *Rules
		Rows    []learned
		Summary Summary
	}{rules, rows, sum})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// Codes such as GH12JK, of six characters, are a group of ids that joins
// three keys of the scan, of which it holds three names of five each. The
// rows of the other two names of each key claim the group's names first
// in a count, so the rule of ids owns none: it is refused, as a rule that
// owns too few ids is, and each key's names make its row.
func TestIDRuleThatOwnsNoNameIsRefused(t *testing.T) {
	var names []string
	for _, code := range strings.Fields("GH:JK MN:PQ XY:ZW") {
		before, after, _ := strings.Cut(code, ":")
		for _, n := range strings.Fields("12 34 56 1234 5678") {
			names = append(names, before+n+after)
		}
	}
	in := idFolders(len(names), func(i int) string { return "d/" + names[i] }, "a.dat")
	items := trainingOf(t, in)
	models, _ := discoverRefusing(items, map[string]bool{}, nil)
	for _, m := range models {
		m.row.Rule = m.predicate()
	}
	few, _, _ := claimSample(context.Background(), items, models)
	group := slices.IndexFunc(models, func(m *model) bool { return hasIDCapture(m.path[1].Shape) })
	if group < 0 {
		t.Fatal("no group of ids is taken")
	}
	if key := pathKey(models[group].path[:2]); len(models[group].items) != 0 || !few[key] {
		t.Fatalf("the rule of ids owns %d names, refused %v", len(models[group].items), few)
	}
	checkRows(t, checkedSummary(t, in),
		"5 d/GH{12,34,56,1234,5678}JK/a.dat",
		"5 d/MN{12,34,56,1234,5678}PQ/a.dat",
		"5 d/XY{12,34,56,1234,5678}ZW/a.dat")
}

// A group of ids that owns too few ids in a count of the sample is refused,
// and the names it took off their keys of the scan go back to their key's
// row. Here a key of four codes, RS12TU to RS1234TU, gives three to the
// group of six characters and makes no row of the fourth; the group then
// owns those three alone.
func TestRefusedGroupsOfTooFewIDsGiveTheirNamesBack(t *testing.T) {
	var names []string
	for _, code := range strings.Fields("GH:JK MN:PQ XY:ZW") {
		before, after, _ := strings.Cut(code, ":")
		for _, n := range strings.Fields("12 34 56 1234 5678") {
			names = append(names, before+n+after)
		}
	}
	names = append(names, "RS12TU", "RS34TU", "RS56TU", "RS1234TU")
	in := idFolders(len(names), func(i int) string { return "d/" + names[i] }, "a.dat")
	items := trainingOf(t, in)
	models, _, _, _ := discoverRules(context.Background(), items, map[string]bool{})
	var got []string
	for _, m := range models {
		got = append(got, fmt.Sprintf("%d %s", len(m.items), m.row.Template))
	}
	// The rows are what a count of the sample gives them, and every rule
	// of ids owns ids.
	few, _, _ := claimSample(context.Background(), items, models)
	for i, m := range models {
		if again := fmt.Sprintf("%d %s", len(m.items), m.row.Template); again != got[i] {
			t.Fatalf("a count of the sample makes %q %q", got[i], again)
		}
	}
	if len(few) > 0 {
		t.Fatalf("rules own too few ids: %v", few)
	}
	slices.Sort(got)
	if want := []string{"4 d/RS{1}TU/a.dat", "5 d/GH{1}JK/a.dat", "5 d/MN{1}PQ/a.dat", "5 d/XY{1}ZW/a.dat"}; !slices.Equal(got, want) {
		t.Fatalf("rows %v, want %v", got, want)
	}
}

// Codes of 9, 10 and 6 characters are three groups of ids, one row of
// three paths. In each count of the sample one group owns too few ids
// and is refused: of 9 characters, then of 10, then of 6. The last is
// refused after the last round of discovery, so its path leaves the row
// and the row goes. Three keys of four codes keep their rows; the codes
// of the groups refused whose keys make no row lie outside.
func TestGroupsOfIDsRefusedInTheLastRoundLeaveTheirRows(t *testing.T) {
	names := strings.Fields("SG63BM SG94069BM SG6549BM SG66346BM ZU994657QV ZU20QV ZU809395QV ZU47QV GD69673UC TS667160GB GL612651JF GL03294JF GL17566JF GL642553JF GT54ZT AX54YQ AX53YQ")
	s := checkedSummary(t, idFolders(len(names), func(i int) string { return "d/" + names[i] }, "a.dat"))
	checkRows(t, s,
		"4 d/GL{03294,17566,612651,642553}JF/a.dat",
		"4 d/SG{63,6549,66346,94069}BM/a.dat",
		"4 d/ZU{20,47,809395,994657}QV/a.dat")
	if s.Outside.Measure.Count != 5 {
		t.Fatalf("outside %+v", s.Outside.Measure)
	}
}

// A group of ids leaves to the scan the names of a key that it holds less
// than half of, and the scan's row of that key claims them first in a
// count too where it has no more free captures than the rule of ids: of
// two rules of as many free and pinned captures, the one with fewer
// captures of ids. So ua100m stays with ua10m and ua1000m beside ids of
// its width.
func TestScanKeepsAKeyTheIDsLeave(t *testing.T) {
	names := strings.Fields("x72k9p m49p8q q83z2w w25j7h h61t3x ua10m ua100m ua1000m")
	s := checkedSummary(t, idFolders(len(names), func(i int) string { return "d/" + names[i] }, "a.dat"))
	checkRows(t, s, "3 d/ua{10,100,1000}m/a.dat", "5 d/{name · 5 values}/a.dat")

	// A key whose rule has more free captures than the rule of ids, as
	// ua{1}m{2} has, claims after it: ua10m20, of the ids' width, goes to
	// the ids.
	names = strings.Fields("x72k9pq m49p8qw q83z2we w25j7hr h61t3xy ua10m20 ua100m200 ua1000m2000")
	s = checkedSummary(t, idFolders(len(names), func(i int) string { return "d/" + names[i] }, "a.dat"))
	checkRows(t, s, "2 d/ua{100,1000}m{200,2000}/a.dat", "6 d/{name · 6 values}/a.dat")
}

// repeatedFolders makes a listing of sibling folders below a parent that
// each hold several kinds of file, which discovery may sum up as repeated
// folders, beside a few files of their own. Names are drawn from
// alphabet, which may hold control characters; the member folders may
// spell a key and a value.
func repeatedFolders(r *rand.Rand, alphabet string) []file {
	name := func() string { return randomID(r, alphabet, 2+r.IntN(4)) }
	parent := ""
	for range r.IntN(3) {
		parent += name() + "/"
	}
	key := ""
	if r.IntN(3) == 0 {
		key = name() + "="
	}
	var kinds []string
	for range 5 + r.IntN(4) {
		switch r.IntN(3) {
		case 0:
			kinds = append(kinds, name()+".txt")
		case 1:
			kinds = append(kinds, name()+"/"+name()+".json")
		default:
			kinds = append(kinds, fmt.Sprintf("%s-%03d.log", name(), 1+r.IntN(20)))
		}
	}
	var files []file
	for range 2 + r.IntN(6) {
		member := parent + key + name() + "/"
		for _, k := range kinds {
			if r.IntN(4) > 0 {
				files = append(files, file{member + k, 100 + r.Int64N(1000)})
			}
		}
	}
	for range r.IntN(4) {
		files = append(files, file{parent + name() + ".dat", 100 + r.Int64N(1000)})
	}
	// Kinds of file outside the members too, whose rows a repeated folder
	// may displace, and many families of names, whose rows the rows of
	// repeated folders may leave out past the rows a count keeps.
	for range r.IntN(3) {
		other := parent + name() + "-" + fmt.Sprint(r.IntN(10)) + "/"
		for _, k := range kinds {
			if r.IntN(3) == 0 {
				files = append(files, file{other + k, 100 + r.Int64N(1000)})
			}
		}
	}
	if r.IntN(3) == 0 {
		for f := range frozenRouteLimit + r.IntN(10) {
			for n := range 2 + r.IntN(2) {
				files = append(files, file{fmt.Sprintf("z/%s_%02d.dat", word(f), n+1), 10 + r.Int64N(10)})
			}
		}
	}
	files = sortedFiles(files)
	return slices.CompactFunc(files, func(a, b file) bool { return a.key == b.key })
}

// A repeated folder of twenty kinds of file under five ids displaces the
// rows of the kinds, which held a code of the scan each too: ua10m20 and
// its kin beside ua100m200 and ua1000m2000. The names of the rows it
// displaces outside its folders go to the row that claims them next, in
// discovery as in a count.
func TestDisplacedNamesGoWhereACountPutsThem(t *testing.T) {
	var keys []string
	for i := range 20 {
		kind := string(rune('a'+i)) + ".dat"
		for _, id := range strings.Fields("x72k9pq m49p8qw q83z2we w25j7hr h61t3xy") {
			keys = append(keys, "d/"+id+"/"+kind)
		}
		n, m := 10+i, 20+i
		keys = append(keys, fmt.Sprintf("d/ua%dm%d/%s", n, m, kind), fmt.Sprintf("d/ua%d0m%d0/%s", n, m, kind), fmt.Sprintf("d/ua%d00m%d00/%s", n, m, kind))
	}
	slices.Sort(keys)
	in := keysOf(keys...)
	for i := range in {
		in[i].Size = 1
	}
	rules := checkDiscoveryIsCount(t, in)
	if !slices.ContainsFunc(rules.models, func(m *model) bool { return m.folder != nil }) || droppedRows(rules) == 0 {
		t.Fatal("no repeated folder displaces rows")
	}
	sum, err := rules.Recount(context.Background(), fromRows(in), int64(len(in)))
	if err != nil {
		t.Fatal(err)
	}
	// The rows of the codes, one for each kind of file, hold every code.
	var codes int64
	for _, row := range append(sum.Top, sum.Omitted...) {
		if strings.HasPrefix(row.Template, "d/ua") {
			codes += row.Measure.Count
		}
	}
	if codes != 60 {
		t.Fatalf("%d of the 60 codes are in their rows", codes)
	}
}

// Rows that a count of the sample leaves with no name are no rows: none
// left is no rows at all, so that rules whose rows of file names all
// go encode no baseline and compare equal to rules that had none.
func TestNoRowsAreNil(t *testing.T) {
	if got := owning([]*model{{}, {}}); got != nil {
		t.Fatalf("rows %v, want none", got)
	}
}

// Ids under run-2/ do not vouch for a rule of ids under run-1/, whose
// parent the walk pins apart: there the rule owns three codes of RS, too
// few, and is refused, so that the four codes of RS make their row.
func TestIDsOfAnotherPinnedParentDoNotCount(t *testing.T) {
	var keys []string
	for _, code := range strings.Fields("GH:JK MN:PQ XY:ZW") {
		before, after, _ := strings.Cut(code, ":")
		for _, n := range strings.Fields("12 34 56 1234 5678") {
			keys = append(keys, "run-1/"+before+n+after+"/a.dat")
		}
	}
	for _, n := range strings.Fields("12 34 56 1234") {
		keys = append(keys, "run-1/RS"+n+"TU/a.dat")
	}
	for _, id := range strings.Fields("x72k9p m49p8q q83z2w w25j7h h61t3x") {
		keys = append(keys, "run-2/"+id+"/a.dat")
	}
	slices.Sort(keys)
	s := checkedSummary(t, keysOf(keys...))
	titles := rowTitles(s)
	if !slices.Contains(titles, "4 run-1/RS{12,34,56,1234}TU/a.dat") || !slices.Contains(titles, "5 run-2/{name · 5 values}/a.dat") {
		t.Fatalf("rows %v, want the four codes of RS and the ids under run-2/", titles)
	}
}

// A row that loses the path of a group of too few ids keeps its other
// paths, the first of them its path with its pins, as a rule that loads.
func TestLeavingOutAPathKeepsTheOthers(t *testing.T) {
	ids := []rule{{Shape: mark + "d"}, {Shape: mark + "k", IDWidths: "4"}, {Shape: "a.dat"}}
	years := []rule{{Shape: mark + "d"}, {Shape: mark + "q"}, {Shape: "a.dat"}}
	m := &model{path: ids, pinned: 1, alternatives: []learnedPath{{rules: years, pinned: 3}}, guards: make([]Evidence, 2)}
	m.row.Rule = m.predicate()
	m.leaveOut(map[string]bool{pathKey(ids[:2]): true})
	if !slices.Equal(m.path, years) || m.pinned != 3 || m.alternatives != nil || !slices.Equal(m.row.Rule.Segments, years) || m.row.Rule.Alternatives != nil || !m.row.Rule.wellFormed() {
		t.Fatalf("path %v pinned %b, alternatives %v, rule %+v", m.path, m.pinned, m.alternatives, m.row.Rule)
	}
	if m.leaveOut(map[string]bool{pathKey(years[:2]): true}); m.path != nil || m.pinned != 0 {
		t.Fatalf("path %v pinned %b are left of none", m.path, m.pinned)
	}
}

// A row's paths may be pinned apart differently: ids below 1/ under
// 2024/ and 2025/, where 1/ beside 2/ is pinned, and below 1/ under a
// category of folders, where 1/ beside 10/ is a field that holds one
// value. The group of ids each path ends in is named with that path's
// pins, as the walk names it, so that refusing it refuses that group.
func TestGroupsOfIDsAreNamedByTheirOwnPath(t *testing.T) {
	var keys []string
	ids := strings.Fields("x72k9p m49p8q q83z2w w25j7h h61t3x")
	for _, year := range strings.Fields("2024 2025") {
		for _, n := range strings.Fields("1 2") {
			for _, id := range ids {
				keys = append(keys, year+"/"+n+"/"+id+"/f.dat")
			}
		}
	}
	for _, word := range strings.Fields("x7k2 m4p9 q8z3 w2j5 h6t1") {
		for _, id := range ids {
			keys = append(keys, word+"/1/"+id+"/f.dat")
		}
		keys = append(keys, word+"/10/g.dat")
	}
	slices.Sort(keys)
	items := trainingOf(t, keysOf(keys...))
	models, _ := discoverRefusing(items, map[string]bool{}, nil)
	at := slices.IndexFunc(models, func(m *model) bool { return len(m.alternatives) == 1 })
	if at < 0 {
		t.Fatal("no row of two paths")
	}
	m := models[at]
	m.row.Rule = m.predicate()
	if m.pinned == m.alternatives[0].pinned {
		t.Fatal("the paths are pinned alike")
	}
	for i := range 2 {
		path := m.pathAt(i).rules
		again, _ := discoverRefusing(items, map[string]bool{}, map[string]bool{m.groupKey(i, 2): true})
		// The paths below 2/ are rules of the same shapes, of another row.
		for _, o := range again {
			for _, p := range append([][]rule{o.path}, o.alternativeRules()...) {
				if slices.Equal(p, path) && o.row.Template == m.row.Template {
					t.Fatalf("path %d is found again though its group of ids is refused", i)
				}
			}
		}
	}
}

// Discovery's counts of the sample stop with the context: the rounds of
// discovery, a count, the counts that leave out groups of too few ids,
// learning, and a summary of a scan that holds nothing.
func TestCountsOfTheSampleStopWithTheirContext(t *testing.T) {
	var names []string
	for _, code := range strings.Fields("GH:JK MN:PQ XY:ZW") {
		before, after, _ := strings.Cut(code, ":")
		for _, n := range strings.Fields("12 34 56 1234 5678") {
			names = append(names, before+n+after)
		}
	}
	names = append(names, "RS12TU", "RS34TU", "RS56TU", "RS1234TU")
	in := idFolders(len(names), func(i int) string { return "d/" + names[i] }, "a.dat")
	items := trainingOf(t, in)
	models, _ := discoverRefusing(items, map[string]bool{}, nil)
	for _, m := range models {
		m.row.Rule = m.predicate()
	}
	few, _, err := claimSample(context.Background(), items, models)
	if err != nil || len(few) == 0 {
		t.Fatalf("no group of too few ids: %v", err)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, _, err := discoverRules(canceled, items, map[string]bool{}); !errors.Is(err, context.Canceled) {
		t.Errorf("discovery: %v", err)
	}
	if _, _, err := claimSample(canceled, items, models); !errors.Is(err, context.Canceled) {
		t.Errorf("a count of the sample: %v", err)
	}
	if _, err := settle(canceled, items, models, few); !errors.Is(err, context.Canceled) {
		t.Errorf("leaving out groups of too few ids: %v", err)
	}
	if _, err := Learn(canceled, samplerOf(t, in), ""); !errors.Is(err, context.Canceled) {
		t.Errorf("learning: %v", err)
	}
	if _, err := Compute(canceled, fromRows(nil)); !errors.Is(err, context.Canceled) {
		t.Errorf("a summary of no file: %v", err)
	}
}

// Ids that a repeated folder takes are weighed no more for the rule of
// ids beside it: the folder of twenty kinds of file under five ids takes
// those 100 files, and the rule of ids that held them and two extras,
// d/{id}/extra.dat, then owns two ids, too few, and leaves the answer
// with both extras outside.
func TestFoldersLeaveGroupsOfIDsTooFew(t *testing.T) {
	var keys []string
	for _, id := range strings.Fields("x72k9pq m49p8qw q83z2we w25j7hr h61t3xy") {
		for i := range 20 {
			keys = append(keys, "d/"+id+"/"+string(rune('a'+i))+".dat")
		}
	}
	keys = append(keys, "d/x72k9pq/extra.dat", "d/ua10m20/extra.dat")
	slices.Sort(keys)
	in := keysOf(keys...)
	for i := range in {
		in[i].Size = 1
	}
	rules := checkDiscoveryIsCount(t, in)
	if !slices.ContainsFunc(rules.models, func(m *model) bool { return m.folder != nil }) {
		t.Fatal("no repeated folder is admitted")
	}
	sum, err := rules.Recount(context.Background(), fromRows(in), int64(len(in)))
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range append(sum.Top, sum.Omitted...) {
		if strings.Contains(row.Template, "extra") {
			t.Fatalf("%d files in %s", row.Measure.Count, row.Display())
		}
	}
	if sum.Outside.Measure.Count != 2 {
		t.Fatalf("%d files outside, want the two extras", sum.Outside.Measure.Count)
	}
}

func TestDenseRangeAfterDistinctCap(t *testing.T) {
	const paths = 70000
	var lanes [2]fieldCounter
	for n := range paths {
		lanes[n%2].add(strconv.Itoa(n), true, paths, 1)
	}

	lanes[0].merge(lanes[1])
	stats := lanes[0].summary(Evidence{Type: "COUNTER", Complete: true, Min: "0", Max: "69999"})
	if stats.MoreThan != distinctCap || stats.Range != "complete" || stats.IntegerSpan != "70000" || len(stats.Top) != 0 {
		t.Fatalf("dense field after merging alternating lanes: %+v", stats)
	}
}

func TestWideIntegerRange(t *testing.T) {
	// The endpoints straddle a 64-bit boundary. Leading zeros are part of the name.
	prefix := strings.Repeat("0", 128)
	rows := []Example{
		{Key: "id-" + prefix + "18446744073709551615.bin", Size: 1},
		{Key: "id-" + prefix + "18446744073709551616.bin", Size: 1},
	}
	result, err := Compute(context.Background(), fromRows(rows))
	if err != nil || len(result.Top) != 1 {
		t.Fatalf("wide counters: %v, %d rows", err, len(result.Top))
	}
	field := result.Top[0].Fields[0]
	if field.Min != prefix+"18446744073709551615" || field.Statistics.Range != "complete" || !strings.Contains(result.Top[0].Display(), "{148 digits}") {
		t.Fatal(field, result.Top[0].Display())
	}
}

func TestCalendarDisplayChecksInteriorValues(t *testing.T) {
	rows := []Example{
		{Key: "log-20240228010000.dat", Size: 1},
		{Key: "log-20240229010000.dat", Size: 1},
		{Key: "log-20240301010000.dat", Size: 1},
	}
	for _, valid := range []bool{true, false} {
		if !valid {
			rows[1].Key = "log-20240230010000.dat"
		}
		result, err := Compute(context.Background(), fromRows(rows))
		if err != nil || len(result.Top) != 1 {
			t.Fatalf("expected one timestamp-shaped rule: %v", err)
		}
		want := "log-{14 digits}.dat"
		if valid {
			want = "log-{times 2024-02-28T01:00:00..2024-03-01T01:00:00 · 3 values}.dat"
		}
		if got := result.Top[0].Display(); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}

func TestDirectoryFieldCountsNames(t *testing.T) {
	var rows []Example
	for dir, count := range []int{2, 7, 3} {
		for n := range count {
			rows = append(rows, Example{Key: fmt.Sprintf("run-%02d/step-%04d.bin", dir, 10*n), Size: 1})
		}
	}
	result, err := Compute(context.Background(), fromRows(rows))
	if err != nil || len(result.Top) != 1 {
		t.Fatalf("expected one run/step rule: %v", err)
	}
	row := result.Top[0]
	want := []ValueFrequency{{"01", 7}, {"02", 3}, {"00", 2}}
	if !slices.Equal(row.Fields[0].Statistics.Top, want) || row.Display() != "run-{00,01,02}/step-{0000..0060 · 7 values}.bin" {
		t.Fatalf("directory counts %+v, table %s", row.Fields[0].Statistics, row.Display())
	}
}

func TestNamedVocabulary(t *testing.T) {
	for input, want := range map[string]string{
		"crawl=autumn": "crawl=autumn",
		"crawl=1..99":  "crawl={1 value}",
	} {
		r, err := Compute(context.Background(), fromRows([]Example{
			{Key: input + "/part-01.bin", Size: 3},
			{Key: input + "/part-02.bin", Size: 5},
		}))
		if err != nil || len(r.Top) != 1 || r.Top[0].Display() != want+"/part-{01,02}.bin" {
			t.Fatalf("%s: %v %+v", input, err, r.Top)
		}
	}
}

func TestCrawlProductDirectoriesStaySeparate(t *testing.T) {
	rows := []Row{
		{Template: "segments/warc/file.warc.gz", Measure: Measure{Count: 19}},
		{Template: "segments/wet/file.warc.wet.gz", Measure: Measure{Count: 20}},
		{Template: "segments/wet/file.warc.gz", Measure: Measure{Count: 2}},
	}
	groups := rowGroups(rows)
	if len(groups) != 3 || !slices.Equal(groups[0], []int{0}) || !slices.Equal(groups[1], []int{1}) || !slices.Equal(groups[2], []int{2}) {
		t.Fatal(groups)
	}
}

func TestRangeEvidenceIsBounded(t *testing.T) {
	// A count whose files are unknown proves no gap from how far apart two
	// values are: values 4,096 apart would each keep a chunk of their own.
	const paths = 2_000_000
	var c fieldCounter
	for i := range paths {
		c.add(strconv.Itoa(4096*i), true, math.MaxInt64, 1)
	}
	if len(c.chunks) > rangeChunks {
		t.Fatalf("%d values kept %d chunks", paths, len(c.chunks))
	}
	// The range holds more numbers than there are files: some are missing,
	// though how many is not known.
	stats := c.summary(Evidence{Type: "COUNTER", Complete: true, Min: "0", Max: strconv.Itoa(4096 * (paths - 1))})
	if stats.Range != "incomplete" || stats.Missing != nil {
		t.Fatalf("sparse field: %+v", stats)
	}
}

// A dense range past the bound is not checked; one within it is.
func TestDenseRangeIsCheckedToTheBound(t *testing.T) {
	for _, numbers := range []int{rangeChunks * 4096, rangeChunks*4096 + 1} {
		var c fieldCounter
		for n := range numbers {
			c.add(strconv.Itoa(n), true, math.MaxInt64, 1)
		}
		stats := c.summary(Evidence{Type: "COUNTER", Complete: true, Min: "0", Max: strconv.Itoa(numbers - 1)})
		want := "complete"
		if numbers > rangeChunks*4096 {
			want = "unchecked"
		}
		if stats.Range != want || (want == "complete") != (stats.Missing != nil && *stats.Missing == 0) {
			t.Errorf("%d numbers: %+v, want %s", numbers, stats, want)
		}
	}
}

// The numbers missing are counted exactly from the values while every one
// is kept, a number spelled two ways counting once, and from the chunks
// past that.
func TestMissingNumbersAreCountedExactly(t *testing.T) {
	count := func(values []string) *FieldStatistics {
		// Of files not known, so that no gap is proven from how far
		// apart two values are, which gives the chunks up.
		var c fieldCounter
		for _, v := range values {
			c.add(v, true, math.MaxInt64, 1)
		}
		return c.summary(Evidence{Type: "COUNTER", Complete: true, Min: values[0], Max: values[len(values)-1]})
	}
	if stats := count([]string{"1", "2", "3", "5", "8", "13"}); stats.Range != "incomplete" || stats.Missing == nil || *stats.Missing != 7 {
		t.Errorf("1..13: %+v, want 7 missing", stats)
	}
	// 01 and 1 are one number: 2 and 3 are missing, not one number.
	if stats := count([]string{"01", "1", "4"}); stats.Range != "incomplete" || stats.Missing == nil || *stats.Missing != 2 {
		t.Errorf("01, 1, 4: %+v, want 2 missing", stats)
	}

	var values []string
	for n := range 10_000 {
		if n != 17 && n != 500 && n != 9_000 {
			values = append(values, strconv.Itoa(n))
		}
	}
	if stats := count(values); stats.MoreThan == 0 || stats.Range != "incomplete" || stats.Missing == nil || *stats.Missing != 3 {
		t.Errorf("0..9999 but three: %+v, want 3 missing", stats)
	}
}

func TestFieldCounterMergeAdoptsAnchor(t *testing.T) {
	// Merging a populated counter into an empty receiver adopts the source
	// anchor so any post-merge add near those numbers does not trigger a false
	// gap overflow against anchor 0.
	const base = 20260101000000
	var lane fieldCounter
	for i := range 5 {
		lane.add(strconv.Itoa(base+i), true, 100, 1)
	}

	var merged fieldCounter
	merged.merge(lane)
	merged.add(strconv.Itoa(base+5), true, 100, 1)

	stats := merged.summary(Evidence{
		Type:     "COUNTER",
		Complete: true,
		Min:      strconv.Itoa(base),
		Max:      strconv.Itoa(base + 5),
	})
	if merged.unchecked || stats.Range != "complete" {
		t.Fatalf("merged counter unexpectedly unchecked=%v, stats=%+v", merged.unchecked, stats)
	}
}

func TestParseUint64ResidueMatchesBigInt(t *testing.T) {
	mod := new(big.Int).Lsh(big.NewInt(1), 64)
	cases := []string{
		"0",
		"000000",
		"42",
		"18446744073709551615",
		"18446744073709551616",
		"18446744073709551658",
		"36893488147419103231",
		strings.Repeat("9", 200),
		strings.Repeat("0", 128) + "18446744073709551616",
	}
	for _, s := range cases {
		got, ok := parseUint64Residue(s)
		if !ok {
			t.Fatalf("parseUint64Residue(%q) returned !ok", s)
		}
		bigVal, _ := new(big.Int).SetString(s, 10)
		want := new(big.Int).Mod(bigVal, mod).Uint64()
		if got != want {
			t.Fatalf("parseUint64Residue(%q) = %d, want %d", s, got, want)
		}
	}
	for _, bad := range []string{"", "-1", "+1", "12a", " 1"} {
		if _, ok := parseUint64Residue(bad); ok {
			t.Fatalf("parseUint64Residue(%q) = ok, want false", bad)
		}
	}
}

func FuzzParseUint64Residue(f *testing.F) {
	f.Add("0")
	f.Add("18446744073709551615")
	f.Add("18446744073709551616")
	f.Add(strings.Repeat("9", 64))
	f.Add("-1")

	mod := new(big.Int).Lsh(big.NewInt(1), 64)
	f.Fuzz(func(t *testing.T, s string) {
		got, ok := parseUint64Residue(s)
		wantOK := digits(s)
		if ok != wantOK {
			t.Fatalf("parseUint64Residue(%q) ok=%v, want %v", s, ok, wantOK)
		}
		if !ok {
			return
		}
		bigVal, parsed := new(big.Int).SetString(s, 10)
		if !parsed {
			t.Fatalf("big.Int failed to parse digit string %q", s)
		}
		want := new(big.Int).Mod(bigVal, mod).Uint64()
		if got != want {
			t.Fatalf("parseUint64Residue(%q) = %d, want %d", s, got, want)
		}
	})
}

func TestCalendarFieldDetails(t *testing.T) {
	// The wire counts integers. None of the 8,869 between December 31
	// and January 1 is a missing day.
	for _, field := range []Evidence{
		{Type: "DATE_COMPACT", Min: "20261231", Max: "20270101"},
		{Type: "COUNTER", Min: "20261231235959", Max: "20270101000000"},
	} {
		field.Complete = true
		field.Statistics = &FieldStatistics{Timestamp: field.Type == "COUNTER", Range: "incomplete", Distinct: 2, Missing: new(int64(8869))}
		detail, _ := fieldDetail(field, 2)
		if strings.Contains(detail, "missing") || !strings.Contains(detail, field.Min+".."+field.Max) {
			t.Errorf("calendar field: %s", detail)
		}
	}
}

func TestMixedFieldExtrema(t *testing.T) {
	for _, tc := range []struct {
		name, pattern, kind, first, last string
		values                           []string
	}{
		{"hex", "part-%s.bin", "HEX_ID", "0000000a", "99999999", []string{"99999999", "0000000a", "0000000b", "00000100"}},
		{"short and hex", "part-%s.bin", "HEX_ID", "0000000a", "99", []string{"99", "0000000a", "0000000b", "01"}},
		{"partition", "id=%s/file.bin", "VAR", "00098", "9999", []string{"01", "9999", "000ab", "00098"}},
		{"digits only", "id=%s/file.bin", "COUNTER", "01", "9999", []string{"01", "9999", "00098"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var rows []Example
			for _, value := range tc.values {
				rows = append(rows, Example{Key: fmt.Sprintf(tc.pattern, value), Size: 1})
			}
			result, err := Compute(t.Context(), fromRows(rows))
			if err != nil || len(result.Top) != 1 || len(result.Top[0].Fields) != 1 {
				t.Fatal(err, result.Top)
			}
			f := result.Top[0].Fields[0]
			if f.Type != tc.kind || f.Min != tc.first || f.Max != tc.last {
				t.Errorf("got %s %s..%s, want %s %s..%s", f.Type, f.Min, f.Max, tc.kind, tc.first, tc.last)
			}
		})
	}
}

// Lanes that see only numbers of one width keep no byte order of their
// own, and each passes the distinct cap before the merge. Merged with the
// lane of a hexadecimal value, the field still has its byte extremes.
func TestMixedFieldAfterDistinctCap(t *testing.T) {
	files := []file{{"part-0000000a.bin", 1}, {"part-99999999.bin", 1}}
	for n := range 8 * (distinctCap + 1) {
		files = append(files, file{fmt.Sprintf("part-%08d.bin", 100+n), 1})
	}
	files = sortedFiles(files)
	s := NewSampler(InferenceSampleK)
	feed(t, s, files)
	rules, err := Learn(t.Context(), s, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, lanes := range []int{1, 4} {
		for seed := range uint64(4) {
			result := countOnLanes(t, rules, files, lanes, seed)
			if len(result.Top) != 1 || len(result.Top[0].Fields) != 1 {
				t.Fatal(result.Top)
			}
			f := result.Top[0].Fields[0]
			if f.Min != "0000000a" || f.Max != "99999999" || f.Statistics.MoreThan != distinctCap {
				t.Errorf("%d lanes, seed %d: %s..%s, want 0000000a..99999999", lanes, seed, f.Min, f.Max)
			}
		}
	}
}

// A folder of ids, a fifth of them digits alone, below one-digit folders:
// the ids are a field of the id reading and the digit a oneDigit field.
// On any split into lanes, each past the distinct cap, the count gives
// what one lane gives, and the ids keep their byte extremes, which no
// ordering that puts digits first gives.
func TestIDAndOneDigitFieldsOnLanes(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	id := func(n int) string {
		if n%5 == 0 {
			return randomID(random, crockford[:10], 20)
		}
		return randomID(random, crockford, 20)
	}
	files := []file{{"set-0/000AB3K7Q9M2X5T8W1ZC/part-0.bin", 1}, {"set-1/99999999999999999999/part-0.bin", 1}}
	for n := range 8 * (distinctCap + 1) {
		files = append(files, file{fmt.Sprintf("set-%d/%s/part-%d.bin", n%4, id(n), n%7), 1})
	}
	files = sortedFiles(files)
	s := NewSampler(InferenceSampleK)
	feed(t, s, files)
	rules, err := Learn(t.Context(), s, "")
	if err != nil {
		t.Fatal(err)
	}
	one := countOnLanes(t, rules, files, 1, 0)
	if len(one.Top) != 1 || one.Top[0].Display() != "set-{0,1,2,3}/{name · >256 values}/part-{0..6}.bin" {
		t.Fatalf("rows %v", one.Top)
	}
	digit, ids := one.Top[0].Fields[0], one.Top[0].Fields[1]
	if digit.Type != "COUNTER" || digit.Min != "0" || digit.Max != "3" || ids.Type != "VAR" || ids.Min != "000AB3K7Q9M2X5T8W1ZC" || ids.Max < "Z" {
		t.Fatalf("fields %+v and %+v", digit, ids)
	}
	want := everything(t, one)
	for seed, lanes := range []int{2, 3, 4, 8} {
		if got := everything(t, countOnLanes(t, rules, files, lanes, uint64(seed))); got != want {
			t.Fatalf("on %d lanes:\n%s\n%s", lanes, got, want)
		}
	}
}

func TestScopeTally(t *testing.T) {
	inputs := []Example{
		{Key: "", Size: 5},
		{Key: "README.md", Size: 100},
		{Key: "unsized.dat", Size: UnknownLength},
		{Key: "/", Size: 0},
		{Key: "sole/", Size: 0},
		{Key: "nonzero/", Size: 42},
		{Key: "dup/", Size: 0},
		{Key: "dup/", Size: 0},
		{Key: "mixed/", Size: 0},
		{Key: "mixed/a.txt", Size: 20},
		{Key: "nested/sub/b.txt", Size: 30},
		{Key: "mixed/c.txt", Size: UnknownLength},
	}

	wantTotal := Measure{Count: 12, Size: 197, Unsized: 2}
	// Direct includes "", "README.md", "unsized.dat", plus sole-object folders
	// "/", "nonzero/", and "sole/" (but not "dup/" with Count=2 or "mixed/").
	wantDirect := Measure{Count: 6, Size: 147, Unsized: 1}
	wantChildren := []ScopeFolder{
		{Label: "/", Measure: Measure{Count: 1, Size: 0}, SoleObject: true},
		{Label: "dup/", Measure: Measure{Count: 2, Size: 0}, SoleObject: false},
		{Label: "mixed/", Measure: Measure{Count: 3, Size: 20, Unsized: 1}, SoleObject: false},
		{Label: "nested/", Measure: Measure{Count: 1, Size: 30}, SoleObject: false},
		{Label: "nonzero/", Measure: Measure{Count: 1, Size: 42}, SoleObject: true},
		{Label: "sole/", Measure: Measure{Count: 1, Size: 0}, SoleObject: true},
	}

	reversed := slices.Clone(inputs)
	slices.Reverse(reversed)

	for name, seq := range map[string][]Example{"forward": inputs, "reversed": reversed} {
		t.Run(name, func(t *testing.T) {
			var tally ScopeTally
			for _, x := range seq {
				if err := tally.Add(x.Key, x.Size); err != nil {
					t.Fatalf("Add(%q, %d): %v", x.Key, x.Size, err)
				}
			}

			if err := tally.Add("bad.bin", -2); err == nil {
				t.Fatal("expected error for size < UnknownLength")
			}
			if err := tally.Add("huge.bin", math.MaxInt64); !errors.Is(err, ErrSizeOverflow) {
				t.Fatalf("expected ErrSizeOverflow, got %v", err)
			}

			got := tally.Figures()
			if got.Total != wantTotal {
				t.Fatalf("Total = %+v, want %+v", got.Total, wantTotal)
			}
			if got.Direct != wantDirect {
				t.Fatalf("Direct = %+v, want %+v", got.Direct, wantDirect)
			}
			// Children are already sorted by Label deterministically.
			if !slices.Equal(got.Children, wantChildren) {
				t.Fatalf("Children = %+v, want %+v", got.Children, wantChildren)
			}
		})
	}
}

func TestScopeTallyMerge(t *testing.T) {
	inputs := []Example{
		{Key: "", Size: 5},
		{Key: "README.md", Size: 100},
		{Key: "unsized.dat", Size: UnknownLength},
		{Key: "/", Size: 0},
		{Key: "sole/", Size: 0},
		{Key: "nonzero/", Size: 42},
		{Key: "dup/", Size: 0},
		{Key: "dup/", Size: 0},
		{Key: "mixed/", Size: 0},
		{Key: "mixed/a.txt", Size: 20},
		{Key: "nested/sub/b.txt", Size: 30},
		{Key: "mixed/c.txt", Size: UnknownLength},
	}

	var single ScopeTally
	for _, x := range inputs {
		if err := single.Add(x.Key, x.Size); err != nil {
			t.Fatal(err)
		}
	}
	want := single.Figures()

	// Split across three workers so "dup/" and "mixed/" cross worker boundaries
	// (testing sole-object -> non-sole transition across Merge).
	var w0, w1, w2 ScopeTally
	for i, x := range inputs {
		dst := []*ScopeTally{&w0, &w1, &w2}[i%3]
		if err := dst.Add(x.Key, x.Size); err != nil {
			t.Fatal(err)
		}
	}
	if err := w0.Merge(nil); err != nil {
		t.Fatalf("Merge(nil): %v", err)
	}
	if err := w0.Merge(&w0); err == nil {
		t.Fatal("expected error merging tally into itself")
	}
	if err := w0.Merge(&w1); err != nil {
		t.Fatalf("Merge(w1): %v", err)
	}
	if err := w0.Merge(&w2); err != nil {
		t.Fatalf("Merge(w2): %v", err)
	}
	got := w0.Figures()
	if got.Total != want.Total || got.Direct != want.Direct || !slices.Equal(got.Children, want.Children) {
		t.Fatalf("merged = %+v, want %+v", got, want)
	}

	// Merging into a zero-value ScopeTally copies children cleanly without aliasing.
	var empty ScopeTally
	if err := empty.Merge(&w0); err != nil {
		t.Fatalf("empty.Merge: %v", err)
	}
	if err := w0.Add("extra/file.txt", 9); err != nil {
		t.Fatal(err)
	}
	gotEmpty := empty.Figures()
	if gotEmpty.Total != want.Total || !slices.Equal(gotEmpty.Children, want.Children) {
		t.Fatalf("empty tally aliased source after merge: %+v", gotEmpty)
	}

	// Overflow leaves receiver untouched.
	var big ScopeTally
	if err := big.Add("a/huge.bin", math.MaxInt64-10); err != nil {
		t.Fatal(err)
	}
	if err := empty.Merge(&big); !errors.Is(err, ErrSizeOverflow) {
		t.Fatalf("expected ErrSizeOverflow, got %v", err)
	}
	afterOverflow := empty.Figures()
	if afterOverflow.Total != want.Total || afterOverflow.Direct != want.Direct || !slices.Equal(afterOverflow.Children, want.Children) {
		t.Fatalf("tally mutated on overflow: %+v, want %+v", afterOverflow, want)
	}
}

// awkwardScope is a folder below the root whose files are judged
// differently as whole keys and relative to it: its own key with bytes, a
// marker, files directly in it, keys too long or too deep as whole keys
// but not below it, a literal, and largest files of one size, one of them
// with a name too long to show.
func awkwardScope() (string, []file) {
	scope := strings.Repeat("deep/", 10) + strings.Repeat("q", 400) + "/"
	files := []file{
		{scope, 10},
		{scope + "README.md", 7},
		{scope + "notes.txt", 3},
		{scope + "a{b}.txt", 5},
		{scope + "runs/", 0},
		{scope + strings.Repeat("r", 1100) + ".bin", 900},
		{scope + strings.Repeat("s/", 25) + "x.bin", 2},
	}
	for i := range 4 {
		files = append(files, file{fmt.Sprintf("%sbig/%c.bin", scope, 'a'+i), 900})
	}
	for i := range 40 {
		files = append(files, file{fmt.Sprintf("%sruns/run-%02d/part-%d.csv", scope, i, i%3), int64(100 + i)})
	}
	files = append(files, file{"elsewhere/x.bin", 1})
	slices.SortFunc(files, func(a, b file) int { return strings.Compare(a.key, b.key) })
	return scope, files
}

// A scope below the root that its Sampler holds whole summarizes as
// Compute does, whichever of its keys are eligible only relative to it.
func TestExactScopeBelowRoot(t *testing.T) {
	scope, files := awkwardScope()
	s := NewSampler(InferenceSampleK)
	for _, f := range files {
		if strings.HasPrefix(f.key, scope) {
			if err := s.Add(f.key, f.size); err != nil {
				t.Fatal(err)
			}
		}
	}
	rules, err := Learn(context.Background(), s, scope)
	if err != nil {
		t.Fatal(err)
	}
	got, err := rules.Summarize(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	want, err := Compute(context.Background(), scopeScan(files, scope))
	if err != nil {
		t.Fatal(err)
	}
	if got.Inference.Estimate != nil || encode(t, got) != encode(t, want) {
		t.Fatalf("differs from Compute:\n%s\n%s", encode(t, got), encode(t, want))
	}
}

// Learn takes only a folder or the root, and Summarize only the Sampler
// the rules were learned from, unchanged since.
func TestRulesBelongToTheirSample(t *testing.T) {
	ctx := context.Background()
	s := NewSampler(64)
	other := NewSampler(64)
	for i := range 10 {
		if err := s.Add(fmt.Sprintf("a/%d.bin", i), 10); err != nil {
			t.Fatal(err)
		}
		if err := other.Add(fmt.Sprintf("b/%d.bin", i), 10); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Learn(ctx, s, "a"); err == nil {
		t.Fatal("a scope that is no folder was taken")
	}
	if _, err := Learn(ctx, s, "b/"); err == nil {
		t.Fatal("a sample outside the scope was taken")
	}
	rules, err := Learn(ctx, s, "a/")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rules.Summarize(ctx, other); err == nil {
		t.Fatal("another sample of the same size was taken")
	}
	if err := s.Add("a/10.bin", 10); err != nil {
		t.Fatal(err)
	}
	if _, err := rules.Summarize(ctx, s); err == nil {
		t.Fatal("a sample changed since learning was taken")
	}
}

func TestMemberTextCannotForgeMeasure(t *testing.T) {
	var in []Example
	for n := 10; n < 13; n++ {
		for _, ext := range []string{".txt", ".bam 777 files · 9 PB | forged"} {
			in = append(in, Example{Key: fmt.Sprintf("part-%02d%s", n, ext), Size: 1})
		}
	}
	s, err := Compute(context.Background(), fromRows(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Top) != 2 || len(rowGroups(s.Top)) != 2 {
		t.Fatalf("literal member text enters the table's measure list: %+v", s.Top)
	}
}

func TestCategoryCountsOnlyAdmissibleSiblings(t *testing.T) {
	for _, tc := range []struct {
		name string
		dirs []string
		want int64
	}{
		{"descriptor folder", []string{"node", "src", "README"}, 0},
		{"hex shards", []string{"node", "src", "aa", "ab", "ac", "ad"}, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var in []Example
			for _, dir := range tc.dirs {
				for _, file := range []string{"main.go", "types.go"} {
					in = append(in, Example{Key: dir + "/" + file, Size: 1})
				}
			}
			s, err := Compute(context.Background(), fromRows(in))
			if err != nil {
				t.Fatal(err)
			}
			if s.Matched.Count != tc.want {
				t.Fatalf("category threshold counted excluded siblings: matched %d, want %d", s.Matched.Count, tc.want)
			}
		})
	}
}

// FuzzFoldedInventory compares a wire round trip with an independent replay of
// each generated inventory, then changes the reader's order and partitioning.
func FuzzFoldedInventory(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11})
	f.Add([]byte("mixed categories shards suffixes and missing combinations"))
	f.Fuzz(func(t *testing.T, seed []byte) {
		var rows []Example

		dirs := []string{"node", "src", "docs", "README", "aa", "01", "x=autumn", "x=winter", "warc", "wet", "wat", "wrong"}
		exts := []string{".bam", ".bam.bai", ".bam.bas", ".mp4", ".mp4.srt", ".tar.gz", ".tar.gz.md5", ".parquet", ".parquet.sha256", ".warc.gz", ".warc.wet.gz", ".warc.wat.gz", ".csv", ".txt | misleading"}
		for i, b := range seed[:min(len(seed), 100)] {
			for j := range 3 {
				dir := dirs[int(b)%len(dirs)]
				if b&32 != 0 {
					dir = dirs[(int(b)/8+i)%len(dirs)] + "/" + dir
				}
				ext := exts[(int(b)/len(dirs)+j)%len(exts)]
				key := fmt.Sprintf("%s/item-%02d-%02d%s", dir, i%7+10, int(b)%4+10, ext)
				x := Example{Key: key, Size: int64(i + int(b) + j)}
				rows = append(rows, x)
			}
		}

		s, err := Compute(context.Background(), fromRows(rows))
		if err != nil {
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
		for _, row := range wire.Top {
			if row.Rule == nil || len(row.Rule.Segments) == 0 && row.Rule.Folder == nil {
				t.Fatal("member has no serialized predicate")
			}
			if row.Group < 1 || row.Group > TemplateMaxRows {
				t.Fatalf("row.Group = %d outside [1, %d]", row.Group, TemplateMaxRows)
			}
		}
		for _, groups := range [][][]int{shownGroups(wire.Top), rowGroups(wire.Top)} {
			for _, group := range groups {
				if len(group) < 2 {
					continue
				}
				members := make([]Row, len(group))
				for i, member := range group {
					members[i] = wire.Top[member]
				}
				header, memberLabels := groupFolded(members)
				if header == "" {
					t.Fatalf("groupFolded returned empty header for %+v", members)
				}
				labels := map[string]bool{}
				for i, row := range members {
					label := memberLabels[i]
					if labels[label] {
						t.Fatalf("two members labeled %q under %q", label, header)
					}
					labels[label] = true
					if strings.Replace(header, "{suffix}", label, 1) != row.Display() {
						t.Fatalf("'%s' in '%s' misstates member '%s'", label, header, row.Display())
					}
				}
			}
		}
		checkEveryRecord(t, rows, wire)
		for order := range 3 {
			checkPermutation(t, rows, len(seed)+order, data)
		}
	})
}

type measuredScan func(func(int, string, Measure) error) error

func measuresEqual(a, b Measure) bool {
	return !a.bad && !b.bad && a.Count == b.Count && a.Size == b.Size && a.Unsized == b.Unsized && a.Length == b.Length && a.Unlengthed == b.Unlengthed
}

// Recheck each eligible record against every published predicate, including
// singletons and class guards. A record belongs to the first path in claim
// order that matches it, of a shown row or of a hidden rule, which leaves it
// outside. This extra read is diagnostic, outside timing.
func (s Summary) audit(scan measuredScan) error {
	predicates := make([]*Predicate, 0, len(s.Top)+len(s.hidden))
	for _, row := range s.Top {
		predicates = append(predicates, row.Rule)
	}
	predicates = append(predicates, s.hidden...)
	claims := claimOrder(predicates)
	return s.checkAudit(scan, func(k string) (int, error) {
		ps := splitPath(k)
		raw := strings.Split(k, "/")
		for _, c := range claims {
			if predicates[c.index].matchPath(c.path, ps, raw) {
				if c.index >= len(s.Top) {
					return -1, nil
				}
				return c.index, nil
			}
		}
		return -1, nil
	})
}

func (s Summary) checkAudit(scan measuredScan, match func(string) (int, error)) error {
	totals := make([]Measure, len(s.Top))
	var loose, total Measure
	branches := map[string]*BranchHint{}
	for _, hint := range s.UncoveredBranches {
		branches[hint.Name] = new(BranchHint)
	}
	standalone := s.StandaloneFamily()
	var mu sync.Mutex
	err := scan(func(_ int, k string, m Measure) error {
		found := -1
		size := m.Size
		if m.Partial() {
			size = -1
		}
		if _, ok := eligible(k, size); ok {
			var err error
			found, err = match(k)
			if err != nil {
				return err
			}
		}
		mu.Lock()
		defer mu.Unlock()
		addM(&total, m)
		if len(branches) > 0 {
			if child, _, ok := strings.Cut(k, "/"); ok {
				if b := branches[child]; b != nil {
					addM(&b.Total, m)
					if found >= 0 && (!s.Abstain || found == standalone) {
						addM(&b.Covered, m)
					}
				}
			}
		}
		if found < 0 {
			addM(&loose, m)
		} else {
			addM(&totals[found], m)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, hint := range s.UncoveredBranches {
		b := branches[hint.Name]
		if b.Total.Size-b.Covered.Size != hint.UnexplainedBytes || !measuresEqual(b.Total, hint.Total) || !measuresEqual(b.Covered, hint.Covered) || hint.ByteShare != float64(b.Covered.Size)/float64(b.Total.Size) {
			return fmt.Errorf("audit child coverage differs for %q", hint.Name)
		}
	}
	if !measuresEqual(total, s.Total) {
		return fmt.Errorf("audit source totals differ")
	}
	for i, m := range totals {
		if !measuresEqual(s.Top[i].Measure, m) {
			return fmt.Errorf("audit %q reported %d/%d, rematched %d/%d", s.Top[i].Template, s.Top[i].Measure.Count, s.Top[i].Measure.Size, m.Count, m.Size)
		}
	}
	if !measuresEqual(loose, s.Outside.Measure) {
		return fmt.Errorf("audit loose reported %d/%d, rematched %d/%d", s.Outside.Measure.Count, s.Outside.Measure.Size, loose.Count, loose.Size)
	}
	return nil
}

// AuditBucket replays a bucket listing and checks every published predicate and the complement.
func (s Summary) AuditBucket(scan Scan) error {
	return s.audit(func(y func(int, string, Measure) error) error {
		return scan(func(k string, n int64) error { return y(0, k, Measure{Count: 1, Size: n}) })
	})
}

// Where no layout sums a folder of more than 32 folders up, the folders
// view lists those of 5% of the bytes or more, then the other folders
// together and the files directly in the folder, so that the table adds
// up to the scope, then the folder limit.
func TestCappedFolderFallbackAddsUp(t *testing.T) {
	random := rand.New(rand.NewPCG(3, 9))
	words := []string{"alpha", "bravo", "cedar", "delta", "ember", "fjord", "gamma", "harbor", "ivory", "juniper", "kelp", "lumen", "maple", "nectar", "onyx", "prism", "quartz", "raven", "sable", "tundra"}
	exts := []string{".go", ".md", ".json", ".txt", ".bin", ".tsx", ".yaml", ".css", ".png", ".lock"}
	var keys []Example
	for f := range 40 {
		folder := fmt.Sprintf("%s-%s%d", words[random.IntN(len(words))], words[random.IntN(len(words))], f)
		n := 3 + random.IntN(5)
		size := int64(1000)
		if f < 3 {
			n, size = 20, 200_000
		}
		for i := range n {
			name := words[random.IntN(len(words))] + strings.Repeat("_", random.IntN(3)) + words[random.IntN(len(words))] + exts[random.IntN(len(exts))]
			keys = append(keys, Example{Key: fmt.Sprintf("%s/%s/%d%s", folder, words[random.IntN(len(words))], i, name), Size: size + int64(random.IntN(500))})
		}
	}
	keys = append(keys, Example{Key: "top.txt", Size: 77})
	s, lines := writeReport(t, keys, TableOptions{FolderSizes: "varve du archive:runs"})
	if !s.Abstain || !s.FoldersCapped {
		t.Fatalf("abstain %t, capped %t; want a capped folder no pattern sums up", s.Abstain, s.FoldersCapped)
	}
	got := strings.Join(lines, "\n")
	want := strings.Join([]string{
		"      FILES        SIZE  FOLDER (each holds 5% of the bytes or more)",
		"         20     3.8 MiB  tundra-lumen1/",
		"         20     3.8 MiB  alpha-lumen0/",
		"         20     3.8 MiB  maple-gamma2/",
		"  + other folders · 178 files · 218.5 KiB",
		"  1 file directly in this folder · 77 B",
		"  More than 32 folders here. To list them by size: varve du archive:runs",
	}, "\n")
	if !strings.Contains(got, want) {
		t.Errorf("report:\n%s\nwant the lines:\n%s", got, want)
	}

	// With every folder of the answer, the head says how many it names.
	_, lines = writeReport(t, keys, TableOptions{All: true, FolderSizes: "varve du archive:runs"})
	if got, want := strings.Join(lines, "\n"), "      FILES        SIZE  FOLDER (32 of more than 32)"; !strings.Contains(got, want) {
		t.Errorf("report with every folder:\n%s\nwant the head:\n%s", got, want)
	}
}

// TestReportTellsAnEndSpace checks that a space beginning or ending a
// component of a template, an example path, or a folder name prints as
// \u{20}, while the command to summarize that folder keeps the name as it is.
func TestReportTellsAnEndSpace(t *testing.T) {
	var keys []Example
	for n := 1; n <= 6; n++ {
		keys = append(keys, Example{Key: fmt.Sprintf("runs /run-%03d.bin", n), Size: 100})
	}
	_, lines := writeReport(t, keys, TableOptions{})
	report := strings.Join(lines, "\n")

	if !strings.Contains(report, `  runs\u{20}/run-{`) {
		t.Errorf("the template does not print runs\\u{20}/:\n%s", report)
	}
	if !slices.ContainsFunc(lines, func(line string) bool { return strings.HasSuffix(line, "  e.g. runs\\u{20}/run-001.bin") }) {
		t.Errorf("the example does not print runs\\u{20}/run-001.bin:\n%s", report)
	}
	if strings.Contains(report, "runs /") {
		t.Errorf("a component-end space prints as it is:\n%s", report)
	}

	s := Summary{
		Abstain:       true,
		FoldersCapped: true,
		Total:         Measure{Count: 100, Size: 1000},
		Matched:       Measure{Count: 60, Size: 900},
		Outside:       OutsideSummary{Measure: Measure{Count: 40, Size: 100}},
		Inference:     Inference{SampleSize: new(int64(100))},
		Top:           []Row{{Template: "a/part.bin", Measure: Measure{Count: 10, Size: 600}}},
		UncoveredBranches: []BranchHint{
			{Name: "atlas ", Total: Measure{Count: 50, Size: 800}, UnexplainedBytes: 500, Covered: Measure{Count: 20, Size: 300}},
		},
	}
	options := TableOptions{FolderCommand: func(name string) string { return "pathshape 'plain/" + name + "/'" }}
	var out strings.Builder
	if err := WriteTable(&out, s, "plain:", "fixture", options); err != nil {
		t.Fatal(err)
	}

	hint := "         50       800 B  atlas\\u{20}/\n"
	command := "\n  Next: pathshape 'plain/atlas /'\n"
	if !strings.Contains(out.String(), hint) || !strings.Contains(out.String(), command) {
		t.Errorf("want the folder as %q and the command as %q:\n%s", hint, command, out.String())
	}
}

// TestImmediateFolderTellsAnEndSpace checks that a folder name ending in a
// space prints as \u{20}, matching the sample path under it.
func TestImmediateFolderTellsAnEndSpace(t *testing.T) {
	s := Summary{
		Abstain:   true,
		Total:     Measure{Count: 100, Size: 1000},
		Matched:   Measure{Count: 60, Size: 900},
		Outside:   OutsideSummary{Measure: Measure{Count: 40, Size: 100}},
		Inference: Inference{SampleSize: new(int64(100))},
		Folders:   []NamedMeasure{{Name: "docs ", Measure: Measure{Count: 50, Size: 800}}},
	}
	var out strings.Builder
	if err := WriteTable(&out, s, "plain:", "fixture", TableOptions{}); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(out.String(), `  docs\u{20}/`+"\n") {
		t.Errorf("the immediate folder does not print docs\\u{20}/:\n%s", out.String())
	}
}

// TestCappedFolderKeepsItsLayout checks that a folder listed among more
// than the answer names keeps its mark, and that Next names it when the
// larger folder above it holds one file.
func TestCappedFolderKeepsItsLayout(t *testing.T) {
	s := Summary{
		Abstain:       true,
		FoldersCapped: true,
		Total:         Measure{Count: 100, Size: 1000},
		Matched:       Measure{Count: 60, Size: 300},
		Outside:       OutsideSummary{Measure: Measure{Count: 40, Size: 700}},
		Inference:     Inference{SampleSize: new(int64(100))},
		Top:           []Row{{Template: "aaa/part-{1}.bin", Measure: Measure{Count: 60, Size: 300}}},
		UncoveredBranches: []BranchHint{
			{Name: "aab", Total: Measure{Count: 1, Size: 500}, UnexplainedBytes: 500},
			{Name: "aaa", Total: Measure{Count: 60, Size: 300}, UnexplainedBytes: 300},
		},
		FolderLayouts: map[string]bool{"aaa": true},
	}
	options := TableOptions{FolderCommand: func(name string) string { return "pathshape plain/" + name + "/" }}
	var out strings.Builder
	if err := WriteTable(&out, s, "plain:", "fixture", options); err != nil {
		t.Fatal(err)
	}

	for _, line := range []string{"         60       300 B  aaa/  · has a pattern\n", "\n  Next: pathshape plain/aaa/\n"} {
		if !strings.Contains(out.String(), line) {
			t.Errorf("missing %q:\n%s", line, out.String())
		}
	}
}

func TestZeroByteFolderMarkersDoNotTriggerAbstention(t *testing.T) {
	scanOf := func(xs []Example) Scan {
		return func(yield func(string, int64) error) error {
			for _, x := range xs {
				if err := yield(x.Key, x.Size); err != nil {
					return err
				}
			}
			return nil
		}
	}
	var in []Example
	for i := range 100 {
		in = append(in, Example{Key: fmt.Sprintf("data/part-%03d.parquet", i), Size: 1024})
	}
	for i := range 250 {
		in = append(in, Example{Key: fmt.Sprintf("dir-%03d/", i), Size: 0})
	}

	s, err := Compute(t.Context(), scanOf(in))
	if err != nil {
		t.Fatal(err)
	}
	if s.Abstain {
		t.Fatalf("abstained despite 100/100 non-marker files matching: %+v", s)
	}
	if s.Total.Count != 350 || s.Matched.Count != 100 || s.Outside.Measure.Count != 250 || s.Outside.Unnamed != 250 || s.Outside.FolderMarkers != 250 {
		t.Fatalf("accounting mismatch: total=%+v matched=%+v outside=%+v", s.Total, s.Matched, s.Outside)
	}
	if s.Total.Size != 102400 || s.Matched.Size != 102400 || s.Outside.Measure.Size != 0 {
		t.Fatalf("byte accounting mismatch: total=%+v matched=%+v outside=%+v", s.Total, s.Matched, s.Outside)
	}

	var table strings.Builder
	if err := WriteTable(&table, s, "bucket", "", TableOptions{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(table.String(), "data/part-{000..099}.parquet") || strings.Contains(table.String(), "No pattern sums") {
		t.Fatalf("expected pattern table without abstention, got:\n%s", table.String())
	}

	var explain strings.Builder
	if err := WriteExplain(&explain, s, "bucket"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(explain.String(), "excluding 250 zero-byte folder markers") {
		t.Fatalf("expected folder marker note in explain, got:\n%s", explain.String())
	}

	// Parallel CountLane + ScopeTally must produce the exact same FolderMarkers and Abstain.
	smp := NewSampler(InferenceSampleK)
	for _, x := range in {
		if err := smp.Add(x.Key, x.Size); err != nil {
			t.Fatal(err)
		}
	}
	rules, err := Learn(t.Context(), smp, "")
	if err != nil {
		t.Fatal(err)
	}
	cnt := rules.Count(int64(len(in)))
	laneA, laneB := cnt.Lane(), cnt.Lane()
	var tallyA, tallyB ScopeTally
	for i, x := range in {
		if i%2 == 0 {
			if err := laneA.Add(x.Key, x.Size); err != nil {
				t.Fatal(err)
			}
			if err := tallyA.Add(x.Key, x.Size); err != nil {
				t.Fatal(err)
			}
		} else {
			if err := laneB.Add(x.Key, x.Size); err != nil {
				t.Fatal(err)
			}
			if err := tallyB.Add(x.Key, x.Size); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := cnt.Fold(laneA); err != nil {
		t.Fatal(err)
	}
	if err := cnt.Fold(laneB); err != nil {
		t.Fatal(err)
	}
	if err := tallyA.Merge(&tallyB); err != nil {
		t.Fatal(err)
	}
	par, err := cnt.Summary(t.Context(), tallyA.Figures())
	if err != nil {
		t.Fatal(err)
	}
	if par.Abstain != s.Abstain || par.Outside.FolderMarkers != 250 || par.Total != s.Total || par.Matched != s.Matched {
		t.Fatalf("parallel summary diverged: par=%+v single=%+v", par, s)
	}

	// Differential oracle cross-check.
	verifyOracle(t, in)

	// A bucket containing only zero-byte folder markers must still abstain.
	onlyMarkers := make([]Example, 50)
	for i := range onlyMarkers {
		onlyMarkers[i] = Example{Key: fmt.Sprintf("empty-%02d/", i), Size: 0}
	}
	sm, err := Compute(t.Context(), scanOf(onlyMarkers))
	if err != nil {
		t.Fatal(err)
	}
	if !sm.Abstain || sm.Total.Count != 50 || sm.Outside.FolderMarkers != 50 {
		t.Fatalf("markers-only bucket should abstain: abstain=%v total=%+v outside=%+v", sm.Abstain, sm.Total, sm.Outside)
	}

	// Non-zero-byte trailing-slash objects are NOT zero-byte folder markers.
	var nonZero []Example
	for i := range 10 {
		nonZero = append(nonZero, Example{Key: fmt.Sprintf("data/part-%02d.parquet", i), Size: 100})
	}
	for i := range 20 {
		nonZero = append(nonZero, Example{Key: fmt.Sprintf("weird-%02d/", i), Size: 50})
	}
	snz, err := Compute(t.Context(), scanOf(nonZero))
	if err != nil {
		t.Fatal(err)
	}
	if !snz.Abstain || snz.Outside.FolderMarkers != 0 {
		t.Fatalf("non-zero trailing-slash keys must stay in abstention denominator: abstain=%v markers=%d", snz.Abstain, snz.Outside.FolderMarkers)
	}
}
