// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestDiscoveryBackfillsAfterTitleCollisions(t *testing.T) {
	var items sampleHeap
	add := func(key string) {
		items = append(items, sampleItem{x: Example{Key: key, Size: 1}})
	}
	for i := range 20 {
		for _, stem := range []string{"10000/10000", "10001/10001", "2024-01-01/2024-01-01", "2024-01-02/2024-01-02"} {
			for range 2 {
				add(fmt.Sprintf("%s/x%c", stem, 'a'+i))
			}
		}
	}
	for i := range 60 {
		for n := range 2 {
			add(fmt.Sprintf("safe/run-%02d.%c%c", n, 'a'+i/26, 'a'+i%26))
		}
	}

	reasons := map[string]bool{}
	models, _ := discoverRefusing(items, reasons, nil)
	if len(models) != frozenRouteLimit {
		t.Fatalf("got %d models, reasons %v", len(models), reasons)
	}
	if !slices.ContainsFunc(models, func(m *model) bool { return len(m.alternatives) > 0 }) {
		t.Fatal("no collision was unioned")
	}
}

func TestScannerGoldens(t *testing.T) {
	for dir, cases := range map[bool]map[string]string{
		false: {"v2": "v@n", "s3": "s@n", "md5": "md@n", "utf8": "utf@n", "x86_64": "x@n_@n", "h264": "h@n", "2024": "@y", "2100": "@y", "part-0001": "part-@n", "20250307": "@D", "2025-03-07": "@d", "2024-02-29": "@d", "2025-02-29": "@y-@n-@n", "2100-01-01": "@d", "18500101T000000Z.nc": "@t.nc", "20250231T1200Z.log": "@nT@nZ.log", "deadbeef": "deadbeef", "550E8400-E29B-41D4-A716-446655440000": "@u", "ERR000001": "@a@n", "run-001": "run-@n", "step1000": "step@n", "a.tar.gz": "a.tar.gz", "x.snappy.parquet": "x.snappy.parquet", "part-00000-550e8400-e29b-41d4-a716-446655440000-c000.snappy.parquet": "part-@n-@u-c@n.snappy.parquet", "syslog.1.gz": "syslog.@i.gz", "a.7z.001": "a.@jz.@n", ".bashrc": ".bashrc", ".env": ".env", "name.": "name.", "README": "README", "file{1}.txt": "file{@i}.txt", "2025-02-31T03:04:05Z.log": "@y-@n-31T03:04:05Z.log"},
		true:  {"key=": "key=", "a=b=c": "a=@p", "a-b=7": "a-b=@p", "9bad=x": "9bad=x", "𐐀=x": "𐐀=x", "2100": "@y", "21000101": "@D", "deadbeef": "deadbeef"},
	} {
		for s, want := range cases {
			if got := strings.ReplaceAll(scanSegment(s, dir).shape, mark, "@"); got != want {
				t.Errorf("%s: %s want %s", s, got, want)
			}
		}
	}
	for s, want := range map[string]string{"x.zstd.parquet": ".zstd.parquet", "x.gz.parquet": ".gz.parquet", "x.lz4.parquet": ".lz4.parquet", "x.tsv.zst": ".tsv.zst", "x.7z": ".7z", "x.7z.001": "", "x.123456789": "", "x.ABCDEFGHI": "", "x.vcf.gz.tbi": ".tbi", "x.JPG": ".JPG"} {
		if suffix(s) != want {
			t.Errorf("%s: suffix %s", s, suffix(s))
		}
	}
	if p := splitPath("a//b/c.txt"); len(p) != 4 || p[1].shape != "" {
		t.Fatal(p)
	}
}

func TestDeterminismMatrix(t *testing.T) {
	rows := slices.DeleteFunc(fixture(), func(x Example) bool { _, ok := eligible(x.Key, x.Size); return !ok })
	base, e := Compute(context.Background(), fromRows(rows))
	if e != nil {
		t.Fatal(e)
	}
	want, _ := json.Marshal(base)
	for seed := range 50 {
		checkPermutation(t, rows, seed, want)
	}
}

func checkPermutation(t *testing.T, rows []Example, seed int, want []byte) {
	t.Helper()
	shuffled := slices.Clone(rows)
	rand.New(rand.NewSource(int64(seed))).Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
	summary, err := Compute(context.Background(), fromRows(shuffled))
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(summary)
	if err != nil || !bytes.Equal(want, got) {
		t.Fatalf("seed %d: %v\n%s\n%s", seed, err, want, got)
	}
}

func TestAdversarial(t *testing.T) {
	var a []Example
	for i := range 5000 {
		a = append(a, Example{Key: fmt.Sprintf("run-%05d/out/config.json", i), Size: 1})
	}
	for i := range 16 {
		a = append(a, Example{Key: fmt.Sprintf("static%c/help.txt", 'a'+i), Size: 1})
	}
	for range 2 {
		r, e := Compute(context.Background(), fromRows(a))
		if e != nil || len(r.Top) != 1 || r.Top[0].Measure.Count != 5000 || r.Outside.Measure.Count != 16 {
			t.Fatal(e, r)
		}
		slices.Reverse(a)
	}
	verifyOracle(t, a)
	var shards []Example
	for i := range 256 {
		shards = append(shards, Example{Key: fmt.Sprintf("shared/%02x/%02x/image.bin", i, (i*71)%256), Size: 1})
	}
	verifyOracle(t, shards)
	r, _ := Compute(context.Background(), fromRows(shards))
	if len(r.Top) != 1 || r.Top[0].Fields[0].Type != "HEX_SHARD" || r.Top[0].Fields[1].Type != "HEX_SHARD" {
		t.Fatal(r)
	}
	var overflow []Example
	for i := range 5000 {
		overflow = append(overflow, Example{Key: fmt.Sprintf("literal-%c%c%c/data", 'a'+i/676, 'a'+i/26%26, 'a'+i%26), Size: 1})
	}
	overflow = append(overflow, Example{Key: "docs/manual", Size: 5})
	verifyOracle(t, overflow)
	r, e := Compute(context.Background(), fromRows(overflow))
	if e != nil || len(r.Top) != 1 || r.Top[0].Measure.Count != 5000 || r.Outside.Measure.Count != 1 {
		t.Fatal(r, e)
	}
}

func TestAbort(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	_, e := Compute(ctx, func(f func(string, int64) error) error { _ = f("a", 3); cancel(); return ctx.Err() })
	if !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	bad := errors.New("broken inventory")
	r, e := Compute(context.Background(), func(f func(string, int64) error) error { _ = f("a", 1); return bad })
	if !errors.Is(e, bad) || r.Version != "" {
		t.Fatal(r, e)
	}
	pass := 0
	_, e = Compute(context.Background(), func(f func(string, int64) error) error {
		pass++
		if err := f("a", int64(pass)); err != nil {
			return err
		}
		return f("b", 3-int64(pass))
	})
	if e == nil {
		t.Fatal("mixed run")
	}
}

// TestScanErrorAsContextEnds ends the context as the scan fails of itself:
// the failure is returned, not a *Stopped.
func TestScanErrorAsContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	unreadable := errors.New("unreadable inventory")
	_, err := Compute(ctx, func(visit func(string, int64) error) error {
		if err := visit("a", 1); err != nil {
			return err
		}
		cancel()
		return unreadable
	})
	var stopped *Stopped
	if !errors.Is(err, unreadable) || errors.As(err, &stopped) {
		t.Fatalf("Compute = %v, want the scan's own error and no Stopped", err)
	}
}

func TestDepthBomb(t *testing.T) {
	if os.Getenv("PTMPL_STRESS") != "1" {
		t.Skip("full 16^6 inventory: PTMPL_STRESS=1")
	}
	abc := "ghijklmnopqrstuv"
	var b [13]byte
	for i := 1; i < 12; i += 2 {
		b[i] = '/'
	}
	b[12] = 'x'
	r, e := Compute(context.Background(), func(yield func(string, int64) error) error {
		for i := range 1 << 24 {
			v := i
			for j := 5; j >= 0; j-- {
				b[2*j] = abc[v&15]
				v >>= 4
			}
			if e := yield(string(b[:]), 1); e != nil {
				return e
			}
		}
		return nil
	})
	if e != nil || r.Total.Count != 1<<24 || r.Outside.Measure.Count != 1<<24 {
		t.Fatal("C", e, r)
	}
}

func TestFullShardGrid(t *testing.T) {
	rows := make([]Example, 0, 65536)
	for i := range 256 {
		for j := range 256 {
			rows = append(rows, Example{Key: fmt.Sprintf("objects/%02x/%02x/file", i, j), Size: 1})
		}
	}
	r, e := Compute(context.Background(), fromRows(rows))
	if e != nil || len(r.Top) != 1 || r.Top[0].Measure.Count != 65536 || r.Top[0].Fields[0].Type != "HEX_SHARD" || r.Top[0].Fields[1].Type != "HEX_SHARD" || r.Inference.Capped {
		t.Fatal("C", e, r)
	}
}

func TestFieldLimits(t *testing.T) {
	rows := []Example{{Key: "take=" + strings.Repeat("a", 129) + "/file", Size: 4}, {Key: "take=" + strings.Repeat("b", 129) + "/file", Size: 3}, {Key: strings.Repeat("x-01", 17) + ".dat", Size: 5}}
	r, e := Compute(context.Background(), fromRows(rows))
	if e != nil || len(r.Top) != 1 || len(r.Top[0].Fields) != 1 || r.Top[0].Fields[0].Complete || r.Outside.Measure.Size != 5 || !r.Inference.Capped {
		t.Fatal("C", r, e)
	}
}

func TestRareHuge(t *testing.T) {
	if os.Getenv("PTMPL_STRESS") != "1" {
		t.Skip("2M inventory: PTMPL_STRESS=1")
	}
	r, e := Compute(context.Background(), func(add func(string, int64) error) error {
		for i := range 2_000_000 {
			if e := add(fmt.Sprintf("runs/chunk-%07d.bin", i), 1); e != nil {
				return e
			}
		}
		return add("unexpected.dump", 1<<50)
	})
	if e != nil || len(r.Largest) == 0 || r.Largest[0].Key != "unexpected.dump" || r.Outside.Measure.Size != 1<<50 || r.Outside.Sample[0].Key != "unexpected.dump" {
		t.Fatal("C", e, r)
	}
}

func TestWiden(t *testing.T) {
	for _, in := range [][]Example{{{Key: "2024/file", Size: 1}, {Key: "10/file", Size: 2}}, {{Key: "id-20240101.dat", Size: 12}, {Key: "id-20240202.dat", Size: 22}, {Key: "id-01234567.dat", Size: 30}, {Key: "id-deadbe01.dat", Size: 15}}} {
		verifyOracle(t, in)
	}
}

func TestMixedLooseAndBIDS(t *testing.T) {
	var rows []Example
	for i := range 20 {
		rows = append(rows, Example{Key: fmt.Sprintf("sub-%03d/anat/sub-%03d_T1w.nii.gz", i, i), Size: int64(i + 10)})
	}
	rows = append(rows, Example{Key: "dataset_description.json", Size: 2})
	verifyOracle(t, rows)
	r, e := Compute(context.Background(), fromRows(rows))
	if e != nil || r.Top[0].Template != "sub-{1}/anat/sub-{2}_T1w.nii.gz" {
		t.Fatal(r, e)
	}
	var docs []Example
	for _, p := range []string{"lease.pdf", "proposal.pdf", "receipt.pdf", "budget.xlsx", "portrait.JPG", "README.md", "notes.txt"} {
		docs = append(docs, Example{Key: p, Size: 200})
	}
	verifyOracle(t, docs)
	r, _ = Compute(context.Background(), fromRows(docs))
	if !r.Abstain || r.Outside.Measure.Count != 7 {
		t.Fatal(r)
	}
}

