// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import (
	"iter"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/varveio/pathshape/internal/termtext"
	"golang.org/x/text/width"
)

func renderRow(path []rule, g *tally) Row {
	r := Row{Measure: g.m, Examples: g.examples, Fields: []Evidence{}, estimated: g.files, estimatedBytes: g.bytes}
	var title strings.Builder
	var markers [templateMaxFields]int
	idx := 0
	for i, v := range path {
		if i > 0 {
			title.WriteByte('/')
		}
		s := v.Shape
		for {
			pos := strings.IndexByte(s, 0)
			if pos < 0 {
				break
			}
			title.WriteString(termtext.Name(s[:pos]))
			f := g.fields[idx]
			idx++
			if f.Complete && !f.Multiple && s[pos+1] != kindPartition {
				title.WriteString(termtext.Name(f.Min))
			} else {
				if len(g.stats) > 0 {
					c := g.stats[idx-1]
					if f.Complete && c.byteMin != nil && c.maxWidth <= TemplateValueBytes && mixedValues(f.Min, f.Max) {
						f.Min, f.Max = string(c.byteMin), string(c.byteMax)
					}
					if c.dates(f) {
						f.Type = "DATE_COMPACT"
					}
					f.Statistics = c.summary(f)
				}
				f.Position = len(r.Fields)
				markers[idx-1] = f.Position + 1
				if f.Multiple {
					for _, pair := range g.equal {
						if pair.second == idx-1 && markers[pair.first] > 0 {
							f.SameAsField = markers[pair.first]
							break
						}
					}
				}
				r.Fields = append(r.Fields, f)
				num := "{" + strconv.Itoa(f.Position+1) + "}"
				title.WriteString(num)
			}
			s = s[pos+2:]
		}
		title.WriteString(termtext.Name(s))
	}
	r.Template = title.String()
	if n := possibleCombinations(r); n > 0 && !g.names.none {
		r.Combinations, r.PossibleCombinations = int64(g.names.count()), n
	}
	return r
}

// possibleCombinations is Row.PossibleCombinations, from the row's fields.
func possibleCombinations(r Row) int64 {
	product, varying := int64(1), 0
	for _, f := range r.Fields {
		if f.SameAsField > 0 {
			continue
		}
		if f.Statistics == nil || f.Statistics.Distinct == 0 {
			return 0
		}
		n := int64(f.Statistics.Distinct)
		if product > math.MaxInt64/n {
			return 0
		}
		product *= n
		if n > 1 {
			varying++
		}
	}
	if varying < 2 {
		return 0
	}
	return product
}

func rangeDisplay(r Row) string {
	s := r.Template
	var b strings.Builder
	var labels [templateMaxFields]bool
	for i, f := range r.Fields {
		if f.SameAsField > 0 && f.SameAsField <= min(i, len(labels)) {
			labels[f.SameAsField-1] = true
		}
	}
	var letters [templateMaxFields]rune
	next := 'A'
	for i, used := range labels {
		if used {
			letters[i] = next
			next++
		}
	}
	for i, f := range r.Fields {
		marker := "{" + strconv.Itoa(i+1) + "}"
		prefix, tail, _ := strings.Cut(s, marker)
		b.WriteString(prefix)
		if f.SameAsField > 0 && f.SameAsField <= min(i, len(labels)) {
			b.WriteString("{=" + string(letters[f.SameAsField-1]) + "}")
		} else {
			value := fieldDisplay(f)
			if i < len(labels) && labels[i] {
				value = "{" + string(letters[i]) + "=" + strings.TrimSuffix(strings.TrimPrefix(value, "{"), "}") + "}"
			}
			b.WriteString(value)
		}
		s = tail
	}
	b.WriteString(s)
	return b.String()
}

