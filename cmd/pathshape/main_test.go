// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/varveio/pathshape"
)

func TestCLIPathsStdinAndSpill(t *testing.T) {
	var in strings.Builder
	for i := 1; i <= 20; i++ {
		fmt.Fprintf(&in, "./runs/2026-03-%02d/part-%04d.parquet\n", (i%5)+1, i)
	}
	in.WriteString("./README.md\n")

	// Force temp-file spill with a tiny --buffer=64.
	var out, errBuf bytes.Buffer
	code := run(context.Background(), []string{"--buffer", "64", "--json"}, strings.NewReader(in.String()), &out, &errBuf)
	if code != exitOK {
		t.Fatalf("exit=%d stderr=%s", code, errBuf.String())
	}
	var sum pathshape.Summary
	if err := json.Unmarshal(out.Bytes(), &sum); err != nil {
		t.Fatalf("unmarshal json: %v\n%s", err, out.String())
	}
	if sum.Total.Count != 21 || len(sum.Top) != 1 || sum.Top[0].Measure.Count != 20 || sum.Outside.Measure.Count != 1 {
		t.Fatalf("unexpected counts: total=%+v top=%+v outside=%+v", sum.Total, sum.Top, sum.Outside.Measure)
	}
}

func TestCLIS3LSAndRulesReplay(t *testing.T) {
	var listing strings.Builder
	for i := 1; i <= 12; i++ {
		fmt.Fprintf(&listing, "2026-03-01 12:00:00 %10d align/HG%05d.cram\n", 1000+i, i)
		fmt.Fprintf(&listing, "2026-03-01 12:00:00 %10d align/HG%05d.cram.crai\n", 100, i)
	}
	dir := t.TempDir()
	listFile := filepath.Join(dir, "s3.txt")
	rulesFile := filepath.Join(dir, "rules.json")
	if err := os.WriteFile(listFile, []byte(listing.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	var out1, err1 bytes.Buffer
	if code := run(context.Background(), []string{"--emit-rules", rulesFile, "--json", listFile}, nil, &out1, &err1); code != exitOK {
		t.Fatalf("emit-rules exit=%d stderr=%s", code, err1.String())
	}

	// Replay with saved rules across 4 parallel workers from stdin (single-pass).
	var out2, err2 bytes.Buffer
	if code := run(context.Background(), []string{"--rules", rulesFile, "--workers", "4", "--json"}, strings.NewReader(listing.String()), &out2, &err2); code != exitOK {
		t.Fatalf("replay exit=%d stderr=%s", code, err2.String())
	}
	if out1.String() != out2.String() {
		t.Fatalf("replay output differed from two-pass:\ngot:\n%s\nwant:\n%s", out2.String(), out1.String())
	}
}

func TestCLILocalDirAndNullDelimited(t *testing.T) {
	dir := t.TempDir()
	for i := 1; i <= 6; i++ {
		p := filepath.Join(dir, "logs", fmt.Sprintf("day-0%d.log", i))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("hello"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var out, errBuf bytes.Buffer
	if code := run(context.Background(), []string{"--width", "80", dir}, nil, &out, &errBuf); code != exitOK {
		t.Fatalf("dir exit=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "logs/day-{01..06}.log") {
		t.Fatalf("unexpected table:\n%s", out.String())
	}
	if strings.Contains(out.String(), "inventory of") {
		t.Fatalf("CLI output should omit 'inventory of' header:\n%s", out.String())
	}

	var nullIn bytes.Buffer
	for i := 1; i <= 5; i++ {
		fmt.Fprintf(&nullIn, "data/item-%02d.bin\x00", i)
	}
	var nullOut, nullErr bytes.Buffer
	if code := run(context.Background(), []string{"-0", "--json"}, &nullIn, &nullOut, &nullErr); code != exitOK {
		t.Fatalf("-0 exit=%d stderr=%s", code, nullErr.String())
	}
	var sum pathshape.Summary
	if err := json.Unmarshal(nullOut.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.Total.Count != 5 || len(sum.Top) != 1 || sum.Top[0].Measure.Count != 5 {
		t.Fatalf("unexpected -0 counts: total=%+v top=%+v", sum.Total, sum.Top)
	}
}

func TestCLIEstimateAndExitCodes(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run(context.Background(), []string{"--workers", "0"}, nil, &out, &errBuf); code != exitUsage {
		t.Fatalf("invalid flag exit=%d, want %d", code, exitUsage)
	}

	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"--version"}, nil, &out, &errBuf); code != exitOK || !strings.Contains(out.String(), pathshape.AlgorithmVersion) || !strings.HasSuffix(out.String(), homeURL+"\n") {
		t.Fatalf("--version exit=%d out=%q", code, out.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"--help"}, nil, &out, &errBuf); code != exitOK || errBuf.Len() != 0 || !strings.Contains(out.String(), "--json") || !strings.HasSuffix(out.String(), "Docs: "+homeURL+"\n") {
		t.Fatalf("--help exit=%d stdout=%q stderr=%q", code, out.String(), errBuf.String())
	}

	var in strings.Builder
	for i := 1; i <= 10; i++ {
		fmt.Fprintf(&in, "%d\tchunk/part-%04d.dat\n", 512, i)
	}
	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"--estimate", "--json"}, strings.NewReader(in.String()), &out, &errBuf); code != exitOK {
		t.Fatalf("--estimate exit=%d stderr=%s", code, errBuf.String())
	}
	var sum pathshape.Summary
	if err := json.Unmarshal(out.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.Total.Count != 10 || len(sum.Top) != 1 || sum.Top[0].Measure.Count != 10 || sum.Inference.Method != "sample_frozen_recount" {
		t.Fatalf("unexpected estimate counts: total=%+v top=%+v inference=%+v", sum.Total, sum.Top, sum.Inference)
	}
}

func TestCLIPrefixNormalizationAndParallelReplay(t *testing.T) {
	var listing strings.Builder
	for i := 1; i <= 10; i++ {
		fmt.Fprintf(&listing, "100\tdata/subA/item-%03d.bin\n", i)
		fmt.Fprintf(&listing, "200\tdata/subB/log-%03d.txt\n", i)
		// Sibling prefix sharing "data" must NOT match "--prefix data".
		fmt.Fprintf(&listing, "999\tdatafiles/other-%03d.bin\n", i)
	}
	dir := t.TempDir()
	listFile := filepath.Join(dir, "list.tsv")
	rulesFile := filepath.Join(dir, "rules.json")
	if err := os.WriteFile(listFile, []byte(listing.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	// Pass --prefix without trailing slash; must normalize to "data/" and not double-strip.
	var out1, err1 bytes.Buffer
	if code := run(context.Background(), []string{"--prefix", "data", "--emit-rules", rulesFile, "--json", listFile}, nil, &out1, &err1); code != exitOK {
		t.Fatalf("--prefix exit=%d stderr=%s", code, err1.String())
	}
	var sum1 pathshape.Summary
	if err := json.Unmarshal(out1.Bytes(), &sum1); err != nil {
		t.Fatal(err)
	}
	if sum1.Total.Count != 20 || sum1.Total.Size != 3000 {
		t.Fatalf("unexpected prefixed totals: %+v (want 20 files, 3000 bytes)", sum1.Total)
	}

	// Replay saved prefixed rules across 4 workers against the unfiltered listing.
	var out4, err4 bytes.Buffer
	if code := run(context.Background(), []string{"--rules", rulesFile, "--workers", "4", "--json"}, strings.NewReader(listing.String()), &out4, &err4); code != exitOK {
		t.Fatalf("prefixed parallel replay exit=%d stderr=%s", code, err4.String())
	}
	if out1.String() != out4.String() {
		t.Fatalf("prefixed parallel replay differed:\ngot:\n%s\nwant:\n%s", out4.String(), out1.String())
	}

	// Conflicting --prefix with --rules must fail with usage error.
	var conflictOut, conflictErr bytes.Buffer
	if code := run(context.Background(), []string{"--rules", rulesFile, "--prefix", "other", listFile}, nil, &conflictOut, &conflictErr); code != exitUsage {
		t.Fatalf("conflicting prefix exit=%d, want %d (stderr=%s)", code, exitUsage, conflictErr.String())
	}
}

func TestCLIEmitRulesStdoutAndS3PREAndSymlink(t *testing.T) {
	// --emit-rules - with --json must fail with exitUsage.
	var out, errBuf bytes.Buffer
	if code := run(context.Background(), []string{"--emit-rules", "-", "--json"}, strings.NewReader("a/1.txt\n"), &out, &errBuf); code != exitUsage {
		t.Fatalf("--emit-rules - --json exit=%d, want %d", code, exitUsage)
	}

	// --emit-rules - runs single-pass and writes valid Rules JSON to stdout.
	var s3Listing strings.Builder
	s3Listing.WriteString("                           PRE align/\n")
	for i := 1; i <= 6; i++ {
		fmt.Fprintf(&s3Listing, "2026-03-01 12:00:00 %10d align/HG%05d.cram\n", 1000+i, i)
	}
	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"--emit-rules", "-"}, strings.NewReader(s3Listing.String()), &out, &errBuf); code != exitOK {
		t.Fatalf("--emit-rules - exit=%d stderr=%s", code, errBuf.String())
	}
	var rules pathshape.Rules
	if err := json.Unmarshal(out.Bytes(), &rules); err != nil {
		t.Fatalf("unmarshal emitted rules: %v\n%s", err, out.String())
	}

	// Auto-detect s3-ls starting with PRE line.
	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"--json"}, strings.NewReader(s3Listing.String()), &out, &errBuf); code != exitOK {
		t.Fatalf("s3-ls with PRE exit=%d stderr=%s", code, errBuf.String())
	}
	var sum pathshape.Summary
	if err := json.Unmarshal(out.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.Total.Count != 6 || sum.Total.Size != 6021 {
		t.Fatalf("unexpected s3-ls PRE counts: %+v", sum.Total)
	}

	// Root symlink target must be refused.
	dir := t.TempDir()
	realDir := filepath.Join(dir, "real")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(dir, "link")
	if err := os.Symlink(realDir, linkPath); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{linkPath}, nil, &out, &errBuf); code != exitError {
		t.Fatalf("symlink target exit=%d, want %d (stderr=%s)", code, exitError, errBuf.String())
	}
}

func TestCLIEstimateIncompleteAndS3SummarizeAndPartialNote(t *testing.T) {
	// Trigger incomplete-sample estimate quickly with a >4 KiB ineligible key.
	var estIn strings.Builder
	for i := 1; i <= 12; i++ {
		fmt.Fprintf(&estIn, "1024\truns/part-%04d.csv\n", i)
	}
	fmt.Fprintf(&estIn, "1024\t%s.bin\n", strings.Repeat("x", 5000))

	var out, errBuf bytes.Buffer
	if code := run(context.Background(), []string{"--estimate"}, strings.NewReader(estIn.String()), &out, &errBuf); code != exitOK {
		t.Fatalf("--estimate exit=%d stderr=%s", code, errBuf.String())
	}
	if strings.Contains(out.String(), "No pattern repeats here") || !strings.Contains(out.String(), "sample_estimate") {
		t.Fatalf("unexpected --estimate table:\n%s", out.String())
	}

	// aws s3 ls --recursive --summarize footer lines should be skipped cleanly.
	s3 := strings.Join([]string{
		"2026-03-01 12:00:00       1024 runs/part-0001.parquet",
		"2026-03-01 12:00:00       1024 runs/part-0002.parquet",
		"2026-03-01 12:00:00       1024 runs/part-0003.parquet",
		"",
		"Total Objects: 3",
		"   Total Size: 3072",
	}, "\n") + "\n"
	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"--json"}, strings.NewReader(s3), &out, &errBuf); code != exitOK {
		t.Fatalf("s3 --summarize exit=%d stderr=%s", code, errBuf.String())
	}
	var sum pathshape.Summary
	if err := json.Unmarshal(out.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.Total.Count != 3 || sum.Total.Size != 3072 {
		t.Fatalf("unexpected s3 --summarize totals: %+v", sum.Total)
	}

	// Partial sizes emit a stderr note and omit misleading 100% byte share.
	partial := "100\tdata/part-0001.csv\n100\tdata/part-0002.csv\n100\tdata/part-0003.csv\n100\tdata/part-0004.csv\n-1\tREADME.md\n"
	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), nil, strings.NewReader(partial), &out, &errBuf); code != exitOK {
		t.Fatalf("partial exit=%d stderr=%s", code, errBuf.String())
	}
	if strings.Contains(out.String(), "400 B (100%)") || !strings.Contains(errBuf.String(), "unknown size") {
		t.Fatalf("unexpected partial output:\nstdout=%s\nstderr=%s", out.String(), errBuf.String())
	}
}

