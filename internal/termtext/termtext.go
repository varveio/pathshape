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

// Name writes a file name, or a part of one, so that it is safe to print, no
// two names are written alike, and braces can stand for something else beside
// it: a backslash before each \, { and }, \u{hex} for each unsafe character, and
// \x{hex} for each byte that is not UTF-8.
func Name(s string) string {
	if Clean(s) && !strings.ContainsAny(s, `\{}`) {
		return s
	}
	var escaped strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&escaped, `\x{%X}`, s[i])
		case Unsafe(r):
			fmt.Fprintf(&escaped, `\u{%X}`, r)
		case r == '\\' || r == '{' || r == '}':
			escaped.WriteByte('\\')
			fallthrough
		default:
			escaped.WriteRune(r)
		}
		i += size
	}
	return escaped.String()
}

// Clean reports whether s is UTF-8 with no unsafe character.
func Clean(s string) bool {
	return utf8.ValidString(s) && strings.IndexFunc(s, Unsafe) < 0
}
