// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The pinned TSV inventories contain size and key, separated by the first tab.
func TestPinnedTables(t *testing.T) {
	replayed := map[string]bool{}
	run := func(name string, replay func(*testing.T)) {
		replayed[name+".txt"] = true
		t.Run(name, replay)
	}

	for _, name := range []string{"1000G_2504_high_coverage", "data", "release", "bids", "cmip6"} {
		run(name, func(t *testing.T) {
			checkTable(t, name, tsvScan(name), TableOptions{})
		})
	}
	// At 80 columns, matching narrow-terminal output.
	for _, name := range []string{"1000G_2504_high_coverage", "release"} {
		options := TableOptions{Width: 80, NextCommand: func(prefix string) string { return "pathshape " + name + "/" + prefix }}
		run(name+".80", func(t *testing.T) {
			checkTable(t, name+".80", tsvScan(name), options)
		})
	}

	// Large inventories use the prototype's recounted answer as renderer input.
	for _, name := range []string{"all", "phase3", "pilot_data", "technical", "ml"} {
		run(name, func(t *testing.T) {
			checkRenderedTable(t, name, pinnedSummary(t, name), TableOptions{Filesystem: name == "ml"})
		})
	}

	run("reserve", func(t *testing.T) {
		checkTable(t, "reserve", func(add func(string, int64) error) error {
			for i := range 66000 {
				if err := add(fmt.Sprintf("part-%06d.csv", i), 1); err != nil {
					return err
				}
			}
			// Both hashes start with ffff, beyond this inventory's uniform sample.
			for _, name := range []string{"heavy-00023753.bin", "heavy-00106842.bin"} {
				if err := add(name, 999999); err != nil {
					return err
				}
			}
			return nil
		}, TableOptions{})
	})
	run("suffix", func(t *testing.T) {
		var rows []Example
		for _, ext := range []string{"bam", "csv", "tsv", "txt", "json"} {
			for n := 10; n < 14; n++ {
				rows = append(rows, Example{Key: fmt.Sprintf("part-%02d.%s", n, ext), Size: 1})
			}
		}
		checkTable(t, "suffix", fromRows(rows), TableOptions{})
	})

	tables, err := filepath.Glob("testdata/tables/*.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		if !replayed[filepath.Base(table)] {
			t.Errorf("no replay for %s", table)
		}
	}
}

// pinnedSummary is the recounted answer pinned as testdata/inputs/NAME.json.gz.
func pinnedSummary(t *testing.T, name string) Summary {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "inputs", name+".json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	var legacy struct {
		Summary
		LegacyOutside *OutsideSummary `json:"without_template"`
	}
	if err := json.NewDecoder(z).Decode(&legacy); err != nil {
		t.Fatal(err)
	}
	summary := legacy.Summary
	if legacy.LegacyOutside != nil {
		summary.Outside = *legacy.LegacyOutside
	}
	summary.Matched = Measure{Count: summary.Total.Count - summary.Outside.Measure.Count, Size: summary.Total.Size - summary.Outside.Measure.Size}
	numberGroups(summary.Top) // The prototype answer predates numbered groups.
	return summary
}

// tsvScan reads the pinned inventory name: size and key on each line,
// separated by the first tab.
func tsvScan(name string) Scan {
	return func(add func(string, int64) error) error {
		f, err := os.Open(filepath.Join("testdata", "inputs", name+".tsv.gz"))
		if err != nil {
			return err
		}
		defer f.Close()
		z, err := gzip.NewReader(f)
		if err != nil {
			return err
		}
		defer z.Close()
		lines := bufio.NewScanner(z)
		for lines.Scan() {
			raw, key, ok := strings.Cut(lines.Text(), "\t")
			if !ok {
				return fmt.Errorf("missing key")
			}
			n, err := strconv.ParseInt(raw, 10, 64)
			if err != nil {
				return err
			}
			if err := add(key, n); err != nil {
				return err
			}
		}
		return lines.Err()
	}
}

func checkTable(t *testing.T, name string, scan Scan, options TableOptions) {
	t.Helper()
	summary, err := Compute(context.Background(), scan)
	if err != nil {
		t.Fatal(err)
	}
	checkRenderedTable(t, name, summary, options)
}

func checkRenderedTable(t *testing.T, name string, summary Summary, options TableOptions) {
	t.Helper()
	bare := regexp.MustCompile(`^\{[^{} ·]+\.\.[^{} ·]+\}$`)
	for _, row := range summary.Top {
		for _, field := range row.Fields {
			st := field.Statistics
			if st == nil {
				t.Fatalf("%s lacks field statistics", row.Template)
			}
			if st.Distinct > 0 && st.Distinct <= 4 || (field.Type == "COUNTER" || field.Type == "YEAR") && st.Range != "complete" {
				field.SameAsField = 0
				position := Row{Template: "{1}", Fields: []Evidence{field}}
				if title := position.Display(); bare.MatchString(title) {
					t.Fatalf("%s field %d printed %s", row.Template, field.Position, title)
				}
			}
		}
	}
	var got bytes.Buffer
	label, _, _ := strings.Cut(name, ".")
	if err := WriteTable(&got, summary, label, "fixture", options); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("testdata", "tables", name+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), want) {
		if os.Getenv("PATHSHAPE_UPDATE_TABLES") != "" {
			if err := os.WriteFile(filepath.Join("testdata", "tables", name+".txt"), got.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
			return
		}
		t.Errorf("table changed:\n%s", got.String())
	}
}

