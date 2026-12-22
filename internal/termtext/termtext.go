// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

// Package termtext makes untrusted names safe to print on a terminal.
package termtext

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Unsafe reports whether r may move the cursor, change how a terminal shows
// the text after it, or begin a line: a control or format character, or a line
// or paragraph separator.
func Unsafe(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
}

// Escape writes each unsafe character of s as \u{hex}, and each byte that is
// not UTF-8 as the replacement character.
func Escape(s string) string {
	if Clean(s) {
		return s
	}
	var escaped strings.Builder
	for _, r := range s {
		if Unsafe(r) {
			fmt.Fprintf(&escaped, `\u{%X}`, r)
		} else {
			escaped.WriteRune(r)
		}
	}
	return escaped.String()
}

// Clean reports whether s is UTF-8 with no unsafe character.
func Clean(s string) bool {
	return utf8.ValidString(s) && strings.IndexFunc(s, Unsafe) < 0
}
