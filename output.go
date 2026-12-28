// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import (
	"cmp"
	"fmt"
	"io"
	"math/bits"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// lineBudget is the number of lines a report aims at, L in the summary
// note. It is fixed, so that one command prints one report in every
// window and in every test.
const lineBudget = 24

const (
	// allOutsideLimit is the default number of outside examples printed when
	// TableOptions.All is set and TableOptions.ShowOutside is 0.
	allOutsideLimit = 8

	// allDescriptorLimit is the maximum number of descriptor examples printed
	// on the descriptor summary line when TableOptions.All is set.
	allDescriptorLimit = 5
)

// View chooses what a report shows under its header.
type View int

const (
	// ViewAuto shows the layouts where the groups printed sum TARGET up,
	// and the folders otherwise.
	ViewAuto View = iota
	// ViewLayouts shows the layouts whatever they hold.
	ViewLayouts
	// ViewFolders shows the folders whatever the layouts hold.
	ViewFolders
)

// TableOptions selects what a report prints and how wide its lines are.
type TableOptions struct {
	// Fields adds field profiles under each layout printed.
	Fields bool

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

	// All prints every group and fits nothing, and shows the layouts
	// unless View is ViewFolders.
	All bool

	// ShowOutside, when positive, prints up to ShowOutside representative
	// filenames from Summary.Outside.Sample even when All is false, and
	// overrides All's default limit (8) when both are set.
	ShowOutside int

	// View forces the layouts or the folders.
	View View

	// FolderCommand formats the command that summarizes the named
	// immediate folder. It gets the name as it is and its result is printed
	// as it is, so it must quote control characters for the terminal.
	FolderCommand func(string) string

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
}

