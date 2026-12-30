// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import (
	"cmp"
	"fmt"
	"io"
	"math/bits"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/varveio/pathshape/internal/termtext"
)

// lineBudget is the number of lines a report aims at, L in the summary
// note. It is fixed, so that one command prints one report in every
// window and in every test.
const lineBudget = 24

const (
	// allOutsideLimit is the default number of outside examples printed when
	// TableOptions.Full is set and TableOptions.ShowOutside is 0.
	allOutsideLimit = 8

	// allDescriptorLimit is the maximum number of descriptor examples printed
	// on the descriptor summary line when TableOptions.Full is set.
	allDescriptorLimit = 5
)

// OptionNames are the names by which the program that prints a report lets
// its user ask for more, as the report's hints give them.
type OptionNames struct {
	// Values is the option that sets TableOptions.Values, "--values" where
	// empty.
	Values string

	// Full is the option that sets TableOptions.Full, "--full" where empty.
	Full string
}

// TableOptions selects what a report prints and how wide its lines are.
type TableOptions struct {
	// Values adds, under each layout printed, a line for each of its fields:
	// how many values it has, their range and its gaps, and the commonest. It
	// also says of every layout how many combinations of its values are there,
	// which is otherwise said only where a reader could take it for a full
	// product (possible).
	Values bool

	// NoHeader leaves out the heads of the columns, such as FILES, SIZE and
	// PATTERN.
	NoHeader bool

	// Names are the names of the options that the report's hints mention.
	Names OptionNames

	// UnknownSize is what stands for a size that is not known, "unknown"
	// where empty.
	UnknownSize string

	// Filesystem identifies a replay of a filesystem inventory.
	Filesystem bool

	// Source, when set, is the first line, which says what the figures
	// were read from and when, in place of the header's last clause.
	Source string

	// Truncated marks every count and size added up as a lower bound.
	Truncated bool

	// SymbolBounds uses ≥ in prose as well as in cells.
	SymbolBounds bool

	// Incomplete suppresses conclusions that require a complete listing.
	Incomplete bool

	// Width is the terminal's width in columns. A line wider than it is
	// fitted to it; 0 fits nothing, as for output that is not a terminal.
	Width int

	// Color enables ANSI styling for terminal output (cyan variable fields,
	// amber cross-segment back-references, dimmed headers and notes).
	// Width fitting and escaping always run on plain text before styling.
	Color bool

	// Full prints every group and fits nothing, and shows the layouts
	// whether or not they sum the scope up.
	Full bool

	// ShowOutside, when positive, prints up to ShowOutside representative
	// filenames from Summary.Outside.Sample even when Full is false, and
	// overrides Full's default limit (8) when both are set.
	ShowOutside int

	// NextCommand formats the command that summarizes the folder
	// Summary.NextPrefix. It gets the prefix as it is, with the slash at its
	// end, and its result is printed as it is, so it must quote control
	// characters for the terminal.
	NextCommand func(prefix string) string

	// FolderSizes is the command that lists the folders of TARGET by size,
	// printed where the answer cannot rank them.
	FolderSizes string

	// Replayed marks that the summary came from replaying saved rules rather
	// than learning from the counted listing, labeling the header's sample
	// count as "rules learned from N sampled names".
	Replayed bool
}

// group is the rows of one line of the report: a row alone, or the rows
// whose templates differ only in an ending of the name.
type group struct {
	rows     []Row
	measure  Measure
	title    string
	suffixes []string
}

// folder is one folder line of the folders view.
type folder struct {
	name    string
	measure Measure
	layout  bool
}

// page collects the lines of a report and fits each to its width.
type page struct {
	lines []string
	width int
	color bool

	// bound and cell come before a lower bound in a sentence and in a
	// cell.
	bound, cell string

	// unknown stands for a size that is not known, and names are the
	// options that hints mention.
	unknown string
	names   OptionNames

	// heads is whether columns have heads.
	heads bool
}

// newPage is an empty report.
func newPage(options TableOptions) *page {
	p := &page{
		width:   options.Width,
		color:   options.Color,
		unknown: cmp.Or(options.UnknownSize, "unknown"),
		names: OptionNames{
			Values: cmp.Or(options.Names.Values, "--values"),
			Full:   cmp.Or(options.Names.Full, "--full"),
		},
		heads: !options.NoHeader,
	}
	if options.Full {
		p.width = 0
	}
	if options.Truncated {
		p.bound, p.cell = "at least ", "≥"
		if options.SymbolBounds {
			p.bound = p.cell
		}
	}
	return p
}

// WriteTable prints the adaptive report of a summary: the header, then
// the layouts that sum TARGET up, the ones with the most bytes first, or,
// where none do, the folders under it, each line fitted to the width of
// options. A pattern that is wider is continued on the next line, never cut.
// When options.Source is empty and observed is non-empty, the header appends
// "inventory of <observed>"; pass empty observed to omit it. An answer of
// another version, or of none (Summary.Version), is printed without its gaps
// and combinations, which that version may have worked out by other rules, and
// with a line that says so.
func WriteTable(w io.Writer, s Summary, label, observed string, options TableOptions) error {
	note := s.omittedClaims()
	s = s.vetted()
	p := newPage(options)
	source := "inventory"
	if options.Filesystem {
		source = "filesystem inventory"
	}
	size := p.size(s.Total, p.bound)
	if s.OnDisk {
		size += " on disk"
	}
	total := []string{size}
	if options.Source != "" {
		p.putStyled(options.Source, p.dim(options.Source))
	} else if observed != "" {
		total = append(total, source+" of "+terminal(observed))
	}
	safeLabel := terminal(label)
	plainHead := safeLabel + "  " + p.bound + files(s.Total.Count)
	styledHead := p.bold(safeLabel) + "  " + p.bound + files(s.Total.Count)
	p.wrapHeader(plainHead, styledHead, total)

	groups := tableGroups(s.Top)
	if s.Inference.Estimate != nil {
		p.estimate(s, groups, options)
		_, err := io.WriteString(w, strings.Join(p.lines, "\n")+"\n")
		return err
	}

	// Rows that this package counted are in this order already.
	slices.SortStableFunc(groups, func(a, b group) int { return largestFirst(s.Total)(a.measure, b.measure) })
	selected, rest := budgetGroups(groups, s.Total)
	layouts := options.Full || !s.Abstain && sumsUp(selected, s.Total, s.Others, s.Outside.FolderMarkers)

	if options.Full {
		if slices.Contains(s.Inference.Reasons, "ambiguous_title") {
			p.wrapProse("  ", "Some patterns would print as the same line. Only the one with the most files is shown, and the files of the others count as outside.")
		}
		if s.SharedIdentities {
			p.put("  Some hard-linked names put the same file in multiple measures. Coverage counts each file once.")
		}
	}

	switch {
	case s.Total.Count == 0:
		if options.Full {
			sampled := int64(0)
			if s.Inference.SampleSize != nil {
				sampled = *s.Inference.SampleSize
			}
			p.put("  " + count(sampled) + " names sampled · 0 pattern groups shown")
		}
		if options.Incomplete || options.Truncated {
			p.put("  No files observed.")
		} else {
			p.put("  No files here.")
		}
	case layouts:
		if options.Full {
			selected, rest = groups, nil
		}
		p.layouts(s, groups, selected, rest, options)
	default:
		p.folders(s, groups, options)
	}

	if note != "" {
		p.wrapStyled("  "+note, p.dim)
	}
	_, err := io.WriteString(w, strings.Join(p.lines, "\n")+"\n")
	return err
}

func singleRowGroup(row Row) group {
	title := printedPattern(row.Display())
	if row.Measure.Count == 1 && len(row.Examples) == 1 {
		title = termtext.Path(row.Examples[0])
	}
	return group{
		rows:    []Row{row},
		measure: row.Measure,
		title:   title,
	}
}

