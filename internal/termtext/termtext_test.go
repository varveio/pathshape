// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package termtext

import "testing"

func TestName(t *testing.T) {
	written := map[string]string{}
	for name, want := range map[string]string{
		"plain name.txt":     "plain name.txt",
		"写真 é":               "写真 é",
		`a\b`:                `a\\b`,
		"{01}":               `\{01\}`,
		"a\nb":               `a\u{A}b`,
		`a\u{A}b`:            `a\\u\{A\}b`,
		"a\xffb":             `a\x{FF}b`,
		`a\x{FF}b`:           `a\\x\{FF\}b`,
		"a\u202eb":           `a\u{202E}b`,
		"\u00ff\ufffd\\\x80": "\u00ff\ufffd" + `\\\x{80}`,
	} {
		got := Name(name)
		if got != want || !Clean(got) {
			t.Errorf("%q: %s, want %s", name, got, want)
		}
		if other, ok := written[got]; ok {
			t.Errorf("%q and %q are both %s", name, other, got)
		}
		written[got] = name
	}
}

func TestPath(t *testing.T) {
	for path, want := range map[string]string{
		"a b/c.txt":  "a b/c.txt",
		" a/b /c d ": `\u{20}a/b\u{20}/c d\u{20}`,
		"a/ /b":      `a/\u{20}/b`,
		`f\01.dat`:   `f\\01.dat`,
	} {
		if got := Path(path); got != want {
			t.Errorf("%q: %s, want %s", path, got, want)
		}
	}
}

func TestEscape(t *testing.T) {
	for in, want := range map[string]string{
		"plain/naïve 写真.txt": "plain/naïve 写真.txt",
		"a\x1b[31mb":         `a\u{1B}[31mb`,
		"a\nb\tc\rd":         `a\u{A}b\u{9}c\u{D}d`,
		"a\u009b2Jb":         `a\u{9B}2Jb`,
		"a\u202eb":           `a\u{202E}b`,
		"a\u2028b\u2029c":    `a\u{2028}b\u{2029}c`,
		"a\xffb\x9b":         "a\ufffdb\ufffd",
	} {
		if got := Escape(in); got != want {
			t.Errorf("Escape(%q) = %q, want %q", in, got, want)
		}
		if Clean(in) != (in == want) {
			t.Errorf("Clean(%q) = %v", in, Clean(in))
		}
		if !Clean(Escape(in)) {
			t.Errorf("Escape(%q) is not clean", in)
		}
	}
}