func TestCLIPassFingerprintDetectsChangedInput(t *testing.T) {
	var fp1, fp2 passFingerprint
	fp1.add("runs/part-0001.csv", 100)
	fp1.add("runs/part-0002.csv", 200)
	fp2.add("runs/part-0002.csv", 200)
	fp2.add("runs/part-0001.csv", 100)
	if fp1 != fp2 {
		t.Fatalf("passFingerprint must be order-independent: %+v != %+v", fp1, fp2)
	}
	fp2.add("runs/part-0003.csv", 300)
	if fp1 == fp2 {
		t.Fatal("passFingerprint failed to detect added entry")
	}

	// Entries that repeat an even number of times still count.
	var old, changed passFingerprint
	for range 2 {
		old.add("runs/old.csv", 100)
		changed.add("runs/new.csv", 100)
	}
	if old == changed {
		t.Fatal("passFingerprint failed to detect a change among repeated entries")
	}
}

func TestCLIInterruptUnblocksStdin(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	defer pr.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var out, errBuf bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- run(ctx, nil, pr, &out, &errBuf)
	}()

	time.Sleep(25 * time.Millisecond)
	cancel()

	select {
	case code := <-done:
		if code != exitError {
			t.Fatalf("canceled stdin exit=%d, want %d (stderr=%s)", code, exitError, errBuf.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("run blocked on stdin after context cancellation")
	}
}

func TestCLIWalkSkipsUnreadableSubdir(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("chmod 0000 permission test requires non-root Unix")
	}
	dir := t.TempDir()
	goodDir := filepath.Join(dir, "logs")
	badDir := filepath.Join(dir, "restricted")
	if err := os.MkdirAll(goodDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(badDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 4; i++ {
		if err := os.WriteFile(filepath.Join(goodDir, fmt.Sprintf("app-%04d.log", i)), []byte("hello"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(badDir, "hidden.txt"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(badDir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(badDir, 0o755) })

	var out, errBuf bytes.Buffer
	if code := run(context.Background(), []string{"--json", dir}, nil, &out, &errBuf); code != exitOK {
		t.Fatalf("walk with unreadable subdir exit=%d stderr=%s", code, errBuf.String())
	}
	var sum pathshape.Summary
	if err := json.Unmarshal(out.Bytes(), &sum); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out.String())
	}
	if sum.Total.Count != 4 {
		t.Fatalf("file_count=%d, want 4", sum.Total.Count)
	}
	if !strings.Contains(errBuf.String(), "warning: skipping") {
		t.Fatalf("expected warning about skipped unreadable directory, got stderr=%q", errBuf.String())
	}
}

func TestCLIBOMAndOverwriteGuardAndTrailingSlashSymlinkAndNextHint(t *testing.T) {
	// 1. UTF-8 BOM on a size-key TSV listing must not break auto-detection.
	bomInput := "\uFEFF1000\tlogs/app-0001.log\n2000\tlogs/app-0002.log\n3000\tlogs/app-0003.log\n"
	var out, errBuf bytes.Buffer
	if code := run(context.Background(), []string{"--json"}, strings.NewReader(bomInput), &out, &errBuf); code != exitOK {
		t.Fatalf("BOM TSV exit=%d stderr=%s", code, errBuf.String())
	}
	var sum pathshape.Summary
	if err := json.Unmarshal(out.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.Total.Count != 3 || sum.Total.Size != 6000 || sum.Total.Unsized != 0 {
		t.Fatalf("BOM TSV lost sizes: %+v", sum.Total)
	}

	// 2. --emit-rules X X must fail with exitUsage and leave X untouched.
	dir := t.TempDir()
	listFile := filepath.Join(dir, "list.tsv")
	orig := "100\ta/1.txt\n100\ta/2.txt\n"
	if err := os.WriteFile(listFile, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"--emit-rules", listFile, listFile}, nil, &out, &errBuf); code != exitUsage {
		t.Fatalf("--emit-rules X X exit=%d, want %d", code, exitUsage)
	}
	after, err := os.ReadFile(listFile)
	if err != nil || string(after) != orig {
		t.Fatalf("input file modified by refused --emit-rules: got=%q err=%v", string(after), err)
	}

	// 3. Trailing-slash symlink (linkdir/) must still be refused.
	realDir := filepath.Join(dir, "real")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(dir, "linkdir")
	if err := os.Symlink(realDir, linkDir); err == nil {
		out.Reset()
		errBuf.Reset()
		if code := run(context.Background(), []string{linkDir + string(filepath.Separator)}, nil, &out, &errBuf); code != exitError {
			t.Fatalf("trailing-slash symlink exit=%d, want %d (stderr=%s)", code, exitError, errBuf.String())
		}
		if !strings.Contains(errBuf.String(), "refusing to follow symbolic link") {
			t.Fatalf("expected symlink refusal, got stderr=%q", errBuf.String())
		}
	}

	// 4. --prefix appears in the header and abstaining target prints Next: command.
	abstainFile := filepath.Join(dir, "abstain.tsv")
	abstainData := strings.Join([]string{
		"10\troot/scans/page-01.tif",
		"10\troot/scans/page-02.tif",
		"10\troot/scans/dark-01.fit",
		"10\troot/scans/dark-02.fit",
		"10\troot/scans/flat-01.raw",
		"10\troot/scans/flat-02.raw",
		"10\troot/scans/bias-01.dat",
		"10\troot/scans/bias-02.dat",
		"10\troot/docs/guide.pdf",
		"10\troot/docs/notes.txt",
		"10\troot/img/cover.png",
		"10\troot/img/banner.jpg",
		"10\troot/top.txt",
	}, "\n") + "\n"
	if err := os.WriteFile(abstainFile, []byte(abstainData), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"--prefix", "root", abstainFile}, nil, &out, &errBuf); code != exitOK {
		t.Fatalf("abstain --prefix exit=%d stderr=%s", code, errBuf.String())
	}
	table := out.String()
	if !strings.Contains(table, abstainFile+":root/") {
		t.Fatalf("expected --prefix in table header, got:\n%s", table)
	}
	if !strings.Contains(table, "Next: pathshape --prefix root/scans/ ") {
		t.Fatalf("expected Next: hint with --prefix, got:\n%s", table)
	}

	// 5. TSV header rows (size\tpath and path\tsize) are skipped cleanly in auto mode.
	for _, tc := range []struct {
		name string
		in   string
	}{
		{"size-key", "size_bytes\tpath\n1000\tlogs/a-01.log\n2000\tlogs/a-02.log\n3000\tlogs/a-03.log\n"},
		{"key-size", "path\tsize\nlogs/a-01.log\t1000\nlogs/a-02.log\t2000\nlogs/a-03.log\t3000\n"},
	} {
		out.Reset()
		errBuf.Reset()
		if code := run(context.Background(), []string{"--json"}, strings.NewReader(tc.in), &out, &errBuf); code != exitOK {
			t.Fatalf("%s header exit=%d stderr=%s", tc.name, code, errBuf.String())
		}
		var s pathshape.Summary
		if err := json.Unmarshal(out.Bytes(), &s); err != nil {
			t.Fatal(err)
		}
		if s.Total.Count != 3 || s.Total.Size != 6000 || s.Total.Unsized != 0 {
			t.Fatalf("%s header lost sizes: %+v", tc.name, s.Total)
		}
	}

	// Single-line tab input must not be dropped as a header.
	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"--json"}, strings.NewReader("only\tone.txt\n"), &out, &errBuf); code != exitOK {
		t.Fatalf("1-line tab exit=%d stderr=%s", code, errBuf.String())
	}
	var one pathshape.Summary
	if err := json.Unmarshal(out.Bytes(), &one); err != nil {
		t.Fatal(err)
	}
	if one.Total.Count != 1 {
		t.Fatalf("1-line tab dropped: %+v", one.Total)
	}

	// 6. Tab-containing first path followed by an ordinary path stays plain paths.
	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"--json"}, strings.NewReader("dir\tname/a.txt\nplain/b.txt\n"), &out, &errBuf); code != exitOK {
		t.Fatalf("tab path + plain path exit=%d stderr=%s", code, errBuf.String())
	}
	var mixed pathshape.Summary
	if err := json.Unmarshal(out.Bytes(), &mixed); err != nil {
		t.Fatal(err)
	}
	if mixed.Total.Count != 2 || !strings.Contains(out.String(), `"unsized_files": 2`) {
		t.Fatalf("tab path + plain path mismatch: %+v\n%s", mixed.Total, out.String())
	}

	// 7. TSV header followed by blank lines before numeric rows is skipped cleanly.
	out.Reset()
	errBuf.Reset()
	blankHeader := "size_bytes\tpath\n\n100\tlogs/a-01.log\n200\tlogs/a-02.log\n"
	if code := run(context.Background(), []string{"--json"}, strings.NewReader(blankHeader), &out, &errBuf); code != exitOK {
		t.Fatalf("header + blank line exit=%d stderr=%s", code, errBuf.String())
	}
	var blankSum pathshape.Summary
	if err := json.Unmarshal(out.Bytes(), &blankSum); err != nil {
		t.Fatal(err)
	}
	if blankSum.Total.Count != 2 || blankSum.Total.Size != 300 || strings.Contains(out.String(), `"unsized_files"`) {
		t.Fatalf("header + blank line mismatch: %+v\n%s", blankSum.Total, out.String())
	}

	// 8. Explicit --input=size-key rejects a non-numeric header row.
	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"--input", "size-key"}, strings.NewReader("size\tpath\n10\ta.txt\n"), &out, &errBuf); code != exitError {
		t.Fatalf("explicit size-key header exit=%d, want %d", code, exitError)
	}

	// 9. --emit-rules refuses overwriting a same-file hard-link alias.
	hardAlias := filepath.Join(dir, "list-alias.tsv")
	if err := os.Link(listFile, hardAlias); err == nil {
		out.Reset()
		errBuf.Reset()
		if code := run(context.Background(), []string{"--emit-rules", hardAlias, listFile}, nil, &out, &errBuf); code != exitUsage {
			t.Fatalf("--emit-rules hard-link alias exit=%d, want %d", code, exitUsage)
		}
	}

	// 10. --help writes to stdout with empty stderr.
	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"--help"}, nil, &out, &errBuf); code != exitOK {
		t.Fatalf("--help exit=%d, want %d", code, exitOK)
	}
	if !strings.Contains(out.String(), "Usage: pathshape") || errBuf.Len() != 0 {
		t.Fatalf("--help stdout/stderr mismatch: out=%q err=%q", out.String(), errBuf.String())
	}

	// 11. Leading ./ normalization matches between plain paths and -0 NUL input.
	plainIn := "./sub/item-01.csv\n./sub/item-02.csv\n./sub/item-03.csv\n"
	nullIn := "./sub/item-01.csv\x00./sub/item-02.csv\x00./sub/item-03.csv\x00"
	var outPlain, outNull bytes.Buffer
	errBuf.Reset()
	if code := run(context.Background(), []string{"--json", "--prefix", "sub"}, strings.NewReader(plainIn), &outPlain, &errBuf); code != exitOK {
		t.Fatalf("plain ./ exit=%d stderr=%s", code, errBuf.String())
	}
	errBuf.Reset()
	if code := run(context.Background(), []string{"-0", "--json", "--prefix", "sub"}, strings.NewReader(nullIn), &outNull, &errBuf); code != exitOK {
		t.Fatalf("null ./ exit=%d stderr=%s", code, errBuf.String())
	}
	if outPlain.String() != outNull.String() {
		t.Fatalf("plain vs -0 ./ JSON diverged:\nplain: %s\nnull:  %s", outPlain.String(), outNull.String())
	}
	var normSum pathshape.Summary
	if err := json.Unmarshal(outPlain.Bytes(), &normSum); err != nil {
		t.Fatal(err)
	}
	if normSum.Total.Count != 3 {
		t.Fatalf("normalized ./ count=%d, want 3", normSum.Total.Count)
	}
}

