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

// stylePattern applies restrained ANSI styling to a line of a terminal-safe
// pattern: "per suffix:" is dimmed, cross-segment back-references ({A=...},
// {=A}) are amber, and other variable placeholders ({...}) are cyan. Literal
// path text stays unstyled, braces of a file's own name (\{) included.
func stylePattern(title string) string {
	var b strings.Builder
	b.Grow(len(title) + 32)

	rest, suffix := strings.CutPrefix(title, suffixLabel)
	if suffix {
		b.WriteString(ansiDim + strings.TrimSuffix(suffixLabel, " ") + ansiReset + " ")
	}
	for token := range patternTokens(rest) {
		content, ok := braceContent(token)
		if !ok {
			b.WriteString(token)
			continue
		}
		b.WriteString(braceColor(content) + token + ansiReset)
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