// tableGroups folds the rows into the groups the report prints, each
// with the sum of its rows, which is exact since no two rows of a listing
// hold the same key.
func tableGroups(rows []Row) []group {
	var groups []group
	indexesByGroup := shownGroups(rows)
	if len(rows) > 0 && rows[0].Group == 0 {
		indexesByGroup = rowGroups(rows)
	}
	for _, indexes := range indexesByGroup {
		if len(indexes) == 1 {
			groups = append(groups, singleRowGroup(rows[indexes[0]]))
			continue
		}
		var g group
		for _, index := range indexes {
			g.rows = append(g.rows, rows[index])
			g.measure = plus(g.measure, rows[index].Measure)
		}
		title, labels := groupFolded(g.rows)
		if title == "" {
			// Legacy stored summaries (such as pre-sample-frozen-12 crawl-product
			// groups) may carry rows that share no suffix header; emit each row
			// with its own exact measure instead of summing under the first title.
			for _, row := range g.rows {
				groups = append(groups, singleRowGroup(row))
			}
			continue
		}
		g.title = printedPattern(title)
		for _, label := range labels {
			g.suffixes = append(g.suffixes, terminal(label))
		}
		groups = append(groups, g)
	}
	return groups
}

// largestFirst compares two groups or rows of a scope of measure total by the
// order that an answer lists them in: the most bytes first where any size is
// known, then the most files.
func largestFirst(total Measure) func(a, b Measure) int {
	bytes := knownBytes(total)
	return func(a, b Measure) int {
		if bytes {
			if a.Sizeless() != b.Sizeless() {
				if a.Sizeless() {
					return 1
				}
				return -1
			}
			if a.Size != b.Size {
				return cmp.Compare(b.Size, a.Size)
			}
		}
		return cmp.Compare(b.Count, a.Count)
	}
}

// orderName says what largestFirst orders by.
func orderName(bytes bool) string {
	if bytes {
		return "largest first"
	}
	return "most files first"
}

// budgetGroups splits groups, which are in the order of largestFirst, after
// the last that holds at least 1% of the files or of the bytes of total, so
// that every group left out is smaller than each one kept. The answer has at
// most 15 groups, within the 16 the line budget leaves.
func budgetGroups(groups []group, total Measure) (selected, rest []group) {
	n := 0
	for i, g := range groups {
		if atLeast(g.measure.Count, total.Count, 100) || knownBytes(total) && atLeast(g.measure.Size, total.Size, 100) {
			n = i + 1
		}
	}
	return groups[:n], groups[n:]
}

// sumsUp reports whether the groups printed hold at least half of the
// files and a quarter of the bytes of total, the engine's two thresholds
// applied to what is printed.
func sumsUp(groups []group, total, others Measure, folderMarkers int64) bool {
	m := sum(groups)
	effective := max(0, total.Count-folderMarkers)
	return effective > 0 && atLeast(m.Count, effective, 2) && (!knownBytes(total) || !filesHoldBytes(total, others) || atLeast(m.Size, total.Size, 4))
}

// atLeast reports whether part is at least whole/parts, rounded up, for a
// whole of 0 or more. It divides, since a size times 100 overflows an
// int64 at tens of PiB.
func atLeast(part, whole, parts int64) bool {
	return part >= whole/parts+min(whole%parts, 1)
}

func sum(groups []group) Measure {
	var m Measure
	for _, g := range groups {
		m = plus(m, g.measure)
	}
	return m
}

// plus is the sum of two measures: of the sizes that are known, and of the
// files whose size is not.
func plus(a, b Measure) Measure {
	return Measure{Count: a.Count + b.Count, Size: a.Size + b.Size, Unsized: a.Unsized + b.Unsized, Entries: a.Entries + b.Entries}
}

func knownBytes(m Measure) bool {
	return !m.Sizeless() && m.Size > 0
}

const abstentionLine = "  Patterns do not sum this prefix up."

// fallbackGroups is the most groups printed above the folders where the
// patterns do not sum TARGET up.
const fallbackGroups = 3

// patternIndent is the column at which a pattern or a folder begins.
const patternIndent = 25

// figures is the start of a table line: the files and the size of m.
func (p *page) figures(m Measure) string {
	return fmt.Sprintf("  %9s  %10s  ", p.cell+count(m.Count), p.size(m, p.cell))
}

// titles is how each group's template is printed. One that takes more than two
// lines has its long braces shortened ({#}, {*}), unless another would then
// print as the same line, or the lines of its fields under it name them.
func (p *page) titles(groups []group, values bool) []string {
	titles := make([]string, len(groups))
	shortened := map[string]int{}
	for i, g := range groups {
		titles[i] = g.display(0)
		if !values && p.width > 0 && len(p.patternLines(titles[i], patternIndent)) > 2 {
			titles[i] = g.display(1)
		}
		shortened[titles[i]]++
	}
	for i, g := range groups {
		if shortened[titles[i]] > 1 {
			titles[i] = g.display(0)
		}
	}
	return titles
}

// patternLines breaks a template into lines for a table whose figures take
// indent columns, the lines after the first two columns further in.
func (p *page) patternLines(title string, indent int) []string {
	if p.width <= 0 {
		return []string{title}
	}
	return breakPattern(title, max(p.width-indent, 1), max(p.width-indent-2, 1))
}

// tableLine prints figures and then title, a template or a folder, whole: it
// goes on in further lines where the width leaves no room, and under the
// figures where they leave it next to none.
func (p *page) tableLine(figures, title string, style func(string) string) {
	indent := cells(figures)
	lead := figures
	if p.width > 0 && p.width < indent+20 && cells(title) > p.width-indent {
		p.putRaw(fit(strings.TrimRight(figures, " "), p.width))
		indent = min(4, p.width/4)
		lead = strings.Repeat(" ", indent)
	}
	for _, line := range p.patternLines(title, indent) {
		p.putRaw(lead + style(line))
		lead = strings.Repeat(" ", indent+2)
	}
}

// patternTable prints the head of the pattern table and one line for each
// group, with its members, its fields and, for the first, an example. It
// returns the templates as printed.
func (p *page) patternTable(s Summary, selected []group, options TableOptions) []string {
	titles := p.titles(selected, options.Values)
	head := "PATTERN"
	if len(tableGroups(s.Top)) > 1 {
		head += " (" + orderName(knownBytes(s.Total)) + ")"
	}
	p.head(fmt.Sprintf("  %9s  %10s  %s", "FILES", sizeHead(s), head))
	for i, g := range selected {
		p.tableLine(p.figures(g.measure), titles[i], p.pattern)
		p.members(g, options.Values || options.Full)
		if options.Values {
			p.fields(g, options.Full)
		}
		if i == 0 && len(g.rows[0].Examples) > 0 {
			p.putFitted(fmt.Sprintf("  %9s  %10s  e.g. %s", "", "", termtext.Path(g.rows[0].Examples[0])))
		}
	}

	return titles
}

// possible reports whether a report says how many combinations of its fields'
// values row has: where some are missing and the reader could take it for a full
// product, since at least half of them are there, or each field shows all of its
// values. Of a sparser row, such as one of dates and serial numbers, it would
// say only that the numbers are unrelated. Always asks for every row that lacks
// some. A row with too many to count may lack some, and has no more than files.
func possible(row Row, always bool) bool {
	have, all := row.Combinations, row.PossibleCombinations
	if all == 0 || have >= all {
		return false
	}
	if have == 0 {
		have = min(row.Measure.Count, all)
	}
	return always || have >= all-all/2 || !slices.ContainsFunc(row.Fields, func(f Evidence) bool {
		return f.SameAsField == 0 && f.Statistics.Missing == nil && shortList(f) == ""
	})
}

// combinationWords says how many of the possible combinations of its fields'
// values row has, and noun what they are, or that they were too many to count.
// Cell comes before a count of what a listing held that is not complete.
func combinationWords(row Row, cell, noun string) string {
	all := count(row.PossibleCombinations) + " possible" + noun
	switch {
	case row.PossibleCombinations == 0 || row.Combinations >= row.PossibleCombinations:
		return ""
	case row.Combinations > 0:
		return cell + count(row.Combinations) + " of " + all
	case cell == "" && row.Measure.Count < row.PossibleCombinations:
		return "at most " + count(row.Measure.Count) + " of " + all
	}
	return all + ", too many to check"
}