func TestCLISelectAndOutside(t *testing.T) {
	var listing strings.Builder
	for i := 1; i <= 10; i++ {
		fmt.Fprintf(&listing, "1000\tbackups/2026-03-%02d/db-%04d.sql.gz\n", (i%5)+1, i)
		fmt.Fprintf(&listing, "200\tbackups/2026-03-%02d/db-%04d.sql.gz.sha256\n", (i%5)+1, i)
	}
	listing.WriteString("50\tREADME.md\n")
	listing.WriteString("75\tnotes/todo.txt\n")

	dir := t.TempDir()
	listFile := filepath.Join(dir, "list.tsv")
	rulesFile := filepath.Join(dir, "rules.json")
	if err := os.WriteFile(listFile, []byte(listing.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	// Select pattern group 1 directly (two-pass + emit-rules) and verify exact count (20 files in suffix group).
	var selOut, errBuf bytes.Buffer
	if code := run(context.Background(), []string{"--emit-rules", rulesFile, "--select", "1", listFile}, nil, &selOut, &errBuf); code != exitOK {
		t.Fatalf("--select 1 exit=%d stderr=%s", code, errBuf.String())
	}
	gotSel := strings.Split(strings.TrimSpace(selOut.String()), "\n")
	if len(gotSel) != 20 {
		t.Fatalf("--select 1 got %d paths, want 20:\n%s", len(gotSel), selOut.String())
	}

	// Replay saved rules with --outside and verify exact 2 outside paths.
	var outBuf bytes.Buffer
	errBuf.Reset()
	if code := run(context.Background(), []string{"--rules", rulesFile, "--outside", listFile}, nil, &outBuf, &errBuf); code != exitOK {
		t.Fatalf("--rules --outside exit=%d stderr=%s", code, errBuf.String())
	}
	gotOutside := strings.Split(strings.TrimSpace(outBuf.String()), "\n")
	if len(gotOutside) != 2 || gotOutside[0] != "README.md" || gotOutside[1] != "notes/todo.txt" {
		t.Fatalf("--outside got %q, want [README.md notes/todo.txt]", gotOutside)
	}

	// Verify -0 --outside emits NUL-delimited output on stdin.
	var nulIn strings.Builder
	for i := 1; i <= 6; i++ {
		fmt.Fprintf(&nulIn, "logs/app-%04d.log\x00", i)
	}
	nulIn.WriteString("stray.txt\x00")
	outBuf.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"-0", "--outside"}, strings.NewReader(nulIn.String()), &outBuf, &errBuf); code != exitOK {
		t.Fatalf("-0 --outside exit=%d stderr=%s", code, errBuf.String())
	}
	if outBuf.String() != "stray.txt\x00" {
		t.Fatalf("-0 --outside got %q, want %q", outBuf.String(), "stray.txt\x00")
	}

	// Out-of-range --select and conflicting flags fail with exitUsage.
	for _, args := range [][]string{
		{"--select", "0", listFile},
		{"--select", "9", listFile},
		{"--select", "1", "--outside", listFile},
		{"--outside", "--estimate", listFile},
		{"--outside", "--json", listFile},
		{"--explain", "--json", listFile},
		{"--explain", "--outside", listFile},
		{"--explain", "--emit-rules", "-", listFile},
	} {
		outBuf.Reset()
		errBuf.Reset()
		if code := run(context.Background(), args, nil, &outBuf, &errBuf); code != exitUsage {
			t.Fatalf("args %v: exit=%d, want %d (stderr=%s)", args, code, exitUsage, errBuf.String())
		}
	}

	// --explain renders diagnostic report cleanly.
	outBuf.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"--explain", listFile}, nil, &outBuf, &errBuf); code != exitOK {
		t.Fatalf("--explain exit=%d stderr=%s", code, errBuf.String())
	}
	for _, want := range []string{"Explain:", "Algorithm:", "Decision: summarized", "Selected groups"} {
		if !strings.Contains(outBuf.String(), want) {
			t.Fatalf("--explain output missing %q:\n%s", want, outBuf.String())
		}
	}
}