// numberGroups gives each row the number of its group in rowGroups, from 1.
func numberGroups(rows []Row) {
	for g, members := range rowGroups(rows) {
		for _, i := range members {
			rows[i].Group = g + 1
		}
	}
}

// The layout fixtures are small invented listings, each shaped like a
// kind of folder found in real listings (the widths, the cardinalities,
// the fan-out, the mix of families and the stray files), with the table
// the engine gives for it. testdata/layouts/NAME.tsv holds the listing,
// size and key on each line separated by the first tab, and NAME.txt the
// table. Every name in them is invented. TestGenerateLayoutFixtures
// writes the listings from layoutFixtures with the seed layoutSeed;
// TestLayoutFixtures replays them, checks every count against an
// independent replay of the rules, and compares the tables. Set
// PATHSHAPE_UPDATE_TABLES to rewrite a table that changed, and review it.
const layoutSeed = 20261214

// layoutFixture is one fixture: what it stands for and its listing.
type layoutFixture struct {
	name, about string
	keys        func(r *rand.Rand) []Example
}

// crockford is the alphabet of the ids of chunked array stores.
const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

func randomID(r *rand.Rand, alphabet string, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = alphabet[r.IntN(len(alphabet))]
	}
	return string(b)
}

// sized gives each key a size drawn around mean.
func sized(r *rand.Rand, mean int64, keys ...string) []Example {
	out := make([]Example, len(keys))
	for i, k := range keys {
		out[i] = Example{Key: k, Size: mean/2 + r.Int64N(mean+1)}
	}
	return out
}

// Invented words: place-like names, codes and variables. None is a real
// dataset's.
var (
	towns    = []string{"Amberley", "Brookmere", "Calderton", "Dunmore", "Eastvale", "Fernhill", "Glenrock", "Harrowby", "Ivybridge", "Juniper Bay", "Kestrel", "Larchmont", "Millbrook", "Northam", "Oakhurst", "Pinecrest", "Quarry Hill", "Ravensworth", "Stonegate", "Thornbury", "Upton Vale", "Westmere"}
	codes    = []string{"AUT", "BEL", "CHE", "DEU", "DNK", "ESP", "EST", "FIN", "FRA", "GRC", "HRV", "HUN", "IRL", "ITA", "LTU", "LUX", "LVA", "NLD", "NOR", "POL", "PRT", "SVK", "SVN", "SWE"}
	states   = []string{"AK", "AL", "AZ", "CA", "CO", "FL", "GA", "ID", "KS", "MN", "NM", "OR", "TX", "UT", "WA"}
	weather  = []string{"tas", "pr", "huss", "rsds", "sfcwind", "tasmax", "tasmin"}
	families = []string{"KB", "LM", "QR", "TV", "WX", "ZP", "MN", "DF"}
)

