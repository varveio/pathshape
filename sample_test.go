// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/metrics"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type file struct {
	key  string
	size int64
}

// sampledFiles is a set of keys of every kind a Sampler tells apart:
// eligible names in folders, folder markers, names too long or too deep to
// take part, and files of unknown size.
func sampledFiles(n int, seed uint64) []file {
	random := rand.New(rand.NewPCG(seed, 1))
	var files []file
	for i := range n {
		key := fmt.Sprintf("set-%d/part-%05d.csv", i%7, i)
		size := random.Int64N(1 << 20)
		switch i % 41 {
		case 1:
			key, size = fmt.Sprintf("set-%d/folder-%d/", i%7, i), 0
		case 2:
			key = fmt.Sprintf("set-%d/%s-%d.bin", i%7, strings.Repeat("x", TemplateKeyBytes), i)
		case 3:
			key = fmt.Sprintf("set-%d/%s%d.txt", i%7, strings.Repeat("d/", templateDepthLimit), i)
		case 4:
			size = UnknownLength
		}
		files = append(files, file{key, size})
	}
	slices.SortFunc(files, func(a, b file) int { return strings.Compare(a.key, b.key) })
	return files
}

// feed adds files to s; it may run on a goroutine of its own.
func feed(t *testing.T, s *Sampler, files []file) {
	t.Helper()
	for _, f := range files {
		if err := s.Add(f.key, f.size); err != nil {
			t.Error(err)
			return
		}
	}
}

// samplerState is what a Sampler holds, in an order that does not depend
// on the order it was fed or merged in.
type samplerState struct {
	Uniform, Heavy, Rest []string
	Rejected             string
	Partial              bool
	Files, Eligible      Measure
	Unnamed              int64
	Reasons              map[string]bool
	Largest              []largestEntry
}

func stateOf(s *Sampler) samplerState {
	keys := func(items []sampleItem, sorted bool) []string {
		out := []string{}
		for _, it := range items {
			out = append(out, fmt.Sprintf("%s:%d", it.x.Key, it.x.Size))
		}
		if sorted {
			slices.Sort(out)
		}
		return out
	}
	state := samplerState{
		Uniform: keys(s.uniform, true), Heavy: keys(s.heavy, false), Rest: keys(s.rest, true),
		Files: s.files, Eligible: s.eligible, Unnamed: s.unnamed, Reasons: s.reasons, Largest: s.largest,
	}
	if s.rejected != nil {
		state.Rejected = s.rejected.x.Key
	}
	state.Partial = s.partial
	return state
}

// Samplers fed the parts of any partition, on lanes of their own and
// merged in any order, hold what one Sampler fed everything holds.
func TestSamplerMergeIsExact(t *testing.T) {
	files := sampledFiles(600, 1)
	for _, limit := range []int{1, 3, 40, 300, 570, 600, 601, 5000} {
		whole := NewSampler(limit)
		feed(t, whole, files)
		want := stateOf(whole)
		if limit >= len(files) && len(want.Rest)+len(want.Uniform) != len(files) {
			t.Fatalf("limit %d: a complete sample holds %d of %d files", limit, len(want.Rest)+len(want.Uniform), len(files))
		}
		if limit == 570 && (whole.eligible.Count > int64(limit) || whole.complete()) {
			t.Fatalf("limit %d: %d eligible files, complete %v", limit, whole.eligible.Count, whole.complete())
		}
		for trial := range 6 {
			random := rand.New(rand.NewPCG(uint64(limit), uint64(trial)))
			owners := make([][]file, 1+random.IntN(9))
			for _, f := range files {
				i := random.IntN(len(owners))
				owners[i] = append(owners[i], f)
			}

			// Each owner's files are read on lanes of their own at once,
			// and each lane's Sampler is merged into the owner's.
			samplers := make([]*Sampler, len(owners))
			var wg sync.WaitGroup
			for i, part := range owners {
				lanes := make([]*Sampler, 1+random.IntN(4))
				split := make([][]file, len(lanes))
				for _, f := range part {
					j := random.IntN(len(lanes))
					split[j] = append(split[j], f)
				}
				for j := range lanes {
					lanes[j] = NewSampler(limit)
					wg.Go(func() { feed(t, lanes[j], split[j]) })
				}
				wg.Wait()
				samplers[i] = lanes[0]
				for _, lane := range lanes[1:] {
					if err := samplers[i].Merge(lane); err != nil {
						t.Fatal(err)
					}
				}
			}

			// Fold the owners in a random order, a merged one again into
			// another as a parent is folded into its own parent.
			random.Shuffle(len(samplers), func(i, j int) { samplers[i], samplers[j] = samplers[j], samplers[i] })
			for len(samplers) > 1 {
				i := random.IntN(len(samplers) - 1)
				before := stateOf(samplers[i+1])
				if err := samplers[i].Merge(samplers[i+1]); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(before, stateOf(samplers[i+1])) {
					t.Fatal("merge changed the sampler merged in")
				}
				samplers = slices.Delete(samplers, i+1, i+2)
			}
			if got := stateOf(samplers[0]); !reflect.DeepEqual(got, want) {
				t.Fatalf("limit %d, trial %d: merged sample differs:\n got %+v\nwant %+v", limit, trial, got, want)
			}
		}
	}
}