func fieldDisplay(f Evidence) string {
	st := f.Statistics
	if f.Type == "RELATIVE_PATH" {
		// A relative path is a whole subtree's name: count them, never list them.
		switch {
		case st != nil && st.MoreThan > 0:
			return "{>" + strconv.Itoa(st.MoreThan) + " paths}"
		case st != nil && st.Distinct == 1:
			return "{1 path}"
		case st != nil && st.Distinct > 0:
			return "{" + strconv.Itoa(st.Distinct) + " paths}"
		}
		return "{path}"
	}
	if f.Type == "UUID" {
		return "{id}"
	}
	if f.Type == "HEX_ID" || f.Type == "HEX_SHARD" && (st == nil || st.Distinct > 5 || st.MoreThan > 0) {
		return "{hex}"
	}
	// Prefer actual spellings, including small contiguous sets. A long list
	// falls through to a measured width, labeled span or cardinality.
	if st != nil && st.Distinct > 0 && (st.Distinct <= 4 || st.Distinct == 5 && integerField(f.Type) && st.Range != "complete") {
		if list := shortList(f); list != "" {
			return list
		}
	}
	if st != nil && (f.Name != nil && f.Type != "DATE_ISO" && f.Type != "DATE_COMPACT" && f.Type != "COUNTER" || f.Type == "CATEGORICAL") {
		return observedValues(f)
	}
	if f.Type == "SHORT_CODE" && f.Codes != "" {
		return "{" + f.Codes + "}"
	}
	if f.Type == "SHORT_CODE" {
		if st != nil {
			return observedValues(f)
		}
		return "{code}"
	}
	if f.Complete && f.Type == "COUNTER" && st != nil && st.Width >= 12 {
		if st.Timestamp && len(f.Min) == 14 && len(f.Max) == 14 {
			date := func(s string) string {
				return s[:4] + "-" + s[4:6] + "-" + s[6:8] + "T" + s[8:10] + ":" + s[10:12] + ":" + s[12:]
			}
			return "{times " + date(f.Min) + ".." + date(f.Max) + rangeQualifier(f) + "}"
		}
		return "{" + strconv.Itoa(st.Width) + " digits}"
	}
	if f.Complete && (f.Type == "COUNTER" || f.Type == "YEAR" || f.Type == "ISO_TIMESTAMP" || f.Type == "LOCAL_TIMESTAMP" || (f.Type == "DATE_COMPACT" || f.Type == "DATE_ISO" && len(f.Min) == 10 && len(f.Max) == 10)) {
		return "{" + displayValue(f, f.Min) + ".." + displayValue(f, f.Max) + rangeQualifier(f) + "}"
	}
	if st != nil {
		return observedValues(f)
	}
	switch f.Type {
	case "CATEGORICAL", "VAR":
		return "{name}"
	case "TIMESTAMP_TEXT":
		return "{timestamp}"
	case "":
		return "{field}"
	default:
		return "{" + strings.ToLower(f.Type) + "}"
	}
}

func displayValue(f Evidence, v string) string {
	if (f.Type == "ISO_TIMESTAMP" || f.Type == "LOCAL_TIMESTAMP") && len(v) < 20 {
		if t, ok := parsedTimestamp(v); ok {
			if f.Type == "LOCAL_TIMESTAMP" {
				return t.Format("2006-01-02T15:04:05")
			}
			return t.Format("2006-01-02T15:04:05Z07:00")
		}
	}
	return v
}

// rangeQualifier labels a range by its count of values. A range of more
// than four values has no label where every number or date of it was seen, each
// spelled one way, or its type is neither a number nor a date. A range of no
// known count is labeled endpoints.
func rangeQualifier(f Evidence) string {
	st := f.Statistics
	if st == nil {
		return " · endpoints"
	}
	if spelledNumbers(f) > 0 {
		return " · " + strconv.Itoa(st.Distinct) + " spellings"
	}
	if (st.Distinct > 4 || st.MoreThan > 0) && (st.Range == "complete" || !integerField(f.Type) && !dateField(f.Type)) {
		return ""
	}
	if st.MoreThan > 0 {
		return " · >" + strconv.Itoa(st.MoreThan) + " values"
	}
	if st.Distinct > 0 {
		return " · " + strconv.Itoa(st.Distinct) + " values"
	}
	return " · endpoints"
}