func TestLiteralOverflowQuality(t *testing.T) {
	var rows []Example
	for i := range 5000 {
		rows = append(rows, Example{Key: fmt.Sprintf("trial-%c%c%c/checkpoint.bin", 'a'+i/676, 'a'+i/26%26, 'a'+i%26), Size: 1})
	}
	for i := range 16 {
		rows = append(rows, Example{Key: fmt.Sprintf("static%c/checkpoint.bin", 'a'+i), Size: 1})
	}
	for range 2 {
		r, e := Compute(context.Background(), fromRows(rows))
		if e != nil {
			t.Fatal(e)
		}
		if err := r.AuditBucket(fromRows(rows)); err != nil {
			t.Fatal(err)
		}
		if len(r.Top) != 1 {
			t.Fatal(r)
		}
		want := int64(5000)

		if r.Top[0].Measure.Count != want {
			t.Fatal("C", r)
		}
		slices.Reverse(rows)
	}
	verifyOracle(t, rows)
}

func TestLiteralSnapshotsAndWidths(t *testing.T) {
	for s, expected := range map[string]string{"a=b=c": "a=@p", "key=": "key=", "year-key=2024": "year-key=@p", "9bad=x": "9bad=x", "sub-v2": "sub-v2", "prefix-2024": "prefix-@n", "AaB1cDeF": "@h"} {
		if got := strings.ReplaceAll(scanSegment(s, true).shape, mark, "@"); got != expected {
			t.Fatal(s, got)
		}
	}
	var dirBuf tokenBuffer
	if got := strings.ReplaceAll(dirBuf.scanDirOneDigit("sub-v2").shape, mark, "@"); got != "sub-v@j" {
		t.Fatalf("scanDirOneDigit(sub-v2) = %q, want sub-v@j", got)
	}
	for _, p := range []string{"2025-03-07T23:59:59.123Z.log", "2025-03-07T23:59:59+09:30.log", "2025-03-07T23:59:59-02:30.log"} {
		if a := scanSegment(p, false); a.shape != mark+"t.log" {
			t.Fatal(p, a)
		}
	}
	verifyOracle(t, []Example{{Key: "ERR000001/ERR000001.bam", Size: 1}, {Key: "ERR000002/ERR000002.bam", Size: 1}, {Key: "00/ff/image", Size: 2}, {Key: "ff/00/image", Size: 3}, {Key: "a//./b.txt", Size: 1}})
}

func TestFrozenRouteBudget(t *testing.T) {
	pairs := [][2]string{{"12345", "67890"}, {"2024-10-01", "2024-11-02"}, {"550e8400-e29b-41d4-a716-446655440000", "550e8400-e29b-41d4-a716-446655440001"}}
	var rows []Example
	for _, a := range pairs {
		for _, b := range pairs {
			for _, c := range pairs {
				for i := range 2 {
					rows = append(rows, Example{Key: a[i] + "/" + b[i] + "/" + c[i] + "/one.dat", Size: 1})
				}
			}
		}
	}

	r, e := Compute(context.Background(), fromRows(rows))
	if e != nil || r.Distinct != 1 || len(r.Top) != 1 || r.Top[0].Measure.Count != 54 || len(r.Top[0].Rule.Alternatives) != 26 || r.AuditBucket(fromRows(rows)) != nil {
		t.Fatal(r, e)
	}
}

func TestDeepMiddle(t *testing.T) {
	var rows []Example
	for i := range 18 {
		k := fmt.Sprintf("experiment/left/static/stage/trial-%c/run/final/export/checkpoints/weights.bin", 'a'+i)
		rows = append(rows, Example{Key: k, Size: 9})
	}
	want := "experiment/left/static/stage/{1}/run/final/export/checkpoints/weights.bin"
	r, e := Compute(context.Background(), fromRows(rows))
	if e != nil || len(r.Top) != 1 || r.Top[0].Template != want || r.Top[0].Measure.Count != 18 {
		t.Fatal(r, e)
	}
	verifyOracle(t, rows)
}

func TestDelimiterGrammar(t *testing.T) {
	for s, w := range map[string]string{"run(001)": "run(001)", "report 012.pdf": "report @n.pdf", "résumé-012.PDF": "résumé-@n.PDF", "a[1]-00.dat": "a[1]-@n.dat", "run-001.data": "run-@n.data"} {
		if got := strings.ReplaceAll(scanSegment(s, false).shape, mark, "@"); got != w {
			t.Fatal(s, got, w)
		}
	}
}

func TestRepeatedLogicalKey(t *testing.T) {
	rows := []Example{{Key: "manual", Size: 1}, {Key: "manual", Size: 4}, {Key: "manual", Size: 3}}
	for range 2 {
		r, e := Compute(context.Background(), fromRows(rows))
		if e != nil || r.Total.Count != 3 || r.Outside.Measure.Size != 8 || len(r.Outside.Sample) != 1 || r.Outside.Sample[0].Size != 4 {
			t.Fatal("C", e, r)
		}
		slices.Reverse(rows)
	}
}

func TestCheckedAccounting(t *testing.T) {
	const largest = int64(1<<63 - 1)
	r, e := Compute(context.Background(), fromRows([]Example{{Key: "huge", Size: largest}, {Key: "one", Size: 1}}))
	if e == nil || r.Version != "" {
		t.Fatal("overflow succeeded")
	}

	r, e = Compute(context.Background(), fromRows([]Example{{Key: "bad", Size: -2}}))
	if e == nil || r.Version != "" {
		t.Fatal("negative size succeeded")
	}
}

func TestFrozenNumberedSuffix(t *testing.T) {
	for _, tc := range []struct{ name, shape string }{
		{"X001_1.filt.fastq.gz", "X@n_@n.filt.fastq.gz"},
		{"report_1.csv", "report_@i.csv"},
		{"X001_1a.csv", "X@n_@ja.csv"},
		{"X001_1.d1", "X@n_@n.d1"},
		{"__7_15.distcp", "__@n_@n.distcp"},
		{"x-3-2.bin", "x-@n-@n.bin"},
	} {
		if got := strings.ReplaceAll(scanSegment(tc.name, false).shape, mark, "@"); got != tc.shape {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.shape)
		}
	}
}

func TestDottedCounterSuffixesDoNotSplit(t *testing.T) {
	cases := []struct {
		name  string
		build func() []Example
		want  string
	}{
		{
			name: "zero-padded part rollover 01..20",
			build: func() []Example {
				var in []Example
				for i := 1; i <= 20; i++ {
					in = append(in, Example{Key: fmt.Sprintf("archive.part%02d", i), Size: 100})
				}
				return in
			},
			want: "20 archive.part{01..20}",
		},
		{
			name: "zero-based shard 0..9",
			build: func() []Example {
				var in []Example
				for i := 0; i <= 9; i++ {
					in = append(in, Example{Key: fmt.Sprintf("model.bin.shard%d", i), Size: 100})
				}
				return in
			},
			want: "10 model.bin.shard{0..9}",
		},
		{
			name: "unpadded chunk 7..25",
			build: func() []Example {
				var in []Example
				for i := 7; i <= 25; i++ {
					in = append(in, Example{Key: fmt.Sprintf("a.bin.chunk%d", i), Size: 100})
				}
				return in
			},
			want: "19 a.bin.chunk{7..25}",
		},
		{
			name: "compressed part rollover 01..20.gz",
			build: func() []Example {
				var in []Example
				for i := 1; i <= 20; i++ {
					in = append(in, Example{Key: fmt.Sprintf("data.part%02d.gz", i), Size: 100})
				}
				return in
			},
			want: "20 data.part{01..20}.gz",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := tc.build()
			s := checkedSummary(t, in)
			checkRows(t, s, tc.want)
			if s.Outside.Measure.Count != 0 {
				t.Fatalf("loose count = %d, want 0", s.Outside.Measure.Count)
			}
			verifyOracle(t, in)
		})
	}
}

func TestAllLetterLeafWordsNotHexID(t *testing.T) {
	var in []Example
	for i := 1; i <= 8; i++ {
		in = append(in,
			Example{Key: fmt.Sprintf("dir/run-%02d/deadbeef.txt", i), Size: 100},
			Example{Key: fmt.Sprintf("dir/run-%02d/cafebabe.txt", i), Size: 100},
		)
	}
	s := checkedSummary(t, in)
	checkRows(t, s,
		"8 dir/run-{01..08}/cafebabe.txt",
		"8 dir/run-{01..08}/deadbeef.txt",
	)
	verifyOracle(t, in)

	// All-letter 8-char folder stays literal too.
	dirIn := keysOf("deadbeef/file-01.txt", "deadbeef/file-02.txt", "deadbeef/file-03.txt")
	sd := checkedSummary(t, dirIn)
	checkRows(t, sd, "3 deadbeef/file-{01,02,03}.txt")
	verifyOracle(t, dirIn)
}

func TestGregorianDatesAndYearRange(t *testing.T) {
	for _, s := range []string{
		"1900-01-01", "2000-02-29", "2024-02-29", "2025-04-30",
		"2100-01-01", "2199-12-31", "20240229", "21000101",
	} {
		if !validDate(s) {
			t.Errorf("validDate(%q) = false, want true", s)
		}
	}
	for _, s := range []string{
		"1899-12-31", "1900-02-29", "2200-01-01", "2025-02-29",
		"2100-02-29", "2025-02-31", "2025-04-31", "2025-13-01",
		"2025-00-10", "20250229", "21000229", "20250231",
	} {
		if validDate(s) {
			t.Errorf("validDate(%q) = true, want false", s)
		}
	}
	if !yearQuarter("2100Q1") || yearQuarter("2200Q1") {
		t.Errorf("yearQuarter bounds mismatch: 2100Q1=%v 2200Q1=%v", yearQuarter("2100Q1"), yearQuarter("2200Q1"))
	}

	// Dates crossing 2100 unify into one DATE_ISO pattern.
	var across2100 []Example
	for y := 2098; y <= 2102; y++ {
		across2100 = append(across2100, Example{Key: fmt.Sprintf("cmip/tas_%d-01-01.nc", y), Size: 1000})
	}
	s := checkedSummary(t, across2100)
	checkRows(t, s, "5 cmip/tas_{2098-01-01..2102-01-01 · 5 values}.nc")
	if got := s.Top[0].Fields[0].Type; got != "DATE_ISO" {
		t.Errorf("field type = %q, want %q", got, "DATE_ISO")
	}
	verifyOracle(t, across2100)

	// Impossible date 2025-02-31 is rejected from the date pattern.
	feb := keysOf(
		"logs/2025-02-26.log",
		"logs/2025-02-27.log",
		"logs/2025-02-28.log",
		"logs/2025-02-31.log",
	)
	sf := checkedSummary(t, feb)
	checkRows(t, sf, "3 logs/{2025-02-26,2025-02-27,2025-02-28}.log")
	if sf.Outside.Measure.Count != 1 {
		t.Fatalf("outside count = %d, want 1", sf.Outside.Measure.Count)
	}
	verifyOracle(t, feb)

	// Compact ISO timestamps before 1900 and crossing 1899/1900 remain TIMESTAMP.
	pre1900 := keysOf(
		"climate/18500101T000000Z.nc",
		"climate/18750101T000000Z.nc",
		"climate/18950101T000000Z.nc",
	)
	sp := checkedSummary(t, pre1900)
	checkRows(t, sp, "3 climate/{1850-01-01T00:00:00Z..1895-01-01T00:00:00Z · 3 values}.nc")
	if got := sp.Top[0].Fields[0].Type; got != "ISO_TIMESTAMP" {
		t.Errorf("pre-1900 field type = %q, want ISO_TIMESTAMP", got)
	}
	verifyOracle(t, pre1900)

	across1900 := keysOf(
		"18991230T120000Z.log",
		"18991231T120000Z.log",
		"19000101T120000Z.log",
	)
	sa := checkedSummary(t, across1900)
	checkRows(t, sa, "3 {1899-12-30T12:00:00Z..1900-01-01T12:00:00Z · 3 values}.log")
	if got := sa.Top[0].Fields[0].Type; got != "ISO_TIMESTAMP" {
		t.Errorf("across-1900 field type = %q, want ISO_TIMESTAMP", got)
	}
	verifyOracle(t, across1900)
}