// A Sampler cut down to a lower limit (Reduce), or merged with one of a
// lower limit, holds what one of that limit fed the same files holds, in
// room for that limit.
func TestSamplerReduceIsExact(t *testing.T) {
	files := sampledFiles(600, 3)
	for _, large := range []int{40, 300, 600, 5000} {
		for _, limit := range []int{1, 3, 40, 299, 570} {
			if limit > large {
				continue
			}
			whole := NewSampler(limit)
			feed(t, whole, files)
			want := stateOf(whole)

			reduced := NewSampler(large)
			feed(t, reduced, files)
			reduced.Reduce(limit)
			if got := stateOf(reduced); !reflect.DeepEqual(got, want) || reduced.Limit() != limit || cap(reduced.uniform) > limit+1 {
				t.Fatalf("%d cut to %d: limit %d, room %d, sample differs:\n got %+v\nwant %+v", large, limit, reduced.Limit(), cap(reduced.uniform), got, want)
			}

			// Either way round, a merge takes the lower limit.
			for _, lowFirst := range []bool{false, true} {
				low, high := NewSampler(limit), NewSampler(large)
				feed(t, low, files[:250])
				feed(t, high, files[250:])
				into, other := high, low
				if lowFirst {
					into, other = low, high
				}
				if err := into.Merge(other); err != nil {
					t.Fatal(err)
				}
				if got := stateOf(into); !reflect.DeepEqual(got, want) || into.Limit() != limit {
					t.Fatalf("%d merged with %d (low first %t): limit %d, sample differs:\n got %+v\nwant %+v", large, limit, lowFirst, into.Limit(), got, want)
				}
			}
		}
	}
}

// A limit below the heavy slots keeps its heavy files among the largest
// and a training sample within the limit.
func TestSmallLimitKeepsHeavyFiles(t *testing.T) {
	files := sampledFiles(200, 2)
	var sizes []int64
	for _, f := range files {
		if _, ok := eligible(f.key, f.size); ok {
			sizes = append(sizes, f.size)
		}
	}
	slices.Sort(sizes)
	slices.Reverse(sizes)
	for limit := 1; limit <= 2*heavySlots+2; limit++ {
		s := NewSampler(limit)
		feed(t, s, files)
		if len(s.heavy) != min(heavySlots, limit/2) {
			t.Fatalf("limit %d: %d heavy files", limit, len(s.heavy))
		}
		for i, it := range s.heavy {
			if it.x.Size != sizes[i] {
				t.Fatalf("limit %d: heavy file %d has %d bytes, want %d", limit, i, it.x.Size, sizes[i])
			}
		}
		items, _, _, err := s.training("", map[string]bool{})
		if err != nil || len(items) > limit {
			t.Fatalf("limit %d: %d training names, %v", limit, len(items), err)
		}
	}
}

// Merge refuses no sample, the sample itself and a sum of
// sizes past the largest int64; Add refuses that sum too. Each refusal
// leaves the sample as it was, so that it never claims files it lost.
func TestSamplerRefusals(t *testing.T) {
	s := NewSampler(2)
	if err := s.Add("a/1.bin", math.MaxInt64); err != nil {
		t.Fatal(err)
	}
	before := stateOf(s)
	if err := s.Add("a/2.bin", 1); !errors.Is(err, ErrSizeOverflow) {
		t.Fatalf("a sum of sizes past the largest int64 gave %v", err)
	}
	other := NewSampler(2)
	if err := other.Add("b/1.bin", 1); err != nil {
		t.Fatal(err)
	}
	for _, refused := range []*Sampler{nil, s, other} {
		if err := s.Merge(refused); err == nil {
			t.Fatalf("merge of %v was taken", refused)
		}
	}
	if !reflect.DeepEqual(stateOf(s), before) {
		t.Fatal("a refusal changed the sample")
	}
}

// BenchmarkSamplerAdd feeds 32,768 keys of sizes up to 1 MiB to a Sampler
// of 4,096 names.
func BenchmarkSamplerAdd(b *testing.B) {
	keys := make([]string, 32768)
	sizes := make([]int64, len(keys))
	for i := range keys {
		sizes[i] = int64(i) * 2654435761 % (1 << 20)
		keys[i] = fmt.Sprintf("logs/%02d/%02d/part-%05d.json", i%12, i%28, i)
	}
	b.ReportAllocs()
	for b.Loop() {
		s := NewSampler(4096)
		for i, key := range keys {
			if err := s.Add(key, sizes[i]); err != nil {
				b.Fatal(err)
			}
		}
	}
}

// testdata/sampler/main.json is goldenOf as the previous release computes
// it: this file's goldenListing, goldenRecord and goldenOf, run against
// that release's package with the record written out as indented JSON.
// The listing gives the same sample. One difference it cannot show: the
// heavy files of one size are ordered by another half of the hash, and
// its sizes are distinct. The rules and answers differ: the previous
// release pinned each folder set-0 to set-6 to a row of its own
// (TestOneDigitFoldersOfThePreviousReleaseAreOneRow).
func TestSamplerMatchesThePreviousRelease(t *testing.T) {
	if got, want := sampleJSON(t, goldenOf(t, uncomparedListing())), sampleJSON(t, previousRecord(t)); !bytes.Equal(got, want) {
		t.Fatalf("differs from the previous release:\n%s", got)
	}
}