// spelledNumbers is FieldStatistics.DistinctNumbers, worked out from the range
// where a summary that was built from another form of the answer lacks it: more
// spellings than a range has numbers means that some have two.
func spelledNumbers(f Evidence) int {
	st := f.Statistics
	if st.DistinctNumbers > 0 || st.Missing == nil || !integerField(f.Type) {
		return st.DistinctNumbers
	}
	lo, err := strconv.ParseInt(f.Min, 10, 64)
	hi, hiErr := strconv.ParseInt(f.Max, 10, 64)
	if numbers := hi - lo + 1 - *st.Missing; err == nil && hiErr == nil && numbers > 0 && numbers < int64(st.Distinct) {
		return int(numbers)
	}
	return 0
}

func shortList(f Evidence) string {
	st := f.Statistics
	if st.Distinct > 0 && st.Distinct == len(st.Top) {
		values := make([]string, 0, len(st.Top))
		for _, v := range st.Top {
			// Values are listed only where the list can be read back: an equals
			// sign would look like the notation of repeated text ({=A}).
			if v.Value == "" || strings.ContainsAny(v.Value, ",{}= \t\r\n") || strings.Contains(v.Value, "..") {
				return ""
			}
			values = append(values, termtext.Name(displayValue(f, v.Value)))
		}
		sort.Slice(values, func(i, j int) bool { return lessValue(values[i], values[j]) })
		if mixedValues(values[0], values[len(values)-1]) {
			sort.Strings(values)
		}
		list := strings.Join(values, ",")
		if len(values) == 1 && st.Distinct == 1 && len(list) <= 32 {
			return list
		}
		if len(values) == st.Distinct && len(list) <= 32 {
			return "{" + list + "}"
		}
	}
	return ""
}

// observedValues prints a complete short vocabulary or its observed cardinality.
func observedValues(f Evidence) string {
	if list := shortList(f); list != "" {
		return list
	}
	st := f.Statistics
	label := ""
	if f.Name == nil {
		switch f.Type {
		case "SHORT_CODE":
			label = "code · "
		case "HEX_SHARD":
			label = "shard · "
		case "TIMESTAMP_TEXT":
			label = "timestamp · "
		case "VAR", "CATEGORICAL":
			label = "name · "
		}
	}
	if st.MoreThan > 0 {
		return "{" + label + ">" + strconv.Itoa(st.MoreThan) + " values}"
	}
	if st.Distinct == 1 {
		return "{" + label + "1 value}"
	}
	return "{" + label + strconv.Itoa(st.Distinct) + " values}"
}

// lexicalExt returns a trailing lexical extension ('.' followed by a lowercase
// ASCII letter and zero or more ASCII alphanumerics) from a leaf name, or "".
func lexicalExt(leaf string) string {
	i := strings.LastIndexByte(leaf, '.')
	if i <= 0 || i+1 >= len(leaf) || leaf[i+1] < 'a' || leaf[i+1] > 'z' {
		return ""
	}
	for j := i + 2; j < len(leaf); j++ {
		if !alnum(leaf[j]) {
			return ""
		}
	}
	return leaf[i:]
}

// foldedTitle factors a single lexical extension from a rendered row display,
// returning the folded header and suffix label.
func foldedTitle(display string) (header, label string) {
	dir, leaf := "", display
	if i := strings.LastIndexByte(display, '/'); i >= 0 {
		dir, leaf = display[:i+1], display[i+1:]
	}
	if ext := lexicalExt(leaf); ext != "" {
		// Only a lexical extension can enter the table's list of measured members.
		return dir + leaf[:len(leaf)-len(ext)] + "{suffix}", ext
	}
	return "", ""
}

// FoldedTitle factors a single lexical extension while preserving each
// member's measure. Sidecar rows (such as foo.mp4.srt beside foo.mp4 or
// foo.cram.crai beside foo.cram) are paired with their base row by
// rowGroups and formatted by groupFolded.
func (row Row) FoldedTitle() (string, string) {
	return foldedTitle(row.Display())
}

