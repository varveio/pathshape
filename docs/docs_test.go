// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package docs

import (
	"bufio"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// british matches British spellings that should be written in American English.
var british = regexp.MustCompile(`(?i)\b(?:` +
	`(?:colou|behaviou|favou|honou|neighbou|flavou|labou)r\w*|` +
	`(?:cancel|label|model|travel|total|dial|signal|marshal)l(?:ed|ing)|` +
	`(?:recogn|summar|organ|normal|initial|serial|capital|parenthes|synchron|optim|custom|author|categor|priorit|standard|general|visual|final|util|material|sanit|canonical|character|minim|maxim)is(?:e[sd]?|ing|ations?)|` +
	`analys(?:e|ed|ing)|practis(?:ed|ing)|catalogue[sd]?|artefacts?|cent(?:re[sd]?|ring)|grey|licences?|` +
	`judgement|whilst|amongst|learnt|(?:mis)?spelt` +
	`)\b`)

// TestAmericanSpelling checks all repository prose, Go source, and YAML files
// for British spellings.
func TestAmericanSpelling(t *testing.T) {
	exts := []string{".md", ".go", ".yml", ".yaml"}
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "bin", "testdata":
				return fs.SkipDir
			}
			return nil
		}
		if !slices.Contains(exts, filepath.Ext(path)) {
			return nil
		}
		if filepath.Base(path) == "docs_test.go" {
			return nil
		}
		checkSpellingFile(t, path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// britishAllowed are spellings required by external systems (not ours to choose).
var britishAllowed = []string{
	"cancelled()", // GitHub Actions built-in expression function
}

func checkSpellingFile(t *testing.T, path string) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for lineNum := 1; sc.Scan(); lineNum++ {
		line := sc.Text()
		for _, allowed := range britishAllowed {
			line = strings.ReplaceAll(line, allowed, "")
		}
		if word := british.FindString(line); word != "" {
			t.Errorf("%s:%d: %q is British spelling; use American English", path, lineNum, word)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

var (
	mdLinkRE    = regexp.MustCompile(`!?\[[^\]]*\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
	mdHeadingRE = regexp.MustCompile(`^#{1,6}\s+(.+?)\s*#*\s*$`)
)

// TestMarkdownLinks verifies that every relative Markdown link and fragment
// anchor across top-level and docs/ Markdown files resolves to an existing
// target and heading.
func TestMarkdownLinks(t *testing.T) {
	var files []string
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "bin":
				return fs.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) == ".md" {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no markdown files found")
	}

	headingsCache := make(map[string]map[string]bool)
	getHeadings := func(target string) map[string]bool {
		clean := filepath.Clean(target)
		if h, ok := headingsCache[clean]; ok {
			return h
		}
		h := extractHeadingSlugs(t, clean)
		headingsCache[clean] = h
		return h
	}

	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		inFence := false
		for lineNum, line := range strings.Split(string(data), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "```") {
				inFence = !inFence
				continue
			}
			if inFence {
				continue
			}
			// Strip inline code spans so code like `[x](y)` is not treated as a link.
			stripped := stripInlineCode(line)
			for _, m := range mdLinkRE.FindAllStringSubmatch(stripped, -1) {
				raw := strings.Trim(m[1], "<>")
				if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "mailto:") {
					continue
				}
				targetPath, fragment, hasFrag := strings.Cut(raw, "#")
				var resolved string
				if targetPath == "" {
					resolved = file
				} else {
					resolved = filepath.Join(filepath.Dir(file), filepath.FromSlash(targetPath))
				}
				info, err := os.Stat(resolved)
				if err != nil {
					t.Errorf("%s:%d: broken link %q (%v)", file, lineNum+1, raw, err)
					continue
				}
				if hasFrag && fragment != "" && !info.IsDir() && filepath.Ext(resolved) == ".md" {
					slugs := getHeadings(resolved)
					if !slugs[fragment] {
						t.Errorf("%s:%d: broken anchor %q in %s", file, lineNum+1, raw, resolved)
					}
				}
			}
		}
	}
}

func stripInlineCode(s string) string {
	var b strings.Builder
	inCode := false
	for i := 0; i < len(s); i++ {
		if s[i] == '`' {
			inCode = !inCode
			continue
		}
		if !inCode {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func extractHeadingSlugs(t *testing.T, path string) map[string]bool {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	slugs := make(map[string]bool)
	counts := make(map[string]int)
	inFence := false
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		m := mdHeadingRE.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		base := githubSlug(m[1])
		if base == "" {
			continue
		}
		if n := counts[base]; n > 0 {
			slugs[base+"-"+strconv.Itoa(n)] = true
		} else {
			slugs[base] = true
		}
		counts[base]++
	}
	return slugs
}

func githubSlug(heading string) string {
	// Strip inline markdown formatting like `code` or [text](url).
	s := strings.ReplaceAll(heading, "`", "")
	s = strings.ReplaceAll(s, "*", "")
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
	}
	return b.String()
}