var layoutFixtures = []layoutFixture{
	{"opaque-ids", "a chunked array store: chunk, manifest and snapshot files named by 20-character ids in a non-hexadecimal alphabet, beside a few fixed names", func(r *rand.Rand) []Example {
		var keys []Example
		keys = append(keys, sized(r, 400, "repo", "config.yaml", "refs/branch.main/ref.json")...)
		for range 60 {
			keys = append(keys, sized(r, 2_000_000, "chunks/"+randomID(r, crockford, 20))...)
		}
		for _, dir := range []string{"manifests", "snapshots", "transactions"} {
			for range 8 {
				keys = append(keys, sized(r, 9_000, dir+"/"+randomID(r, crockford, 20))...)
			}
		}
		return keys
	}},
	{"opaque-ids-near-miss", "four id-like names and four words: too few distinct values to call a family, so no row", func(r *rand.Rand) []Example {
		var keys []Example
		for range 4 {
			keys = append(keys, sized(r, 1000, "store/"+randomID(r, crockford, 20))...)
		}
		keys = append(keys, sized(r, 300, "store/config", "store/HEAD", "store/notes", "store/index")...)
		return keys
	}},
	{"short-hex-ids", "files named by three hexadecimal digits of one width (cell ids), some all digits, some with letters and some letters alone, one family", func(r *rand.Rand) []Example {
		var keys []Example
		seen := map[string]bool{}
		for len(keys) < 48 {
			id := randomID(r, "0123456789abcdef", 3)
			if !seen[id] {
				seen[id] = true
				keys = append(keys, sized(r, 50_000, "cells/"+id+"_footprints.fgb")...)
			}
		}
		return keys
	}},
	{"tile-ids", "tiles named by a two-digit zone and three letters, as grid tiles are, with a date", func(r *rand.Rand) []Example {
		var keys []Example
		for range 40 {
			tile := fmt.Sprintf("%02d%s", 1+r.IntN(60), randomID(r, "CDEFGHJKLMNPQRSTUVWX", 3))
			keys = append(keys, sized(r, 80_000_000, fmt.Sprintf("tiles/%s_2025%02d%02d_B04.tif", tile, 1+r.IntN(12), 1+r.IntN(28)))...)
		}
		return keys
	}},
	{"one-digit-folders", "chunk coordinates as one-digit folders under each variable of an array store, beside its metadata files", func(r *rand.Rand) []Example {
		var keys []Example
		keys = append(keys, sized(r, 900, "zarr.json")...)
		for _, v := range []string{"tas", "pr"} {
			keys = append(keys, sized(r, 900, v+"/zarr.json")...)
			for a := range 4 {
				for b := range 3 {
					for c := range 5 {
						keys = append(keys, sized(r, 1_500_000, fmt.Sprintf("%s/c/%d/%d/%d", v, a, b, c))...)
					}
				}
			}
		}
		return keys
	}},
	{"pyramid-levels", "levels of an image pyramid as one-digit folders, each with a tile grid", func(r *rand.Rand) []Example {
		var keys []Example
		for level := range 5 {
			n := 1 << level
			for x := range n {
				for y := range min(n, 4) {
					keys = append(keys, sized(r, 20_000, fmt.Sprintf("%d/%d/%d.png", level, x, y))...)
				}
			}
		}
		return keys
	}},
	{"number-widths", "numbers that change width along a family (R8 beside R12, res1km beside res16km) and one-digit codes in words (M1 to M5)", func(r *rand.Rand) []Example {
		var keys []Example
		for row := 7; row <= 12; row++ {
			for col := 1; col <= 4; col++ {
				keys = append(keys, sized(r, 4_000_000, fmt.Sprintf("grid/mosaic_R%d_C%d.tif", row, col))...)
			}
		}
		for _, res := range []int{1, 2, 4, 8, 16, 32} {
			keys = append(keys, sized(r, 9_000_000, fmt.Sprintf("masks/mask_res%dkm.nc", res))...)
		}
		for m := 1; m <= 5; m++ {
			keys = append(keys, sized(r, 5_000_000, fmt.Sprintf("models/Run2021-M%d_cog.tif", m))...)
		}
		return keys
	}},
	{"one-digit-near-miss", "one-digit numbers that take two values only stay literal: two numbered folders, two parts (three make a field: one-digit-folders, number-widths)", func(r *rand.Rand) []Example {
		var keys []Example
		keys = append(keys, sized(r, 1000, "1/summary.csv", "2/summary.csv", "export_1.csv", "export_2.csv")...)
		for i := range 12 {
			keys = append(keys, sized(r, 1000, fmt.Sprintf("daily/obs_%03d.csv", i+1))...)
		}
		return keys
	}},
	{"word-family", "near miss: one file per region named by a three-letter code, and one per town named by a place; the default discovery reads no family of words, so no row", func(r *rand.Rand) []Example {
		var keys []Example
		for _, c := range codes {
			keys = append(keys, sized(r, 3_000_000, "regions/"+c+".parquet")...)
		}
		for _, town := range towns {
			keys = append(keys, sized(r, 900_000, "places/"+strings.ReplaceAll(town, " ", "")+".geojson")...)
		}
		keys = append(keys, sized(r, 2_000, "README.md")...)
		return keys
	}},
	{"word-family-two-fields", "near miss: one file per town named by a state code and a town, and crops named by a code and a year; no row of words", func(r *rand.Rand) []Example {
		var keys []Example
		for i, town := range towns {
			keys = append(keys, sized(r, 700_000, fmt.Sprintf("towns/%s_%s.parquet", states[i%len(states)], strings.ReplaceAll(town, " ", "")))...)
		}
		for i, c := range codes[:12] {
			keys = append(keys, sized(r, 200_000, fmt.Sprintf("crops/%s_%d_LC22.fgb", c[:2], 2018+i%4))...)
		}
		return keys
	}},
	{"code-before-number", "sample sheets whose family code in capitals precedes a number of varying width: a row a code, as the scanner reads them, no field of words", func(r *rand.Rand) []Example {
		var keys []Example
		for i := range 48 {
			f := families[i%len(families)]
			keys = append(keys, sized(r, 2_000, fmt.Sprintf("pedigrees/%s%0*d_SM%05d.ped", f, 2+i%2, 1+r.IntN(90), 10000+r.IntN(9000)))...)
		}
		return keys
	}},
	{"words-near-miss", "four words at one place of a longer name stay literal, as five do (word-family-two-fields), beside four documents of one extension and a data family", func(r *rand.Rand) []Example {
		var keys []Example
		keys = append(keys, sized(r, 5_000, "docs/guide.md", "docs/setup.md", "docs/usage.md", "docs/faq.md")...)
		for _, w := range []string{"alpha", "bravo", "carbon", "delta"} {
			keys = append(keys, sized(r, 50_000, "runs/run_"+w+"_final.csv")...)
		}
		for i := range 20 {
			keys = append(keys, sized(r, 1_000_000, fmt.Sprintf("data/part-%05d.parquet", i))...)
		}
		return keys
	}},
	{"unrelated-near-miss", "a folder of unrelated files, each of its own form: no row, the answer abstains", func(r *rand.Rand) []Example {
		return sized(r, 50_000, "notes.txt", "config.yaml", "schema.json", "build.sh", "Makefile", "results-final.xlsx", "plot_v2.png", "archive.tar.gz")
	}},
	{"echo", "one folder per variable whose files repeat the folder's name, with a year: a row a variable, as the default discovery reads no words (the word reading joins them with a back-reference)", func(r *rand.Rand) []Example {
		var keys []Example
		for _, v := range weather {
			for y := 2015; y <= 2024; y++ {
				keys = append(keys, sized(r, 30_000_000, fmt.Sprintf("daily/%s/%s_day_%d.nc", v, v, y))...)
			}
		}
		return keys
	}},
	{"echo-near-miss", "the folders of echo, whose files do not repeat the folder's name: one row, no back-reference", func(r *rand.Rand) []Example {
		var keys []Example
		for _, v := range weather {
			for y := 2015; y <= 2024; y++ {
				keys = append(keys, sized(r, 30_000_000, fmt.Sprintf("daily/%s/obs_day_%d.nc", v, y))...)
			}
		}
		return keys
	}},
	{"unrelated-words", "five unrelated scripts and five unrelated documents, each a word and one extension: five names of one shape are no naming convention, so no row", func(r *rand.Rand) []Example {
		var keys []Example
		keys = append(keys, sized(r, 4_000, "scripts/build.sh", "scripts/clean.sh", "scripts/deploy.sh", "scripts/lint.sh", "scripts/serve.sh")...)
		keys = append(keys, sized(r, 40_000, "office/agenda.txt", "office/budget.txt", "office/invoice.txt", "office/minutes.txt", "office/proposal.txt")...)
		return keys
	}},
	{"word-reports-in-folders", "run folders each holding the same twelve reports named by words, and reads: the reports are no family of words", func(r *rand.Rand) []Example {
		var keys []Example
		for _, run := range []string{"1", "2", "9b7e021f", "c88f4b2a"} {
			for n := range 4 {
				keys = append(keys, sized(r, 1_000_000, fmt.Sprintf("%s/reads-%05d.fastq", run, n+1))...)
			}
			for _, report := range []string{"alignment", "coverage", "depth", "duplication", "flags", "fragments", "gc", "histogram", "inserts", "mapping", "quality", "yield"} {
				keys = append(keys, sized(r, 2_000, run+"/"+report+".txt")...)
			}
		}
		return keys
	}},
	{"repeated-folders", "sample folders that repeat one another's reports, the report names of many shapes, beside a folder of their own", func(r *rand.Rand) []Example {
		reports := []string{"summary.txt", "insert_size.pdf", "coverage/depth.tsv", "coverage/histogram.png", "qc/gc_content.png", "qc/duplication-levels.png", "qc/adapter.content.png", "logs/run.log", "logs/stderr.txt", "metrics.json", "flagstat.txt", "idxstats.txt"}
		var keys []Example
		for _, sample := range []string{"control-a", "case_b", "patient=07", "tumor.left", "normal", "pool-3x"} {
			for _, rep := range reports {
				keys = append(keys, sized(r, 40_000, fmt.Sprintf("samples/%s/%s", sample, rep))...)
			}
		}
		keys = append(keys, sized(r, 900_000, "aggregate/report.html", "aggregate/data.zip")...)
		return keys
	}},
	{"wide", "many sibling folders, each with a few files of one family, at reduced scale", func(r *rand.Rand) []Example {
		var keys []Example
		for i := range 40 {
			site := fmt.Sprintf("site-%03d", i*7+3)
			for d := 1; d <= 3; d++ {
				keys = append(keys, sized(r, 100_000, fmt.Sprintf("sites/%s/2024-03-%02d.csv", site, d))...)
			}
		}
		return keys
	}},
	{"deep", "one family eight folders deep, with a date and a counter on the way", func(r *rand.Rand) []Example {
		var keys []Example
		for d := 1; d <= 6; d++ {
			for n := range 5 {
				keys = append(keys, sized(r, 2_000_000, fmt.Sprintf("archive/mission/instrument/level2/2023/05/%02d/granule-%03d/swath.h5", d, n))...)
			}
		}
		return keys
	}},
	{"mixed", "families of several kinds in one folder, stray files and descriptors beside them", func(r *rand.Rand) []Example {
		var keys []Example
		keys = append(keys, sized(r, 3_000, "README.md", "LICENSE", "catalog.json", "thumbnail.png")...)
		for d := 1; d <= 20; d++ {
			keys = append(keys, sized(r, 5_000_000, fmt.Sprintf("daily/obs_2024-04-%02d.parquet", d))...)
		}
		for _, c := range codes[:10] {
			keys = append(keys, sized(r, 400_000, "by-country/"+c+".geojson")...)
		}
		for range 12 {
			keys = append(keys, sized(r, 60_000, "blobs/"+randomID(r, "0123456789abcdef", 16)+".bin")...)
		}
		keys = append(keys, sized(r, 9_000, "scratch/tmp-notes.txt", "scratch/old_version.csv")...)
		return keys
	}},
	{"capabilities", "the forms the scanner reads as fields: counters, ISO and compact dates, timestamps, long hex ids, UUIDs, key=value folders", func(r *rand.Rand) []Example {
		var keys []Example
		for i := range 30 {
			keys = append(keys, sized(r, 1_000, fmt.Sprintf("logs/app-2024-01-%02dT%02d:00:00Z.log", 1+i%28, i%24))...)
		}
		for i := range 25 {
			keys = append(keys, sized(r, 100_000, fmt.Sprintf("year=2024/month=%02d/part-%05d.parquet", 1+i%12, i))...)
		}
		for i := range 20 {
			keys = append(keys, sized(r, 7_000, fmt.Sprintf("daily/report_202402%02d.csv", i+1))...)
		}
		for range 15 {
			keys = append(keys, sized(r, 30_000, "objects/"+randomID(r, "0123456789abcdef", 40)+".blob")...)
		}
		for range 10 {
			u := randomID(r, "0123456789abcdef", 32)
			keys = append(keys, sized(r, 30_000, fmt.Sprintf("runs/%s-%s-%s-%s-%s/out.json", u[:8], u[8:12], u[12:16], u[16:20], u[20:]))...)
		}
		return keys
	}},
	{"lists", "the cases the built-in word lists and generic sidecar rules cover: compressed and codec extensions, sidecar files, descriptor files, common folder names beside data folders, and web crawl segments", func(r *rand.Rand) []Example {
		var keys []Example
		for i := range 8 {
			keys = append(keys, sized(r, 9_000_000, fmt.Sprintf("tables/batch-%03d.csv.gz", i), fmt.Sprintf("tables/batch-%03d.tsv.gz", i))...)
			keys = append(keys, sized(r, 9_000_000, fmt.Sprintf("parquet/part-%05d.snappy.parquet", i))...)
			keys = append(keys, sized(r, 900_000_000, fmt.Sprintf("align/SM%05d.bam", 100+i))...)
			keys = append(keys, sized(r, 9_000, fmt.Sprintf("align/SM%05d.bam.bai", 100+i))...)
		}
		keys = append(keys, sized(r, 2_000, "README", "LICENSE", "manifest.json", "align/README.txt")...)
		for _, d := range []string{"docs", "metadata", "alpha", "beta", "gamma", "delta", "epsilon"} {
			keys = append(keys, sized(r, 1_000, "sections/"+d+"/index.json", "sections/"+d+"/table.csv")...)
		}
		for s := range 3 {
			for _, p := range []string{"warc", "wat", "wet"} {
				ext := ".warc.gz"
				if p != "warc" {
					ext = ".warc." + p + ".gz"
				}
				keys = append(keys, sized(r, 1_000_000_000, fmt.Sprintf("crawl/segments/%d/%s/part-%05d%s", 1700000000+s, p, s, ext))...)
			}
		}
		return keys
	}},
}

