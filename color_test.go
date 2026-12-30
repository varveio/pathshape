// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import (
	"bytes"
	"context"
	"regexp"
	"strings"
	"testing"
)

var ansiEscape = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func TestWriteTableColorMatchesPlainWhenStripped(t *testing.T) {
	// Repeated sibling folders with matching folder/file IDs produce both
	// amber cross-segment back-references ({A=...}/{=A}) and cyan placeholders.
	paths := []string{
		"HG00096/HG00096.final.cram",
		"HG00096/HG00096.final.cram.crai",
		"HG00171/HG00171.final.cram",
		"HG00171/HG00171.final.cram.crai",
		"HG00240/HG00240.final.cram",
		"HG00240/HG00240.final.cram.crai",
		"NA12878/NA12878.final.cram",
		"NA12878/NA12878.final.cram.crai",
		"NA19240/NA19240.final.cram",
		"NA19240/NA19240.final.cram.crai",
		"NA20502/NA20502.final.cram",
		"NA20502/NA20502.final.cram.crai",
		"README.md",
	}
	summary, err := Compute(context.Background(), FromPaths(paths))
	if err != nil {
		t.Fatalf("Compute: %v", err)
	}

	for _, width := range []int{0, 80, 48} {
		var plain, colored bytes.Buffer
		if err := WriteTable(&plain, summary, "bucket", "", TableOptions{Width: width, Color: false}); err != nil {
			t.Fatalf("WriteTable plain (width=%d): %v", width, err)
		}
		if err := WriteTable(&colored, summary, "bucket", "", TableOptions{Width: width, Color: true}); err != nil {
			t.Fatalf("WriteTable colored (width=%d): %v", width, err)
		}

		if strings.Contains(plain.String(), "\x1b[") {
			t.Fatalf("plain output contains ANSI escapes (width=%d):\n%q", width, plain.String())
		}
		if width != 48 && !strings.Contains(colored.String(), ansiCyan) {
			t.Fatalf("colored output missing cyan placeholders (width=%d):\n%q", width, colored.String())
		}
		if !strings.Contains(colored.String(), ansiAmber) {
			t.Fatalf("colored output missing amber back-references (width=%d):\n%q", width, colored.String())
		}
		if got := ansiEscape.ReplaceAllString(colored.String(), ""); got != plain.String() {
			t.Fatalf("stripped colored output differs from plain (width=%d):\ngot:\n%s\nwant:\n%s", width, got, plain.String())
		}
	}

	// Folders view must also round-trip identically when ANSI escapes are stripped.
	var plainFolders, coloredFolders bytes.Buffer
	if err := WriteTable(&plainFolders, summary, "bucket", "", TableOptions{View: ViewFolders, Color: false}); err != nil {
		t.Fatalf("WriteTable folders plain: %v", err)
	}
	if err := WriteTable(&coloredFolders, summary, "bucket", "", TableOptions{View: ViewFolders, Color: true}); err != nil {
		t.Fatalf("WriteTable folders colored: %v", err)
	}
	if got := ansiEscape.ReplaceAllString(coloredFolders.String(), ""); got != plainFolders.String() {
		t.Fatalf("stripped colored folders output differs from plain:\ngot:\n%s\nwant:\n%s", got, plainFolders.String())
	}
}

func TestStylePatternHostileEscapesAlreadySanitized(t *testing.T) {
	paths := []string{
		"dir/run-01-\x1b[31mred.log",
		"dir/run-02-\x1b[31mred.log",
		"dir/run-03-\x1b[31mred.log",
		"dir/run-04-\x1b[31mred.log",
	}
	summary, err := Compute(context.Background(), FromPaths(paths))
	if err != nil {
		t.Fatalf("Compute: %v", err)
	}

	var colored bytes.Buffer
	if err := WriteTable(&colored, summary, "hostile\x1b[31m", "", TableOptions{Color: true}); err != nil {
		t.Fatalf("WriteTable: %v", err)
	}
	out := colored.String()
	if strings.Contains(out, "\x1b[31m") {
		t.Fatalf("untrusted ANSI escape passed through raw:\n%q", out)
	}
	if !strings.Contains(out, `\u{1B}[31m`) {
		t.Fatalf("expected sanitized escape sequence in output:\n%q", out)
	}
	if strings.Contains(out, ansiCyan+`{1B}`+ansiReset) {
		t.Fatalf("control-char escape \\u{1B} should not be styled as a variable:\n%q", out)
	}
}

// A file's own braces are literal text, and the field between them is not.
func TestStylePatternLeavesLiteralBraces(t *testing.T) {
	const title = `per suffix: item-\{{01..15}\}{.bin,.idx}`
	want := ansiDim + "per suffix:" + ansiReset + ` item-\{` + ansiCyan + "{01..15}" + ansiReset + `\}` + ansiCyan + "{.bin,.idx}" + ansiReset
	if got := stylePattern(title); got != want {
		t.Fatalf("styled %q, want %q", got, want)
	}
}