// layouts prints the groups selected, one line each, and the lines after
// them.
func (p *page) layouts(s Summary, groups, selected, rest []group, options TableOptions) {
	p.coverage(s, len(groups), options.Full, options.Replayed)
	if s.Abstain {
		p.put(abstentionLine)
	}
	ranges := slices.ContainsFunc(selected, func(g group) bool { return strings.Contains(g.display(0), "..") })
	if ranges && (options.Full || s.Abstain) {
		p.wrapProse("  ", rangeLegend)
	}

	var titles []string
	if len(selected) > 0 {
		titles = p.patternTable(s, selected, options)
	}

	more := ""
	if slices.Contains(s.Inference.Reasons, "model_limit") && len(groups) >= TemplateMaxRows {
		more = fmt.Sprintf("more past the limit of %d", TemplateMaxRows)
	}
	if len(rest) > 0 {
		m := sum(rest)
		parts := []string{p.bound + files(m.Count), p.size(m, p.bound)}
		if more != "" {
			parts = append(parts, more)
		}
		p.wrapDim(fmt.Sprintf("  + %d smaller %s", len(rest), noun(len(rest), "pattern")), append(parts, p.names.Full+" shows them"))
	}

	outside := fmt.Sprintf("all %d patterns", len(groups))
	switch len(groups) {
	case 0:
		outside = "any pattern"
	case 1:
		outside = "the pattern"
	}
	head := fmt.Sprintf("  Outside %s: %s", outside, p.bound+files(s.Outside.Measure.Count))
	parts := []string{p.size(s.Outside.Measure, p.bound)}
	if s.Outside.Unnamed > 0 {
		parts = append(parts, fmt.Sprintf("%s%s empty, invalid or folder-marker %s", p.bound, count(s.Outside.Unnamed), noun(int(min(s.Outside.Unnamed, 2)), "name")))
	}
	if s.Outside.Skipped > 0 {
		parts = append(parts, p.skipped(s))
	}
	if more != "" && options.Full {
		parts = append(parts, more)
	}
	outsideLimit := options.ShowOutside
	if options.Full && outsideLimit <= 0 {
		outsideLimit = allOutsideLimit
	}
	branches := slices.DeleteFunc(slices.Clone(s.UncoveredBranches), func(b BranchHint) bool { return b.Total.Count == 1 })
	line := head + " · " + strings.Join(parts, " · ")
	switch {
	case options.Full:
		p.putDim(line)
		p.outsideNames(s.Outside.Sample, outsideLimit)
		p.branches(s, branches)
	case p.width > 0 && cells(line) > p.width:
		p.wrapDim(head, parts)
		p.outsideNames(s.Outside.Sample, outsideLimit)
	default:
		p.putDim(p.largestShare(s, line, branches))
		p.outsideNames(s.Outside.Sample, outsideLimit)
	}

	if s.Others.Size > 0 || s.Others.Unsized > 0 {
		p.putDim("  Folders and other entries: " + p.size(s.Others, p.bound) + " on disk")
	}

	if line := p.dominantFile(s, options.Incomplete || options.Truncated); line != "" {
		p.put("  " + line)
	}
	if options.Full {
		p.descriptors(s)
		if s.Abstain {
			if i := s.StandaloneFamily(); i >= 0 {
				family := s.Top[i]
				p.put(fmt.Sprintf("  Largest repeated family (%s of scope): %s", byteShare(family.Measure, s.Total), printedPattern(family.Display())))
			}
			p.folderTable(s, options, branches)
			p.largestFiles(s.Largest)
		}
	}
	p.legend(titles)
	p.next(s, options)
}

// skipped says how many files have names that were compared with no pattern.
func (p *page) skipped(s Summary) string {
	return fmt.Sprintf("%s%s not compared (over %s bytes, over %d folders deep, or not a file name)",
		p.bound, count(s.Outside.Skipped)+" "+noun(int(min(s.Outside.Skipped, 2)), "name"), count(TemplateKeyBytes), templateDepthLimit-1)
}

// legend explains, on one line, the notation that the templates printed use, if
// any does.
func (p *page) legend(titles []string) {
	var suffix, letters, braces, backslash, number, name bool
	used := map[string]bool{}
	for _, title := range titles {
		suffix = suffix || strings.HasPrefix(title, suffixLabel)
		for token := range patternTokens(title) {
			content, ok := braceContent(token)
			if !ok {
				braces = braces || token == `\{` || token == `\}`
				backslash = backslash || token == `\\`
				continue
			}
			if strings.HasPrefix(content, "=") {
				letters = true
				continue
			}
			if m := letterText.FindStringSubmatch(content); m != nil {
				content = m[2]
			}
			kind, _, counted := strings.Cut(content, " · ")
			switch {
			case content == "#":
				number = true
			case content == "*":
				name = true
			case content == "hex", content == "id", counted && (kind == "name" || kind == "code"):
				used[kind] = true
			case content == "path", content == "1 path", strings.HasSuffix(content, " paths"):
				used["paths"] = true
			}
		}
	}

	var parts []string
	add := func(when bool, part string) {
		if when {
			parts = append(parts, part)
		}
	}
	add(suffix, "per suffix = files that differ only in their ending, counted together")
	add(letters, "{A=…} and {=A} = the same text in both places")
	add(used["hex"], "{hex} = a hexadecimal ID")
	add(used["id"], "{id} = a UUID")
	add(used["name"], "{name · N values} = N different names")
	add(used["code"], "{code · N values} = N different short codes")
	add(used["paths"], "{N paths} = N different paths inside those folders")
	add(braces, `\{ and \} = braces in the names themselves`)
	add(backslash, `\\ = a backslash in the names themselves`)
	add(number, "{#} = a number")
	add(name, "{*} = a name")
	add(number || name, p.names.Values+" shows ranges and counts")
	if len(parts) == 0 {
		return
	}
	line := "  Key: " + parts[0]
	for _, part := range parts[1:] {
		if p.width > 0 && cells(line+"; "+part) > p.width {
			p.wrapStyled(line+";", p.dim)
			line = "    " + part
			continue
		}
		line += "; " + part
	}
	p.wrapStyled(line, p.dim)
}

// members prints, under a suffix group, the files and the size of each of
// its rows by its ending, joined by " | ", on a second line where the
// width leaves no room for the next. Under any group it says where files are
// fewer than the combinations of the values shown (possible).
func (p *page) members(g group, always bool) {
	if len(g.suffixes) == 0 {
		if row := g.rows[0]; possible(row, always) {
			p.putDim(fmt.Sprintf("%*s%s", patternIndent, "", combinationWords(row, p.cell, " combinations")))
		}
		return
	}

	const indent = "                "
	// Endings that miss as many share one line for it.
	first, short := g.rows[0], true
	for _, row := range g.rows {
		short = short && possible(row, always) && combinationWords(row, p.cell, "") == combinationWords(first, p.cell, "")
	}
	line := ""
	for i, row := range g.rows {
		of := ""
		switch {
		case short || !possible(row, always):
		case row.Combinations == row.Measure.Count:
			of = " of " + count(row.PossibleCombinations) + " possible"
		default: // The listing repeats some names, or has too many.
			of = " (" + combinationWords(row, p.cell, "") + ")"
		}
		part := fmt.Sprintf("%s %s%s · %s", g.suffixes[i], p.cell+files(row.Measure.Count), of, p.size(row.Measure, p.cell))
		switch {
		case line == "":
			line = indent + part
		case p.width > 0 && cells(line)+cells(" | "+part) > p.width:
			p.putDim(line)
			line = indent + part
		default:
			line += " | " + part
		}
	}
	p.putDim(line)
	if short {
		p.putDim(indent + combinationWords(first, p.cell, " combinations for each ending"))
	}
}