// TestGenerateLayoutFixtures writes the listings of layoutFixtures. It is
// skipped unless PATHSHAPE_GENERATE_LAYOUTS is set; the listings are
// committed, so that a change of Go's random numbers changes no fixture.
func TestGenerateLayoutFixtures(t *testing.T) {
	if os.Getenv("PATHSHAPE_GENERATE_LAYOUTS") == "" {
		t.Skip("set PATHSHAPE_GENERATE_LAYOUTS to write the layout fixtures")
	}
	for _, f := range layoutFixtures {
		// Each fixture's stream is its name's, so that adding a fixture
		// changes no other.
		h := fnv.New64a()
		h.Write([]byte(f.name))
		r := rand.New(rand.NewPCG(layoutSeed, h.Sum64()))
		keys := f.keys(r)
		slices.SortFunc(keys, func(a, b Example) int { return strings.Compare(a.Key, b.Key) })
		var b bytes.Buffer
		fmt.Fprintf(&b, "# %s\n", f.about)
		for _, x := range keys {
			fmt.Fprintf(&b, "%d\t%s\n", x.Size, x.Key)
		}
		if err := os.WriteFile(filepath.Join("testdata", "layouts", f.name+".tsv"), b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// readLayoutFixture reads a fixture's listing; a line beginning with #
// says what the fixture stands for.
func readLayoutFixture(t *testing.T, name string) []Example {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "layouts", name+".tsv"))
	if err != nil {
		t.Fatal(err)
	}
	var keys []Example
	for line := range strings.SplitSeq(strings.TrimSuffix(string(data), "\n"), "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		raw, key, ok := strings.Cut(line, "\t")
		if !ok {
			t.Fatalf("%s: no tab in %q", name, line)
		}
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, Example{Key: key, Size: n})
	}
	return keys
}