// testdata/sampler/answers.json is the rules, estimate and on-demand
// summary that goldenOf gives in this release.
func TestSamplerRulesAndAnswers(t *testing.T) {
	want, err := os.ReadFile(filepath.Join("testdata", "sampler", "answers.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got := answersJSON(t, goldenOf(t, goldenListing())); !bytes.Equal(got, bytes.TrimSpace(want)) {
		t.Fatalf("rules and answers differ from testdata/sampler/answers.json:\n%s", got)
	}
}

// Outside its rows, what the sample stands for and what a count measures
// are the previous release's: the estimate's eligible files, heaviest
// files, uniform sample and covered share, to a rounding error, and
// Compute's totals, immediate folders, largest files and abstention.
func TestSamplerAnswersOutsideTheRowsAreThePreviousRelease(t *testing.T) {
	type estimate struct {
		Inference struct {
			Estimate struct {
				Eligible int64   `json:"eligible_file_count"`
				Heavy    int64   `json:"largest_file_count"`
				Uniform  int64   `json:"uniform_sample_size"`
				Covered  float64 `json:"covered_file_share"`
			} `json:"estimate"`
		} `json:"inference"`
	}
	type prevMeasure struct {
		Files int64  `json:"file_count"`
		Bytes *int64 `json:"size_bytes"`
	}
	type prevFolder struct {
		Kind    string      `json:"kind"`
		Name    string      `json:"name"`
		Nearest string      `json:"nearest"`
		Measure prevMeasure `json:"measure"`
	}
	type prevExample struct {
		Key     *string `json:"key"`
		Size    *int64  `json:"size_bytes"`
		Omitted bool    `json:"name_omitted,omitempty"`
	}
	type compute struct {
		Totals  prevMeasure   `json:"descriptive_totals"`
		Folders []prevFolder  `json:"immediate_folders"`
		Largest []prevExample `json:"largest_files"`
		Abstain bool          `json:"abstain"`
	}
	prev, got := previousRecord(t), goldenOf(t, uncomparedListing())
	var prevEstimate, gotEstimate estimate
	var prevCompute, gotCompute compute
	for _, x := range []struct {
		data json.RawMessage
		into any
	}{{prev.Estimate, &prevEstimate}, {got.Estimate, &gotEstimate}, {prev.Compute, &prevCompute}, {got.Compute, &gotCompute}} {
		if err := json.Unmarshal(x.data, x.into); err != nil {
			t.Fatal(err)
		}
	}
	p, g := prevEstimate.Inference.Estimate, gotEstimate.Inference.Estimate
	if p.Eligible != g.Eligible || p.Heavy != g.Heavy || p.Uniform != g.Uniform || math.Abs(p.Covered-g.Covered) > 1e-9 {
		t.Fatalf("estimate %+v, previous release %+v", g, p)
	}
	if !reflect.DeepEqual(prevCompute, gotCompute) {
		t.Fatalf("compute %+v, previous release %+v", gotCompute, prevCompute)
	}
}

// The previous release pinned each one-digit folder set-0 to set-6 to a
// row of its own; this one reads the digit as a field of one row, which
// holds the files and bytes of the seven.
func TestOneDigitFoldersOfThePreviousReleaseAreOneRow(t *testing.T) {
	type answer struct {
		Top []struct {
			Template string `json:"template"`
			Measure  struct {
				Files int64 `json:"file_count"`
				Bytes int64 `json:"size_bytes"`
			} `json:"measure"`
		} `json:"top"`
	}
	var prev, got answer
	if err := json.Unmarshal(previousRecord(t).Compute, &prev); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(goldenOf(t, uncomparedListing()).Compute, &got); err != nil {
		t.Fatal(err)
	}
	var files, size int64
	for _, row := range prev.Top {
		files, size = files+row.Measure.Files, size+row.Measure.Bytes
	}
	if len(prev.Top) != 7 || len(got.Top) != 1 || got.Top[0].Template != "set-{1}/part-{2}.csv" || got.Top[0].Measure.Files != files || got.Top[0].Measure.Bytes != size {
		t.Fatalf("previous rows %+v, of %d files and %d bytes; rows %+v", prev.Top, files, size, got.Top)
	}
}

// previousRecord is testdata/sampler/main.json with this release's
// algorithm versions, as it would be of uncomparedListing: the previous release
// compared neither names with braces nor names with a NUL with a pattern.
func previousRecord(t *testing.T) goldenRecord {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "sampler", "main.json"))
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.ReplaceAll(data, []byte("{part}"), []byte(`\u0000part`))
	data = bytes.ReplaceAll(data, []byte("sample-frozen-8"), []byte(countVersion))
	data = bytes.ReplaceAll(data, []byte("sample-estimate-1"), []byte(estimateVersion))
	var r goldenRecord
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