func TestCLIColorSuppression(t *testing.T) {
	in := strings.Join([]string{
		"100\tdata/HG00096/HG00096.cram",
		"100\tdata/HG00171/HG00171.cram",
		"100\tdata/NA12878/NA12878.cram",
		"100\tdata/NA19240/NA19240.cram",
	}, "\n") + "\n"

	// Non-terminal buffer stdout must never emit ANSI escapes.
	var out, errBuf bytes.Buffer
	if code := run(context.Background(), nil, strings.NewReader(in), &out, &errBuf); code != exitOK {
		t.Fatalf("default table exit=%d stderr=%s", code, errBuf.String())
	}
	if strings.Contains(out.String(), "\x1b[") {
		t.Fatalf("non-terminal output contained ANSI escapes:\n%q", out.String())
	}

	// Explicit --no-color flag is accepted and emits plain text.
	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"--no-color"}, strings.NewReader(in), &out, &errBuf); code != exitOK {
		t.Fatalf("--no-color exit=%d stderr=%s", code, errBuf.String())
	}
	if strings.Contains(out.String(), "\x1b[") {
		t.Fatalf("--no-color output contained ANSI escapes:\n%q", out.String())
	}

	// Regular files, --no-color, NO_COLOR, and TERM=dumb all disable stdoutColor.
	tmp, err := os.CreateTemp(t.TempDir(), "out-*.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer tmp.Close()
	if stdoutColor(tmp, false) {
		t.Fatal("stdoutColor returned true for a regular file")
	}
	if stdoutColor(&out, false) {
		t.Fatal("stdoutColor returned true for bytes.Buffer")
	}
	if stdoutColor(tmp, true) {
		t.Fatal("stdoutColor returned true with --no-color")
	}

	t.Setenv("NO_COLOR", "1")
	if stdoutColor(os.Stdout, false) {
		t.Fatal("stdoutColor returned true when NO_COLOR is set")
	}
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "dumb")
	if stdoutColor(os.Stdout, false) {
		t.Fatal("stdoutColor returned true when TERM=dumb")
	}
}