// WriteTable prints the adaptive report of a summary: the header, then
// the layouts that sum TARGET up or, where none do, the folders under it,
// each line fitted to the width of options. When options.Source is empty
// and observed is non-empty, the header appends "inventory of <observed>";
// pass empty observed to omit it.
func WriteTable(w io.Writer, s Summary, label, observed string, options TableOptions) error {
	p := page{width: options.Width, color: options.Color}
	if options.All {
		p.width = 0
	}
	if options.Truncated {
		p.bound, p.cell = "at least ", "≥"
		if options.SymbolBounds {
			p.bound = p.cell
		}
	}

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

	selected, rest := budgetGroups(groups, s.Total)
	summarized := !s.Abstain && sumsUp(selected, s.Total, s.Others, s.Outside.FolderMarkers)
	layouts := summarized
	switch {
	case options.View == ViewFolders:
		layouts = false
	case options.View == ViewLayouts || options.All:
		layouts = true
	}

	if options.All {
		if slices.Contains(s.Inference.Reasons, "ambiguous_title") {
			p.put("  Some families share a title. At most one is shown per title.")
		}
		if s.SharedIdentities {
			p.put("  Some hard-linked names put the same file in multiple measures. Coverage counts each file once.")
		}
	}

	switch {
	case s.Total.Count == 0:
		if options.All {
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
		if options.All {
			selected, rest = groups, nil
		}
		p.layouts(s, groups, selected, rest, options)
	default:
		p.folders(s, groups, selected, rest, options, summarized)
	}

	_, err := io.WriteString(w, strings.Join(p.lines, "\n")+"\n")
	return err
}

func singleRowGroup(row Row) group {
	title := row.Display()
	if row.Measure.Count == 1 && len(row.Examples) == 1 {
		title = row.Examples[0]
	}
	return group{
		rows:    []Row{row},
		measure: row.Measure,
		title:   terminalPath(title),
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
		g.title = terminalPath(title)
		for _, label := range labels {
			g.suffixes = append(g.suffixes, terminal(label))
		}
		groups = append(groups, g)
	}
	return groups
}

// budgetGroups keeps, in the answer's order, each group of at least 1% of
// the files or of the bytes of total, and returns the others apart. The
// answer has at most 15 groups, within the 16 the line budget leaves.
func budgetGroups(groups []group, total Measure) (selected, rest []group) {
	for _, g := range groups {
		big := atLeast(g.measure.Count, total.Count, 100) || knownBytes(total) && atLeast(g.measure.Size, total.Size, 100)
		if big {
			selected = append(selected, g)
		} else {
			rest = append(rest, g)
		}
	}
	return selected, rest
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

// patternTable prints the head of the pattern table and one line for each
// group, with its members, its fields and, for the first, an example. It
// returns the level the templates were printed at (display).
func (p *page) patternTable(s Summary, selected []group, options TableOptions) int {
	room := p.width - 24
	level := 0
	if p.width > 0 && slices.ContainsFunc(selected, func(g group) bool { return cells(g.display(0)) > room }) {
		level = 1
	}
	p.putDim(fmt.Sprintf("  %9s  %10s  %s", "FILES", sizeHead(s), "PATTERN"))
	for i, g := range selected {
		title := g.display(level)
		if p.width > 0 {
			title = fit(title, room)
		}
		prefix := fmt.Sprintf("  %9s  %10s  ", p.cell+count(g.measure.Count), p.size(g.measure, p.cell))
		plain := prefix + title
		if p.width > 0 {
			plain = fit(plain, p.width)
		}
		if strings.HasPrefix(plain, prefix) {
			p.putRaw(prefix + p.pattern(plain[len(prefix):]))
		} else {
			p.putRaw(plain)
		}
		p.members(g)
		if options.Fields {
			p.fields(g, options.All)
		}
		if i == 0 && len(g.rows[0].Examples) > 0 {
			p.putDim(fmt.Sprintf("  %9s  %10s  e.g. %s", "", "", terminalPath(g.rows[0].Examples[0])))
		}
	}

	return level
}

// layouts prints the groups selected, one line each, and the lines after
// them.
func (p *page) layouts(s Summary, groups, selected, rest []group, options TableOptions) {
	p.coverage(s, len(groups), options.All, options.Replayed)
	if s.Abstain {
		p.put(abstentionLine)
	}
	if options.All || s.Abstain && len(selected) > 0 {
		p.wrapProse("  ", rangeLegend)
		if legend := s.EqualityLegend(); legend != "" {
			p.wrapProse("  ", legend)
		}
	}

	level := p.patternTable(s, selected, options)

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
		p.wrapDim(fmt.Sprintf("  + %d smaller %s", len(rest), noun(len(rest), "pattern")), append(parts, "--all shows them"))
	}

	outside := "the pattern"
	if len(groups) != 1 {
		outside = fmt.Sprintf("all %d patterns", len(groups))
	}
	head := fmt.Sprintf("  Outside %s: %s", outside, p.bound+files(s.Outside.Measure.Count))
	parts := []string{p.size(s.Outside.Measure, p.bound)}
	if s.Outside.Unnamed > 0 {
		parts = append(parts, fmt.Sprintf("%s%s empty, invalid or folder-marker %s", p.bound, count(s.Outside.Unnamed), noun(int(min(s.Outside.Unnamed, 2)), "name")))
	}
	if more != "" && options.All {
		parts = append(parts, more)
	}
	outsideLimit := options.ShowOutside
	if options.All && outsideLimit <= 0 {
		outsideLimit = allOutsideLimit
	}
	branches := slices.DeleteFunc(slices.Clone(s.UncoveredBranches), func(b BranchHint) bool { return b.Total.Count == 1 })
	line := head + " · " + strings.Join(parts, " · ")
	switch {
	case options.All:
		p.putDim(line)
		p.outsideNames(s.Outside.Sample, outsideLimit)
		p.branches(s, branches, options.FolderCommand)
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

	next := ""
	if len(branches) > 0 && options.FolderCommand != nil {
		next = options.FolderCommand(branches[0].Name)
	}

	if line := s.dominantFile(options.Incomplete || options.Truncated); line != "" {
		p.put("  " + line)
	}
	if options.All {
		p.descriptors(s)
		if s.Abstain {
			if i := s.StandaloneFamily(); i >= 0 {
				family := s.Top[i]
				p.put(fmt.Sprintf("  Largest repeated family (%s of scope): %s", byteShare(family.Measure, s.Total), terminalPath(family.Display())))
			}
			p.folderTable(s, options)
			p.largestFiles(s.Largest)
		}
	}
	p.shortened(level)
	p.next(next)
}

// shortened explains the marks of templates printed at a level above 0.
func (p *page) shortened(level int) {
	if level > 0 {
		p.wrapDim("  {#} a number", []string{"{*} a name", "--fields shows ranges and counts"})
	}
}

// members prints, under a suffix group, the files and the size of each of
// its rows by its ending, joined by " | ", on a second line where the
// width leaves no room for the next.
func (p *page) members(g group) {
	if len(g.suffixes) == 0 {
		return
	}

	const indent = "                "
	line := ""
	for i, row := range g.rows {
		part := fmt.Sprintf("%s %s · %s", g.suffixes[i], p.cell+files(row.Measure.Count), p.size(row.Measure, p.cell))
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
		add := fmt.Sprintf(", %s/ (%s)", terminalPath(b.Name), p.cell+sizeText(b.UnexplainedBytes))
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

// branches prints, with --all, one line for each folder that holds much
// of what is outside, with its files, its size and how much of it the
// layouts leave out. Those of an abstained answer are measured against
// its largest layout, or against none.
func (p *page) branches(s Summary, branches []BranchHint, command func(string) string) {
	standalone := s.StandaloneFamily()
	for i, b := range branches {
		line := fmt.Sprintf("  %s/ · %s · %s", terminalPath(b.Name), p.bound+files(b.Total.Count), p.size(b.Total, p.bound))
		switch {
		case !s.Abstain:
			line += fmt.Sprintf(" · %s outside the patterns · %s of its bytes in them", p.bound+sizeText(b.UnexplainedBytes), share(b.Covered.Size, b.Total.Size))
		case standalone >= 0:
			line += fmt.Sprintf(" · %s outside the largest pattern · %s of its bytes in it", p.bound+sizeText(b.UnexplainedBytes), share(b.Covered.Size, b.Total.Size))
		default:
			line += fmt.Sprintf(" · %s unexplained · %s covered", p.bound+sizeText(b.UnexplainedBytes), share(b.Covered.Size, b.Total.Size))
		}
		// The first branch's command is printed with Next.
		if i > 0 && command != nil {
			if step := command(b.Name); step != "" {
				line += " · " + step
			}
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

	line := "  Outside, e.g. " + largestFile(names[0])
	for _, x := range names[1:] {
		item := largestFile(x)
		if p.width > 0 && cells(line)+cells(", "+item) > p.width {
			p.put(line)
			line = "    " + item
			continue
		}
		line += ", " + item
	}
	p.put(line)
}

// descriptors prints, with --all, the files such as README and LICENSE,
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
		examples = append(examples, terminalPath(d.Nearest))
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
	line := "  Largest files: " + largestFile(largest[0])
	if len(largest) > 1 {
		second := ", " + largestFile(largest[1])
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
	if options.All {
		shown = groups
	} else {
		for _, g := range groups {
			fShare, bShare, rowHasBytes := estimateGroupShares(g)
			if fShare >= 0.01 || (rowHasBytes && bShare >= 0.01) {
				shown = append(shown, g)
			} else {
				folded = append(folded, g)
			}
		}
		if len(shown) == 0 {
			n := min(10, len(groups))
			shown, folded = groups[:n], groups[n:]
		}
	}

	if hasBytes {
		p.putDim(fmt.Sprintf("  %6s  %6s  %s", "FILES%", "BYTES%", "PATTERN"))
	} else {
		p.putDim("      SHARE  PATTERN")
	}
	for gi, g := range shown {
		groupShare, groupByteShare, rowHasBytes := estimateGroupShares(g)
		title := g.title
		if len(g.rows) > 1 && len(g.suffixes) > 0 {
			title = "per suffix: " + title
		}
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
		rowLine := prefix + terminal(title)
		if p.width > 0 && cells(rowLine) > p.width {
			rowLine = truncateLine(rowLine, p.width)
		}
		if p.width > 0 {
			rowLine = fit(rowLine, p.width)
		}
		if strings.HasPrefix(rowLine, prefix) {
			p.putRaw(prefix + p.pattern(rowLine[len(prefix):]))
		} else {
			p.putRaw(rowLine)
		}
		if gi == 0 && len(g.rows) > 0 && len(g.rows[0].Examples) > 0 {
			indent := 13
			if hasBytes {
				indent = 18
			}
			ex := fmt.Sprintf("%*se.g. %s", indent, "", terminalPath(g.rows[0].Examples[0]))
			if p.width > 0 && cells(ex) > p.width {
				ex = truncateLine(ex, p.width)
			}
			p.putDim(ex)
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
		foldedParts = append(foldedParts, "--all shows them")
		p.wrap(foldedHead, foldedParts)
	}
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

func truncateLine(line string, width int) string {
	if width <= 1 || cells(line) <= width {
		return line
	}
	var b strings.Builder
	used := 0
	for _, r := range line {
		w := cells(string(r))
		if used+w >= width {
			break
		}
		b.WriteRune(r)
		used += w
	}
	b.WriteRune('…')
	return b.String()
}

// fallbackPatterns prints the largest layouts found above the folders, and
// one line for the others. The largest are those of the most bytes where
// TARGET's bytes are known, of the most files otherwise and between equal
// sizes, and among equals those the answer has first.
func (p *page) fallbackPatterns(s Summary, selected, rest []group, options TableOptions) {
	ranked := slices.Concat(selected, rest)
	bytes := knownBytes(s.Total)
	slices.SortStableFunc(ranked, func(a, b group) int {
		if bytes && a.measure.Size != b.measure.Size {
			return cmp.Compare(b.measure.Size, a.measure.Size)
		}
		return cmp.Compare(b.measure.Count, a.measure.Count)
	})
	selected, rest = ranked, nil
	if len(ranked) > fallbackGroups {
		selected, rest = ranked[:fallbackGroups], ranked[fallbackGroups:]
	}
	level := 0
	if len(selected) > 0 {
		level = p.patternTable(s, selected, options)
	}
	if len(rest) > 0 {
		m := sum(rest)
		p.wrapDim(fmt.Sprintf("  + %d smaller %s", len(rest), noun(len(rest), "pattern")), []string{p.bound + files(m.Count), p.size(m, p.bound), "--all shows them"})
	}
	p.shortened(level)
}

// folders prints the folders under TARGET by size, where the layouts do not
// sum it up or when ViewFolders was explicitly requested. In the first case
// the largest layouts found come before them.
func (p *page) folders(s Summary, groups, selected, rest []group, options TableOptions, summarized bool) {
	if s.Matched.Count == 0 {
		p.put("  No pattern repeats here.")
	} else {
		verb := "hold"
		if len(groups) == 1 {
			verb = "holds"
		}
		verdict := ""
		if !summarized {
			verdict = ", too few to sum it up"
		}
		held := fmt.Sprintf("%s %s %s of the files", plural(len(groups), "pattern"), verb, share(s.Matched.Count, s.Total.Count))
		if s.Total.Unsized > s.Matched.Unsized {
			p.wrapProse("  ", fmt.Sprintf("%s (%s of known bytes; %s)%s", held, p.size(s.Matched, ""), plural(int(s.Total.Unsized), "unsized file"), verdict))
		} else {
			p.wrapProse("  ", fmt.Sprintf("%s · %s of the bytes%s", held, byteShare(s.Matched, s.Total), verdict))
		}
		if options.View != ViewFolders {
			p.fallbackPatterns(s, selected, rest, options)
		}
	}

	shown := p.folderTable(s, options)
	p.largestFiles(s.Largest)
	if options.ShowOutside > 0 {
		p.outsideNames(s.Outside.Sample, options.ShowOutside)
	}

	pick := slices.IndexFunc(shown, func(f folder) bool { return f.layout })
	if pick < 0 && len(shown) > 0 && shown[0].measure.Count > 1 {
		pick = 0
	}
	if pick >= 0 && s.Total.Count > 1 && options.FolderCommand != nil {
		p.next(options.FolderCommand(shown[pick].name))
	}
}

// folderTable prints the folders under TARGET that hold at least 1% of
// its files or bytes, every folder with --all, and then the line of the
// others, and returns the folders printed.
func (p *page) folderTable(s Summary, options TableOptions) []folder {
	all := s.folderList(options.All)
	var shown, rest []folder
	for _, f := range all {
		big := atLeast(f.measure.Count, s.Total.Count, 100) || knownBytes(s.Total) && atLeast(f.measure.Size, s.Total.Size, 100)
		if options.All || (s.FoldersCapped || big) && len(shown) < lineBudget-8 {
			shown = append(shown, f)
		} else {
			rest = append(rest, f)
		}
	}

	if len(shown) > 0 {
		heading := "FOLDER"
		switch {
		case s.FoldersCapped && options.All:
			heading = fmt.Sprintf("FOLDER (%d of more than %d)", len(shown), folderCap)
		case s.FoldersCapped:
			heading = "FOLDER (each holds 5% of the bytes or more)"
		}
		p.putDim(fmt.Sprintf("  %9s  %10s  %s", "FILES", sizeHead(s), heading))
	}
	for _, f := range shown {
		mark := ""
		if f.layout {
			mark = "  " + p.cyan("· has a pattern")
		}
		plain := fmt.Sprintf("  %9s  %10s  %s/", p.cell+count(f.measure.Count), p.size(f.measure, p.cell), terminalPath(f.name))
		if f.layout {
			plain += "  · has a pattern"
		}
		if p.width > 0 && cells(plain) > p.width {
			p.put(plain)
		} else {
			p.putRaw(fmt.Sprintf("  %9s  %10s  %s/%s", p.cell+count(f.measure.Count), p.size(f.measure, p.cell), terminalPath(f.name), mark))
		}
	}

	overlap := slices.Contains(s.Inference.Reasons, folderOverlap)
	if overlap && len(shown) > 0 {
		p.put("  Some counts may overlap. The total counts each entry once.")
	}
	if s.FoldersCapped {
		p.cappedRest(s, shown, overlap || options.Incomplete || options.Truncated)
		line := fmt.Sprintf("  More than %d folders here.", folderCap)
		if options.FolderSizes != "" {
			line += " To list them by size: " + options.FolderSizes
		}
		p.put(line)
	} else {
		p.folderRest(s, all, rest, options.Incomplete || options.Truncated)
	}
	return shown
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
		verb := "are"
		if total.Count == 1 {
			verb = "is"
		}
		p.put(fmt.Sprintf("  All %s %s directly in this folder, in no folder under it.", files(total.Count), verb))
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

func largestFile(f Example) string {
	name := terminalPath(f.Key)
	if name == "" {
		name = "[path omitted]"
	}
	return name + " (" + sizeText(f.Size) + ")"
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
		brace, kind, detail string
		values              []string
	}
	var lines []line
	braceWidth, kindWidth := 0, 0
	for _, f := range row.Fields {
		brace := terminal(fieldDisplay(f))
		if f.SameAsField > 0 || !strings.HasPrefix(brace, "{") {
			continue
		}
		l := line{brace: brace, kind: fieldKind(f.Type)}
		l.detail, l.values = fieldDetail(f, row.Measure.Count)
		lines = append(lines, l)
		braceWidth = max(braceWidth, cells(l.brace))
		kindWidth = max(kindWidth, cells(l.kind))
	}

	if ending != "" && len(lines) > 0 {
		p.put(fmt.Sprintf("%16sin the %s files:", "", ending))
	}
	for _, l := range lines {
		head := fmt.Sprintf("%16s%s  %s  %s", "", padCells(l.brace, braceWidth), padCells(l.kind, kindWidth), l.detail)
		values := l.values
		text := head + commonest(values)
		for p.width > 0 && len(values) > 0 && cells(text) > p.width {
			values = values[:len(values)-1]
			text = head + commonest(values)
		}
		p.put(text)
	}
}

func (p *page) fullField(f Evidence) {
	distinct, status, top := "unknown", "unknown", "unavailable"
	if st := f.Statistics; st != nil {
		distinct = count(int64(st.Distinct))
		if st.MoreThan > 0 {
			distinct = fmt.Sprintf("more than %d", st.MoreThan)
		}
		if st.Range != "" {
			status = st.Range
		}
		var values []string
		for _, v := range st.Top {
			values = append(values, fmt.Sprintf("%s (%s)", terminal(v.Value), files(v.Paths)))
		}
		if len(values) > 0 {
			top = strings.Join(values, ", ")
		}
	}
	span := "unavailable"
	if f.Complete {
		span = terminal(f.Min) + ".." + terminal(f.Max)
	}
	p.put(fmt.Sprintf("                Field %d · %s · %s distinct · range %s (%s) · top values %s", f.Position+1, terminal(f.Type), distinct, span, status, top))
}

func commonest(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return " · commonest " + strings.Join(values, ", ")
}

// fieldKind is a field's type as the --fields lines name it.
func fieldKind(kind string) string {
	switch kind {
	case "COUNTER":
		return "number"
	case "VAR", "CATEGORICAL":
		return "name"
	}
	return strings.ReplaceAll(strings.ToLower(kind), "_", " ")
}

// fieldDetail is how many values a field has, the range they span, and
// the commonest values. Equal frequencies are summarized when the top
// values all have the same count and it accounts for every file in the row.
// Division checks the total without overflowing.
func fieldDetail(f Evidence, rowFiles int64) (string, []string) {
	st := f.Statistics
	if st == nil {
		return "no details", nil
	}

	detail := plural(st.Distinct, "value")
	if st.MoreThan > 0 {
		detail = fmt.Sprintf("more than %d values", st.MoreThan)
	}
	if f.Complete {
		detail += ", " + terminal(f.Min) + ".." + terminal(f.Max)
		// The decimal gap across a month boundary includes impossible dates.
		if f.Type != "DATE_COMPACT" && !st.Timestamp {
			detail += missingWords(st)
		}
	}

	distinct := int64(st.Distinct)
	even := len(st.Top) > 0 && st.MoreThan == 0 && distinct > 0 && rowFiles%distinct == 0 && rowFiles/distinct == st.Top[0].Paths
	for _, v := range st.Top {
		even = even && v.Paths == st.Top[0].Paths
	}
	if even {
		detail += " · " + files(st.Top[0].Paths) + " each"
		return detail, nil
	}
	var values []string
	for _, v := range st.Top {
		values = append(values, terminal(v.Value)+" ("+files(v.Paths)+")")
	}
	return detail, values
}

// missingWords is what a field line says of the whole numbers of its range
// that no name has, by the range's status: none, how many where that is
// known, some, or that the range was not checked for them.
func missingWords(st *FieldStatistics) string {
	switch st.Range {
	case "complete":
		return ", none missing"
	case "incomplete":
		if st.Missing != nil && *st.Missing > 0 {
			return ", " + count(*st.Missing) + " missing"
		}
		return ", some missing"
	case "unchecked":
		return ", not checked for gaps"
	}
	return ""
}

// display is the group's template as a line shows it: at level 0 with
// every brace whole, at level 1 with each long brace marked {#} or {*}.
// The endings of a suffix group are never shortened, and its template is
// labeled per suffix, since each of its rows has the counts it shows.
func (g group) display(level int) string {
	title := compact(g.title, level)
	if len(g.suffixes) > 0 {
		title = "per suffix: " + strings.TrimSuffix(title, "{suffix}") + "{" + strings.Join(g.suffixes, ",") + "}"
	}
	return title
}

// dominantFile names the largest file when it holds more than half of the
// bytes. A truncated listing bounds the total from below, so no share of
// it is proven.
func (s Summary) dominantFile(truncated bool) string {
	if truncated || !knownBytes(s.Total) || s.Total.Partial() || len(s.Largest) == 0 {
		return ""
	}
	largest := s.Largest[0]
	if largest.Size <= 0 || largest.Size <= s.Total.Size-largest.Size {
		return ""
	}
	return fmt.Sprintf("One file is %s of the bytes: %s", share(largest.Size, s.Total.Size), largestFile(largest))
}

// next prints the one command the report suggests, if any. It is never
// cut, so that it can be pasted as it is printed: one wider than the
// terminal is left out.
func (p *page) next(command string) {
	line := "  Next: " + command
	if command == "" || p.width > 0 && cells(line) > p.width {
		return
	}
	if p.color {
		p.lines = append(p.lines, p.dim("  Next:")+" "+command)
		return
	}
	p.lines = append(p.lines, line)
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
	if p.width > 0 {
		line = fit(line, p.width)
	}
	p.lines = append(p.lines, p.dim(line))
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
	words := strings.Fields(text)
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
	if p.width > 0 {
		line = fit(line, p.width)
	}
	p.lines = append(p.lines, line)
}

// sizeHead is the head of the size column: ON DISK on an on-disk scan, whose
// sizes are allocated space on disk, and SIZE on a plain listing.
func sizeHead(s Summary) string {
	if s.OnDisk {
		return "ON DISK"
	}
	return "SIZE"
}

// size is a measure's size after prefix, or unknown.
func (p *page) size(m Measure, prefix string) string {
	if m.Sizeless() {
		return "unknown"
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