// groupFolded returns the shared folded header and per-member suffix labels
// for a group produced by rowGroups, or ("", nil) if the rows do not share
// a valid folded header.
func groupFolded(rows []Row) (string, []string) {
	if len(rows) == 0 {
		return "", nil
	}
	displays := make([]string, len(rows))
	header := ""
	for i, row := range rows {
		d := row.Display()
		displays[i] = d
		t, _ := foldedTitle(d)
		if t != "" && (header == "" || len(t) < len(header)) {
			header = t
		}
	}
	if header == "" {
		return "", nil
	}
	prefix := strings.TrimSuffix(header, "{suffix}")
	for !allHaveDotPrefix(displays, prefix) {
		dot := strings.LastIndexByte(prefix, '.')
		bound := max(strings.LastIndexByte(prefix, '/')+1, strings.LastIndexByte(prefix, '}'))
		if dot <= bound {
			break
		}
		prefix = prefix[:dot]
	}
	if !allHaveDotPrefix(displays, prefix) {
		return "", nil
	}
	header = prefix + "{suffix}"
	labels := make([]string, len(rows))
	for i, d := range displays {
		labels[i] = strings.TrimPrefix(d, prefix)
	}
	return header, labels
}

func allHaveDotPrefix(displays []string, prefix string) bool {
	for _, d := range displays {
		if len(d) <= len(prefix)+1 || !strings.HasPrefix(d, prefix) || d[len(prefix)] != '.' {
			return false
		}
	}
	return true
}

// rowGroups retains the rank of the first member and limits each suffix list.
// Rows sharing a single-extension stem or pairing as leaf sidecars (where one
// row's display is another row's display plus a lexical extension, and the
// sidecar has no sidecars of its own) join the same group.
func rowGroups(rows []Row) [][]int {
	byDisplay := make(map[string]string, len(rows))
	titles := make([]string, len(rows))
	displays := make([]string, len(rows))
	for i, row := range rows {
		d := row.Display()
		displays[i] = d
		title, _ := foldedTitle(d)
		titles[i] = title
		if title != "" && row.Measure.Count > 1 {
			byDisplay[d] = title
		}
	}
	hasChild := make(map[string]bool)
	for i, row := range rows {
		title := titles[i]
		if title == "" || row.Measure.Count <= 1 {
			continue
		}
		if base, ok := strings.CutSuffix(title, "{suffix}"); ok {
			if _, found := byDisplay[base]; found {
				hasChild[base] = true
			}
		}
	}
	var groups [][]int
	byTitle := make(map[string]int, len(rows))
	for i, row := range rows {
		title := titles[i]
		if title != "" && row.Measure.Count > 1 && !hasChild[displays[i]] {
			if base, ok := strings.CutSuffix(title, "{suffix}"); ok {
				if parentTitle, found := byDisplay[base]; found {
					title = parentTitle
				}
			}
		}
		if group, ok := byTitle[title]; ok && len(groups[group]) < 4 && row.Measure.Count > 1 &&
			!slices.ContainsFunc(groups[group], func(member int) bool { return displays[member] == displays[i] }) {
			groups[group] = append(groups[group], i)
			continue
		}
		if title != "" && row.Measure.Count > 1 {
			byTitle[title] = len(groups)
		}
		groups = append(groups, []int{i})
	}
	return groups
}

// shownGroups gathers the rows by their Group, each group where its first
// row stands, so a client prints the groups the answer gives.
func shownGroups(rows []Row) [][]int {
	var groups [][]int
	byGroup := map[int]int{}
	for i, row := range rows {
		if g, ok := byGroup[row.Group]; ok {
			groups[g] = append(groups[g], i)
			continue
		}
		byGroup[row.Group] = len(groups)
		groups = append(groups, []int{i})
	}
	return groups
}

// FirstRowExample returns the example shown beneath the first displayed row.
func (s Summary) FirstRowExample() string {
	if s.Abstain || len(s.Top) == 0 || len(s.Top[0].Examples) == 0 {
		return ""
	}
	return s.Top[0].Examples[0]
}

// rangeLegend explains the notation used by Display. A name with letters in
// place of a numeric range (chrX beside chr{1..22}) cannot match that row, so
// the legend says where such a name is counted.
const rangeLegend = "Ranges show the smallest and largest values seen. A name with letters in place of a numeric range, such as chrX among chr1 to chr22, is in another row or outside the rows."