func TestCLIErgonomicsFlagsGzipAndDirDrillDown(t *testing.T) {
	ctx := context.Background()

	// 1. Flags after PATH (both boolean and value flags, plus "-" stdin).
	var plain strings.Builder
	for i := 1; i <= 12; i++ {
		fmt.Fprintf(&plain, "%d\tsub/part-%04d.parquet\n", 100*i, i)
	}
	dir := t.TempDir()
	listFile := filepath.Join(dir, "listing.tsv")
	if err := os.WriteFile(listFile, []byte(plain.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	var beforeOut, afterOut, stdinAfterOut, errBuf bytes.Buffer
	if code := run(ctx, []string{"--prefix", "sub", "--json", listFile}, nil, &beforeOut, &errBuf); code != exitOK {
		t.Fatalf("flags before PATH exit=%d stderr=%s", code, errBuf.String())
	}
	if code := run(ctx, []string{listFile, "--prefix", "sub", "--json"}, nil, &afterOut, &errBuf); code != exitOK {
		t.Fatalf("flags after PATH exit=%d stderr=%s", code, errBuf.String())
	}
	if beforeOut.String() != afterOut.String() {
		t.Fatalf("flags-after-PATH mismatch:\nbefore:\n%s\nafter:\n%s", beforeOut.String(), afterOut.String())
	}
	if code := run(ctx, []string{"-", "--prefix", "sub", "--json"}, strings.NewReader(plain.String()), &stdinAfterOut, &errBuf); code != exitOK {
		t.Fatalf("stdin - before flags exit=%d stderr=%s", code, errBuf.String())
	}
	if beforeOut.String() != stdinAfterOut.String() {
		t.Fatalf("stdin '-' before flags mismatch")
	}

	// 2. Transparent gzip decompression for both regular .gz files and gzipped stdin.
	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	if _, err := gzw.Write([]byte(plain.String())); err != nil {
		t.Fatal(err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatal(err)
	}
	gzFile := filepath.Join(dir, "listing.tsv.gz")
	if err := os.WriteFile(gzFile, gzBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	var gzFileOut, gzStdinOut bytes.Buffer
	if code := run(ctx, []string{gzFile, "--prefix", "sub", "--json"}, nil, &gzFileOut, &errBuf); code != exitOK {
		t.Fatalf("gzip file exit=%d stderr=%s", code, errBuf.String())
	}
	if gzFileOut.String() != beforeOut.String() {
		t.Fatalf("gzip file JSON differs from plain file:\ngot:\n%s\nwant:\n%s", gzFileOut.String(), beforeOut.String())
	}
	if code := run(ctx, []string{"--prefix", "sub", "--json"}, bytes.NewReader(gzBuf.Bytes()), &gzStdinOut, &errBuf); code != exitOK {
		t.Fatalf("gzip stdin exit=%d stderr=%s", code, errBuf.String())
	}
	if gzStdinOut.String() != beforeOut.String() {
		t.Fatalf("gzip stdin JSON differs from plain file:\ngot:\n%s\nwant:\n%s", gzStdinOut.String(), beforeOut.String())
	}

	// 3. Local directory Next: drill-down suggests the direct subfolder path,
	//    and --prefix prunes unrelated sibling directories via fs.SkipDir.
	tree := filepath.Join(dir, "tree")
	for _, rel := range []string{
		"scans/run-01.dat", "scans/run-02.dat", "scans/dark-01.fit", "scans/dark-02.fit",
		"scans/flat-01.raw", "scans/flat-02.raw", "scans/bias-01.tif", "scans/bias-02.tif",
		"misc/readme.md", "misc/notes.txt", "misc/todo.txt", "misc/changelog.md",
		"misc/alpha.cfg", "misc/bravo.ini", "misc/charlie.toml", "misc/delta.yaml",
		"misc/echo.json", "misc/foxtrot.xml",
	} {
		full := filepath.Join(tree, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("hello"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var treeOut bytes.Buffer
	errBuf.Reset()
	if code := run(ctx, []string{tree}, nil, &treeOut, &errBuf); code != exitOK {
		t.Fatalf("tree exit=%d stderr=%s", code, errBuf.String())
	}
	wantNext := "Next: pathshape " + shellQuoteArg(filepath.Join(tree, "scans"))
	if !strings.Contains(treeOut.String(), wantNext) {
		t.Fatalf("expected direct directory Next: %q, got:\n%s", wantNext, treeOut.String())
	}

	// Unreadable sibling directory must be pruned (not warned) when --prefix targets scans/.
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		locked := filepath.Join(tree, "locked")
		if err := os.MkdirAll(locked, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(locked, "secret.txt"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(locked, 0o000); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(locked, 0o755)

		var prefixOut, prefixErr bytes.Buffer
		if code := run(ctx, []string{tree, "--prefix", "scans", "--json"}, nil, &prefixOut, &prefixErr); code != exitOK {
			t.Fatalf("pruned --prefix exit=%d stderr=%s", code, prefixErr.String())
		}
		if prefixErr.Len() != 0 {
			t.Fatalf("expected no warning for pruned sibling dir, got stderr:\n%s", prefixErr.String())
		}
	}
}

func TestCLISnapshotDiagnosticsAndFingerprint(t *testing.T) {
	ctx := context.Background()

	// 1. passFingerprint.add is order-independent and zero-allocation.
	var fp1, fp2 passFingerprint
	entries := []struct {
		k string
		n int64
	}{
		{"a/part-0001.parquet", 1024},
		{"b/part-0002.parquet", 2048},
		{"c/part-0003.parquet", -1},
	}
	for _, e := range entries {
		fp1.add(e.k, e.n)
	}
	for i := len(entries) - 1; i >= 0; i-- {
		fp2.add(entries[i].k, entries[i].n)
	}
	if fp1 != fp2 {
		t.Fatalf("passFingerprint not order-independent: %+v vs %+v", fp1, fp2)
	}
	if allocs := testing.AllocsPerRun(100, func() {
		var f passFingerprint
		f.add("warehouse/day=2026-01-01/part-00001.parquet", 123456)
	}); allocs != 0 {
		t.Fatalf("passFingerprint.add allocated %.1f times, want 0", allocs)
	}

	// 2. Single-walk buffered directory snapshot replays cleanly even when spilled (--buffer 0)
	//    and even if a file is modified concurrently right after Pass 1.
	dir := t.TempDir()
	tree := filepath.Join(dir, "live")
	for i := 1; i <= 10; i++ {
		p := filepath.Join(tree, "runs", fmt.Sprintf("part-%02d.dat", i))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("hello"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var notes scanNotes
	scan, cleanup := openDirSource(ctx, tree, "", 0, false, io.Discard, &notes)
	defer cleanup()
	pass1Count := 0
	if err := scan(func(key string, size int64) error {
		pass1Count++
		return nil
	}); err != nil {
		t.Fatalf("dir snapshot pass 1: %v", err)
	}
	// Mutate the live directory before Pass 2; Pass 2 must still see Pass 1's snapshot.
	if err := os.WriteFile(filepath.Join(tree, "runs", "part-01.dat"), []byte("modified-and-longer"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, "runs", "part-99.dat"), []byte("brand-new"), 0o644); err != nil {
		t.Fatal(err)
	}
	pass2Count := 0
	if err := scan(func(key string, size int64) error {
		pass2Count++
		if size != 5 {
			t.Fatalf("pass 2 saw mutated size %d for %s, want 5", size, key)
		}
		return nil
	}); err != nil {
		t.Fatalf("dir snapshot pass 2: %v", err)
	}
	if pass1Count != 10 || pass2Count != 10 {
		t.Fatalf("snapshot counts pass1=%d pass2=%d, want 10/10", pass1Count, pass2Count)
	}

	// 3. aws s3 ls --human-readable is rejected explicitly instead of misparsed as paths.
	humanS3 := "2026-03-01 12:00:00   12.3 KiB logs/app-0001.log\n2026-03-01 12:00:01    0 Bytes logs/app-0002.log\n"
	var out, errBuf bytes.Buffer
	if code := run(ctx, nil, strings.NewReader(humanS3), &out, &errBuf); code != exitError {
		t.Fatalf("s3 --human-readable exit=%d, want %d (stderr=%s)", code, exitError, errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "--human-readable") {
		t.Fatalf("expected --human-readable error, got: %s", errBuf.String())
	}

	// 4. Stale --rules replay (>50% Outside) emits a stderr note without affecting stdout JSON.
	rulesFile := filepath.Join(dir, "rules.json")
	var day1, day2 strings.Builder
	for i := 1; i <= 10; i++ {
		fmt.Fprintf(&day1, "100\tday1/part-%04d.parquet\n", i)
		fmt.Fprintf(&day2, "100\tday2/part-%04d.parquet\n", i)
	}
	day1File := filepath.Join(dir, "day1.tsv")
	day2File := filepath.Join(dir, "day2.tsv")
	if err := os.WriteFile(day1File, []byte(day1.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(day2File, []byte(day2.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if code := run(ctx, []string{"--emit-rules", rulesFile, day1File}, nil, &out, &errBuf); code != exitOK {
		t.Fatalf("emit-rules exit=%d stderr=%s", code, errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	if code := run(ctx, []string{"--rules", rulesFile, "--json", day2File}, nil, &out, &errBuf); code != exitOK {
		t.Fatalf("stale --rules exit=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "saved rules left 100% of files outside patterns") {
		t.Fatalf("expected stale-rules stderr note, got: %q", errBuf.String())
	}

	// 5. --prefix matching 0 of N entries emits a stderr note.
	out.Reset()
	errBuf.Reset()
	if code := run(ctx, []string{"--prefix", "missing", day1File}, nil, &out, &errBuf); code != exitOK {
		t.Fatalf("missing prefix exit=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(errBuf.String(), `note: --prefix "missing/" matched no entries`) {
		t.Fatalf("expected empty-prefix stderr note, got: %q", errBuf.String())
	}

	// 6. -0 on a newline-delimited stream emits a stderr note.
	out.Reset()
	errBuf.Reset()
	if code := run(ctx, []string{"-0"}, strings.NewReader("a/1.txt\na/2.txt\na/3.txt\n"), &out, &errBuf); code != exitOK {
		t.Fatalf("-0 newline exit=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "--null read 1 entry containing newlines") {
		t.Fatalf("expected -0 newline stderr note, got: %q", errBuf.String())
	}

	// 7. No duplicated "pathshape: pathshape:" error prefix on library errors.
	overflow := fmt.Sprintf("%d\ta/1.bin\n%d\ta/2.bin\n", int64(1)<<62, int64(1)<<62)
	out.Reset()
	errBuf.Reset()
	if code := run(ctx, nil, strings.NewReader(overflow), &out, &errBuf); code != exitError {
		t.Fatalf("size overflow exit=%d, want %d", code, exitError)
	}
	if strings.Contains(errBuf.String(), "pathshape: pathshape:") {
		t.Fatalf("duplicate pathshape: prefix in error: %q", errBuf.String())
	}

	// 8. Summary JSON uses sentinel-free rules (no \u0000/\u0001), outside,
	//    file_share/size_share, no modified_at, and includes prefix when set.
	out.Reset()
	errBuf.Reset()
	if code := run(ctx, []string{"--prefix", "day1", "--json", day1File}, nil, &out, &errBuf); code != exitOK {
		t.Fatalf("json summary exit=%d stderr=%s", code, errBuf.String())
	}
	js := out.String()
	for _, bad := range []string{`\u0000`, `\u0001`, `"without_template"`, `"modified_at"`} {
		if strings.Contains(js, bad) {
			t.Fatalf("Summary JSON unexpectedly contained %s:\n%s", bad, js)
		}
	}
	for _, good := range []string{`"prefix": "day1/"`, `"outside":`, `"file_share":`, `"size_share":`, `"literals":`, `"captures":`} {
		if !strings.Contains(js, good) {
			t.Fatalf("Summary JSON missing %s:\n%s", good, js)
		}
	}

	// 9. /dev/stdin on Unix reads stdin instead of being refused as a symlink.
	if runtime.GOOS != "windows" {
		out.Reset()
		errBuf.Reset()
		in := "10\truns/part-01.csv\n20\truns/part-02.csv\n30\truns/part-03.csv\n"
		if code := run(ctx, []string{"--json", "/dev/stdin"}, strings.NewReader(in), &out, &errBuf); code != exitOK {
			t.Fatalf("/dev/stdin exit=%d stderr=%s", code, errBuf.String())
		}
		if !strings.Contains(out.String(), `"file_count": 3`) {
			t.Fatalf("/dev/stdin unexpected json:\n%s", out.String())
		}
	}

	// 10. Auto-detected format parse failure hints --input override.
	out.Reset()
	errBuf.Reset()
	bad := "100\ta/part-01.csv\nnot-a-size\ta/part-02.csv\n"
	if code := run(ctx, nil, strings.NewReader(bad), &out, &errBuf); code != exitError {
		t.Fatalf("auto-detect mismatch exit=%d, want %d", code, exitError)
	}
	if !strings.Contains(errBuf.String(), "auto-detected size-key; pass --input to override") {
		t.Fatalf("expected --input override hint in error, got: %q", errBuf.String())
	}
}

// Lines before a listing must never turn it into plain paths, which would
// count sizes as names and report no bytes.
func TestCLIAutoDetectLeadingLines(t *testing.T) {
	const tsv = "100\ta/f-001.txt\n100\ta/f-002.txt\n100\ta/f-003.txt\n"
	const s3 = "2026-01-01 00:00:00        100 a/f-001.txt\n2026-01-01 00:00:00        200 a/f-002.txt\n"
	paths := strings.Repeat("a/plain.txt\n", autoDetectLines)

	for _, tc := range []struct {
		name, in    string
		count, size int64
		stderr      string // in stderr, whatever the exit code
		fails       bool
	}{
		{name: "comment", in: "# exported 2026-12-21\n" + tsv, count: 3, size: 300, stderr: "skipped 1 leading comment"},
		{name: "comment_with_tab_number", in: "# total_files\t3\n" + tsv, count: 3, size: 300, stderr: "skipped 1 leading comment"},
		{name: "comments_and_header", in: "# a\n#b\nsize\tpath\n" + tsv, count: 3, size: 300, stderr: "skipped 2 leading comment"},
		{name: "comment_before_s3", in: "# a\n" + s3, count: 2, size: 300, stderr: "skipped 1 leading comment"},
		{name: "banner", in: "Listing for bucket foo\n" + tsv, fails: true, stderr: "line 2 looks like size-key but line 1 does not"},
		{name: "warning_before_s3", in: "warning: skipping\n\n" + s3, fails: true, stderr: "line 3 looks like s3-ls but line 1 does not"},
		{name: "two_headers", in: "a\tb\nsize\tpath\n" + tsv, fails: true, stderr: "line 3 looks like size-key"},
		{name: "last_held_line", in: strings.Repeat("a/plain.txt\n", autoDetectLines-1) + tsv, fails: true, stderr: "pass --input"},
		// Past the window a listing of plain paths may hold any name.
		{name: "past_the_window", in: paths + "100\tb\n", count: autoDetectLines + 1},
		{name: "names_with_a_hash", in: "#notes.txt\n#todo.txt\n", count: 2},
		{name: "short_list", in: "one.txt\ntwo.txt\n", count: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			code := run(context.Background(), []string{"--json"}, strings.NewReader(tc.in), &out, &errBuf)
			if want := map[bool]int{false: exitOK, true: exitError}[tc.fails]; code != want {
				t.Fatalf("exit=%d, want %d (stderr=%s)", code, want, errBuf.String())
			}
			if !strings.Contains(errBuf.String(), tc.stderr) || tc.stderr == "" && errBuf.Len() > 0 {
				t.Fatalf("stderr=%q, want %q in it", errBuf.String(), tc.stderr)
			}
			if tc.fails {
				return
			}
			var s pathshape.Summary
			if err := json.Unmarshal(out.Bytes(), &s); err != nil {
				t.Fatal(err)
			}
			if s.Total.Count != tc.count || s.Total.Size != tc.size {
				t.Fatalf("total %+v, want %d files of %d bytes", s.Total, tc.count, tc.size)
			}
		})
	}
}

func TestCLIPrefixHintsAtLeadingDotSlash(t *testing.T) {
	var out, errBuf bytes.Buffer
	in := "10\t./a/f-001.txt\n10\t./a/f-002.txt\n"
	if code := run(context.Background(), []string{"--prefix", "a/"}, strings.NewReader(in), &out, &errBuf); code != exitOK {
		t.Fatalf("exit=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(errBuf.String(), `keys here start with "./"`) {
		t.Fatalf("stderr=%q", errBuf.String())
	}
}

// NUL-delimited records carry sizes beside names that hold any other
// character, on both passes and in selection.
func TestCLINullDelimitedSizes(t *testing.T) {
	names := []string{"a/f-001.txt", "a/f-002.txt", "a/f-003.txt", "odd\nname\there.txt"}
	records := func(format string) string {
		var b strings.Builder
		for i, n := range names {
			if format == "size-key" {
				fmt.Fprintf(&b, "%d\t%s\x00", 100*(i+1), n)
			} else {
				fmt.Fprintf(&b, "%s\t%d\x00", n, 100*(i+1))
			}
		}
		return b.String()
	}
	for _, format := range []string{"size-key", "key-size"} {
		for _, extra := range [][]string{nil, {"--workers", "4"}, {"--buffer", "0"}, {"--estimate"}} {
			var out, errBuf bytes.Buffer
			args := append([]string{"-0", "--input", format, "--json"}, extra...)
			if code := run(context.Background(), args, strings.NewReader(records(format)), &out, &errBuf); code != exitOK {
				t.Fatalf("%v exit=%d stderr=%s", args, code, errBuf.String())
			}
			var s pathshape.Summary
			if err := json.Unmarshal(out.Bytes(), &s); err != nil {
				t.Fatal(err)
			}
			if s.Total.Count != 4 || s.Total.Size != 1000 || s.Total.Unsized != 0 {
				t.Fatalf("%v total %+v", args, s.Total)
			}
		}
		var out, errBuf bytes.Buffer
		if code := run(context.Background(), []string{"-0", "--input", format, "--outside"}, strings.NewReader(records(format)), &out, &errBuf); code != exitOK || out.String() != names[3]+"\x00" {
			t.Fatalf("%s --outside exit=%d out=%q stderr=%s", format, code, out.String(), errBuf.String())
		}
	}

	var out, errBuf bytes.Buffer
	if code := run(context.Background(), []string{"-0", "--input", "size-key"}, strings.NewReader("1\ta\x00b\x00"), &out, &errBuf); code != exitError || !strings.Contains(errBuf.String(), "record 2 (size-key)") {
		t.Fatalf("bad record exit=%d stderr=%s", code, errBuf.String())
	}
	errBuf.Reset()
	if code := run(context.Background(), []string{"-0", "--input", "s3-ls"}, strings.NewReader(""), &out, &errBuf); code != exitUsage {
		t.Fatalf("-0 s3-ls exit=%d stderr=%s", code, errBuf.String())
	}

	// A single NUL-terminated entry containing a newline must not emit the
	// "omit -0" warning.
	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"-0", "--input", "size-key", "--json"}, strings.NewReader("100\todd\nname.txt\x00"), &out, &errBuf); code != exitOK {
		t.Fatalf("single NUL record with newline exit=%d stderr=%s", code, errBuf.String())
	}
	if errBuf.Len() != 0 {
		t.Fatalf("unexpected stderr on valid NUL-terminated single record: %q", errBuf.String())
	}

	// Passing a newline-delimited key-size listing to -0 --input key-size must
	// fail rather than silently trimming trailing newlines off the last size.
	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"-0", "--input", "key-size"}, strings.NewReader("a.txt\t100\nb.txt\t200\n"), &out, &errBuf); code != exitError {
		t.Fatalf("newline key-size under -0 exit=%d, want %d (stderr=%s)", code, exitError, errBuf.String())
	}

	// Auto-detecting key-size must check the last tab so a tab in line 1's key
	// does not cause settleLeading to discard line 1 as a header.
	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"--json"}, strings.NewReader("weird\tname.txt\t100\nnormal.txt\t200\n"), &out, &errBuf); code != exitOK {
		t.Fatalf("key-size with tab in first key exit=%d stderr=%s", code, errBuf.String())
	}
	var ks pathshape.Summary
	if err := json.Unmarshal(out.Bytes(), &ks); err != nil {
		t.Fatal(err)
	}
	if ks.Total.Count != 2 || ks.Total.Size != 300 {
		t.Fatalf("key-size with tab in first key total=%+v, want 2 files of 300 bytes", ks.Total)
	}
}

func TestShowOutsideFlag(t *testing.T) {
	var sb strings.Builder
	for i := 1; i <= 60; i++ {
		fmt.Fprintf(&sb, "1024\tdata/part-%04d.parquet\n", i)
	}
	for i, name := range []string{"COPYING", "LICENSE", "README.md", "dataset_config.yaml", "dataset_description.json", "manifest.json"} {
		fmt.Fprintf(&sb, "%d\t%s\n", 100+i, name)
	}
	for i, name := range []string{"alpha.yaml", "bravo.json", "charlie.txt", "delta.csv", "echo.toml", "foxtrot.xml", "golf.ini", "hotel.cfg", "india.tsv", "juliet.md"} {
		fmt.Fprintf(&sb, "%d\t%s\n", 500+i, name)
	}
	fmt.Fprintf(&sb, "%d\tdeep/huge_outlier.bin\n", 9_000_000)
	listing := sb.String()

	// Default table omits outside examples and descriptor summary line.
	var out, errBuf bytes.Buffer
	if code := run(context.Background(), []string{"--input", "size-key"}, strings.NewReader(listing), &out, &errBuf); code != exitOK {
		t.Fatalf("default exit=%d stderr=%s", code, errBuf.String())
	}
	if strings.Contains(out.String(), "Outside, e.g.") {
		t.Fatalf("default output should not list outside examples:\n%s", out.String())
	}

	// --show-outside 10 shows 10 outside entries without --full.
	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"--input", "size-key", "--show-outside", "10"}, strings.NewReader(listing), &out, &errBuf); code != exitOK {
		t.Fatalf("--show-outside 10 exit=%d stderr=%s", code, errBuf.String())
	}
	var outsideLine string
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.HasPrefix(line, "  Outside, e.g. ") {
			outsideLine = line
			break
		}
	}
	if outsideLine == "" {
		t.Fatalf("--show-outside 10 missing Outside, e.g. line:\n%s", out.String())
	}
	if items := strings.Split(strings.TrimPrefix(outsideLine, "  Outside, e.g. "), ", "); len(items) != 10 {
		t.Fatalf("--show-outside 10 printed %d items, want 10: %q", len(items), outsideLine)
	}
	if !strings.Contains(outsideLine, "README.md") || !strings.Contains(outsideLine, "deep/huge_outlier.bin") {
		t.Fatalf("--show-outside 10 missing expected files: %q", outsideLine)
	}

	// --full --show-outside 12 overrides --full's default of 8 and prints up to 5 descriptors.
	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"--input", "size-key", "--full", "--show-outside", "12"}, strings.NewReader(listing), &out, &errBuf); code != exitOK {
		t.Fatalf("--full --show-outside 12 exit=%d stderr=%s", code, errBuf.String())
	}
	var allOutside, allDesc string
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.HasPrefix(line, "  Outside, e.g. ") {
			allOutside = line
		}
		if strings.HasPrefix(line, "  README, LICENSE") {
			allDesc = line
		}
	}
	if items := strings.Split(strings.TrimPrefix(allOutside, "  Outside, e.g. "), ", "); len(items) != 12 {
		t.Fatalf("--full --show-outside 12 printed %d items, want 12: %q", len(items), allOutside)
	}
	_, descEx, ok := strings.Cut(allDesc, " · e.g. ")
	if !ok || len(strings.Split(descEx, ", ")) != 5 {
		t.Fatalf("--full descriptor line unexpected: %q", allDesc)
	}

	// Invalid flag values and combinations return exitUsage.
	for _, bad := range [][]string{
		{"--show-outside", "-1"},
		{"--outside", "--show-outside", "5"},
		{"--select", "1", "--show-outside", "5"},
		{"--emit-rules", "-", "--show-outside", "5"},
	} {
		out.Reset()
		errBuf.Reset()
		if code := run(context.Background(), bad, strings.NewReader(listing), &out, &errBuf); code != exitUsage {
			t.Fatalf("%v exit=%d, want %d (stderr=%s)", bad, code, exitUsage, errBuf.String())
		}
	}

	// --estimate --show-outside works on a complete sample (no stderr note) and
	// emits a stderr note when --estimate produces an incomplete-sample estimate.
	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"--input", "size-key", "--estimate", "--show-outside", "5"}, strings.NewReader(listing), &out, &errBuf); code != exitOK {
		t.Fatalf("--estimate --show-outside (complete) exit=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "  Outside, e.g. ") || errBuf.Len() != 0 {
		t.Fatalf("--estimate --show-outside (complete) unexpected out=%q stderr=%q", out.String(), errBuf.String())
	}
	// An ineligible key over 4 KiB makes Sampler.Complete() false.
	incompleteListing := listing + "10\toversized/" + strings.Repeat("a", 4100) + ".bin\n"
	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"--input", "size-key", "--estimate", "--show-outside", "5"}, strings.NewReader(incompleteListing), &out, &errBuf); code != exitOK {
		t.Fatalf("--estimate --show-outside (incomplete) exit=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "--show-outside has no effect on an incomplete-sample estimate") {
		t.Fatalf("--estimate --show-outside (incomplete) missing stderr note: %q", errBuf.String())
	}

	// --help documents --show-outside.
	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"--help"}, nil, &out, &errBuf); code != exitOK || !strings.Contains(out.String(), "--show-outside") {
		t.Fatalf("--help exit=%d missing --show-outside:\n%s", code, out.String())
	}
}

// --values and --full add to the report, whose hints name them, and the names
// they replace are refused.
func TestReportFlags(t *testing.T) {
	const listing = "a/run-01.csv\na/run-02.csv\na/run-03.csv\n"
	report := func(args ...string) (string, int) {
		var out, errBuf bytes.Buffer
		code := run(context.Background(), args, strings.NewReader(listing), &out, &errBuf)
		return out.String(), code
	}
	if got, code := report("--values"); code != exitOK || !strings.Contains(got, "3 values in 01..03, none missing") {
		t.Errorf("--values: exit %d:\n%s", code, got)
	}
	if got, code := report("--full"); code != exitOK || !strings.Contains(got, "an unknown share of logical bytes") {
		t.Errorf("--full: exit %d:\n%s", code, got)
	}
	for _, flag := range []string{"--fields", "--all", "--folders", "--patterns"} {
		if _, code := report(flag); code != exitUsage {
			t.Errorf("%s: exit %d, want %d", flag, code, exitUsage)
		}
	}
}