func TestPrefixedCountersCorroborated(t *testing.T) {
	// Multi-prefix (>=3 prefixes, 2-letter and 4-letter) in folders and leaves with back-ref.
	var multi []Example
	for _, pref := range []string{"US", "EU", "AP"} {
		for n := 1; n <= 3; n++ {
			id := fmt.Sprintf("%s%05d", pref, n)
			multi = append(multi, Example{Key: "regions/" + id + "/" + id + ".parquet", Size: 100})
		}
	}
	s := checkedSummary(t, multi)
	checkRows(t, s, "9 regions/{A=AP,EU,US}{B=00001,00002,00003}/{=A}{=B}.parquet")
	verifyOracle(t, multi)

	var fourLetter []Example
	for _, pref := range []string{"ACCT", "BILL", "USER"} {
		for n := 1; n <= 3; n++ {
			fourLetter = append(fourLetter, Example{Key: fmt.Sprintf("exports/%s%04d.csv", pref, n), Size: 50})
		}
	}
	s4 := checkedSummary(t, fourLetter)
	checkRows(t, s4, "9 exports/{ACCT,BILL,USER}{0001,0002,0003}.csv")
	verifyOracle(t, fourLetter)

	// Two prefixes with <4 distinct counters stay separate rows (DOCS/TODO).
	twoPref := keysOf("DOCS0001.txt", "DOCS0002.txt", "DOCS0003.txt", "TODO0001.txt", "TODO0002.txt", "TODO0003.txt")
	s2p := checkedSummary(t, twoPref)
	checkRows(t, s2p, "3 DOCS{0001,0002,0003}.txt", "3 TODO{0001,0002,0003}.txt")
	verifyOracle(t, twoPref)

	// Two prefixes each with >=4 distinct counters merge by depth (e.g. HG/NA, IS/SS, ERR/SRR).
	twoPrefDeep := keysOf(
		"HG00096.bam", "HG00097.bam", "HG00098.bam", "HG00099.bam",
		"NA06984.bam", "NA06985.bam", "NA06986.bam", "NA06987.bam",
	)
	s2pd := checkedSummary(t, twoPrefDeep)
	checkRows(t, s2pd, "8 {HG,NA}{00096..06987 · 8 values}.bam")
	verifyOracle(t, twoPrefDeep)

	// Hex-letter prefixes (CA, DE) beside non-hex prefixes (NY, TX) stay unified
	// in one prefixed-counter family rather than splitting into {hex}.
	states := keysOf(
		"CA000001.csv", "CA000002.csv",
		"DE000001.csv", "DE000002.csv",
		"NY000001.csv", "NY000002.csv",
		"TX000001.csv", "TX000002.csv",
	)
	sStates := checkedSummary(t, states)
	checkRows(t, sStates, "8 {CA,DE,NY,TX}{000001,000002}.csv")
	verifyOracle(t, states)

	// Single-prefix spells the prefix literally and takes only 1 capture slot.
	var single []Example
	for n := 1; n <= 4; n++ {
		single = append(single, Example{Key: fmt.Sprintf("reads/ERR%06d/out.bam", n), Size: 200})
	}
	ss := checkedSummary(t, single)
	checkRows(t, ss, "4 reads/ERR{000001,000002,000003,000004}/out.bam")
	if got := len(ss.Top[0].Rule.Fixed); got != 1 {
		t.Fatalf("single-prefix Fixed len = %d, want 1 (%+v)", got, ss.Top[0].Rule)
	}
	verifyOracle(t, single)

	// Two singletons stay pinned and abstain; a stray prefix stays outside.
	abstainIn := keysOf("AB00001.txt", "XY00002.txt")
	sa := checkedSummary(t, abstainIn)
	if !sa.Abstain || len(sa.Top) != 0 {
		t.Fatalf("two singletons should abstain, got %v", rowTitles(sa))
	}
	verifyOracle(t, abstainIn)

	var stray []Example
	for n := 1; n <= 6; n++ {
		stray = append(stray, Example{Key: fmt.Sprintf("data/AB%05d.bin", n), Size: 100})
	}
	stray = append(stray, Example{Key: "data/XY00001.bin", Size: 100})
	st := checkedSummary(t, stray)
	checkRows(t, st, "6 data/AB{00001..00006}.bin")
	if st.Outside.Measure.Count != 1 {
		t.Fatalf("stray prefix outside = %d, want 1", st.Outside.Measure.Count)
	}
	verifyOracle(t, stray)

	// Folder with both pinned prefixCode and pinned trailing one-digit counter.
	dirPinned := keysOf(
		"SM00100-1/part-01.dat",
		"SM00101-1/part-02.dat",
		"SM00102-1/part-03.dat",
	)
	sd := checkedSummary(t, dirPinned)
	checkRows(t, sd, "3 SM{00100,00101,00102}-1/part-{01,02,03}.dat")
	verifyOracle(t, dirPinned)

	// 8-char uppercase hex hashes (not prefix+digits) stay HEX_ID in files and folders.
	hexFiles := keysOf("blobs/AB12CD34.bin", "blobs/DEADB001.bin", "blobs/C4FE2024.bin", "blobs/9F8E7D6C.bin")
	sh := checkedSummary(t, hexFiles)
	checkRows(t, sh, "4 blobs/{hex}.bin")
	if got := sh.Top[0].Fields[0].Type; got != "HEX_ID" {
		t.Fatalf("hex file field type = %q, want HEX_ID", got)
	}
	verifyOracle(t, hexFiles)

	hexDirs := keysOf("AB12CD34/out.bin", "DEADB001/out.bin", "C4FE2024/out.bin", "9F8E7D6C/out.bin")
	shd := checkedSummary(t, hexDirs)
	checkRows(t, shd, "4 {hex}/out.bin")
	if got := shd.Top[0].Fields[0].Type; got != "HEX_ID" {
		t.Fatalf("hex dir field type = %q, want HEX_ID", got)
	}
	verifyOracle(t, hexDirs)

	// Pinned AB{n} folders beside width-4 hex shards stay disjoint via HexMask.
	mixedHex := keysOf(
		"AB01/item.bin", "CD02/item.bin", "EF03/item.bin", "9A04/item.bin",
		"AB00001/item.bin", "AB00002/item.bin", "AB00003/item.bin",
	)
	sm := checkedSummary(t, mixedHex)
	checkRows(t, sm, "4 {9A04,AB01,CD02,EF03}/item.bin", "3 AB{00001,00002,00003}/item.bin")
	verifyOracle(t, mixedHex)
}