// coverage prints the line of what every layout of the answer holds, the
// files and the bytes of covered, with the count of names the layouts
// were learned from.
func (p *page) coverage(s Summary, layouts int, full, replayed bool) {
	verb := "hold"
	if layouts == 1 {
		verb = "holds"
	}
	head := fmt.Sprintf("  %s %s %s (%s)", plural(layouts, "pattern"), verb, p.bound+files(s.Matched.Count), share(s.Matched.Count, s.Total.Count))
	bytes := p.size(s.Matched, p.bound)
	unit := "logical bytes"
	if s.OnDisk {
		unit = "space on disk"
	}
	switch {
	case full && (s.Matched.Sizeless() || s.Total.Sizeless()):
		bytes += " (an unknown share of " + unit + ")"
	case full && s.Total.Unsized > s.Matched.Unsized:
		bytes += " of known " + unit + " (" + plural(int(s.Total.Unsized), "unsized file") + ")"
	case full && s.Total.Size == 0:
		bytes = p.bound + "0 B of " + p.bound + "0 B"
	case !s.Matched.Sizeless():
		if s.Total.Unsized > s.Matched.Unsized {
			bytes += " of known " + unit + " (" + plural(int(s.Total.Unsized), "unsized file") + ")"
		} else {
			bytes += " (" + byteShare(s.Matched, s.Total) + ")"
		}
	}
	parts := []string{bytes}
	if s.Inference.SampleSize != nil {
		label := "from " + count(*s.Inference.SampleSize) + " sampled names"
		if replayed {
			label = "rules learned " + label
		}
		parts = append(parts, label)
	}
	p.wrapDim(head, parts)
}

// largestShare is the line of what is outside the layouts with, after it,
// the folders that hold the most of it, as many as the width leaves room
// for. An abstained answer measures its branches against one family at
// most, and so not against the layouts the line counts.
func (p *page) largestShare(s Summary, line string, branches []BranchHint) string {
	for i, b := range branches {
		add := fmt.Sprintf(", %s/ (%s)", termtext.Path(b.Name), p.cell+sizeText(b.UnexplainedBytes))
		if i == 0 {
			add = " · largest share in" + add[1:]
		}
		if s.Abstain || p.width > 0 && cells(line)+cells(add) > p.width {
			break
		}
		line += add
	}
	return line
}

// branches prints, in the full report, one line for each folder that holds much
// of what is outside, with its files, its size and how much of it the
// layouts leave out. Those of an abstained answer are measured against
// its largest layout, or against none.
func (p *page) branches(s Summary, branches []BranchHint) {
	standalone := s.StandaloneFamily()
	for _, b := range branches {
		line := fmt.Sprintf("  %s/ · %s · %s", termtext.Path(b.Name), p.bound+files(b.Total.Count), p.size(b.Total, p.bound))
		switch {
		case !s.Abstain:
			line += fmt.Sprintf(" · %s outside the patterns · %s of its bytes in them", p.bound+sizeText(b.UnexplainedBytes), share(b.Covered.Size, b.Total.Size))
		case standalone >= 0:
			line += fmt.Sprintf(" · %s outside the largest pattern · %s of its bytes in it", p.bound+sizeText(b.UnexplainedBytes), share(b.Covered.Size, b.Total.Size))
		default:
			line += fmt.Sprintf(" · %s unexplained · %s covered", p.bound+sizeText(b.UnexplainedBytes), share(b.Covered.Size, b.Total.Size))
		}
		p.put(line)
	}
}

// outsideNames prints up to limit representative names from sample. When
// limit is between 2 and len(sample)-1, it prints the first limit-1 entries
// followed by the largest remaining entry (ties broken by key order).
func (p *page) outsideNames(sample []Example, limit int) {
	if len(sample) == 0 || limit <= 0 {
		return
	}
	names := sample
	if len(sample) > limit {
		if limit == 1 {
			names = sample[:1]
		} else {
			largest := sample[limit-1]
			for _, x := range sample[limit:] {
				if x.Size > largest.Size || x.Size == largest.Size && x.Key < largest.Key {
					largest = x
				}
			}
			names = append(slices.Clone(sample[:limit-1]), largest)
		}
	}

	line := "  Outside, e.g. " + p.file(names[0], len("  Outside, e.g. "))
	for _, x := range names[1:] {
		item := p.file(x, 4)
		if p.width > 0 && cells(line)+cells(", "+item) > p.width {
			p.put(line)
			line = "    " + item
			continue
		}
		line += ", " + item
	}
	p.put(line)
}

// descriptors prints, in the full report, the files such as README and LICENSE,
// in the layouts or outside them, and the nearest path for up to the first
// five descriptor families by name (rankByName).
func (p *page) descriptors(s Summary) {
	if s.Descriptors.Count == 0 || len(s.DescriptorFiles) == 0 {
		return
	}
	line := fmt.Sprintf("  README, LICENSE and similar files, in the patterns or outside them · %s · %s", p.bound+files(s.Descriptors.Count), p.size(s.Descriptors, p.bound))
	var examples []string
	for _, d := range s.DescriptorFiles {
		if d.Nearest == "" {
			continue
		}
		examples = append(examples, termtext.Path(d.Nearest))
		if len(examples) == allDescriptorLimit {
			break
		}
	}
	if len(examples) > 0 {
		line += " · e.g. " + strings.Join(examples, ", ")
	}
	p.put(line)
}

// largestFiles prints the first of the largest files and the second where
// the width leaves room.
func (p *page) largestFiles(largest []Example) {
	if len(largest) == 0 {
		return
	}
	lead := "  Largest files: "
	if len(largest) == 1 {
		lead = "  Largest file: "
	}
	line := lead + p.file(largest[0], len(lead))
	if len(largest) > 1 {
		second := ", " + p.file(largest[1], 0)
		if p.width == 0 || cells(line)+cells(second) <= p.width {
			line += second
		}
	}
	p.put(line)
}

// estimate prints the table of an incomplete-sample estimate: estimated file
// shares (and byte shares when sizes are complete and positive) learned from
// the sample without exact recount counts, byte totals, outside totals, or
// folder rollups.
func (p *page) estimate(s Summary, groups []group, options TableOptions) {
	est := s.Inference.Estimate
	sampled := est.Uniform + est.Heavy
	if s.Inference.SampleSize != nil {
		sampled = *s.Inference.SampleSize
	}
	if len(groups) == 0 {
		p.put(fmt.Sprintf("  Estimated from %s sampled names (%s): no repeating patterns found.", count(sampled), terminal(s.Inference.Method)))
		p.largestFiles(s.Largest)
		return
	}

	hasBytes := est.CoveredBytes != nil
	if !hasBytes {
		for _, g := range groups {
			for _, row := range g.rows {
				if row.ByteShare != nil {
					hasBytes = true
					break
				}
			}
			if hasBytes {
				break
			}
		}
	}

	verb := "hold"
	if len(groups) == 1 {
		verb = "holds"
	}
	head := fmt.Sprintf("  Estimated from %s sampled names (%s)", count(sampled), terminal(s.Inference.Method))
	headParts := []string{
		fmt.Sprintf("%s %s %s of files", plural(len(groups), "pattern"), verb, formatEstimateShare(est.Covered)),
	}
	if est.CoveredBytes != nil {
		headParts = append(headParts, fmt.Sprintf("%s of bytes", formatEstimateShare(*est.CoveredBytes)))
	}
	headParts = append(headParts, "exact counts and bytes require two-pass recount")
	p.wrap(head, headParts)

	var shown, folded []group
	if options.Full {
		shown = groups
	} else {
		n := 0
		for i, g := range groups {
			fShare, bShare, rowHasBytes := estimateGroupShares(g)
			if fShare >= 0.01 || rowHasBytes && bShare >= 0.01 {
				n = i + 1
			}
		}
		shown, folded = groups[:n], groups[n:]
		if len(shown) == 0 {
			n := min(10, len(groups))
			shown, folded = groups[:n], groups[n:]
		}
	}

	head = "PATTERN"
	if len(groups) > 1 {
		head += " (" + orderName(hasBytes) + ")"
	}
	if hasBytes {
		p.head(fmt.Sprintf("  %6s  %6s  %s", "FILES%", "BYTES%", head))
	} else {
		p.head("      SHARE  " + head)
	}
	var titles []string
	for gi, g := range shown {
		groupShare, groupByteShare, rowHasBytes := estimateGroupShares(g)
		title := g.display(0)
		titles = append(titles, title)
		var prefix string
		if hasBytes {
			byteCell := "n/a"
			if rowHasBytes {
				byteCell = formatEstimateShare(groupByteShare)
			}
			prefix = fmt.Sprintf("  %6s  %6s  ", formatEstimateShare(groupShare), byteCell)
		} else {
			prefix = fmt.Sprintf("  %9s  ", formatEstimateShare(groupShare))
		}
		p.tableLine(prefix, title, p.pattern)
		if gi == 0 && len(g.rows) > 0 && len(g.rows[0].Examples) > 0 {
			indent := 13
			if hasBytes {
				indent = 18
			}
			p.putFitted(fmt.Sprintf("%*se.g. %s", indent, "", termtext.Path(g.rows[0].Examples[0])))
		}
	}
	if len(folded) > 0 {
		var foldedShare, foldedByteShare float64
		foldedHasBytes := false
		for _, g := range folded {
			fShare, bShare, rowHasBytes := estimateGroupShares(g)
			foldedShare += fShare
			if rowHasBytes {
				foldedByteShare += bShare
				foldedHasBytes = true
			}
		}
		if foldedShare > 1 {
			foldedShare = 1
		}
		if foldedByteShare > 1 {
			foldedByteShare = 1
		}
		foldedHead := fmt.Sprintf("  + %s", plural(len(folded), "smaller pattern"))
		foldedParts := []string{fmt.Sprintf("%s of files", formatEstimateShare(foldedShare))}
		if hasBytes && foldedHasBytes {
			foldedParts = append(foldedParts, fmt.Sprintf("%s of bytes", formatEstimateShare(foldedByteShare)))
		}
		foldedParts = append(foldedParts, p.names.Full+" shows them")
		p.wrap(foldedHead, foldedParts)
	}
	p.legend(titles)
	p.largestFiles(s.Largest)
}