// terminal makes text of the caller's safe to print. Names of a listing are
// written by termtext.Name instead, so that no two of them print alike.
func terminal(s string) string { return termtext.Escape(s) }

// printedPath is a path of the listing as a report prints it.
func printedPath(path string) string { return printedPattern(termtext.Name(path)) }

// printedPattern is a template, whose names are escaped already, as a report
// prints it: safe to print where a stored answer's is not, and with a space that is the first or the last character of a component
// written as \u{20}, since the end of a line or a cell shows none. Every other
// space is written as it is.
func printedPattern(template string) string {
	components := strings.Split(terminal(template), "/")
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

var (
	letterText = regexp.MustCompile(`^([A-Z]=)(.*)$`)
	numberText = regexp.MustCompile(`^[0-9>]`)
	dateText   = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}(\.\.|,|$)`)
)

// patternTokens yields a template as the terminal shows it in pieces: each
// field in braces, each escaped character (\{, \u{20}, \x{FF}), and each other
// character alone.
func patternTokens(title string) iter.Seq[string] {
	return func(yield func(string) bool) {
		for len(title) > 0 {
			n := 0
			switch {
			case title[0] == '\\':
				n = escapeEnd(title)
			case title[0] == '{':
				n = fieldEnd(title)
			}
			if n <= 0 {
				_, n = utf8.DecodeRuneInString(title)
			}
			if !yield(title[:n]) {
				return
			}
			title = title[n:]
		}
	}
}

// escapeEnd is the length of the escaped character that begins title: a
// backslash and one character, or a code in braces after \u or \x.
func escapeEnd(title string) int {
	if strings.HasPrefix(title, `\u{`) || strings.HasPrefix(title, `\x{`) {
		return strings.IndexByte(title, '}') + 1
	}
	_, size := utf8.DecodeRuneInString(title[1:])
	return 1 + size
}

// fieldEnd is the length of the field in braces that begins title, whose
// values may hold escaped characters, or 0 where it has no end.
func fieldEnd(title string) int {
	for i := 1; i < len(title); i++ {
		switch title[i] {
		case '\\':
			i += max(escapeEnd(title[i:]), 1) - 1
		case '}':
			return i + 1
		}
	}
	return 0
}

// braceContent is what a token of patternTokens holds between its braces, or
// false where it is no field.
func braceContent(token string) (string, bool) {
	if len(token) < 2 || token[0] != '{' {
		return "", false
	}
	return token[1 : len(token)-1], true
}

// compact is a template as shown at level 0, braces whole, and at level 1
// with every brace longer than 12 characters, or with a count in it,
// written {#} for a number, {date} for a date and {*} for anything else. A
// short brace stays, and so does the letter that says two fields are the same
// ({A=#}, {=A}).
func compact(template string, level int) string {
	if level == 0 {
		return template
	}
	var b strings.Builder
	for token := range patternTokens(template) {
		content, ok := braceContent(token)
		if !ok || strings.HasPrefix(content, "=") {
			b.WriteString(token)
			continue
		}
		prefix := ""
		if m := letterText.FindStringSubmatch(content); m != nil {
			prefix, content = m[1], m[2]
		}
		if !strings.Contains(content, " · ") && utf8.RuneCountInString(content) <= 12 {
			b.WriteString(token)
			continue
		}
		mark := "*"
		switch {
		case dateText.MatchString(content):
			mark = "date"
		case numberText.MatchString(content) || strings.Contains(content, ".."):
			mark = "#"
		}
		b.WriteString("{" + prefix + mark + "}")
	}
	return b.String()
}

// breakPattern breaks a template into lines of at most first columns, then
// rest: after a slash where it can, then beside a field or after a separator,
// and inside a longer run of characters only where nothing else fits.
func breakPattern(text string, first, rest int) []string {
	var lines []string
	line, room := "", first
	place := func(piece string) bool {
		if cells(line)+cells(piece) > room {
			return false
		}
		line += piece
		return true
	}
	wrap := func() {
		lines = append(lines, line)
		line, room = "", max(rest, 1)
	}
	for _, component := range strings.SplitAfter(text, "/") {
		if place(component) {
			continue
		}
		if cells(component) <= rest {
			wrap()
			line = component
			continue
		}
		for _, piece := range patternPieces(component) {
			if place(piece) {
				continue
			}
			if line != "" {
				wrap()
			}
			for _, r := range piece {
				if place(string(r)) {
					continue
				}
				if line != "" {
					wrap()
				}
				line = string(r)
			}
		}
	}
	if line != "" || len(lines) == 0 {
		lines = append(lines, line)
	}
	return lines
}

// patternPieces splits a path component where a line may be broken: around
// each field and after each separator.
func patternPieces(component string) []string {
	var pieces []string
	piece := ""
	end := func() {
		if piece != "" {
			pieces = append(pieces, piece)
			piece = ""
		}
	}
	for token := range patternTokens(component) {
		if _, field := braceContent(token); field {
			end()
			pieces = append(pieces, token)
			continue
		}
		piece += token
		if len(token) == 1 && delimiter(token[0]) {
			end()
		}
	}
	end()
	return pieces
}

// fit makes text at most room terminal columns wide: first by putting one … in
// place of whole components from its middle, keeping the first and the
// last, then by cutting its end with ….
func fit(text string, room int) string {
	room = max(room, 1)
	if cells(text) <= room {
		return text
	}

	parts := strings.Split(text, "/")
	for len(parts) > 2 && cells(strings.Join(parts, "/")) > room {
		var middle []int
		for i := 1; i < len(parts)-1; i++ {
			if parts[i] != "…" {
				middle = append(middle, i)
			}
		}
		if len(middle) == 0 {
			break
		}
		parts[middle[len(middle)/2]] = "…"
		for j := 1; j < len(parts)-1; {
			if parts[j] == "…" && parts[j+1] == "…" {
				parts = append(parts[:j], parts[j+1:]...)
			} else {
				j++
			}
		}
	}

	text = strings.Join(parts, "/")
	if cells(text) <= room {
		return text
	}
	limit := room - 1
	if limit == 0 {
		return "…"
	}

	// Walk rune clusters (a base rune plus any following zero-width marks) so
	// truncation never splits a combining mark from its base or exceeds room
	// terminal columns on wide runes.
	cut := []rune(text)
	end := 0
	used := 0
	for end < len(cut) {
		w := cell(cut[end])
		if used+w > limit {
			break
		}
		used += w
		end++
		for end < len(cut) && cell(cut[end]) == 0 {
			end++
		}
	}
	// Do not leave a trailing format/joiner rune (such as ZWJ) before ….
	for end > 0 && unicode.Is(unicode.Cf, cut[end-1]) {
		end--
	}
	// A number is never cut: the cut moves back to before its first digit,
	// ignoring zero-width marks attached to digits.
	if end < len(cut) && inNumber(cut[end]) {
		for p := prevVisible(cut, end); p >= 0 && inNumber(cut[p]); p = prevVisible(cut, p) {
			end = p
		}
	}
	if prevVisible(cut, end) < 0 {
		end = 0
	}
	return string(cut[:end]) + "…"
}

// prevVisible returns the index of the last rune with non-zero terminal width
// before end, or -1 if none exists.
func prevVisible(cut []rune, end int) int {
	for i := end - 1; i >= 0; i-- {
		if cell(cut[i]) > 0 {
			return i
		}
	}
	return -1
}

// inNumber reports whether r is a digit or a mark between digits.
func inNumber(r rune) bool {
	return r >= '0' && r <= '9' || r == ',' || r == '.'
}

// cells returns the display width of s in terminal columns.
func cells(s string) int {
	n := 0
	for _, r := range s {
		n += cell(r)
	}
	return n
}

func padCells(s string, width int) string {
	if pad := width - cells(s); pad > 0 {
		return s + strings.Repeat(" ", pad)
	}
	return s
}

// cell gives East Asian Wide and Fullwidth runes two columns and nonspacing
// marks, enclosing marks, format characters, and controls zero columns.
func cell(r rune) int {
	if unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf) || unicode.IsControl(r) {
		return 0
	}
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return 2
	}
	return 1
}