func TestUpperCodesDelimiterNeutralAndCorroborated(t *testing.T) {
	// Leading and hyphen-delimited 3-letter uppercase codes open at >= 6 distinct.
	leading := keysOf(
		"trades/USD_2025-03-01.parquet",
		"trades/EUR_2025-03-02.parquet",
		"trades/GBP_2025-03-03.parquet",
		"trades/JPY_2025-03-04.parquet",
		"trades/CHF_2025-03-05.parquet",
		"trades/CAD_2025-03-06.parquet",
	)
	sl := checkedSummary(t, leading)
	checkRows(t, sl, "6 trades/{code · 6 values}_{2025-03-01..2025-03-06}.parquet")
	verifyOracle(t, leading)

	hyphen := keysOf(
		"metrics/2025-03-01-NYC-stats.csv",
		"metrics/2025-03-02-SFO-stats.csv",
		"metrics/2025-03-03-LON-stats.csv",
		"metrics/2025-03-04-TYO-stats.csv",
		"metrics/2025-03-05-PAR-stats.csv",
		"metrics/2025-03-06-BER-stats.csv",
	)
	shy := checkedSummary(t, hyphen)
	checkRows(t, shy, "6 metrics/{2025-03-01..2025-03-06}-{code · 6 values}-stats.csv")
	verifyOracle(t, hyphen)

	// 3 distinct codes with >= 2 repeated opens cleanly.
	threeRep := keysOf(
		"fx/2025-03-01_USD.csv", "fx/2025-03-02_USD.csv",
		"fx/2025-03-01_EUR.csv", "fx/2025-03-02_EUR.csv",
		"fx/2025-03-01_GBP.csv",
	)
	sr := checkedSummary(t, threeRep)
	checkRows(t, sr, "5 fx/{2025-03-01,2025-03-02}_{EUR,GBP,USD}.csv")
	verifyOracle(t, threeRep)

	// Two 3-letter prefixes with <4 files each stay separate rows (IMG/LOG do not merge).
	twoCodesSep := keysOf("IMG_0001.dat", "IMG_0002.dat", "IMG_0003.dat", "LOG_0001.dat", "LOG_0002.dat", "LOG_0003.dat")
	sSep := checkedSummary(t, twoCodesSep)
	checkRows(t, sSep, "3 IMG_{0001,0002,0003}.dat", "3 LOG_{0001,0002,0003}.dat")
	verifyOracle(t, twoCodesSep)

	// Two 3-letter codes with >=4 sibling files each in the same folder merge cleanly.
	twoCodesDeep := keysOf(
		"patch_0001_80N_CUR.tif", "patch_0002_80N_CUR.tif", "patch_0003_80N_CUR.tif", "patch_0004_80N_CUR.tif",
		"patch_0001_80N_PRO.tif", "patch_0002_80N_PRO.tif", "patch_0003_80N_PRO.tif", "patch_0004_80N_PRO.tif",
	)
	sDeep := checkedSummary(t, twoCodesDeep)
	checkRows(t, sDeep, "8 patch_{0001,0002,0003,0004}_80N_{CUR,PRO}.tif")
	verifyOracle(t, twoCodesDeep)

	// Four unrelated singletons do not open a code field.
	for _, in := range [][]Example{
		keysOf("CAT_01.jpg", "DOG_02.jpg", "SUN_03.jpg", "MAP_04.jpg"),
		keysOf("2024_API.md", "2024_CLI.md", "2024_FAQ.md", "2024_SDK.md"),
	} {
		s := checkedSummary(t, in)
		if !s.Abstain || len(s.Top) != 0 {
			t.Fatalf("four singletons should abstain, got %v", rowTitles(s))
		}
		verifyOracle(t, in)
	}

	// Lowercase/short siblings at a hyphenated 'e' place keep codeEvidence closed
	// when uppercase siblings are <80% (tmp/a cannot hitchhike on 6 uppercase codes).
	mixedCase := keysOf(
		"data-USA-01.csv", "data-GBR-02.csv", "data-FRA-03.csv",
		"data-DEU-04.csv", "data-JPN-05.csv", "data-CAN-06.csv",
		"data-tmp-01.csv", "data-a-01.csv",
	)
	sMix := checkedSummary(t, mixedCase)
	if !sMix.Abstain || len(sMix.Top) != 0 {
		t.Fatalf("mixed-case hyphenated singletons should abstain, got %v", rowTitles(sMix))
	}
	verifyOracle(t, mixedCase)

	// A large uppercase hyphenated collection with 2-letter uppercase codes and a
	// rare stray lowercase sibling (>=80% uppercase) still unifies cleanly.
	var dominantUpper []Example
	for _, code := range []string{"USA", "GBR", "FRA", "DEU", "JPN", "CAN", "RG", "NA"} {
		for n := 1; n <= 2; n++ {
			dominantUpper = append(dominantUpper, Example{Key: fmt.Sprintf("coll_ARC-%s-%02d.jsonl", code, n), Size: 100})
		}
	}
	dominantUpper = append(dominantUpper, Example{Key: "coll_ARC-tmp-01.jsonl", Size: 100})
	sDom := checkedSummary(t, dominantUpper)
	checkRows(t, sDom, "17 coll_ARC-{code · 9 values}-{01,02}.jsonl")
	verifyOracle(t, dominantUpper)

	// 3 unrelated singletons stay pinned and abstain.
	threeSing := keysOf("logs/2025-03-01_API.log", "logs/2025-03-02_WEB.log", "logs/2025-03-03_SQL.log")
	ssing := checkedSummary(t, threeSing)
	if !ssing.Abstain || len(ssing.Top) != 0 {
		t.Fatalf("3 singletons should abstain, got %v", rowTitles(ssing))
	}
	verifyOracle(t, threeSing)

	// Bare 3-letter uppercase stems stay literal and abstain.
	bare := keysOf("regions/POL.parquet", "regions/LVA.parquet", "regions/DEU.parquet", "regions/FRA.parquet", "regions/ESP.parquet", "regions/ITA.parquet")
	sb := checkedSummary(t, bare)
	if !sb.Abstain || len(sb.Top) != 0 {
		t.Fatalf("bare 3-letter stems should abstain, got %v", rowTitles(sb))
	}
	verifyOracle(t, bare)

	// Pinned one-digit / 'i' captures do not act as anchors to unlock upperCode,
	// and multi-parent matching upperCodes still stay pinned without a leaf anchor.
	for _, in := range [][]Example{
		keysOf("1_ABC.txt", "1_DEF.txt", "1_GHI.txt", "1_JKL.txt", "1_MNO.txt", "1_PQR.txt"),
		keysOf("part-1_ABC.txt", "part-1_DEF.txt", "part-1_GHI.txt", "part-1_JKL.txt", "part-1_MNO.txt", "part-1_PQR.txt"),
	} {
		s := checkedSummary(t, in)
		if !s.Abstain || len(s.Top) != 0 {
			t.Fatalf("pinned digit should not unlock upperCode, got %v", rowTitles(s))
		}
		verifyOracle(t, in)
	}
	multiParentNoAnchor := keysOf(
		"sub01/foo_CUR.tif", "sub01/foo_PRO.tif",
		"sub02/foo_CUR.tif", "sub02/foo_PRO.tif",
	)
	smp := checkedSummary(t, multiParentNoAnchor)
	checkRows(t, smp, "2 sub{01,02}/foo_CUR.tif", "2 sub{01,02}/foo_PRO.tif")
	verifyOracle(t, multiParentNoAnchor)

	// Constant 3-letter uppercase tokens spell literally with 0 capture slots,
	// and round-trip through Rules JSON and Predicate.Matches.
	constTags := keysOf(
		"variants/2025-03-01_GRM_WGS_chr1.vcf.gz",
		"variants/2025-03-01_GRM_WGS_chr2.vcf.gz",
		"variants/2025-03-01_GRM_WGS_chr3.vcf.gz",
		"variants/2025-03-01_GRM_WGS_chr4.vcf.gz",
	)
	sc := checkedSummary(t, constTags)
	checkRows(t, sc, "4 variants/2025-03-01_GRM_WGS_chr{1,2,3,4}.vcf.gz")
	if got := len(sc.Top[0].Rule.Fixed); got != 2 {
		t.Fatalf("constant upperCode tags Fixed len = %d, want 2 (%+v)", got, sc.Top[0].Rule)
	}
	if !sc.Top[0].Rule.Matches("variants/2025-03-01_GRM_WGS_chr9.vcf.gz", 10) || sc.Top[0].Rule.Matches("variants/2025-03-01_ALT_WGS_chr9.vcf.gz", 10) {
		t.Fatalf("pinned upperCode Predicate.Matches mismatch: %+v", sc.Top[0].Rule)
	}
	verifyOracle(t, constTags)

	// Two upperCode places in one filename: one stays pinned, one opens via repetition.
	twoCodes := keysOf(
		"batch/ABC_DEF_01.dat", "batch/ABC_DEF_02.dat",
		"batch/ABC_GHI_01.dat", "batch/ABC_GHI_02.dat",
		"batch/ABC_JKL_01.dat",
	)
	s2 := checkedSummary(t, twoCodes)
	checkRows(t, s2, "5 batch/ABC_{DEF,GHI,JKL}_{01,02}.dat")
	if got := len(s2.Top[0].Rule.Fixed); got != 2 {
		t.Fatalf("mixed pinned/open upperCode Fixed len = %d, want 2 (%+v)", got, s2.Top[0].Rule)
	}
	verifyOracle(t, twoCodes)

	// Mixed-length hyphenated codes (QA alongside DEV/STG) stay unified on 'e'.
	mixedHyphen := keysOf(
		"logs/app-01-QA.log", "logs/app-02-QA.log",
		"logs/app-01-DEV.log", "logs/app-02-DEV.log",
		"logs/app-01-STG.log", "logs/app-02-STG.log",
	)
	smh := checkedSummary(t, mixedHyphen)
	checkRows(t, smh, "6 logs/app-{01,02}-{DEV,QA,STG}.log")
	verifyOracle(t, mixedHyphen)

	// Constant upperCode beside opaque IDs stays literal while IDs unify.
	opaqueWithTag := keysOf(
		"runs/9VXXA7HFT_WGS.dat",
		"runs/3KLMN8PQR_WGS.dat",
		"runs/7BCDE2FGH_WGS.dat",
		"runs/4Z8N1R6T3_WGS.dat",
		"runs/6WXYZ5JKL_WGS.dat",
	)
	so := checkedSummary(t, opaqueWithTag)
	checkRows(t, so, "5 runs/{name · 5 values}_WGS.dat")
	if !so.Top[0].Rule.Matches("runs/8ABCD9EFG_WGS.dat", 10) || so.Top[0].Rule.Matches("runs/8ABCD9EFG_EXM.dat", 10) {
		t.Fatalf("opaque-ID with pinned upperCode Predicate.Matches mismatch: %+v", so.Top[0].Rule)
	}

	// Pinned single-prefix folder rule round-trips through Rules JSON and
	// Predicate.Matches accepts matching prefix while rejecting another prefix.
	pinnedDir := keysOf("reads/ERR000001/out.bam", "reads/ERR000002/out.bam", "reads/ERR000003/out.bam")
	sp2 := checkedSummary(t, pinnedDir)
	if !sp2.Top[0].Rule.Matches("reads/ERR000099/out.bam", 10) || sp2.Top[0].Rule.Matches("reads/SRR000099/out.bam", 10) {
		t.Fatalf("pinned prefixCode Predicate.Matches mismatch: %+v", sp2.Top[0].Rule)
	}
	sampler := NewSampler(InferenceSampleK)
	for _, x := range pinnedDir {
		if err := sampler.Add(x.Key, x.Size); err != nil {
			t.Fatal(err)
		}
	}
	rules, err := Learn(context.Background(), sampler, "")
	if err != nil {
		t.Fatal(err)
	}
	reSum, err := roundTrip(t, rules).Recount(context.Background(), fromRows(pinnedDir), int64(len(pinnedDir)))
	if err != nil {
		t.Fatal(err)
	}
	checkRows(t, reSum, "3 reads/ERR{000001,000002,000003}/out.bam")
}

// Each product suffix on its own would fall below the cutoff. Together
// they form the largest group, by files or by bytes in the respective test.
func TestSelectWholeSuffixGroup(t *testing.T) {
	for _, tc := range []struct {
		files int
		size  int64
	}{{10, 1}, {2, 4}} {
		var rows []Example
		for i := range TemplateMaxRows {
			for j := range 11 {
				rows = append(rows, Example{Key: fmt.Sprintf("item%c-%02d.dat", 'a'+i, j), Size: 1})
			}
		}
		for _, suffix := range []string{"csv", "json", "log", "png"} {
			for j := range tc.files {
				rows = append(rows, Example{Key: fmt.Sprintf("product-%02d.%s", j, suffix), Size: tc.size})
			}
		}
		got, err := Compute(t.Context(), fromRows(rows))
		if err != nil {
			t.Fatal(err)
		}
		if got.Outside.Measure.Count != 11 || got.Matched.Count != int64(14*11+4*tc.files) {
			t.Errorf("%d files per suffix of %d bytes: covered %d, outside %d, want one 11-file group outside", tc.files, tc.size, got.Matched.Count, got.Outside.Measure.Count)
		}
	}
}

// Split just before the last value so a lane may never see the gap. Both
// counts know its size, and that a range of which more than a fifth is missing
// is no sequence.
func TestMissingCountAcrossLanes(t *testing.T) {
	const files = distinctCap + 1
	for _, missing := range []int{3, 64, 65, 4096, 4097} {
		last := strconv.Itoa(files + missing)
		for _, split := range []bool{false, true} {
			var a, b fieldCounter
			for i := 1; i < files; i++ {
				a.add(strconv.Itoa(i), true, files, 1)
			}
			if split {
				b.add(last, true, files, 1)
				a.merge(b)
			} else {
				a.add(last, true, files, 1)
			}
			stats := a.summary(Evidence{Type: "COUNTER", Min: "1", Max: last, Complete: true})
			if missing > 64 {
				if stats.Range != "" || stats.Missing != nil {
					t.Errorf("1..%s split=%v: %+v, want no claim", last, split, stats)
				}
				continue
			}
			if stats.Range != "incomplete" || stats.Missing == nil || *stats.Missing != int64(missing) || (len(stats.MissingExamples) == missing) != (missing <= gapNames) {
				t.Errorf("1..%s split=%v: %+v", last, split, stats)
			}
		}
	}
}

// rankGroups alone, for groups that all fit the answer: it orders them by
// their files. selectGroups does not call it for so few groups, and the
// answer lists rows in the order of their own files.
func TestRankFewGroups(t *testing.T) {
	rows := []Row{
		{Template: "a.csv", Measure: Measure{Count: 1, Size: 100}},
		{Template: "b.csv", Measure: Measure{Count: 2, Size: 1}},
		{Template: "b.json", Measure: Measure{Count: 2, Size: 1}},
	}
	groups := [][]int{{0}, {1, 2}}
	rankGroups(groups, rows, Measure{Count: 5, Size: 102})
	if groups[0][0] != 1 || groups[1][0] != 0 {
		t.Fatalf("groups ranked %v", groups)
	}
}

// Two rows of one template and equal measures stay in the order of their
// paths in the last slots too, so which one the title check keeps does not
// depend on the other rows. This many rows make the sort of those slots
// more than an insertion sort.
func TestRankRowsKeepsTiedRowsInPathOrder(t *testing.T) {
	measures := [][2]int64{{9, 6}, {4, 4}, {4, 7}, {9, 6}, {6, 7}, {2, 9}, {9, 9}, {3, 2}, {8, 5}, {1, 2}, {7, 1}, {8, 4},
		{2, 8}, {5, 2}, {1, 5}, {8, 9}, {6, 1}, {2, 9}, {6, 8}, {7, 1}, {8, 9}, {2, 7}, {1, 4}}
	var models []*model
	for i, m := range measures {
		row := Row{Template: fmt.Sprintf("r%02d.csv", i), Measure: Measure{Count: m[0], Size: m[1]}}
		models = append(models, &model{path: []rule{{Shape: fmt.Sprintf("p%02d", i)}}, row: row})
	}
	for _, shape := range []string{"a", "b"} {
		row := Row{Template: "twin.csv", Measure: Measure{Count: 4, Size: 6}}
		models = append(models, &model{path: []rule{{Shape: shape}}, row: row})
	}
	order := rankRows(models, Measure{Count: 1000, Size: 1000})
	a, b := slices.Index(order, len(measures)), slices.Index(order, len(measures)+1)
	if a < countFirst || b < a {
		t.Fatalf("tied rows ranked at %d and %d: %v", a, b, order)
	}
}