func estimateGroupShares(g group) (fileShare, byteShare float64, hasBytes bool) {
	for _, row := range g.rows {
		if row.Share != nil {
			fileShare += *row.Share
		}
		if row.ByteShare != nil {
			byteShare += *row.ByteShare
			hasBytes = true
		}
	}
	return min(fileShare, 1), min(byteShare, 1), hasBytes
}

func formatEstimateShare(f float64) string {
	switch {
	case f <= 0:
		return "0%"
	case f < 0.005:
		return "<1%"
	case f >= 0.995 && f < 1:
		return ">99%"
	default:
		return fmt.Sprintf("~%.0f%%", f*100)
	}
}

// fallbackPatterns prints the first of groups, the largest, above the folders,
// and one line for the others.
func (p *page) fallbackPatterns(s Summary, groups []group, options TableOptions) {
	n := min(len(groups), fallbackGroups)
	selected, rest := groups[:n], groups[n:]
	var titles []string
	if len(selected) > 0 {
		titles = p.patternTable(s, selected, options)
	}
	if len(rest) > 0 {
		m := sum(rest)
		p.wrapDim(fmt.Sprintf("  + %d smaller %s", len(rest), noun(len(rest), "pattern")), []string{p.bound + files(m.Count), p.size(m, p.bound), p.names.Full + " shows them"})
	}
	p.legend(titles)
}

// folders prints the folders under TARGET by size, where the layouts do not
// sum it up, after the largest layouts found.
func (p *page) folders(s Summary, groups []group, options TableOptions) {
	if s.Matched.Count == 0 {
		p.put("  No pattern repeats here.")
	} else {
		verb := "hold"
		if len(groups) == 1 {
			verb = "holds"
		}
		const verdict = ", too few to sum it up"
		held := fmt.Sprintf("%s %s %s of the files", plural(len(groups), "pattern"), verb, share(s.Matched.Count, s.Total.Count))
		if s.Total.Unsized > s.Matched.Unsized {
			p.wrapProse("  ", fmt.Sprintf("%s (%s of known bytes; %s)%s", held, p.size(s.Matched, ""), plural(int(s.Total.Unsized), "unsized file"), verdict))
		} else {
			p.wrapProse("  ", fmt.Sprintf("%s · %s of the bytes%s", held, byteShare(s.Matched, s.Total), verdict))
		}
		p.fallbackPatterns(s, groups, options)
	}

	if s.Outside.Skipped > 0 {
		p.wrapProse("  ", p.skipped(s)+".")
	}

	p.folderTable(s, options, nil)
	p.largestFiles(s.Largest)
	if options.ShowOutside > 0 {
		p.outsideNames(s.Outside.Sample, options.ShowOutside)
	}
	p.next(s, options)
}

// folderTable prints the folders under TARGET that hold at least 1% of
// its files or bytes, every folder in the full report, and then the line of the
// others.
func (p *page) folderTable(s Summary, options TableOptions, told []BranchHint) {
	all := s.folderList(options.Full)
	var shown, rest []folder
	for _, f := range all {
		big := atLeast(f.measure.Count, s.Total.Count, 100) || knownBytes(s.Total) && atLeast(f.measure.Size, s.Total.Size, 100)
		if options.Full || (s.FoldersCapped || big) && len(shown) < lineBudget-8 {
			shown = append(shown, f)
		} else {
			rest = append(rest, f)
		}
	}

	isTold := func(f folder) bool {
		return slices.ContainsFunc(told, func(b BranchHint) bool { return b.Name == f.name })
	}
	listed := slices.DeleteFunc(slices.Clone(shown), isTold)
	if len(listed) > 0 {
		heading := "FOLDER"
		switch {
		case s.FoldersCapped && options.Full:
			heading = fmt.Sprintf("FOLDER (%d of more than %d)", len(listed), folderCap)
		case s.FoldersCapped:
			heading = "FOLDER (each holds 5% of the bytes or more)"
		}
		if len(listed) < len(shown) {
			heading += " besides those above"
		}
		p.head(fmt.Sprintf("  %9s  %10s  %s", "FILES", sizeHead(s), heading))
	}
	for _, f := range listed {
		const mark = "  · has a pattern"
		title := termtext.Path(f.name) + "/"
		if f.layout {
			title += mark
		}
		p.tableLine(p.figures(f.measure), title, func(line string) string {
			if name, ok := strings.CutSuffix(line, mark); ok && f.layout {
				return name + "  " + p.cyan("· has a pattern")
			}
			return line
		})
	}

	overlap := slices.Contains(s.Inference.Reasons, folderOverlap)
	if overlap && len(shown) > 0 {
		p.put("  Some counts may overlap. The total counts each entry once.")
	}
	if s.FoldersCapped {
		p.cappedRest(s, shown, overlap || options.Incomplete || options.Truncated)
		line := fmt.Sprintf("  More than %d folders here.", folderCap)
		if options.FolderSizes == "" {
			p.put(line)
		} else {
			p.command(line+" To list them by size:", options.FolderSizes)
		}
	} else {
		p.folderRest(s, all, rest, options.Incomplete || options.Truncated)
	}
}

// folderList is the folders of the answer, largest first, two of one size
// by name. When the folder list is capped, the compact view instead
// shows the folders the rows leave most unexplained.
func (s Summary) folderList(full bool) []folder {
	var list []folder
	if s.FoldersCapped && !full {
		for _, b := range s.UncoveredBranches {
			list = append(list, folder{name: b.Name, measure: b.Total, layout: s.FolderLayouts[b.Name]})
		}
	} else {
		seen := make(map[string]bool, len(s.Folders))
		for _, f := range s.Folders {
			seen[f.Name] = true
			list = append(list, folder{name: f.Name, measure: f.Measure, layout: s.FolderLayouts[f.Name]})
		}
		if s.FoldersCapped {
			for _, b := range s.UncoveredBranches {
				if !seen[b.Name] {
					seen[b.Name] = true
					list = append(list, folder{name: b.Name, measure: b.Total, layout: s.FolderLayouts[b.Name]})
				}
			}
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].measure.Size != list[j].measure.Size {
			return list[i].measure.Size > list[j].measure.Size
		}
		return list[i].name < list[j].name
	})
	if s.FoldersCapped && full && len(list) > folderCap {
		list = list[:folderCap]
	}
	return list
}