// TestLayoutFixtures replays every layout fixture.
func TestLayoutFixtures(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "layouts", "*.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != len(layoutFixtures) {
		t.Fatalf("%d fixture listings for %d fixtures", len(files), len(layoutFixtures))
	}
	for _, f := range layoutFixtures {
		t.Run(f.name, func(t *testing.T) {
			keys := readLayoutFixture(t, f.name)
			s, err := Compute(context.Background(), fromRows(keys))
			if err != nil {
				t.Fatal(err)
			}
			// Every count, rematched by the rules and by an independent
			// replay of their wire form.
			checkFolderSummary(t, keys, s)
			checkDiscoveryIsCount(t, keys)
			var got bytes.Buffer
			if err := WriteTable(&got, s, f.name, "fixture", TableOptions{}); err != nil {
				t.Fatal(err)
			}
			table := filepath.Join("testdata", "layouts", f.name+".txt")
			want, err := os.ReadFile(table)
			if os.Getenv("PATHSHAPE_UPDATE_TABLES") != "" && (err != nil || !bytes.Equal(got.Bytes(), want)) {
				if err := os.WriteFile(table, got.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got.Bytes(), want) {
				t.Errorf("table changed:\n%s", got.String())
			}
		})
	}
}

// fixtureFiles is a layout fixture's listing as files in key order.
func fixtureFiles(t *testing.T, name string) []file {
	t.Helper()
	var files []file
	for _, x := range readLayoutFixture(t, name) {
		files = append(files, file{x.Key, x.Size})
	}
	return sortedFiles(files)
}