// A row of 257 files in a scope of 20,000 keeps its evidence of a range
// up to 320, of which four fifths are there, on any split.
func TestMissingCountWithinTheScopeBound(t *testing.T) {
	const scope = 20000
	for _, split := range []bool{false, true} {
		var a, b fieldCounter
		for i := 1; i <= distinctCap; i++ {
			a.add(strconv.Itoa(i), true, scope, 1)
		}
		if split {
			b.add("320", true, scope, 1)
			a.merge(b)
		} else {
			a.add("320", true, scope, 1)
		}
		stats := a.summary(Evidence{Type: "COUNTER", Min: "1", Max: "320", Complete: true})
		if stats.Missing == nil || *stats.Missing != 320-distinctCap-1 {
			t.Errorf("split=%v: %+v", split, stats)
		}
	}
}

// A row left out for a repeated title among the first twelve moves the
// boundary between the slots by files and those by share. The rows left
// are ranked again, so that the twelfth by files, which has the least
// share of them, is still shown.
func TestPublishAfterADroppedTitle(t *testing.T) {
	var models []*model
	add := func(template string, count, size int64) {
		row := Row{Template: template, Rule: &Predicate{}, Measure: Measure{Count: count, Size: size}}
		models = append(models, &model{row: row, group: tally{m: row.Measure}})
	}
	add("dup-{1}.dat", 200, 1000)
	add("dup-{1}.dat", 150, 1000)
	for i := range 10 {
		add(fmt.Sprintf("fam%c-{1}.dat", 'a'+i), int64(100-i), 1000)
	}
	add("x-{1}.log", 80, 80)
	for i := range 5 {
		add(fmt.Sprintf("big%c-{1}.bin", 'a'+i), 20, 1<<30)
	}
	r := Summary{Top: []Row{}}
	for _, m := range models {
		addM(&r.Total, m.row.Measure)
	}
	reasons := map[string]bool{}
	if err := publishRows(&r, &laneState{}, nil, nil, models, reasons); err != nil {
		t.Fatal(err)
	}
	// The twelfth row by files is published, last as the least in bytes.
	if !reasons["ambiguous_title"] || len(r.Top) != TemplateMaxRows || r.Top[TemplateMaxRows-1].Template != "x-{1}.log" {
		t.Fatalf("rows %v", templates(r.Top))
	}
}

// Each scanner class has a path spelling from its motivating inventory.
func TestLayoutTokens(t *testing.T) {
	for _, tc := range []struct {
		name  string
		dir   bool
		shape string
	}{
		{"year=2025", true, "year=@p"},
		{"f9", true, "f9"},
		{"7", true, "@n"},
		{"1.3.0-SNAPSHOT", true, "@n.@n.@n-SNAPSHOT"},
		{"2025", true, "@y"},
		{"20250301", true, "@D"},
		{"2025-03-01", true, "@d"},
		{"2025-03-01T02:00:00Z", true, "@t"},
		{"dump-2025-03-01T02:00:00.12Z.sql.gz", false, "dump-@t.sql.gz"},
		{"2025-03-01T02:00:00.12Z", false, "@t"},
		{"20250301-020000.sql.gz", false, "@l.sql.gz"},
		{"20250301T0200Z.log", false, "@t.log"},
		{"550e8400-e29b-41d4-a716-446655440000.bin", false, "@u.bin"},
		{"HG00096.GBR.test.bam", false, "@a@n.@C.test.bam"},
		{"ERR012345", false, "@a@n"},
		{"01 - Track 1.flac", false, "@n - Track @n.flac"},
		{"log.7449c28e.gz", false, "log.@h.gz"},
		{"log.deadbeef.gz", false, "log.deadbeef.gz"},
		{"chrom3.bam", false, "chrom@n.bam"},
		{"sfcWind", true, "sfcWind"},
		{"0.0.0", false, "@n.@n.@n"},
		{"results-68b9930a74962f3c42eee71f51e6dd2646269199", true, "results-@g"},
		{"results-test-e3952161090602b2b96dd729f604f8558e9b6e32", true, "results-test-@g"},
		{"results-68b9930", true, "results-@nb@n"},
		{"backup-a1b2c3d4", true, "backup-a1b2c3d4"},
		{"batch-cafe1234", true, "batch-cafe@n"},
		{"run-550e8400-e29b-41d4-a716-446655440000", true, "run-@u"},
		{"run-550E8400-E29B-41D4-A716-446655440000-attempt-1", true, "run-@u-attempt-@i"},
		{"results-" + strings.Repeat("0123456789abcdef", 4), true, "results-@g"},
		{"results-" + strings.Repeat("0123456789", 4), true, "results-@n"},
		{"log." + strings.Repeat("0123456789abcdef", 4) + ".gz", false, "log.@h.gz"},
		{"68b9930a74962f3c42eee71f51e6dd2646269199", true, "@h"},
		{"results-a1b2c3d4e5f6a7b8c9d0a1b2c3d4e5f6a7b8c9d0", true, "results-a1b2c3d4e5f6a7b8c9d0a1b2c3d4e5f6a7b8c9d0"},
	} {
		if got := strings.ReplaceAll(scanSegment(tc.name, tc.dir).shape, mark, "@"); got != tc.shape {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.shape)
		}
	}
}

func TestHeavyFileSurvivesUniformCutoff(t *testing.T) {
	sample := NewSampler(InferenceSampleK)
	for i := 0; i <= InferenceSampleK; i++ {
		item := sampleItem{x: Example{Key: fmt.Sprintf("key-%06d", i), Size: 1}}
		if i == InferenceSampleK {
			item.x.Size = 1 << 40
			item.hash[0] = 255
		}
		sample.addItem(item)
	}
	items, _, _, err := sample.training("", map[string]bool{})
	if err != nil || len(items) != InferenceSampleK || !slices.ContainsFunc(items, func(it sampleItem) bool { return it.x.Size == 1<<40 }) {
		t.Fatal("heavy file fell outside the sample", err)
	}
}

func TestFourMembersPerSuffixGroup(t *testing.T) {
	var rows []Row
	for _, ext := range []string{"bam", "csv", "tsv", "txt", "json"} {
		rows = append(rows, Row{Template: "file-{1}." + ext, Measure: Measure{Count: 2}})
	}
	groups := rowGroups(rows)
	if len(groups) != 2 || !slices.Equal(groups[0], []int{0, 1, 2, 3}) || !slices.Equal(groups[1], []int{4}) {
		t.Fatal(groups)
	}
}

func TestByteGate(t *testing.T) {
	for _, tc := range []struct {
		outside int64
		abstain bool
	}{{990, true}, {31, true}, {30, false}, {0, false}} {
		rows := []Example{{Key: "x01", Size: 3}, {Key: "x02", Size: 3}, {Key: "x03", Size: 4}, {Key: "manual", Size: tc.outside}}
		s, err := Compute(context.Background(), fromRows(rows))
		if err != nil || s.Abstain != tc.abstain || s.Matched.Size != 10 {
			t.Fatal(tc, s, err)
		}
	}
}

func TestTimestampEndpointsFollowInstants(t *testing.T) {
	earliest := "2024-01-02T00:00:00Z"
	latest := "2024-01-01T23:59:59-02:00"
	rows := []Example{{Key: earliest, Size: 1}, {Key: latest, Size: 1}, {Key: "2024-01-02T00:00:00.001Z", Size: 1}}
	result, err := Compute(context.Background(), fromRows(rows))
	if err != nil || len(result.Top) != 1 {
		t.Fatal(result, err)
	}
	f := result.Top[0].Fields[0]
	if f.Min != earliest || f.Max != latest || f.Statistics.Distinct != 3 {
		t.Fatal(f)
	}
}

func TestDirectoryCategoryAcrossTitles(t *testing.T) {
	var rows []Example
	for _, name := range []string{"The Long Harbor (2019)", "Night Shift Diner (2021)", "Quiet Rivers (2015)", "Glass Orchard (2022)", "Paper Lanterns (2018)"} {
		for _, file := range []string{"poster.jpg", "credits.txt"} {
			rows = append(rows, Example{Key: "TV/" + name + "/" + file, Size: 1})
		}
	}
	result, err := Compute(context.Background(), fromRows(rows))
	if err != nil || len(result.Top) != 2 || result.Outside.Measure.Count != 0 {
		t.Fatal(result, err)
	}
	for _, r := range result.Top {
		if r.Measure.Count != 5 || r.Fields[0].Statistics.Distinct != 5 {
			t.Fatal(r)
		}
	}
}

func TestSiblingWideningBeforeRecount(t *testing.T) {
	var sample sampleHeap
	for _, name := range []string{"part-01-20240301.csv", "part-02-20240302.csv", "part-01-20240301.json", "part-02-20240301.json"} {
		sample = append(sample, sampleItem{x: Example{Key: name, Size: 1}})
	}
	models, _ := discoverRefusing(sample, map[string]bool{}, nil)
	if len(models) != 2 {
		t.Fatal(len(models))
	}
	for _, m := range models {
		m.row.Rule = m.predicate()
	}
	widenSiblingFields(models)
	for _, m := range models {
		if strings.HasSuffix(m.path[0].Shape, ".json") && !m.row.Rule.Matches("part-09-20241231.json", 1) {
			t.Fatal(m.row.Rule)
		}
		if m.row.Rule.Matches("other-09-20241231.json", 1) {
			t.Fatal(m.row.Rule)
		}
	}
}

func TestAmbiguousTitleBeyondUnionBudget(t *testing.T) {
	pairs := [][2]string{{"12345", "67890"}, {"2024-10-01", "2024-11-02"}, {"550e8400-e29b-41d4-a716-446655440000", "550e8400-e29b-41d4-a716-446655440001"}}
	var rows []Example
	for _, a := range pairs {
		for _, b := range pairs {
			for _, c := range pairs {
				for _, d := range pairs {
					for i := range 2 {
						rows = append(rows, Example{Key: strings.Join([]string{a[i], b[i], c[i], d[i], "file"}, "/"), Size: 1})
					}
				}
			}
		}
	}
	result, err := Compute(context.Background(), fromRows(rows))
	// The 81 rows of file names share one title, of which the union budget
	// leaves the one of two files. The folders of a pair have shapes in common,
	// but of their 27 paths only the one of their own names is the same, so
	// they are no repeated folders.
	if err != nil || len(result.Top) != 1 || result.Top[0].Template != "{1}/{2}/{3}/{4}/file" || result.Top[0].Measure.Count != 2 ||
		result.Outside.Measure.Count != 160 || !slices.Contains(result.Inference.Reasons, "ambiguous_title") {
		t.Fatal(result, err)
	}
	if err := auditFolderSummary(result, fromRows(rows)); err != nil {
		t.Fatal(err)
	}

	// The pairs 12345/ and 67890/, 2024-10-01/ and 2024-11-02/, and the two
	// UUIDs each repeat a subtree of their own of 27 files, so each pair is a
	// repeated-folder candidate of the template {1}/{2}. An answer cannot tell
	// them apart, so the first ranked of them is the row of its 54 files and
	// the others leave their files to the rows of file names, of two files each.
	rows = nil
	for p, pair := range pairs {
		for _, folder := range pair {
			for k := range 27 {
				rows = append(rows, Example{Key: folder + "/" + word(100*p+k) + "." + word(1000+100*p+k), Size: 1})
			}
		}
	}
	result, err = Compute(context.Background(), fromRows(rows))
	if err != nil || len(result.Top) < 2 || result.Top[0].Template != "{1}/{2}" || result.Top[0].Measure.Count != 54 ||
		!slices.Contains(result.Inference.Reasons, "ambiguous_title") {
		t.Fatal(result, err)
	}
	for _, row := range result.Top[1:] {
		if row.Template == "{1}/{2}" || row.Measure.Count != 2 {
			t.Fatal(row)
		}
	}
	if err := auditFolderSummary(result, fromRows(rows)); err != nil {
		t.Fatal(err)
	}
}