// folderRest prints the folders too small to list and the files directly
// in TARGET: on an on-disk scan those of direct, and on a plain listing
// those in no folder listed, a folder marker in its folder and a name too
// long to show directly in TARGET. Every file is direct only where no folder holds one.
func (p *page) folderRest(s Summary, all, rest []folder, incomplete bool) {
	if len(rest) > 0 {
		line := fmt.Sprintf("  + %d smaller %s", len(rest), noun(len(rest), "folder"))
		if !slices.Contains(s.Inference.Reasons, folderOverlap) {
			var m Measure
			for _, f := range rest {
				m = plus(m, f.measure)
			}
			line += " · " + p.bound + files(m.Count) + " · " + p.size(m, p.bound)
		}
		p.put(line)
	}

	total, direct, below := s.Total, s.Direct, false
	if !s.OnDisk {
		direct = total
	}
	for _, f := range all {
		below = below || f.measure.Count > 0
		if !s.OnDisk {
			direct.Count -= f.measure.Count
			direct.Size -= f.measure.Size
			direct.Unsized -= f.measure.Unsized
		}
	}
	switch {
	case !incomplete && direct.Count == total.Count && !below:
		all := "All " + files(total.Count) + " are"
		if total.Count == 1 {
			all = "The only file is"
		}
		p.put("  " + all + " directly in this folder, in no folder under it.")
	case direct.Count > 0:
		p.put(fmt.Sprintf("  %s directly in this folder · %s", p.bound+files(direct.Count), p.size(direct, p.bound)))
	}
}

// cappedRest accounts, under a list of folders cut by the folder limit,
// for what the scope holds beyond the folders printed: the other folders
// together, the scope's total less the folders printed and the files
// directly in it, and those files, so that the table adds up to the
// scope. Overlapping counts or lower bounds give no such difference.
func (p *page) cappedRest(s Summary, shown []folder, uncertain bool) {
	if uncertain || s.Total.Partial() || s.Direct.Partial() {
		return
	}
	rest := s.Total
	rest.Count -= s.Direct.Count
	rest.Size -= s.Direct.Size
	for _, f := range shown {
		rest.Count -= f.measure.Count
		rest.Size -= f.measure.Size
		rest.Unsized -= f.measure.Unsized
	}
	if rest.Count > 0 || rest.Size > 0 {
		label := "other folders"
		// Direct holds files alone. The remainder can also hold the
		// current directory's own blocks and those of nearby links.
		if s.OnDisk && s.Others.Size > 0 {
			label = "other folders and entries"
		}
		p.put(fmt.Sprintf("  + %s · %s · %s", label, files(rest.Count), p.size(rest, "")))
	}
	if s.Direct.Count > 0 {
		p.put(fmt.Sprintf("  %s directly in this folder · %s", files(s.Direct.Count), p.size(s.Direct, "")))
	}
}

// file is a file and its size, for a line on which indent columns come before
// it. A name too long for the line is shortened, and its size is not.
func (p *page) file(f Example, indent int) string {
	name := termtext.Path(f.Key)
	if name == "" {
		name = "[path omitted]"
	}
	size := " (" + p.sizeText(f.Size) + ")"
	if room := p.width - indent - cells(size); p.width > 0 && cells(name) > room {
		name = fit(name, room)
	}
	return name + size
}

// sizeText is sizeText, or the page's word for a size that is not known.
func (p *page) sizeText(n int64) string {
	if n < 0 {
		return p.unknown
	}
	return sizeText(n)
}

// fields prints each row's field profiles. The compact view lists independent
// fields displayed in braces. The full view lists every field by position.
func (p *page) fields(g group, full bool) {
	for i, row := range g.rows {
		ending := ""
		if len(g.suffixes) > 0 {
			ending = g.suffixes[i]
		}
		if full {
			if ending != "" && len(row.Fields) > 0 {
				p.put(fmt.Sprintf("%16sin the %s files:", "", ending))
			}
			for _, field := range row.Fields {
				p.fullField(field)
			}
			continue
		}
		p.rowFields(row, ending)
	}
}

func (p *page) rowFields(row Row, ending string) {
	type line struct {
		brace, kind     string
		detail, commons []string
	}
	var lines []line
	braceWidth, kindWidth := 0, 0
	for _, f := range row.Fields {
		brace := terminal(fieldDisplay(f))
		if f.SameAsField > 0 || !strings.HasPrefix(brace, "{") {
			continue
		}
		l := line{brace: brace, kind: fieldKind(f.Type)}
		l.detail, l.commons = fieldDetail(f, row.Measure.Count)
		lines = append(lines, l)
		braceWidth = max(braceWidth, cells(l.brace))
		kindWidth = max(kindWidth, cells(l.kind))
	}

	if ending != "" && len(lines) > 0 {
		p.put(fmt.Sprintf("%16sin the %s files:", "", ending))
	}
	for _, l := range lines {
		head := fmt.Sprintf("%16s%s  %s", "", padCells(l.brace, braceWidth), padCells(l.kind, kindWidth))
		p.flow(head, "  ", append(l.detail, commonest(l.commons)...))
	}
}

// flow prints head, sep and then parts, each of which begins with its own
// separator but the first, and goes on in a further line where the width
// leaves no room for the next, so that no figure is cut. A head that is wider
// than a line breaks as a pattern does, and a part between its words, if they
// all fit a line.
func (p *page) flow(head, sep string, parts []string) {
	const indent = 18
	words := func(line string) {
		if slices.ContainsFunc(units(strings.Fields(line)), func(word string) bool { return cells(word) > p.width-indent-2 }) {
			p.putWhole(line)
			return
		}
		p.put(line)
	}
	line, put := head, p.putWhole
	for i, part := range parts {
		if i == 0 {
			part = sep + part
		}
		if p.width > 0 && cells(line)+cells(part) > p.width {
			if strings.HasPrefix(part, ",") {
				line += ","
			}
			put(strings.TrimRight(line, " "))
			line, put = strings.Repeat(" ", indent)+strings.TrimLeft(part, " ,·"), words
			continue
		}
		line += part
	}
	put(line)
}

// putWhole prints a line that is broken, and not cut, where it is too wide.
func (p *page) putWhole(line string) {
	if p.width <= 0 || cells(line) <= p.width {
		p.putRaw(line)
		return
	}
	indent := min(18, p.width/4)
	for i, part := range breakPattern(line, p.width, p.width-indent) {
		if i > 0 {
			part = strings.Repeat(" ", indent) + part
		}
		p.putRaw(part)
	}
}

func (p *page) fullField(f Evidence) {
	parts := []string{"values unknown"}
	if f.Statistics != nil {
		detail, _ := fieldDetail(f, 0)
		parts = detail
		for i, v := range f.Statistics.Top {
			sep := ", "
			if i == 0 {
				sep = " · commonest "
			}
			parts = append(parts, fmt.Sprintf("%s%s (%s)", sep, termtext.Name(v.Value), files(v.Paths)))
		}
	}
	p.flow(fmt.Sprintf("                Field %d · %s", f.Position+1, terminal(f.Type)), " · ", parts)
}

// commonest is the parts of a line that name values, the first after a label.
func commonest(values []string) []string {
	parts := make([]string, len(values))
	for i, v := range values {
		parts[i] = ", " + v
		if i == 0 {
			parts[i] = " · commonest " + v
		}
	}
	return parts
}

// fieldKind is a field's type as the lines of TableOptions.Values name it.
func fieldKind(kind string) string {
	switch kind {
	case "COUNTER":
		return "number"
	case "VAR", "CATEGORICAL":
		return "name"
	}
	return strings.ReplaceAll(strings.ToLower(kind), "_", " ")
}