// The layout fixtures summarized from samples, as a figures build does:
// whole samples give the answer of Compute, smaller ones a labeled
// estimate, and neither depends on how the files were split among lanes.
func TestLayoutFixturesFromSample(t *testing.T) {
	estimates := 0
	for _, f := range layoutFixtures {
		files := fixtureFiles(t, f.name)
		scopes := []string{""}
		seen := map[string]bool{}
		for _, x := range files {
			if top, _, ok := strings.Cut(x.key, "/"); ok && !seen[top] {
				seen[top] = true
				scopes = append(scopes, top+"/")
			}
		}
		for _, limit := range []int{8, 32, InferenceSampleK} {
			got, exact := ownedSummaries(t, files, scopes, limit, 1, 1)
			again, _ := ownedSummaries(t, files, scopes, limit, 3, 2)
			for _, scope := range scopes {
				summary := encode(t, got[scope])
				if encode(t, again[scope]) != summary {
					t.Fatalf("%s:%s at %d: the summary depends on the partition", f.name, scope, limit)
				}
				if !exact[scope] {
					estimates++
					checkEstimate(t, got[scope], summary)
					continue
				}
				want, err := Compute(context.Background(), scopeScan(files, scope))
				if err != nil {
					t.Fatal(err)
				}
				if summary != encode(t, want) {
					t.Fatalf("%s:%s at %d: differs from Compute:\n%s\n%s", f.name, scope, limit, summary, encode(t, want))
				}
			}
		}
	}
	if estimates == 0 {
		t.Fatal("no fixture was estimated")
	}
}