func TestSparseVersionSiblings(t *testing.T) {
	var rows []Example
	for _, version := range []int{0, 3, 9, 39} {
		rows = append(rows, Example{Key: fmt.Sprintf("tool/1.%d.0/tool-1.%d.0.jar", version, version), Size: 1})
	}
	result, err := Compute(context.Background(), fromRows(rows))
	if err != nil || len(result.Top) != 1 {
		t.Fatal(result, err)
	}
	got := result.Top[0].Display()
	if got != "tool/1.{A=0,3,9,39}.0/tool-1.{=A}.0.jar" {
		t.Fatal(got)
	}
}

func TestLeafRunMatchesTokenizer(t *testing.T) {
	var run leafRun
	for _, s := range []string{
		"CC-MAIN-20200101010101-20200101020101-00000.warc.wat.gz",
		"CC-MAIN-20200101010101-20200101020101-00999.warc.wat.gz",
		"CC-MAIN-20200101010101-20200101020101-00a99.warc.wat.gz",
		"sub-00000_warc-12345.gz", "sub-00001_warc-12346.gz",
		"part-20231201.dat", "part-99999999.dat",
		"backup-20240315-999999.sql.gz", "backup-20240315-021500.sql.gz",
		"backup-18500101-999999.sql.gz", "backup-18500101-021500.sql.gz",
		"part-1900.dat", "part-9999.dat",
		"2001-01-99.txt", "2001-01-01.txt",
		"part-00000.waveform", "part-99999.waveform",
		"part-00000", "part-99999", "part-9999", "",
	} {
		if got, want := run.scan(s), scanSegment(s, false); !reflect.DeepEqual(got, want) {
			t.Fatalf("%q: cached %+v; tokenizer %+v", s, got, want)
		}
	}
}

func FuzzLeafRun(f *testing.F) {
	f.Add("CC-MAIN-20170522151715-20170522171715-", ".warc.wat.gz", uint8(5))
	f.Add("event-2020-01-01T10:30:00.", "Z.txt", uint8(5))
	f.Add("aaaaaaaa-aaaa-aaaa-aaaa-", ".uuid", uint8(12))

	f.Fuzz(func(t *testing.T, prefix, suffix string, width uint8) {
		if len(prefix)+len(suffix) > TemplateKeyBytes || strings.ContainsAny(prefix+suffix, "/\x00") {
			t.Skip()
		}

		var run leafRun
		for _, digit := range []string{"0", "2", "9"} {
			s := prefix + strings.Repeat(digit, int(width%32)) + suffix
			if got, want := run.scan(s), scanSegment(s, false); !reflect.DeepEqual(got, want) {
				t.Fatalf("%q: cached %+v; tokenizer %+v", s, got, want)
			}
		}
	})
}

func FuzzLeafRunTransitions(f *testing.F) {
	f.Add("backup-20240315-", ".sql.gz", "021500", "999999")
	f.Add("backup-18500101-", ".sql.gz", "021500", "999999")
	f.Add("part-", ".dat", "20240229", "99999999")
	f.Add("CC-MAIN-20170522151715-20170522171715-", ".warc.wat.gz", "00001", "00a99")

	f.Fuzz(func(t *testing.T, prefix, suffix, midA, midB string) {
		if len(prefix)+len(suffix)+max(len(midA), len(midB)) > TemplateKeyBytes ||
			strings.ContainsAny(prefix+suffix+midA+midB, "/\x00") {
			t.Skip()
		}

		var run leafRun
		for _, mid := range []string{midA, midB, "00000", "20240229", "021500", "99999", midA} {
			s := prefix + mid + suffix
			if len(s) > TemplateKeyBytes {
				continue
			}
			if got, want := run.scan(s), scanSegment(s, false); !reflect.DeepEqual(got, want) {
				t.Fatalf("%q: cached %+v; tokenizer %+v", s, got, want)
			}
		}
	})
}

func TestFilenameSiblings(t *testing.T) {
	var input []Example
	for n := 1; n <= 30; n++ {
		input = append(input, Example{Key: fmt.Sprintf("module_%d.py", n), Size: int64(n)})
	}
	for _, code := range []string{"A", "B", "C", "aa", "bb"} {
		for n := 1; n <= 2; n++ {
			input = append(input, Example{Key: fmt.Sprintf("sensor-%s-%04d.csv", code, n), Size: 1})
		}
	}
	for _, code := range []string{"AB", "CD"} {
		for n := range 2 {
			input = append(input, Example{Key: fmt.Sprintf("run-%02d/sensor-%s.csv", n, code), Size: 2})
		}
	}
	for n := 1; n <= 2; n++ {
		input = append(input, Example{Key: fmt.Sprintf("literal_%d.csv", n), Size: 1})
	}
	r, err := Compute(context.Background(), fromRows(input))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.AuditBucket(fromRows(input)); err != nil {
		t.Fatal(err)
	}
	if r.Outside.Measure.Count != 2 || len(r.Top) != 3 {
		t.Fatal(r.Outside, r.Top)
	}
	for _, row := range r.Top {
		switch row.Template {
		case "module_{1}.py":
			if row.Measure.Count != 30 || row.Measure.Size != 465 || row.Display() != "module_{1..30}.py" {
				t.Fatal(row)
			}
		case "sensor-{1}-{2}.csv":
			if row.Measure.Count != 10 || row.Display() != "sensor-{A,B,C,aa,bb}-{0001,0002}.csv" {
				t.Fatal(row)
			}
		case "run-{1}/sensor-{2}.csv":
			if row.Measure.Count != 4 || row.Fields[1].Codes != "AB,CD" {
				t.Fatal(row)
			}
		default:
			t.Fatal(row)
		}
	}
}

func TestNotableBranchOutsideFolderPreview(t *testing.T) {
	var input []Example
	for n := range 100 {
		input = append(input, Example{Key: fmt.Sprintf("main/item-%04d.bin", n), Size: 10})
	}
	for n := range 50 {
		input = append(input, Example{Key: fmt.Sprintf("a%03d/readme", n), Size: 1})
	}
	input = append(input, Example{Key: "zzzz/manual", Size: 100}, Example{Key: "zzzz/", Size: 0})
	r, err := Compute(context.Background(), fromRows(input))
	if err != nil {
		t.Fatal(err)
	}
	if !r.FoldersCapped || slices.ContainsFunc(r.Folders, func(f NamedMeasure) bool { return f.Name == "zzzz" }) || len(r.UncoveredBranches) != 1 {
		t.Fatal(r.Folders, r.UncoveredBranches)
	}
	hint := r.UncoveredBranches[0]
	if hint.Name != "zzzz" || hint.Total.Count != 2 || hint.Total.Size != 100 || hint.Covered != (Measure{}) || hint.ByteShare != 0 {
		t.Fatal(hint)
	}
}

func TestBranchHintBoundaries(t *testing.T) {
	branches := map[string]*branchTally{}
	for _, name := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		branches[name] = &branchTally{total: Measure{Size: 60}, matched: routeMeasures{{0, Measure{Size: 10}}}}
	}
	branches["mostly covered"] = &branchTally{total: Measure{Size: 150}, matched: routeMeasures{{0, Measure{Size: 101}}}}
	branches["larger child"] = &branchTally{total: Measure{Size: 200}, matched: routeMeasures{{0, Measure{Size: 149}}}}
	branches["too small"] = &branchTally{total: Measure{Size: 49}}
	branches["quarter covered"] = &branchTally{total: Measure{Size: 100}, matched: routeMeasures{{0, Measure{Size: 25}}}}
	hints := branchHints(Measure{Size: 1000}, branches, []int{0}, false)
	if len(hints) != 5 || hints[0].Name != "quarter covered" || hints[0].UnexplainedBytes != 75 || hints[0].ByteShare != 0.25 || hints[1].Name != "larger child" || hints[1].UnexplainedBytes != 51 || hints[2].Name != "a" || hints[4].Name != "c" || hints[4].UnexplainedBytes != 50 {
		t.Fatal(hints)
	}
}

// A byte gain may cost files. Reject it when the table would lose its
// repetition majority or the last row for another notable child.
func TestBranchSwapProtectsTable(t *testing.T) {
	rows := make([]Row, TemplateMaxRows+1)
	groups := make([][]int, len(rows))
	indexes := make([]int, len(rows))
	a, b := new(branchTally), new(branchTally)
	a.total.Size, b.total.Size = 1000, 100
	for i := range rows {
		groups[i] = []int{i}
		indexes[i] = i
		rows[i].Measure = Measure{Count: 10, Size: 10}
		a.matched.add(i, Measure{Size: 10})
	}
	last := len(rows) - 1
	rows[last].Measure = Measure{Count: 2, Size: 100}
	b.matched.add(last, Measure{Size: 100})
	a.matched[last] = routeMeasure{route: last}
	branches := map[string]*branchTally{"a": a, "b": b}
	for _, tc := range []struct {
		count int64
		swap  bool
	}{{250, true}, {270, false}} {
		selected := selectGroups(groups, rows, indexes, branches, Measure{Count: tc.count, Size: 1100})
		if slices.ContainsFunc(selected, func(g []int) bool { return g[0] == last }) != tc.swap {
			t.Fatal(tc, selected)
		}
	}
	c := new(branchTally)
	c.total.Size = 100
	c.matched.add(0, Measure{Size: 10})
	a.matched[0] = routeMeasure{route: 0}
	branches["c"] = c
	selected := selectGroups(groups, rows, indexes, branches, Measure{Count: 250, Size: 1200})
	if selected[0][0] != 0 || selected[1][0] != last {
		t.Fatal(selected)
	}
}

func TestCodesInSeparateFoldersStayLiteral(t *testing.T) {
	var input []Example
	for i, code := range []string{"m", "r"} {
		for n := range 3 {
			input = append(input, Example{Key: fmt.Sprintf("run-%02d/part-%s-%04d.gz", i, code, n), Size: int64(1 + i)})
		}
	}
	r, err := Compute(context.Background(), fromRows(input))
	if err != nil || len(r.Top) != 2 || r.Top[0].Measure.Count != 3 || r.Top[1].Measure.Count != 3 {
		t.Fatal(err, r.Top)
	}
	if err := r.AuditBucket(fromRows(input)); err != nil {
		t.Fatal(err)
	}
}

func TestComputeShowsRowForNotableBranch(t *testing.T) {
	var input []Example
	// These families fill the table before branch selection considers big/.
	for i, word := range strings.Fields("alpha bravo charlie delta echo foxtrot golf hotel india juliet kilo lima mike november oscar") {
		count, size := 100, int64(1)
		if i >= 12 {
			count, size = 20, 100
		}
		for n := range count {
			key := fmt.Sprintf("main/%s/%s-%04d.dat", word, word, n)
			input = append(input, Example{Key: key, Size: size})
		}
	}
	for n := range 4 {
		input = append(input, Example{Key: fmt.Sprintf("big/part-%04d.bin", n), Size: 250})
	}

	r, err := Compute(context.Background(), fromRows(input))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.AuditBucket(fromRows(input)); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(r.Top, func(row Row) bool { return strings.HasPrefix(row.Template, "big/") }) {
		t.Fatal("big/ has no displayed row")
	}
}