// fieldDetail is how many values a field has, the range they span with its
// gaps, and the commonest values, as parts of one line that each begin with
// their separator. Equal frequencies are summarized when the top values all have
// the same count and it accounts for every file in the row, where rowFiles is
// above 0. Division checks the total without overflowing.
func fieldDetail(f Evidence, rowFiles int64) (detail, values []string) {
	st := f.Statistics
	if st == nil {
		return []string{"no details"}, nil
	}

	word := "value"
	if dateField(f.Type) {
		word = "date"
	}
	head := plural(st.Distinct, word)
	switch {
	case st.MoreThan > 0:
		head = fmt.Sprintf("more than %d %ss", st.MoreThan, word)
	case spelledNumbers(f) > 0:
		head = plural(st.Distinct, "spelling") + " of " + plural(spelledNumbers(f), "number")
	}
	switch {
	case f.Complete && f.Min == f.Max:
		head += ", " + termtext.Name(f.Min)
	case f.Complete:
		head += " in " + termtext.Name(f.Min) + ".." + termtext.Name(f.Max)
	}
	detail = []string{head}
	if gaps := gapWords(st); f.Complete && gaps != "" {
		detail = append(detail, ", "+gaps)
	}

	distinct := int64(st.Distinct)
	even := rowFiles > 0 && len(st.Top) > 0 && st.MoreThan == 0 && distinct > 0 && rowFiles%distinct == 0 && rowFiles/distinct == st.Top[0].Paths
	for _, v := range st.Top {
		even = even && v.Paths == st.Top[0].Paths
	}
	if even {
		return append(detail, " · "+files(st.Top[0].Paths)+" each"), nil
	}
	for _, v := range st.Top {
		values = append(values, termtext.Name(v.Value)+" ("+files(v.Paths)+")")
	}
	return detail, values
}

// gapWords is what a field line says of the gaps in its range, by the range's
// status: none, how many and which, or that they were not checked for. It says
// nothing where the values are no sequence (FieldStatistics.Range).
func gapWords(st *FieldStatistics) string {
	switch {
	case st.Range == "complete" && st.Distinct != 1:
		return "none missing"
	case st.Range == "incomplete" && st.Missing != nil && *st.Missing > 0:
		words := count(*st.Missing) + " missing"
		if len(st.MissingExamples) == 0 {
			return words
		}
		if int64(len(st.MissingExamples)) < *st.Missing {
			words += ", e.g."
		} else {
			words += ":"
		}
		return words + " " + terminal(strings.Join(st.MissingExamples, ", "))
	case st.Range == "unchecked":
		return "not checked for gaps"
	}
	return ""
}

// suffixLabel begins the line of a suffix group.
const suffixLabel = "per suffix: "

// display is the group's template as a line shows it: at level 0 with
// every brace whole, at level 1 with each long brace marked {#} or {*}.
// The endings of a suffix group are never shortened, and its template is
// labeled per suffix, since each of its rows has the counts it shows.
func (g group) display(level int) string {
	title := compact(g.title, level)
	if len(g.suffixes) > 0 {
		title = suffixLabel + strings.TrimSuffix(title, "{suffix}") + "{" + strings.Join(g.suffixes, ",") + "}"
	}
	return title
}

// dominantFile names the largest file when it holds more than half of the
// bytes. A truncated listing bounds the total from below, so no share of
// it is proven.
func (p *page) dominantFile(s Summary, truncated bool) string {
	if truncated || !knownBytes(s.Total) || s.Total.Partial() || len(s.Largest) == 0 {
		return ""
	}
	largest := s.Largest[0]
	if largest.Size <= 0 || largest.Size <= s.Total.Size-largest.Size {
		return ""
	}
	lead := fmt.Sprintf("One file is %s of the bytes: ", share(largest.Size, s.Total.Size))
	return lead + p.file(largest, 2+cells(lead))
}

// next prints the one command the report suggests, if any: a look at the folder
// that the answer names for it.
func (p *page) next(s Summary, options TableOptions) {
	if s.NextPrefix == "" || options.NextCommand == nil {
		return
	}
	if command := options.NextCommand(s.NextPrefix); command != "" {
		p.command("  Next:", command)
	}
}

// command prints lead and then a command, whole, so that it can be pasted as
// it is printed: one that does not fit beside lead has a line of its own, which
// may be wider than the terminal.
func (p *page) command(lead, command string) {
	if p.width > 0 && cells(lead+" "+command) > p.width {
		p.wrapStyled(lead, p.dim)
		p.putRaw("    " + command)
		return
	}
	p.putRaw(p.dim(lead) + " " + command)
}

// wrapStyled prints a line of text word by word in lines of the width that
// begin as far in as it does, each styled.
func (p *page) wrapStyled(line string, style func(string) string) {
	start := len(p.lines)
	text := strings.TrimLeft(line, " ")
	p.wrapProse(line[:len(line)-len(text)], text)
	for i := start; i < len(p.lines); i++ {
		p.lines[i] = style(p.lines[i])
	}
}

// wrap prints head and then each part after " · ", starting a line of four
// spaces and the part where the width leaves no room for it, so that no
// phrase and no figure is cut short.
func (p *page) wrap(head string, parts []string) {
	line := head
	for _, part := range parts {
		if p.width > 0 && cells(line)+cells(" · "+part) > p.width {
			p.put(line)
			line = "    " + part
			continue
		}
		line += " · " + part
	}
	p.put(line)
}

func (p *page) wrapDim(head string, parts []string) {
	line := head
	for _, part := range parts {
		if p.width > 0 && cells(line)+cells(" · "+part) > p.width {
			p.putDim(line)
			line = "    " + part
			continue
		}
		line += " · " + part
	}
	p.putDim(line)
}

func (p *page) wrapHeader(plainHead, styledHead string, parts []string) {
	plain := plainHead
	styled := styledHead
	for _, part := range parts {
		if p.width > 0 && cells(plain)+cells(" · "+part) > p.width {
			p.putStyled(plain, styled)
			plain = "    " + part
			styled = plain
			continue
		}
		plain += " · " + part
		styled += " · " + part
	}
	p.putStyled(plain, styled)
}

func (p *page) putRaw(line string) {
	p.lines = append(p.lines, line)
}

func (p *page) putDim(line string) {
	for _, part := range wrapWords(line, p.width) {
		p.lines = append(p.lines, p.dim(part))
	}
}

// putFitted prints a dim line that ends in a name, cut to the width.
func (p *page) putFitted(line string) {
	if p.width > 0 {
		line = fit(line, p.width)
	}
	p.lines = append(p.lines, p.dim(line))
}

// head prints the heads of the columns.
func (p *page) head(line string) {
	if p.heads {
		p.putFitted(line)
	}
}

func (p *page) putStyled(plain, styled string) {
	if p.width > 0 && cells(plain) > p.width {
		p.put(plain)
		return
	}
	p.lines = append(p.lines, styled)
}

// wrapProse prints prose text word-wrapped to p.width with indent on each line,
// avoiding mid-sentence truncation on 80- or 160-column terminals.
func (p *page) wrapProse(indent, text string) {
	if p.width <= 0 || cells(indent+text) <= p.width {
		p.put(indent + text)
		return
	}
	words := units(strings.Fields(text))
	if len(words) == 0 {
		return
	}
	line := indent + words[0]
	for _, w := range words[1:] {
		if cells(line)+1+cells(w) > p.width {
			p.put(line)
			line = indent + w
			continue
		}
		line += " " + w
	}
	p.put(line)
}

func (p *page) put(line string) {
	p.lines = append(p.lines, wrapWords(line, p.width)...)
}

// unit is a word that a number before it counts.
var unit = regexp.MustCompile(`^([KMGTPE]i)?B\b|^(files?|values?|dates?|names?|numbers|spellings|patterns?|folders?|missing|possible)\b`)

// units joins each number in words with its unit in the word after it, so that
// no line ends between the two.
func units(words []string) []string {
	joined := words[:0:0]
	for i, word := range words {
		if i > 0 && unit.MatchString(word) && strings.ContainsAny(words[i-1], "0123456789") {
			joined[len(joined)-1] += " " + word
			continue
		}
		joined = append(joined, word)
	}
	return joined
}

// wrapWords breaks a line that is wider than width between its words, the lines
// after the first two columns further in, so that no figure is lost. A
// separator at a break is left out, and only a word that is wider than a line,
// such as a name, is cut. A width of 0 breaks nothing.
func wrapWords(line string, width int) []string {
	if width <= 0 || cells(line) <= width {
		return []string{line}
	}
	text := strings.TrimLeft(line, " ")
	indent := min(len(line)-len(text), width/2)
	var lines []string
	line = strings.Repeat(" ", indent)
	indent = min(indent+2, width/2)
	started := false
	for _, word := range units(strings.Split(text, " ")) {
		if started && cells(line)+1+cells(word) > width {
			lines = append(lines, strings.TrimRight(strings.TrimSuffix(line, " ·"), " "))
			line, started = strings.Repeat(" ", indent), false
			if word == "·" {
				continue
			}
		}
		if started {
			line += " "
		}
		line += fit(word, width-cells(line))
		started = true
	}
	return append(lines, line)
}

