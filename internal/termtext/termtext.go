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

// Path writes a whole path as Name does, with a space at an end of a component
// as \u{20} (Ends). It is how every path of a listing is printed.
func Path(path string) string { return Ends(Name(path)) }

// Ends writes a space that is the first or the last character of a component
// of an escaped path as \u{20}, since the end of a line or a cell shows none.
// Every other space is left as it is.
func Ends(path string) string {
	if !strings.Contains(path, " ") {
		return path
	}
	components := strings.Split(path, "/")
	for i, component := range components {
		if strings.HasPrefix(component, " ") {
			component = `\u{20}` + component[1:]
		}
		if strings.HasSuffix(component, " ") {
			component = component[:len(component)-1] + `\u{20}`
		}
		components[i] = component
	}
	return strings.Join(components, "/")
}

// Clean reports whether s is UTF-8 with no unsafe character.
func Clean(s string) bool {
	return utf8.ValidString(s) && strings.IndexFunc(s, Unsafe) < 0
}
