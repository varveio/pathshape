// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import "strings"

const (
	ansiReset = "\x1b[0m"
	ansiBold  = "\x1b[1m"
	ansiDim   = "\x1b[2m"
	ansiAmber = "\x1b[33m"
	ansiCyan  = "\x1b[36m"
)

func (p *page) dim(s string) string {
	if !p.color || s == "" {
		return s
	}
	return ansiDim + s + ansiReset
}

func (p *page) bold(s string) string {
	if !p.color || s == "" {
		return s
	}
	return ansiBold + s + ansiReset
}

func (p *page) cyan(s string) string {
	if !p.color || s == "" {
		return s
	}
	return ansiCyan + s + ansiReset
}

func (p *page) pattern(title string) string {
	if !p.color || title == "" {
		return title
	}
	return stylePattern(title)
}

// stylePattern applies restrained ANSI styling to a terminal-safe, already
// width-fitted pattern display string: "per suffix:" is dimmed, cross-segment
// back-references ({A=...}, {=A}) are amber, and other variable placeholders
// ({...}) are cyan. Literal path text stays unstyled.
func stylePattern(title string) string {
	var b strings.Builder
	b.Grow(len(title) + 32)

	rest := title
	if strings.HasPrefix(rest, "per suffix: ") {
		b.WriteString(ansiDim)
		b.WriteString("per suffix:")
		b.WriteString(ansiReset)
		b.WriteByte(' ')
		rest = rest[len("per suffix: "):]
	}

	for len(rest) > 0 {
		open := strings.IndexByte(rest, '{')
		if open < 0 {
			b.WriteString(rest)
			break
		}
		if open >= 2 && rest[open-2:open] == `\u` {
			closeIdx := strings.IndexByte(rest[open:], '}')
			if closeIdx < 0 {
				b.WriteString(rest)
				break
			}
			b.WriteString(rest[:open+closeIdx+1])
			rest = rest[open+closeIdx+1:]
			continue
		}
		b.WriteString(rest[:open])
		rest = rest[open:]

		closeIdx := strings.IndexByte(rest, '}')
		if closeIdx < 0 {
			// A width-truncated pattern may end with an ellipsis inside a brace.
			if strings.HasSuffix(rest, "…") {
				token := rest[:len(rest)-len("…")]
				b.WriteString(braceColor(token[1:]))
				b.WriteString(token)
				b.WriteString(ansiReset)
				b.WriteString("…")
			} else {
				b.WriteString(rest)
			}
			break
		}

		token := rest[:closeIdx+1]
		content := token[1 : len(token)-1]
		b.WriteString(braceColor(content))
		b.WriteString(token)
		b.WriteString(ansiReset)
		rest = rest[closeIdx+1:]
	}
	return b.String()
}

func braceColor(content string) string {
	if strings.HasPrefix(content, "=") {
		return ansiAmber
	}
	if len(content) >= 2 && content[0] >= 'A' && content[0] <= 'Z' && content[1] == '=' {
		return ansiAmber
	}
	return ansiCyan
}