// sizeHead is the head of the size column: ON DISK on an on-disk scan, whose
// sizes are allocated space on disk, and SIZE on a plain listing.
func sizeHead(s Summary) string {
	if s.OnDisk {
		return "ON DISK"
	}
	return "SIZE"
}

// size is a measure's size after prefix, or the word for an unknown one.
func (p *page) size(m Measure, prefix string) string {
	if m.Sizeless() {
		return p.unknown
	}
	return prefix + sizeText(m.Size)
}

func plural(n int, word string) string {
	return strconv.Itoa(n) + " " + noun(n, word)
}

func noun(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

func files(n int64) string {
	if n == 1 {
		return "1 file"
	}
	return count(n) + " files"
}

// count writes a non-negative integer with commas between thousands.
func count(n int64) string {
	digits := strconv.FormatInt(n, 10)
	if n < 0 {
		return digits
	}
	var grouped strings.Builder
	for i, digit := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			grouped.WriteByte(',')
		}
		grouped.WriteRune(digit)
	}
	return grouped.String()
}

// sizeText writes a size in powers of 1024 with one decimal, promoting a
// size that rounds up to the next unit. The tenths are rounded, half up,
// from the byte count itself, not from a float.
func sizeText(n int64) string {
	const prefixes = "KMGTPE"
	if n < 0 {
		return "unknown"
	}
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}

	unit, exponent := uint64(1024), 0
	for exponent < len(prefixes)-1 && uint64(n) >= unit*1024 {
		unit *= 1024
		exponent++
	}
	tenths := roundedRatio(uint64(n), 10, unit)
	if tenths == 10240 {
		tenths = 10
		exponent++
	}
	return fmt.Sprintf("%d.%d %ciB", tenths/10, tenths%10, prefixes[exponent])
}

// share is a whole percentage. One that would round to 100% and is not all
// of it is >99%, and one that would round to 0% and is above nothing <1%.
func share(n, d int64) string {
	if d <= 0 || n < 0 {
		return "n/a"
	}
	whole, rest := uint64(n/d), uint64(n%d)
	percent := 100*whole + roundedRatio(rest, 100, uint64(d))
	switch {
	case n < d && percent == 100:
		return ">99%"
	case n > 0 && percent == 0:
		return "<1%"
	}
	return fmt.Sprintf("%d%%", percent)
}

// roundedRatio is n×m/d rounded half up, computed exactly: the product is
// held in 128 bits. The quotient must fit in 64 bits, as it does for a
// share of the rest below d and for the tenths of a size in its unit.
func roundedRatio(n, m, d uint64) uint64 {
	hi, lo := bits.Mul64(n, m)
	quotient, remainder := bits.Div64(hi, lo, d)
	if remainder >= d-remainder {
		quotient++
	}
	return quotient
}

func byteShare(part, total Measure) string {
	if part.Sizeless() || total.Sizeless() {
		return "n/a"
	}
	return share(part.Size, total.Size)
}

type rankOrder uint8

const (
	rankByCountThenBytes rankOrder = iota
	rankByBytes
	rankByName
)

func rankedBefore(a, b Measure, sa, sb string, by rankOrder) bool {
	switch by {
	case rankByCountThenBytes:
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		fallthrough
	case rankByBytes:
		if a.Sizeless() != b.Sizeless() {
			return !a.Sizeless()
		}
		if !a.Sizeless() && a.Size != b.Size {
			return a.Size > b.Size
		}
	case rankByName:
		// Order solely by name below.
	}
	return sa < sb
}

// The first slots favor files, then the last three weigh the shares
// of files and bytes together. Use the same policy for rows and groups.
const countFirst = TemplateMaxRows - 3

func preferShare(a, b Measure, sa, sb string, total Measure) bool {
	if total.Count > 0 && total.Size > 0 && !total.Partial() {
		left := float64(a.Count)/float64(total.Count) + float64(a.Size)/float64(total.Size)
		right := float64(b.Count)/float64(total.Count) + float64(b.Size)/float64(total.Size)
		if left != right {
			return left > right
		}
	}
	return rankedBefore(a, b, sa, sb, rankByCountThenBytes)
}

// Preserve discovery indexes for per-folder tallies.
func rankRows(models []*model, total Measure) []int {
	order := make([]int, len(models))
	for i := range models {
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool {
		return preferModel(models[order[i]], models[order[j]], rankByCountThenBytes)
	})
	if len(order) > TemplateMaxRows {
		// Rows of one template and share keep the order of their paths.
		rest := order[countFirst:]
		sort.SliceStable(rest, func(i, j int) bool {
			a, b := models[rest[i]].row, models[rest[j]].row
			return preferShare(a.Measure, b.Measure, a.Template, b.Template, total)
		})
	}
	return order
}

// rankGroups orders suffix groups as rankRows orders rows, each by the
// sum of its rows' measures, and its first row's template breaks a tie.
// The rows within a group keep their order.
func rankGroups(groups [][]int, rows []Row, total Measure) {
	sums := make([]Measure, len(rows))
	for _, group := range groups {
		for _, j := range group {
			addM(&sums[group[0]], rows[j].Measure)
		}
	}
	sort.Slice(groups, func(i, j int) bool {
		a, b := groups[i][0], groups[j][0]
		return rankedBefore(sums[a], sums[b], rows[a].Template, rows[b].Template, rankByCountThenBytes)
	})
	if len(groups) > TemplateMaxRows {
		rest := groups[countFirst:]
		sort.Slice(rest, func(i, j int) bool {
			a, b := rest[i][0], rest[j][0]
			return preferShare(sums[a], sums[b], rows[a].Template, rows[b].Template, total)
		})
	}
}

// Replace at most one redundant group per unseen large child. Exact per-rule
// tallies include groups whose leading segment varies across children.
func selectGroups(groups [][]int, rows []Row, indexes []int, branches map[string]*branchTally, total Measure) [][]int {
	if len(groups) <= TemplateMaxRows {
		return groups
	}
	if len(groups) < len(rows) {
		rankGroups(groups, rows, total)
	}
	if total.Partial() || total.Size <= 0 || len(branches) == 0 {
		return groups[:TemplateMaxRows]
	}
	selected := slices.Clone(groups[:TemplateMaxRows])
	type weight struct{ bytes, repeats int64 }
	weightOf := func(group []int) (w weight) {
		for _, j := range group {
			w.bytes += rows[j].Measure.Size
			w.repeats += repeats(rows[j])
		}
		return
	}
	inBranch := func(group []int, b *branchTally) (size int64) {
		for _, j := range group {
			size += b.matched.of(indexes[j]).Size
		}
		return
	}
	var large []*branchTally
	for _, b := range branches {
		if b.notable(total.Size) {
			large = append(large, b)
		}
	}
	covered := func(b *branchTally) int64 {
		var size int64
		for _, g := range selected {
			size += inBranch(g, b)
		}
		return size
	}
	var repeats int64
	for _, g := range selected {
		repeats += weightOf(g).repeats
	}
	for _, g := range groups[TemplateMaxRows:] {
		if !slices.ContainsFunc(large, func(b *branchTally) bool { return inBranch(g, b) > 0 && covered(b) == 0 }) {
			continue
		}
		w := weightOf(g)
		slot := -1
		var bestCost float64
		for j, old := range selected {
			v := weightOf(old)
			if v.bytes >= w.bytes || repeats-v.repeats+w.repeats < total.Count/2+total.Count%2 {
				continue
			}
			if slices.ContainsFunc(large, func(b *branchTally) bool {
				size := inBranch(old, b)
				return size > 0 && size == covered(b) && inBranch(g, b) == 0
			}) {
				continue
			}
			cost := float64(v.repeats)/float64(total.Count) + float64(v.bytes)/float64(total.Size)
			if slot < 0 || cost < bestCost {
				slot = j
				bestCost = cost
			}
		}
		if slot >= 0 {
			repeats += w.repeats - weightOf(selected[slot]).repeats
			selected[slot] = g
		}
	}
	return selected
}