// Checkpoint folders with a rank and a shard number, __{rank}_{shard}.distcp,
// fold into one row whether there are 8 ranks, all of one digit, or 16.
func TestOneDigitRanksBesideShardsFold(t *testing.T) {
	var input []Example
	for _, run := range []struct {
		name  string
		ranks int
	}{{"small", 8}, {"large", 16}} {
		for step := range 3 {
			for rank := range run.ranks {
				for shard := range 16 {
					input = append(input, Example{Key: fmt.Sprintf("%s/step%04d/model/__%d_%d.distcp", run.name, step*500, rank, shard), Size: 100})
				}
			}
		}
	}
	slices.SortFunc(input, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
	r, err := Compute(context.Background(), fromRows(input))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.AuditBucket(fromRows(input)); err != nil {
		t.Fatal(err)
	}

	var got []string
	for _, row := range r.Top {
		got = append(got, fmt.Sprintf("%d %s", row.Measure.Count, row.Display()))
	}
	want := []string{
		"768 large/step{0000,0500,1000}/model/__{0..15}_{0..15}.distcp",
		"384 small/step{0000,0500,1000}/model/__{0..7}_{0..15}.distcp",
	}
	if !slices.Equal(got, want) || r.Outside.Measure.Count != 0 {
		t.Fatalf("rows:\n%s\nwant:\n%s\noutside %d", strings.Join(got, "\n"), strings.Join(want, "\n"), r.Outside.Measure.Count)
	}
}

// The prototype's full pinned inventory is larger than the scoped repository fixtures.
func TestGenomesRoot(t *testing.T) {
	path := os.Getenv("PATHSHAPE_GENOMES_TSV")
	if path == "" {
		t.Skip("set PATHSHAPE_GENOMES_TSV to a size-tab-key listing")
	}
	result, err := Compute(context.Background(), func(add func(string, int64) error) error {
		f, e := os.Open(path)
		if e != nil {
			return e
		}
		defer f.Close()
		lines := bufio.NewScanner(f)
		for lines.Scan() {
			raw, key, ok := strings.Cut(lines.Text(), "\t")
			if !ok {
				return fmt.Errorf("missing inventory key")
			}
			size, e := strconv.ParseInt(raw, 10, 64)
			if e != nil {
				return e
			}
			if e := add(key, size); e != nil {
				return e
			}
		}
		return lines.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Total.Count != 477714 {
		t.Fatalf("unexpected root inventory: %d files", result.Total.Count)
	}

	var table bytes.Buffer
	options := TableOptions{NextCommand: func(name string) string { return "pathshape g1k/" + name + "/" }}
	if err := WriteTable(&table, result, "g1k:", "fixture", options); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(table.String(), "\n")
	t.Log("\n" + table.String())
	for _, want := range []string{
		"  technical/ · 118663 files · 266.14 TB · 112.61 TB unexplained · rows explain 57.69% of its bytes. Summarize this folder alone to explore its patterns. pathshape g1k/technical/",
		"  phase1/ · 21748 files · 97.94 TB · 79.58 TB unexplained · rows explain 18.74% of its bytes. Summarize this folder alone to explore its patterns. pathshape g1k/phase1/",
		"  phase3/ · 280114 files · 259.07 TB · 59.33 TB unexplained · rows explain 77.10% of its bytes. Summarize this folder alone to explore its patterns. pathshape g1k/phase3/",
	} {
		if !slices.Contains(lines, want) {
			t.Errorf("missing recounted guidance %q", want)
		}
	}
}

func TestEverydayHumanNamesAndUnicodeStems(t *testing.T) {
	ctx := context.Background()

	t.Run("parenthesized_and_bracketed_counters", func(t *testing.T) {
		positive := []struct {
			name string
			fmt  string
			n    int
			want string
		}{
			{"parentheses", "Report (%d).pdf", 40, "Report ({1..40}).pdf"},
			{"square_brackets", "doc [%d].txt", 12, "doc [{1..12}].txt"},
		}
		for _, tc := range positive {
			var rows []Example
			for i := 1; i <= tc.n; i++ {
				rows = append(rows, Example{Key: fmt.Sprintf(tc.fmt, i), Size: 100})
			}
			sum, err := Compute(ctx, fromRows(rows))
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			if sum.Abstain || len(sum.Top) != 1 || sum.Top[0].Measure.Count != int64(tc.n) || sum.Outside.Measure.Count != 0 {
				t.Fatalf("%s: unexpected summary: abstain=%v top=%d outside=%d", tc.name, sum.Abstain, len(sum.Top), sum.Outside.Measure.Count)
			}
			if got := sum.Top[0].Display(); got != tc.want {
				t.Fatalf("%s: display=%q, want %q", tc.name, got, tc.want)
			}
			verifyOracle(t, rows)
		}

		// Negative cases must stay literal rather than generalizing via bracketCounter.
		negative := []struct {
			name string
			keys []string
		}{
			{"single_parenthesized_file", []string{"Report (1).pdf"}},
			{"attached_brackets", []string{"run(001).txt", "run(002).txt", "run(003).txt", "run(004).txt"}},
			{"mismatched_brackets", []string{"doc (1].txt", "doc (2].txt", "doc (3].txt", "doc (4].txt"}},
			{"adjoining_letter", []string{"doc (1)a.txt", "doc (2)a.txt", "doc (3)a.txt", "doc (4)a.txt"}},
			{"directory_titles", []string{
				"Glass Orchard (2020)/a.txt",
				"Glass Orchard (2021)/b.txt",
				"Glass Orchard (2022)/c.txt",
				"Glass Orchard (2023)/d.txt",
			}},
		}
		for _, tc := range negative {
			var rows []Example
			for _, k := range tc.keys {
				rows = append(rows, Example{Key: k, Size: 100})
			}
			sum, err := Compute(ctx, fromRows(rows))
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			if !sum.Abstain || len(sum.Top) != 0 {
				t.Fatalf("%s: expected abstain with 0 patterns, got abstain=%v top=%d", tc.name, sum.Abstain, len(sum.Top))
			}
			verifyOracle(t, rows)
		}
	})

	t.Run("unicode_stems_before_digits", func(t *testing.T) {
		cases := []struct {
			name string
			fmt  string
			n    int
			want string
		}{
			{"cyrillic", "фото%03d.jpg", 20, "фото{001..020}.jpg"},
			{"cjk", "写真%02d.png", 15, "写真{01..15}.png"},
			{"accented", "café%d.pdf", 12, "café{1..12}.pdf"},
		}
		for _, tc := range cases {
			var rows []Example
			for i := 1; i <= tc.n; i++ {
				rows = append(rows, Example{Key: fmt.Sprintf(tc.fmt, i), Size: 100})
			}
			sum, err := Compute(ctx, fromRows(rows))
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			if sum.Abstain || len(sum.Top) != 1 || sum.Top[0].Measure.Count != int64(tc.n) || sum.Outside.Measure.Count != 0 {
				t.Fatalf("%s: abstain=%v top=%d outside=%d", tc.name, sum.Abstain, len(sum.Top), sum.Outside.Measure.Count)
			}
			if got := sum.Top[0].Display(); got != tc.want {
				t.Fatalf("%s: display=%q, want %q", tc.name, got, tc.want)
			}
			verifyOracle(t, rows)
		}
	})

	t.Run("single_digit_folder_counters_with_wide_siblings", func(t *testing.T) {
		var rows []Example
		for i := 1; i <= 30; i++ {
			rows = append(rows, Example{Key: fmt.Sprintf("day%d/data.csv", i), Size: 100})
		}
		sum, err := Compute(ctx, fromRows(rows))
		if err != nil {
			t.Fatal(err)
		}
		if sum.Abstain || len(sum.Top) != 1 || sum.Top[0].Measure.Count != 30 || sum.Outside.Measure.Count != 0 {
			t.Fatalf("day1..day30: abstain=%v top=%d outside=%d", sum.Abstain, len(sum.Top), sum.Outside.Measure.Count)
		}
		if got := sum.Top[0].Display(); got != "day{1..30}/data.csv" {
			t.Fatalf("display=%q, want day{1..30}/data.csv", got)
		}
		verifyOracle(t, rows)

		// Without wide siblings, a lone sub-v2 folder stays literal.
		single, err := Compute(ctx, fromRows([]Example{
			{Key: "sub-v2/part-01.csv", Size: 100},
			{Key: "sub-v2/part-02.csv", Size: 100},
			{Key: "sub-v2/part-03.csv", Size: 100},
		}))
		if err != nil {
			t.Fatal(err)
		}
		if len(single.Top) != 1 || single.Top[0].Display() != "sub-v2/part-{01,02,03}.csv" {
			t.Fatalf("lone sub-v2 did not stay literal: %+v", single.Top)
		}

		// Corroborated day1..day9 beside day10..day30 must not inflate literal
		// sibling counts into a category for unrelated folders (docs, notes).
		mixed := slices.Clone(rows)
		for _, dir := range []string{"docs", "notes"} {
			for i := 1; i <= 5; i++ {
				mixed = append(mixed, Example{Key: fmt.Sprintf("%s/item_%02d.txt", dir, i), Size: 100})
			}
		}
		mixedSum, err := Compute(ctx, fromRows(mixed))
		if err != nil {
			t.Fatal(err)
		}
		gotMixed := rowTitles(mixedSum)
		for _, want := range []string{"30 day{1..30}/data.csv", "5 docs/item_{01..05}.txt", "5 notes/item_{01..05}.txt"} {
			if !slices.Contains(gotMixed, want) {
				t.Fatalf("mixed day1..30 + docs/notes missing %q: %v", want, gotMixed)
			}
		}
		verifyOracle(t, mixed)

		// Compound multi-token single-digit folders corroborated by wide siblings.
		var compound []Example
		for _, run := range []int{1, 10} {
			for _, day := range []int{1, 2, 10, 11, 12} {
				compound = append(compound, Example{Key: fmt.Sprintf("run%d_day%d/out.parquet", run, day), Size: 100})
			}
		}
		compSum, err := Compute(ctx, fromRows(compound))
		if err != nil {
			t.Fatal(err)
		}
		if compSum.Abstain || len(compSum.Top) != 1 || compSum.Top[0].Display() != "run{1,10}_day{1,2,10,11,12}/out.parquet" {
			t.Fatalf("compound single-digit dirs: abstain=%v rows=%v", compSum.Abstain, rowTitles(compSum))
		}
		verifyOracle(t, compound)

		// Mid-word (prmax1day..prmax30day) and leading (4ppm, 16ppm) single-digit
		// folder counters also merge when corroborated by multi-digit siblings.
		var midLead []Example
		for _, d := range []int{1, 5, 10, 20, 30} {
			for i := 1; i <= 3; i++ {
				midLead = append(midLead, Example{Key: fmt.Sprintf("prmax%dday/tile_%02d.nc", d, i), Size: 100})
			}
		}
		for _, ppm := range []int{4, 16} {
			for i := 1; i <= 3; i++ {
				midLead = append(midLead, Example{Key: fmt.Sprintf("%dppm/sample_%02d.dat", ppm, i), Size: 100})
			}
		}
		mlSum, err := Compute(ctx, fromRows(midLead))
		if err != nil {
			t.Fatal(err)
		}
		gotML := rowTitles(mlSum)
		for _, want := range []string{"15 prmax{1,5,10,20,30}day/tile_{01,02,03}.nc", "6 {4,16}ppm/sample_{01,02,03}.dat"} {
			if !slices.Contains(gotML, want) {
				t.Fatalf("mid-word/leading single-digit dirs missing %q: %v", want, gotML)
			}
		}
		verifyOracle(t, midLead)
	})
}

func TestSampleLimitBoundaryHasNoCliff(t *testing.T) {
	ctx := context.Background()
	dirs := []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot"}
	build := func(extra int) []Example {
		var out []Example
		for _, d := range dirs {
			for i := range 6 {
				out = append(out, Example{Key: fmt.Sprintf("regions/%s/summary_%02d.parquet", d, i), Size: 100})
			}
		}
		for i := range extra {
			out = append(out, Example{Key: fmt.Sprintf("events/batch-%06d.json", i), Size: 100})
		}
		return out
	}

	const sampleK = 256
	for _, total := range []int{sampleK - 1, sampleK, sampleK + 1, sampleK + 20} {
		rows := build(total - len(dirs)*6)
		s := NewSampler(sampleK)
		for _, r := range rows {
			if err := s.Add(r.Key, r.Size); err != nil {
				t.Fatal(err)
			}
		}
		rules, err := Learn(ctx, s, "")
		if err != nil {
			t.Fatal(err)
		}
		sum, err := rules.Recount(ctx, fromRows(rows), int64(len(rows)))
		if err != nil {
			t.Fatal(err)
		}
		if sum.Abstain || len(sum.Top) != 2 || sum.Outside.Measure.Count != 0 {
			t.Fatalf("total=%d (sampleK=%d): abstain=%v top=%d outside=%d (want 2 rows, 0 outside)", total, sampleK, sum.Abstain, len(sum.Top), sum.Outside.Measure.Count)
		}
	}
}

// Writers put counters after punctuation other than a space, underscore,
// hyphen or period: Airflow names its task logs attempt=1.log by default.
func TestCountersAfterEverySeparator(t *testing.T) {
	for _, sep := range []string{" ", "_", "-", ".", "=", "@", "+", "~", ",", "#"} {
		t.Run(sep, func(t *testing.T) {
			for _, tc := range []struct {
				format string
				n      int
				want   string
			}{
				{"logs/item%s%d.log", 3, "3 logs/item%s{1,2,3}.log"},
				{"logs/item%s%02d.log", 40, "40 logs/item%s{01..40}.log"},
				// Five digits after a separator take the leafRun fast path.
				{"logs/item%s%05d.log", 40, "40 logs/item%s{00001..00040}.log"},
			} {
				var in []Example
				for i := range tc.n {
					in = append(in, Example{Key: fmt.Sprintf(tc.format, sep, i+1), Size: 10})
				}
				checkRows(t, checkedSummary(t, in), fmt.Sprintf(tc.want, sep))
				verifyOracle(t, in)
			}
		})
	}

	var logs []Example
	for _, task := range []string{"extract", "load", "transform"} {
		for _, day := range []string{"01", "02", "03"} {
			for attempt := range 3 {
				logs = append(logs, Example{Key: fmt.Sprintf("dag_id=etl/run_id=scheduled__2026-02-%sT00:00:00+00:00/task_id=%s/attempt=%d.log", day, task, attempt+1), Size: 10})
			}
		}
	}
	if s := checkedSummary(t, logs); len(s.Top) != 1 || s.Top[0].Measure.Count != 27 {
		t.Fatalf("Airflow task logs: rows %v", rowTitles(s))
	}
	verifyOracle(t, logs)

	// Two one-digit values with no wider one stay apart, as after any separator.
	pair := keysOf("a/mode=1.log", "b/mode=1.log", "a/mode=2.log")
	if s := checkedSummary(t, pair); len(s.Top) != 0 && strings.Contains(s.Top[0].Template, "mode={") {
		t.Fatalf("two digits opened a counter: %v", rowTitles(s))
	}
}

// Folders that hold one structure are one row, however their names are
// spelled. Training runs, tables and hosts are named by people, who mix
// hyphens, digits and words among names that mean the same kind of thing.
func TestFoldersAlikeInsideUnderUnlikeNames(t *testing.T) {
	runs := []string{"llama-7b-lr3e-4", "llama-7b-lr1e-4", "qwen-ft-v2", "baseline", "ablation_nodrop"}
	run := func(name string) []Example {
		var in []Example
		for step := range 12 {
			dir := fmt.Sprintf("runs/%s/checkpoint-%d/", name, 500*(step+1))
			for shard := range 4 {
				in = append(in, Example{Key: fmt.Sprintf("%smodel-%05d.safetensors", dir, shard+1), Size: 1000})
			}
			in = append(in, Example{Key: dir + "optimizer.pt", Size: 900}, Example{Key: dir + "config.json", Size: 1})
		}
		return in
	}

	t.Run("runs", func(t *testing.T) {
		var in []Example
		for _, name := range runs {
			in = append(in, run(name)...)
		}
		s := checkedSummary(t, in)
		var counts []int64
		for _, row := range s.Top {
			if row.Rule.Segments[1].Category != anyCategory {
				t.Fatalf("rows %v", rowTitles(s))
			}
			counts = append(counts, row.Measure.Count)
		}
		if !slices.Equal(counts, []int64{240, 60, 60}) {
			t.Fatalf("rows %v", rowTitles(s))
		}

		// The rules survive storage and take a run they never saw, but no
		// date, number or id beside the runs.
		rules := roundTrip(t, learnAll(t, in))
		grown := slices.Concat(in, run("mistral.v0+rope"), run("2026-01-01"), run("20"), run("9b7e021f55"))
		slices.SortFunc(grown, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
		again, err := rules.Recount(t.Context(), fromRows(grown), UnknownCount)
		if err != nil {
			t.Fatal(err)
		}
		if again.Matched.Count != 6*72 || again.Outside.Measure.Count != 3*72 {
			t.Fatalf("matched %d, outside %d", again.Matched.Count, again.Outside.Measure.Count)
		}
	})

	t.Run("one_varied_file_name_each", func(t *testing.T) {
		var in []Example
		for _, table := range []string{"orders", "raw_events_v2", "crm-contacts", "dim.customer", "2025_backfill", "stgPayments"} {
			for day := range 9 {
				for p := range 3 {
					in = append(in, Example{Key: fmt.Sprintf("lake/%s/day=2026-01-%02d/part-%d.parquet", table, day+1, p), Size: 10})
				}
			}
		}
		if s := checkedSummary(t, in); len(s.Top) != 1 || s.Top[0].Measure.Count != 6*27 {
			t.Fatalf("rows %v", rowTitles(s))
		}
	})

	// Names that a spelling already groups keep what it says of them.
	t.Run("spelled_in_families", func(t *testing.T) {
		var folders []string
		for _, kind := range []string{"alpha", "beta-x", "gamma.y"} {
			for n := range 4 {
				folders = append(folders, fmt.Sprintf("d/%s-%02d", kind, n+10))
			}
		}
		s := checkedSummary(t, filesUnder(folders, "a.txt", "b.txt"))
		checkRows(t, s,
			"4 d/alpha-{10,11,12,13}/a.txt", "4 d/alpha-{10,11,12,13}/b.txt",
			"4 d/beta-x-{10,11,12,13}/a.txt", "4 d/beta-x-{10,11,12,13}/b.txt",
			"4 d/gamma.y-{10,11,12,13}/a.txt", "4 d/gamma.y-{10,11,12,13}/b.txt")
	})

	// Unlike folders stay apart, though their names are spelled apart too.
	t.Run("unlike_inside", func(t *testing.T) {
		in := slices.Concat(
			filesUnder([]string{"d/llama-7b-lr3e-4"}, "f-01.txt", "f-02.txt", "g-01.csv", "g-02.csv"),
			filesUnder([]string{"d/baseline"}, "p-01.png", "p-02.png", "q-01.gif", "q-02.gif"),
			filesUnder([]string{"d/qwen-ft-v2"}, "r-01.zip", "r-02.zip", "s-01.tar", "s-02.tar"),
			filesUnder([]string{"d/ablation_x"}, "t-01.log", "t-02.log", "u-01.xml", "u-02.xml"))
		for _, row := range checkedSummary(t, in).Top {
			if row.Rule.Segments[1].Category == anyCategory {
				t.Fatalf("joined unlike folders: %s", row.Template)
			}
		}
	})

	// Unrelated monorepo directories sharing only static boilerplate files
	// (README.md and Makefile) must not collapse into anyCategory.
	t.Run("boilerplate_monorepo_stays_apart", func(t *testing.T) {
		in := slices.Concat(
			filesUnder([]string{"repo/src"}, "README.md", "Makefile", "main.go", "server.go"),
			filesUnder([]string{"repo/docs"}, "README.md", "Makefile", "guide.md", "faq.md"),
			filesUnder([]string{"repo/api-v2"}, "README.md", "Makefile", "schema.yaml", "client.ts"),
			filesUnder([]string{"repo/web.client"}, "README.md", "Makefile", "index.html", "app.css"),
		)
		for _, row := range checkedSummary(t, in).Top {
			if len(row.Rule.Segments) > 1 && row.Rule.Segments[1].Category == anyCategory {
				t.Fatalf("merged unrelated monorepo directories on boilerplate: %s", row.Template)
			}
		}
	})

	// Unrelated folders with many unique files sharing only a tiny metadata
	// shape must not merge by distinct shape count alone.
	t.Run("file_share_guards_against_single_shared_shape", func(t *testing.T) {
		var in []Example
		for i := range 20 {
			in = append(in,
				Example{Key: fmt.Sprintf("root/src/pkg/mod_%02d.go", i), Size: 100},
				Example{Key: fmt.Sprintf("root/assets-cdn/img/pic_%02d.jpg", i), Size: 100},
				Example{Key: fmt.Sprintf("root/db.backups/dump/tbl_%02d.sql", i), Size: 100},
			)
		}
		for _, dir := range []string{"src", "assets-cdn", "db.backups"} {
			in = append(in, Example{Key: fmt.Sprintf("root/%s/meta/2026-01-01/check-01.txt", dir), Size: 10})
		}
		for _, row := range checkedSummary(t, in).Top {
			if len(row.Rule.Segments) > 1 && row.Rule.Segments[1].Category == anyCategory {
				t.Fatalf("merged unrelated folders on tiny shared metadata file: %s", row.Template)
			}
		}
	})

	// Replay accepts short ordinary names that happen to be hex (cafe, feed, f1)
	// when no hex shards exist, while rejecting hidden directories (.git, .cache).
	t.Run("replay_short_hex_words_and_dotfiles", func(t *testing.T) {
		var in []Example
		for _, name := range runs {
			in = append(in, run(name)...)
		}
		rules := roundTrip(t, learnAll(t, in))
		grown := slices.Concat(in, run("cafe"), run("feed"), run("f1"), run(".git"), run(".cache"))
		slices.SortFunc(grown, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
		again, err := rules.Recount(t.Context(), fromRows(grown), UnknownCount)
		if err != nil {
			t.Fatal(err)
		}
		if again.Matched.Count != 8*72 || again.Outside.Measure.Count != 2*72 {
			t.Fatalf("matched %d (want %d), outside %d (want %d)", again.Matched.Count, 8*72, again.Outside.Measure.Count, 2*72)
		}
	})

	// In claimOrder, narrower rules (scanner, category, and ID families) beat
	// anyCategory so anyCategory cannot steal files from sibling ID families.
	t.Run("claim_order_ranks_any_after_narrower_rules", func(t *testing.T) {
		pAny := &Predicate{Segments: []SegmentRule{{Shape: "d"}, {Shape: markCategory, Category: anyCategory}, {Shape: "a.txt"}}, Fixed: []string{""}}
		pWords := &Predicate{Segments: []SegmentRule{{Shape: "d"}, {Shape: markCategory, Category: "words"}, {Shape: "a.txt"}}, Fixed: []string{""}}
		pRun := &Predicate{Segments: []SegmentRule{{Shape: "d"}, {Shape: "run-" + markNumberRoute}, {Shape: "a.txt"}}, Fixed: []string{""}}
		pID := &Predicate{Segments: []SegmentRule{{Shape: "d"}, {Shape: idMark, IDWidths: "10"}, {Shape: "a.txt"}}, Fixed: []string{""}}
		claims := claimOrder([]*Predicate{pAny, pWords, pRun, pID})
		if last := claims[len(claims)-1]; last.index != 0 {
			t.Fatalf("expected anyCategory predicate (index 0) last in claimOrder, got order %v", claims)
		}
	})
}