// sampleJSON encodes r without its rules and answers. Encodings are
// compared, as an Example keeps a digest that JSON leaves out.
// Unsized counts are cleared here because the historical main.json snapshot
// predates Measure's unsized_files JSON field (TestSamplerRulesAndAnswers
// verifies unsized_files on the current golden output).
func sampleJSON(t *testing.T, r goldenRecord) []byte {
	t.Helper()
	r.Rules, r.Estimate, r.Compute = nil, nil, nil
	r.Files.Unsized, r.Eligible.Unsized = 0, 0
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// answersJSON encodes the rules and answers of r.
func answersJSON(t *testing.T, r goldenRecord) []byte {
	t.Helper()
	data, err := json.MarshalIndent(struct{ Rules, Estimate, Compute json.RawMessage }{r.Rules, r.Estimate, r.Compute}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// goldenListing holds names in folders, file names with a brace, file
// names too long to take part, folder markers and files of unknown size.
// No two sizes are equal, so which files are the largest does not depend
// on the order that breaks a tie.
func goldenListing() []Example {
	var rows []Example
	for i := range 600 {
		key, size := fmt.Sprintf("set-%d/part-%05d.csv", i%7, i), int64(i*7919%6007+1)
		switch i % 9 {
		case 1:
			key = fmt.Sprintf("set-%d/{part}-%d.csv", i%7, i)
		case 2:
			key = fmt.Sprintf("set-%d/%s-%d.bin", i%7, strings.Repeat("x", TemplateKeyBytes), i)
		case 3:
			key, size = fmt.Sprintf("set-%d/folder-%d/", i%7, i), 0
		case 4:
			size = UnknownLength
		}
		rows = append(rows, Example{Key: key, Size: size})
	}
	return rows
}

// uncomparedListing is goldenListing with a NUL in place of the braces, whose
// names this release still compares with no pattern, as the previous one did
// goldenListing's: what it makes of all other names is the previous release's.
// TestSamplerListingWithBraces has what it makes of the names with braces.
func uncomparedListing() []Example {
	rows := goldenListing()
	for i := range rows {
		rows[i].Key = strings.ReplaceAll(rows[i].Key, "{part}", "\x00part")
	}
	return rows
}

// goldenRecord is what a Sampler of 40 names fed the listing holds, the
// rules learned from it for the root, their estimate, and what Compute
// answers of the same listing.
type goldenRecord struct {
	Uniform, Heavy, Rest []string
	Rejected             string
	Partial              bool
	Files, Eligible      Measure
	Unnamed              int64
	Reasons              map[string]bool
	Largest              []Example
	Rules, Estimate      json.RawMessage
	Compute              json.RawMessage
}

func goldenOf(t *testing.T, listing []Example) goldenRecord {
	t.Helper()
	s := NewSampler(40)
	for _, x := range listing {
		if err := s.Add(x.Key, x.Size); err != nil {
			t.Fatal(err)
		}
	}
	state := stateOf(s)
	rules, err := Learn(t.Context(), s, "")
	if err != nil {
		t.Fatal(err)
	}
	estimate, err := rules.Summarize(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	computed, err := Compute(t.Context(), fromRows(listing))
	if err != nil {
		t.Fatal(err)
	}
	r := goldenRecord{Uniform: state.Uniform, Heavy: state.Heavy, Rest: state.Rest, Rejected: state.Rejected, Partial: state.Partial,
		Files: state.Files, Eligible: state.Eligible, Unnamed: state.Unnamed, Reasons: state.Reasons, Largest: largestExamples(state.Largest)}
	if r.Rules, err = json.Marshal(rules); err != nil {
		t.Fatal(err)
	}
	r.Estimate, r.Compute = json.RawMessage(encode(t, estimate)), json.RawMessage(encode(t, computed))
	return r
}

// estimateOf learns and summarizes files, sorted by key, in one Sampler
// of limit names, which must not hold them all.
func estimateOf(t *testing.T, files []file, limit int) (Summary, *Rules) {
	t.Helper()
	slices.SortFunc(files, func(a, b file) int { return strings.Compare(a.key, b.key) })
	s := NewSampler(limit)
	feed(t, s, files)
	rules, err := Learn(context.Background(), s, "")
	if err != nil {
		t.Fatal(err)
	}
	summary, err := rules.Summarize(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	checkEstimate(t, summary, encode(t, summary))
	return summary, rules
}

func rowOf(t *testing.T, s Summary, template string) Row {
	t.Helper()
	i := slices.IndexFunc(s.Top, func(r Row) bool { return r.Template == template })
	if i < 0 {
		t.Fatalf("no row %s in %s", template, s.Version)
	}
	return s.Top[i]
}

// Rows whose estimated files, each rounded from what a small sample saw,
// would add up past the scope's files still cover at most all of them.
// The earlier estimate gave 1.0476 of the files for seed 0 at limit 12.
func TestEstimateCoversAtMostEveryFile(t *testing.T) {
	for seed := range 200 {
		var files []file
		for i := range 5 {
			for j := range 3 + (seed+i)%4 {
				files = append(files, file{fmt.Sprintf("r%d-%d/x%d-%02d.csv", seed, i, i, j), int64(1 + (seed*7+j)%5)})
			}
		}
		for _, limit := range []int{6, 8, 10, 12} {
			s := NewSampler(limit)
			feed(t, s, files)
			rules, err := Learn(context.Background(), s, "")
			if err != nil {
				t.Fatal(err)
			}
			summary, err := rules.Summarize(context.Background(), s)
			if err != nil {
				t.Fatal(err)
			}
			if summary.Inference.Estimate != nil {
				checkEstimate(t, summary, encode(t, summary))
			}
		}
	}
}

// File-share estimation does not depend on file sizes or unknown sizes. When
// all sizes are known, ByteShare exposes how little of the bytes the small
// files hold; when any file has UnknownLength, ByteShare and CoveredBytes stay
// nil.
func TestEstimateIgnoresBytes(t *testing.T) {
	layout := func(sizes func(i int) int64) []file {
		var files []file
		for i := range 30000 {
			files = append(files, file{fmt.Sprintf("runs/r-%05d.txt", i), 1024})
		}
		for i := range 19900 {
			files = append(files, file{fmt.Sprintf("misc/%x/%c.%d", i*7919, 'a'+i%26, i), 1024})
		}
		for i := range 100 {
			files = append(files, file{fmt.Sprintf("big/%c%c.tar", 'a'+i/26, 'a'+i%26), sizes(i)})
		}
		return files
	}
	plain, _ := estimateOf(t, layout(func(int) int64 { return 100 << 20 }), 512)
	odd, _ := estimateOf(t, layout(func(i int) int64 {
		if i == 7 {
			return UnknownLength
		}
		return int64(i+1) << 24
	}), 512)

	const template = "runs/r-{1}.txt"
	for _, s := range []Summary{plain, odd} {
		share := *rowOf(t, s, template).Share
		if math.Abs(share-0.6) > 3*math.Sqrt(0.6*0.4/512) {
			t.Fatalf("share %.4f", share)
		}
	}
	if *rowOf(t, plain, template).Share != *rowOf(t, odd, template).Share {
		t.Fatal("bytes changed the file share estimate")
	}
	plainRow := rowOf(t, plain, template)
	if plainRow.ByteShare == nil || *plainRow.ByteShare <= 0 || *plainRow.ByteShare > 1 || plain.Inference.Estimate.CoveredBytes == nil {
		t.Fatalf("plain byte share %v, covered %v, want valid non-nil byte share", plainRow.ByteShare, plain.Inference.Estimate.CoveredBytes)
	}
	if oddRow := rowOf(t, odd, template); oddRow.ByteShare != nil || odd.Inference.Estimate.CoveredBytes != nil {
		t.Fatalf("partial sizes must leave ByteShare and CoveredBytes nil: row=%v covered=%v", oddRow.ByteShare, odd.Inference.Estimate.CoveredBytes)
	}
}

// Skewed byte distributions: small log files hold most files while huge data
// files hold ~95%+ of bytes. Stratified byte estimation exposes the heavy byte
// pattern accurately and retains it in Top even past TemplateMaxRows families.
func TestEstimateSkewedByteShares(t *testing.T) {
	t.Run("heavy_stratum_ranks_and_exposes_bytes_past_row_limit", func(t *testing.T) {
		var files []file
		// 16 distinct small log families (> TemplateMaxRows = 15) with distinct
		// literal stems so they do not merge into a single family: 80,000 tiny
		// files (~80 MiB total, ~99.98% of files, ~3.7% of bytes).
		services := []string{
			"auth", "billing", "catalog", "dispatch",
			"events", "frontend", "gateway", "health",
			"ingest", "jobs", "kafka", "ledger",
			"metrics", "notify", "orders", "payments",
		}
		for idx, svc := range services {
			for i := range 5000 {
				files = append(files, file{
					key:  fmt.Sprintf("%s/%s-log-%05d.t%02d", svc, svc, i, idx),
					size: 1024,
				})
			}
		}
		// 20 huge checkpoint files (100 MiB each = 2 GiB, ~0.02% of files,
		// ~96.3% of bytes), all captured 1:1 in s.heavy.
		const bigSize int64 = 100 << 20
		for i := range 20 {
			files = append(files, file{
				key:  fmt.Sprintf("checkpoints/ckpt-%04d.bin", i),
				size: bigSize,
			})
		}

		summary, _ := estimateOf(t, files, 1024)
		if len(summary.Top) != TemplateMaxRows || len(summary.Omitted) == 0 {
			t.Fatalf("expected row cap to engage: top=%d omitted=%d", len(summary.Top), len(summary.Omitted))
		}
		big := rowOf(t, summary, "checkpoints/ckpt-{1}.bin")
		if big.ByteShare == nil {
			t.Fatal("expected non-nil ByteShare for checkpoints row")
		}
		wantByteShare := float64(20*bigSize) / float64(20*bigSize+80000*1024)
		if math.Abs(*big.ByteShare-wantByteShare) > 1e-6 {
			t.Fatalf("checkpoint ByteShare = %.6f, want exact %.6f", *big.ByteShare, wantByteShare)
		}
		if *big.Share > 0.001 {
			t.Fatalf("checkpoint file Share = %.6f, want < 0.001", *big.Share)
		}
		if summary.Inference.Estimate.CoveredBytes == nil || *summary.Inference.Estimate.CoveredBytes < 0.95 {
			t.Fatalf("CoveredBytes = %v, want >= 0.95", summary.Inference.Estimate.CoveredBytes)
		}

		// Default view (without --full) must still display the 96%-byte
		// checkpoint pattern even though it sits in slot 13 past the first 12
		// file-count slots.
		var table strings.Builder
		if err := WriteTable(&table, summary, "skewed", "", TableOptions{}); err != nil {
			t.Fatal(err)
		}
		got := table.String()
		for _, want := range []string{"FILES%", "BYTES%", "checkpoints/ckpt-{counter}.bin", "~96%"} {
			if !strings.Contains(got, want) {
				t.Fatalf("default table missing %q:\n%s", want, got)
			}
		}
	})

	t.Run("stratified_heavy_plus_uniform_expansion", func(t *testing.T) {
		var files []file
		// 9,000 tiny logs (90% of files, ~0.09% of bytes).
		for i := range 9000 {
			files = append(files, file{
				key:  fmt.Sprintf("logs/log-%06d.txt", i),
				size: 1024,
			})
		}
		// 1,000 large data files (10% of files, ~99.91% of bytes): 32 land in
		// heavy and the remaining 968 are estimated via stratified byte ratio.
		for i := range 1000 {
			files = append(files, file{
				key:  fmt.Sprintf("data/shard-%06d.parquet", i),
				size: 10 << 20,
			})
		}

		summary, _ := estimateOf(t, files, 512)
		logsRow := rowOf(t, summary, "logs/log-{1}.txt")
		dataRow := rowOf(t, summary, "data/shard-{1}.parquet")
		if logsRow.ByteShare == nil || dataRow.ByteShare == nil {
			t.Fatalf("expected non-nil ByteShare on both rows: logs=%v data=%v", logsRow.ByteShare, dataRow.ByteShare)
		}
		wantDataBytes := float64(1000*(10<<20)) / float64(1000*(10<<20)+9000*1024)
		wantLogsBytes := 1 - wantDataBytes
		if math.Abs(*logsRow.Share-0.90) > 0.05 || math.Abs(*logsRow.ByteShare-wantLogsBytes) > 0.005 {
			t.Fatalf("logs shares: files=%.4f bytes=%.6f (want bytes ~%.6f)", *logsRow.Share, *logsRow.ByteShare, wantLogsBytes)
		}
		if math.Abs(*dataRow.Share-0.10) > 0.05 || math.Abs(*dataRow.ByteShare-wantDataBytes) > 0.005 {
			t.Fatalf("data shares: files=%.4f bytes=%.6f (want bytes ~%.6f)", *dataRow.Share, *dataRow.ByteShare, wantDataBytes)
		}
		if cb := summary.Inference.Estimate.CoveredBytes; cb == nil || math.Abs(*cb-1.0) > 1e-9 {
			t.Fatalf("CoveredBytes = %v, want 1.0", cb)
		}
	})

	t.Run("two_pattern_full_coverage_ratio_no_overshoot_across_prefixes", func(t *testing.T) {
		// Reproduces the 2-pattern 100%-coverage stream across distinct
		// prefixes: ratio estimation must sum accurately to 100% without
		// prefix-dependent overshoot or undershoot.
		for _, prefix := range []string{"a/", "beta/", "prod-2026/"} {
			s := NewSampler(1024)
			var logBytes, dataBytes int64
			for i := range 18000 {
				sz := int64(512 + (i%17)*64)
				logBytes += sz
				if err := s.Add(fmt.Sprintf("%slogs/l-%06d.log", prefix, i), sz); err != nil {
					t.Fatal(err)
				}
			}
			for i := range 2000 {
				sz := int64(2<<20) + int64(i%50)*(128<<10)
				dataBytes += sz
				if err := s.Add(fmt.Sprintf("%sdata/d-%06d.parquet", prefix, i), sz); err != nil {
					t.Fatal(err)
				}
			}
			rules, err := Learn(context.Background(), s, prefix)
			if err != nil {
				t.Fatal(err)
			}
			summary, err := rules.Summarize(context.Background(), s)
			if err != nil {
				t.Fatal(err)
			}
			checkEstimate(t, summary, encode(t, summary))
			logsRow := rowOf(t, summary, "logs/l-{1}.log")
			dataRow := rowOf(t, summary, "data/d-{1}.parquet")
			wantData := float64(dataBytes) / float64(logBytes+dataBytes)
			sumBytes := *logsRow.ByteShare + *dataRow.ByteShare
			if math.Abs(sumBytes-1.0) > 1e-9 {
				t.Fatalf("prefix %q: row byte shares summed to %.6f, want 1.0", prefix, sumBytes)
			}
			if math.Abs(*dataRow.ByteShare-wantData) > 0.01 {
				t.Fatalf("prefix %q: data ByteShare=%.4f, want %.4f", prefix, *dataRow.ByteShare, wantData)
			}
		}
	})

	t.Run("near_max_int64_sizes_never_overflow_ranking", func(t *testing.T) {
		// >TemplateMaxRows genuinely distinct literal families whose total bytes
		// approach math.MaxInt64: 17 distinct (dir, prefix, ext) families have MORE
		// files (40 each) with tiny sizes so they claim the countFirst slots and
		// engage TemplateMaxRows. Two competing giants (y_medium at ~30% bytes and
		// z_giant at ~65% bytes, each with 20 files) must be promoted past countFirst
		// by preferShare using temporary integer t.m.Size without int64 overflow or
		// sign flip, with z_giant strictly ahead of y_medium despite sorting later.
		const totalBudget = math.MaxInt64 - 1024
		const giantFiles = 20
		const noiseFiles = 40
		noiseSpecs := []struct{ dir, pfx, ext string }{
			{"alpha", "doc", "txt"},
			{"bravo", "rec", "csv"},
			{"charlie", "img", "png"},
			{"delta", "aud", "wav"},
			{"echo", "vid", "mp4"},
			{"foxtrot", "cfg", "yml"},
			{"golf", "key", "pem"},
			{"hotel", "log", "out"},
			{"india", "map", "tif"},
			{"juliet", "tbl", "tsv"},
			{"kilo", "idx", "idx"},
			{"lima", "pak", "tar"},
			{"mike", "arc", "zip"},
			{"november", "bin", "raw"},
			{"oscar", "mod", "onnx"},
			{"papa", "vec", "npy"},
			{"quebec", "seg", "xml"},
		}
		const zPerFile = (totalBudget * 65 / 100) / giantFiles
		const yPerFile = (totalBudget * 30 / 100) / giantFiles
		noisePerFile := (totalBudget * 5 / 100) / int64(len(noiseSpecs)*noiseFiles)

		var multi []file
		for _, ns := range noiseSpecs {
			for i := range noiseFiles {
				multi = append(multi, file{fmt.Sprintf("%s/%s-%04d.%s", ns.dir, ns.pfx, i, ns.ext), noisePerFile})
			}
		}
		for i := range giantFiles {
			multi = append(multi, file{fmt.Sprintf("y_medium/mid-%04d.pak", i), yPerFile})
			multi = append(multi, file{fmt.Sprintf("z_giant/mega-%04d.bin", i), zPerFile})
		}
		msum, _ := estimateOf(t, multi, 256)
		if len(msum.Top) != TemplateMaxRows {
			t.Fatalf("expected row cap engaged (len(Top)=%d, want %d)", len(msum.Top), TemplateMaxRows)
		}
		zIdx, yIdx := -1, -1
		for i, r := range msum.Top {
			switch r.Template {
			case "z_giant/mega-{1}.bin":
				zIdx = i
			case "y_medium/mid-{1}.pak":
				yIdx = i
			}
		}
		if zIdx != 0 || yIdx != 1 {
			t.Fatalf("want both giants promoted via preferShare and listed first, by their bytes: zIdx=%d yIdx=%d", zIdx, yIdx)
		}
		if bs := msum.Top[zIdx].ByteShare; bs == nil || *bs < 0.55 || *bs > 0.75 {
			t.Fatalf("z_giant ByteShare = %v, want ~0.65", bs)
		}
		if bs := msum.Top[yIdx].ByteShare; bs == nil || *bs < 0.20 || *bs > 0.40 {
			t.Fatalf("y_medium ByteShare = %v, want ~0.30", bs)
		}
		if cb := msum.Inference.Estimate.CoveredBytes; cb == nil || *cb < 0.90 {
			t.Fatalf("multi-family near-MaxInt64 CoveredBytes = %v, want >= 0.90", cb)
		}
	})
}

// Fully sized deterministic sampled stream must serialize exact expected
// estimated_byte_share and covered_byte_share fields in JSON.
func TestEstimateFullySizedJSONFixture(t *testing.T) {
	var files []file
	for i := range 400 {
		files = append(files, file{fmt.Sprintf("logs/item-%04d.log", i), 1000})
	}
	for i := range 100 {
		files = append(files, file{fmt.Sprintf("blobs/blob-%04d.bin", i), 100000})
	}
	summary, _ := estimateOf(t, files, 64)
	encoded := encode(t, summary)
	var decoded struct {
		Version   string `json:"algorithm_version"`
		Inference struct {
			Method   string `json:"method"`
			Estimate struct {
				Covered      float64  `json:"covered_file_share"`
				CoveredBytes *float64 `json:"covered_byte_share"`
			} `json:"estimate"`
		} `json:"inference"`
		Top []struct {
			Template  string   `json:"template"`
			Share     *float64 `json:"estimated_file_share"`
			ByteShare *float64 `json:"estimated_byte_share"`
		} `json:"top"`
	}
	if err := json.Unmarshal([]byte(encoded), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Version != estimateVersion || decoded.Inference.Method != "sample_estimate" {
		t.Fatalf("unexpected header: %+v", decoded)
	}
	if decoded.Inference.Estimate.CoveredBytes == nil || math.Abs(*decoded.Inference.Estimate.CoveredBytes-1.0) > 1e-9 {
		t.Fatalf("covered_byte_share = %v, want 1.0", decoded.Inference.Estimate.CoveredBytes)
	}
	if len(decoded.Top) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(decoded.Top))
	}
	wantTotal := float64(400*1000 + 100*100000)
	wantBlobs := float64(100*100000) / wantTotal
	var blobRow *float64
	for _, r := range decoded.Top {
		if r.ByteShare == nil {
			t.Fatalf("row %s missing estimated_byte_share", r.Template)
		}
		if r.Template == "blobs/blob-{1}.bin" {
			blobRow = r.ByteShare
		}
	}
	if blobRow == nil || math.Abs(*blobRow-wantBlobs) > 0.03 {
		t.Fatalf("blobs estimated_byte_share = %v, want ~%.4f", blobRow, wantBlobs)
	}
}

// Sizeless, partial-size, zero-byte, and zero-eligible-byte inputs must leave
// Row.ByteShare and Estimate.CoveredBytes nil and omit them from JSON and
// table output.
func TestEstimateByteSharesOmittedWhenSizelessOrPartial(t *testing.T) {
	cases := []struct {
		name  string
		files func() []file
	}{
		{
			name: "sizeless",
			files: func() []file {
				var out []file
				for i := range 200 {
					out = append(out, file{fmt.Sprintf("runs/part-%05d.csv", i), UnknownLength})
				}
				return out
			},
		},
		{
			name: "partial_one_unknown",
			files: func() []file {
				var out []file
				for i := range 200 {
					sz := int64(4096)
					if i == 100 {
						sz = UnknownLength
					}
					out = append(out, file{fmt.Sprintf("runs/part-%05d.csv", i), sz})
				}
				return out
			},
		},
		{
			name: "all_zero_bytes",
			files: func() []file {
				var out []file
				for i := range 200 {
					out = append(out, file{fmt.Sprintf("runs/part-%05d.csv", i), 0})
				}
				return out
			},
		},
		{
			name: "eligible_zero_bytes_ineligible_nonzero",
			files: func() []file {
				var out []file
				for i := range 200 {
					out = append(out, file{fmt.Sprintf("runs/part-%05d.csv", i), 0})
				}
				out = append(out, file{strings.Repeat("x", storedKeyBytes+10) + ".bin", 1 << 20})
				return out
			},
		},
		{
			name: "remaining_non_heavy_bytes_with_zero_sampled_rest_bytes",
			files: func() []file {
				// 16 heavy files (heavyLimit for limit=32) + 1 nonzero file
				// outside heavy that is unlikely to enter the 32-item uniform
				// sample among 2,000 zero-byte files, leaving remBytes > 0 and
				// sampledRestTotalBytes == 0.
				var out []file
				for i := range 17 {
					out = append(out, file{fmt.Sprintf("heavy/h-%04d.bin", i), int64(10000 - i)})
				}
				for i := range 2000 {
					out = append(out, file{fmt.Sprintf("runs/part-%05d.csv", i), 0})
				}
				return out
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			summary, _ := estimateOf(t, tc.files(), 32)
			if summary.Inference.Estimate.CoveredBytes != nil {
				t.Fatalf("CoveredBytes = %v, want nil", *summary.Inference.Estimate.CoveredBytes)
			}
			for _, row := range summary.Top {
				if row.ByteShare != nil {
					t.Fatalf("row %s: ByteShare = %v, want nil", row.Template, *row.ByteShare)
				}
			}
			encoded := encode(t, summary)
			if strings.Contains(encoded, "estimated_byte_share") || strings.Contains(encoded, "covered_byte_share") {
				t.Fatalf("unexpected byte share fields in JSON:\n%s", encoded)
			}
			var table strings.Builder
			if err := WriteTable(&table, summary, tc.name, "", TableOptions{}); err != nil {
				t.Fatal(err)
			}
			if got := table.String(); !strings.Contains(got, "SHARE  PATTERN") || strings.Contains(got, "BYTES%") {
				t.Fatalf("table should omit BYTES%% column:\n%s", got)
			}
		})
	}
}

// Stratified byte-share estimates are deterministic and independent of input
// arrival order and shard merge order.
func TestEstimateByteSharesOrderIndependentAndMergeable(t *testing.T) {
	var files []file
	for i := range 1500 {
		files = append(files, file{fmt.Sprintf("logs/l-%05d.log", i), int64(512 + i%512)})
	}
	for i := range 150 {
		files = append(files, file{fmt.Sprintf("data/d-%05d.bin", i), int64(1<<20) + int64(i)*4096})
	}
	files = append(files, file{"misc/readme.txt", 2048})

	const limit = 128
	wantSummary, _ := estimateOf(t, slices.Clone(files), limit)
	if wantSummary.Inference.Estimate.CoveredBytes == nil {
		t.Fatal("expected non-nil CoveredBytes")
	}
	wantJSON := encode(t, wantSummary)

	// Reversed input order.
	rev := slices.Clone(files)
	slices.Reverse(rev)
	sRev := NewSampler(limit)
	feed(t, sRev, rev)
	rRev, err := Learn(context.Background(), sRev, "")
	if err != nil {
		t.Fatal(err)
	}
	gotRev, err := rRev.Summarize(context.Background(), sRev)
	if err != nil {
		t.Fatal(err)
	}
	if got := encode(t, gotRev); got != wantJSON {
		t.Fatalf("reversed order estimate differs:\ngot:\n%s\nwant:\n%s", got, wantJSON)
	}

	// Shuffled input split across 5 shards merged in random orders.
	for trial := range 5 {
		rng := rand.New(rand.NewPCG(42, uint64(trial)))
		shuffled := slices.Clone(files)
		rng.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })

		shards := make([]*Sampler, 5)
		for i := range shards {
			shards[i] = NewSampler(limit)
		}
		for _, f := range shuffled {
			if err := shards[rng.IntN(len(shards))].Add(f.key, f.size); err != nil {
				t.Fatal(err)
			}
		}
		rng.Shuffle(len(shards), func(i, j int) { shards[i], shards[j] = shards[j], shards[i] })
		merged := shards[0]
		for _, sh := range shards[1:] {
			if err := merged.Merge(sh); err != nil {
				t.Fatal(err)
			}
		}
		rules, err := Learn(context.Background(), merged, "")
		if err != nil {
			t.Fatal(err)
		}
		gotSummary, err := rules.Summarize(context.Background(), merged)
		if err != nil {
			t.Fatal(err)
		}
		gotJSON := encode(t, gotSummary)
		checkEstimate(t, gotSummary, gotJSON)
		if gotJSON != wantJSON {
			t.Fatalf("trial %d: merged estimate differs:\ngot:\n%s\nwant:\n%s", trial, gotJSON, wantJSON)
		}
	}
}

// Rows that show alike after a sample's evidence is stripped are one
// group, though the samples of their fields differ.
func TestEstimateGroupsWhatShowsAlike(t *testing.T) {
	var files []file
	for i := 1; i <= 10000; i++ {
		files = append(files, file{fmt.Sprintf("runs/s-%05d.bam", i), 1 << 20}, file{fmt.Sprintf("runs/s-%05d.bam.bai", i), 1 << 10})
	}
	s, _ := estimateOf(t, files, 4096)
	if bam, bai := rowOf(t, s, "runs/s-{1}.bam"), rowOf(t, s, "runs/s-{1}.bam.bai"); bam.Group != bai.Group {
		t.Fatalf("groups %d and %d", bam.Group, bai.Group)
	}
}

// Rules learned with repeated-folder rows estimate with the rows of file
// names alone; a count of every file keeps them.
func TestEstimateHasNoRepeatedFolders(t *testing.T) {
	var files []file
	for _, x := range sarekReports() {
		files = append(files, file{x.Key, x.Size})
	}
	_, rules := estimateOf(t, files, 600)
	if !slices.ContainsFunc(rules.models, func(m *model) bool { return m.folder != nil }) {
		t.Fatal("the sample found no repeated folder")
	}
}

// A tenth of the files are backups of one size, the largest. Taking the
// 32 heavy files among them in uniform priority order would take the
// sampled backups out of the uniform names that stand for the others, and
// leave their share near 32 files. Each scope samples the same mix anew.
func TestEstimateTiedLargestFiles(t *testing.T) {
	const scopes = 8
	var sum float64
	for scope := range scopes {
		prefix := fmt.Sprintf("scope-%03d/", scope)
		s := NewSampler(256)
		for i := range 10000 {
			name, size := "logs/log-", int64(1)
			if i%10 == 0 {
				name, size = "backup/data-", 1024
			}
			if err := s.Add(fmt.Sprintf("%s%s%08d.csv", prefix, name, i), size); err != nil {
				t.Fatal(err)
			}
		}
		r, err := Learn(t.Context(), s, prefix)
		if err != nil {
			t.Fatal(err)
		}
		result, err := r.Summarize(t.Context(), s)
		if err != nil {
			t.Fatal(err)
		}
		sum += *rowOf(t, result, "backup/data-{1}.csv").Share
	}
	if mean := sum / scopes; math.Abs(mean-0.1) > 0.04 {
		t.Fatalf("mean backup share %.2f%%, want about 10%%", 100*mean)
	}
}

func BenchmarkStoredEstimate(b *testing.B) {
	for _, limit := range []int{256, 4096} {
		b.Run(fmt.Sprint(limit), func(b *testing.B) {
			s := NewSampler(limit)
			for i := range 50000 {
				if err := s.Add(fmt.Sprintf("tenant=%05d/table-zz%s.parquet", i/1000, word(i%1000)), 1); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportAllocs()
			for b.Loop() {
				r, err := Learn(b.Context(), s, "")
				if err != nil {
					b.Fatal(err)
				}
				if _, err = r.Summarize(b.Context(), s); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestSampleRetained(t *testing.T) {
	if os.Getenv("PTMPL_STRESS") != "1" {
		t.Skip("forced GC probe: PTMPL_STRESS=1")
	}
	runtime.GC()
	read := func() int64 {
		a := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
		metrics.Read(a)
		return int64(a[0].Value.Uint64())
	}
	base := read()
	var peak atomic.Int64
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				runtime.GC()
				n := read() - base
				if n > peak.Load() {
					peak.Store(n)
				}
				time.Sleep(2 * time.Millisecond)
			}
		}
	}()
	r, e := Compute(context.Background(), func(add func(string, int64) error) error {
		for i := range InferenceSampleK {
			key := fmt.Sprintf("year=2024/%c%c%c%c%s-%05d.bin", 'a'+i/(26*676), 'a'+i/676%26, 'a'+i/26%26, 'a'+i%26, strings.Repeat("x", 980), i)
			if os.Getenv("PTMPL_DIRECTORY_KEYS") == "1" {
				key = strings.TrimSuffix(key, ".bin") + "/x.bin"
			}
			if err := add(key, 1); err != nil {
				return err
			}
		}
		return nil
	})
	close(stop)
	<-done
	t.Logf("65536 long-key partition families, observed GC live high-water above baseline %d bytes", peak.Load())
	if e != nil || !r.Inference.Capped || r.Distinct != int(*r.Inference.SampleSize) || *r.Inference.SampleSize != InferenceSampleK || len(r.Top) != TemplateMaxRows || peak.Load() > int64(r.sampleBytes) {
		t.Fatal(e, r.Distinct, len(r.Top), peak.Load())
	}
}
