// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/varveio/pathshape"
)

// Saved rules may meet a file that a repeated-folder rule and a file-name rule
// both accept. The summary then leaves repeated folders out, and says so.
func TestCLINotesDroppedFolderRules(t *testing.T) {
	var b strings.Builder
	for i := range 60 {
		for j := range 24 {
			fmt.Fprintf(&b, "100\tproj/s%c%cbcd/report_%c.txt\n", 'a'+i%20, 'a'+i/20, 'a'+j)
		}
	}
	for i := range 400 {
		fmt.Fprintf(&b, "100\tproj/batch-%04d/report_a.txt\n", i)
	}
	dir := t.TempDir()
	listing, rules := filepath.Join(dir, "old.tsv"), filepath.Join(dir, "rules.json")
	if err := os.WriteFile(listing, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	summarize := func(in string, args ...string) (pathshape.Summary, string) {
		t.Helper()
		var out, errBuf bytes.Buffer
		if code := run(context.Background(), append(args, "--json"), strings.NewReader(in), &out, &errBuf); code != exitOK {
			t.Fatalf("exit=%d stderr=%s", code, errBuf.String())
		}
		var s pathshape.Summary
		if err := json.Unmarshal(out.Bytes(), &s); err != nil {
			t.Fatal(err)
		}
		return s, errBuf.String()
	}
	if s, stderr := summarize("", "--emit-rules", rules, listing); len(s.Top) != 2 || stderr != "" {
		t.Fatalf("%d rows, stderr=%s; the fixture no longer has a repeated folder", len(s.Top), stderr)
	}
	for _, workers := range []string{"1", "4"} {
		s, stderr := summarize(b.String()+"100\tproj/batch-0400/report_a.txt\n", "--rules", rules, "--workers", workers)
		if !slices.Contains(s.Inference.Reasons, pathshape.ReasonFolderRulesDropped) || !strings.Contains(stderr, "re-learn the rules") {
			t.Fatalf("workers %s: reasons %v, stderr=%s", workers, s.Inference.Reasons, stderr)
		}
	}
}