func readTruth(t *testing.T, path string) []Example {
	t.Helper()
	f, e := os.Open(path)
	if os.IsNotExist(e) {
		t.Skip("inventory fixture absent:", path)
	}
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	var records []Example
	integer := func(s string) int64 {
		v, e := strconv.ParseInt(s, 10, 64)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	for sc.Scan() {
		size, tail, _ := strings.Cut(sc.Text(), "\t")
		n := integer(size)
		records = append(records, Example{Key: tail, Size: n})
	}
	if e := sc.Err(); e != nil {
		t.Fatal(e)
	}
	return records
}

type independentCount struct {
	count, size int64
}

func (c *independentCount) add(x Example) {
	c.count++
	c.size += x.Size
}

func (c independentCount) check(t *testing.T, group string, m Measure) {
	t.Helper()
	if c.count != m.Count || c.size != m.Size {
		t.Fatalf("reference %s %v differs from measured %+v", group, c, m)
	}
}

type replayRule struct {
	parts  []refRule
	fixed  map[int]string
	row    int
	folder *replayFolder
}

// replayFolder is a repeated-folder predicate decoded from the wire and
// matched without the production matcher: a member name, then a remainder
// whose relative shape, the member's name masked where no letter or digit
// adjoins it, is one of the tails.
type replayFolder struct {
	parent  string
	key     string
	open    bool
	names   map[string]bool
	exclude map[string]bool
	tails   map[string]bool

	// template is the row's template as a pattern, one capture for each
	// placeholder; sameAs is each placeholder's same_as_field, and values
	// the spellings each one captured.
	template *regexp.Regexp
	sameAs   []int
	values   []map[string]bool
}

// placeholder matches an escape, which is no placeholder, or a placeholder with
// its number in a group.
var placeholder = regexp.MustCompile(`\\(?:[ux]\{[0-9A-F]+\}|.)|\{([0-9]+)\}`)

// pattern reads a row's template back as a path pattern: each literal
// part as itself, a placeholder as one component or part of one, and the
// last as a relative path of one component or more, newlines included.
func (f *replayFolder) pattern(row Row) {
	var b strings.Builder
	b.WriteString("^")
	at := 0
	marks := slices.DeleteFunc(placeholder.FindAllStringSubmatchIndex(row.Template, -1), func(m []int) bool { return m[2] < 0 })
	for i, m := range marks {
		b.WriteString(regexp.QuoteMeta(row.Template[at:m[0]]))
		if i == len(marks)-1 {
			b.WriteString("((?s:.+))")
		} else {
			b.WriteString("([^/]*)")
		}
		at = m[1]
	}
	b.WriteString(regexp.QuoteMeta(row.Template[at:]))
	b.WriteString("$")
	f.template = regexp.MustCompile(b.String())
	for _, field := range row.Fields {
		f.sameAs = append(f.sameAs, field.SameAsField)
		f.values = append(f.values, map[string]bool{})
	}
}

// rebuild checks that the row's template gives key back from its
// captures, each same_as_field one equal to its field, and keeps the
// spellings for the field profiles.
func (f *replayFolder) rebuild(t *testing.T, key string) {
	t.Helper()
	m := f.template.FindStringSubmatch(key)
	if m == nil || len(m)-1 != len(f.sameAs) {
		t.Fatalf("template %s does not give %q back", f.template, key)
	}
	for i, v := range m[1:] {
		if same := f.sameAs[i]; same > 0 && m[same] != v {
			t.Fatalf("%q: field %d is %q, not field %d %q", key, i+1, v, same, m[same])
		}
		f.values[i][v] = true
	}
}

// checkFields compares the spellings each field captured with its profile.
func (f *replayFolder) checkFields(t *testing.T, row Row) {
	t.Helper()
	for i, field := range row.Fields {
		st := field.Statistics
		switch {
		case st == nil:
		case st.MoreThan > 0 && len(f.values[i]) <= st.MoreThan:
			t.Fatalf("%s field %d: more than %d spellings, have %d", row.Template, i+1, st.MoreThan, len(f.values[i]))
		case st.MoreThan == 0 && st.Distinct > 0 && st.Distinct != len(f.values[i]):
			t.Fatalf("%s field %d: %d spellings, have %d", row.Template, i+1, st.Distinct, len(f.values[i]))
		}
	}
}

func (f *replayFolder) accept(key string) bool {
	if !strings.HasPrefix(key, f.parent) {
		return false
	}
	member, inside, ok := strings.Cut(key[len(f.parent):], "/")
	if !ok || strings.Contains(inside, "\x01") {
		return false
	}
	if f.open {
		if f.exclude[member] {
			return false
		}
		if f.key != "" && (!strings.HasPrefix(member, f.key+"=") || member == f.key+"=") {
			return false
		}
	} else if !f.names[member] {
		return false
	}
	word := func(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' }
	var masked []byte
	for i := 0; i < len(inside); {
		end := i + len(member)
		if member != "" && strings.HasPrefix(inside[i:], member) && (i == 0 || !word(inside[i-1])) && (end == len(inside) || !word(inside[end])) {
			masked = append(masked, 1)
			i = end
			continue
		}
		masked = append(masked, inside[i])
		i++
	}
	components := strings.Split(string(masked), "/")
	for i, c := range components {
		components[i] = routeShape(refLiteralOnes(scanSegment(c, i+1 < len(components))))
	}
	return f.tails[strings.Join(components, "/")]
}

// auditFolderSummary replays folder predicates and checks their disjointness
// before applying claim order to file-name predicates, including hidden rules.
func auditFolderSummary(s Summary, scan Scan) error {
	predicates := make([]*Predicate, 0, len(s.Top)+len(s.hidden))
	for _, row := range s.Top {
		predicates = append(predicates, row.Rule)
	}
	predicates = append(predicates, s.hidden...)
	claims := claimOrder(predicates)
	return s.checkAudit(func(y func(int, string, Measure) error) error {
		return scan(func(k string, n int64) error { return y(0, k, Measure{Count: 1, Size: n}) })
	}, func(k string) (int, error) {
		folder := -1
		for i, p := range predicates {
			if p.Folder == nil {
				continue
			}
			if _, _, ok := p.Folder.match(k); ok {
				if folder >= 0 {
					return -1, fmt.Errorf("overlapping repeated folders for %q", k)
				}
				folder = i
			}
		}
		parts, raw := splitPath(k), strings.Split(k, "/")
		for _, c := range claims {
			if predicates[c.index].matchPath(c.path, parts, raw) {
				if folder >= 0 {
					return -1, fmt.Errorf("overlapping folder and file-name routes for %q", k)
				}
				folder = c.index
				break
			}
		}
		if folder >= len(s.Top) {
			return -1, nil
		}
		return folder, nil
	})
}

// independentRoutes lists every path of the shown rows and of the hidden
// rules, whose row is -1, in claimOrder.
func independentRoutes(t *testing.T, s Summary) []replayRule {
	var out []replayRule
	var rules, predicates []*Predicate
	for _, row := range s.Top {
		rules = append(rules, row.Rule)
	}
	// Decode wire predicates without using the production matcher.
	for i, rule := range append(rules, s.hidden...) {
		data, err := json.Marshal(rule)
		if err != nil {
			t.Fatal(err)
		}
		var p Predicate
		if err := json.Unmarshal(data, &p); err != nil {
			t.Fatal(err)
		}
		if p.Folder != nil {
			f := &replayFolder{parent: p.Folder.Parent, key: p.Folder.Key, open: p.Folder.Open, names: map[string]bool{}, exclude: map[string]bool{}, tails: map[string]bool{}}
			for _, name := range p.Folder.Names {
				f.names[name] = true
			}
			for _, name := range p.Folder.Exclude {
				f.exclude[name] = true
			}
			for _, tail := range p.Folder.Tails {
				f.tails[tail] = true
			}
			if i < len(s.Top) {
				f.pattern(s.Top[i])
			}
			row := i
			if i >= len(s.Top) {
				row = -1
			}
			out = append(out, replayRule{row: row, folder: f})
		}
		predicates = append(predicates, &p)
	}
	for _, c := range claimOrder(predicates) {
		if predicates[c.index].Folder != nil {
			continue
		}
		row := c.index
		if row >= len(s.Top) {
			row = -1
		}
		r := replayRule{row: row, fixed: map[int]string{}}
		for _, seg := range c.path {
			part := refRule{text: seg.Shape, excluded: seg.HexMask, widths: seg.IDWidths}
			switch {
			case seg.Width > 0:
				part.kind = "hex"
				part.Width = seg.Width
			case seg.Category != "":
				part.kind = "Category"
				part.text = seg.Category
			}
			r.parts = append(r.parts, part)
		}
		for slot, value := range c.fixed {
			if value != "" {
				r.fixed[slot] = value
			}
		}
		out = append(out, r)
	}
	return out
}

func (r replayRule) accept(raw []string) bool {
	if len(raw) != len(r.parts) {
		return false
	}
	field := 0
	for i, p := range r.parts {
		v, ok := p.apply(raw[i], i+1 == len(raw))
		if !ok {
			return false
		}
		for _, s := range v.values {
			if want, yes := r.fixed[field]; yes && want != s {
				return false
			}
			field++
		}
	}
	return true
}

// Holds the listing, independently applies all emitted routes to each
// record, and deduplicates by device/inode once per compared figure.
func checkEveryRecord(t *testing.T, in []Example, s Summary) {
	t.Helper()
	rules := independentRoutes(t, s)
	counts := make([]independentCount, len(s.Top))
	var total, loose independentCount
	for _, r := range in {
		total.add(r)
		row := -1
		if _, ok := eligible(r.Key, r.Size); ok {
			raw := strings.Split(r.Key, "/")
			// Folder rules are disjoint. File-name rules use claim order.
			folderMatched := false
			for _, rule := range rules {
				if rule.folder != nil {
					if !rule.folder.accept(r.Key) {
						continue
					}
					if folderMatched {
						t.Fatalf("oracle found overlapping repeated folders for %q", r.Key)
					}
					folderMatched = true
					if rule.row >= 0 {
						rule.folder.rebuild(t, r.Key)
					}
					row = rule.row
				} else if rule.accept(raw) {
					if folderMatched {
						t.Fatalf("oracle found overlapping folder and file-name routes for %q", r.Key)
					}
					row = rule.row
					break
				}
			}
		}
		if row < 0 {
			loose.add(r)
		} else {
			counts[row].add(r)
		}
	}
	total.check(t, "total", s.Total)
	loose.check(t, "loose", s.Outside.Measure)
	for i, c := range counts {
		c.check(t, s.Top[i].Template, s.Top[i].Measure)
	}
	for _, rule := range rules {
		if rule.folder != nil {
			if rule.row < 0 {
				continue
			}
			rule.folder.checkFields(t, s.Top[rule.row])
		}
	}
}

func TestRealOracles(t *testing.T) {
	if os.Getenv("PTMPL_REAL_ORACLE") != "1" {
		t.Skip("set PTMPL_REAL_ORACLE=1 to hold all listing keys")
	}
	for _, name := range []string{"all", "phase3", "technical", "pilot_data", "data", "1000G_2504_high_coverage", "release", "bids", "cmip6"} {
		t.Run(name, func(t *testing.T) {

			path := "eval/" + name + ".tsv"
			if name == "bids" || name == "cmip6" {
				path = "eval/revised/" + name + ".tsv"
			}
			raw := readTruth(t, path)
			s, err := Compute(context.Background(), fromRows(raw))
			if err != nil {
				t.Fatal(err)
			}
			checkEveryRecord(t, raw, s)
			want, d, loose, _ := reference(t, raw, rankByCountThenBytes)
			if loose.Count != s.Outside.Measure.Count || loose.Size != s.Outside.Measure.Size {
				t.Fatal("reference unmatched measure differs", name, "C", loose, s.Outside.Measure)
			}
			if d != s.Distinct || len(want) != len(s.Top) {
				t.Fatalf("%s reference distinct/top %d/%d got %d/%d", "C", d, len(want), s.Distinct, len(s.Top))
			}
			for i, r := range want {
				g := s.Top[i]
				if g.Template != r.Template || g.Measure.Count != r.Measure.Count || g.Measure.Size != r.Measure.Size {
					t.Fatalf("%s independent discovery row %d: want %s (%d/%d) got %s (%d/%d)", "C", i, r.Template, r.Measure.Count, r.Measure.Size, g.Template, g.Measure.Count, g.Measure.Size)
				}
			}
		})
	}
}
