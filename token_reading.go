// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// idKind is the kind of a capture of the id reading, which reads each
// token of a name whole, so that ids that the scan leaves literal or reads
// in pieces (9VXXA7HFT3RT5S69, 01GDM, 39f) share a shape. Discovery takes a
// family in it only where its values are ids (idFamilies).
const idKind = 'k'

// tokenBytes appends to dst, for each byte of s, whether it is in a
// token: an ASCII digit or letter, or a byte of a character that Unicode
// calls a letter or a mark. Punctuation, symbols, emoji and digits of
// other scripts stay literal and bound tokens. A character is never
// split.
func tokenBytes(dst []bool, s string) []bool {
	n := len(dst)
	dst = slices.Grow(dst, len(s))[:n+len(s)]
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			dst[n+i] = asciiToken[c]
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		in := r != utf8.RuneError && (unicode.IsLetter(r) || unicode.IsMark(r))
		for k := range size {
			dst[n+i+k] = in
		}
		i += size
	}
	return dst
}

// asciiToken reports whether each ASCII byte is in a token: a digit or a
// letter.
var asciiToken = func() (t [utf8.RuneSelf]bool) {
	for c := range byte(utf8.RuneSelf) {
		t[c] = alnum(c)
	}
	return t
}()

// captureSpan is a capture of a name's scan: its bytes in the name, its
// kind and value, and whether it crosses a byte outside a token.
type captureSpan struct {
	at, end int
	kind    byte
	value   string
	crosses bool
}

// numberKind reports whether a capture of the scan is a plain number,
// which the id reading takes into a token.
func numberKind(kind byte) bool {
	return kind == kindCounter || kind == kindIsolatedDigit || kind == oneDigit
}

// tokenReader reads names in the id reading (read) and projects them on
// rules (project), reusing its buffers from one name to the next. A part
// that either method returns holds those buffers until its next call, so a
// caller that keeps its values clones them. The zero value is ready to use.
type tokenReader struct {
	inToken []bool
	spans   []captureSpan
	shape   []byte
	values  []string
	// readShape is the shape read last made.
	readShape string

	kinds     []byte
	projected []string
	// projectedShape is the shape project last made of kinds.
	projectedShape string

	// dirBuf is reused when matching a folder segment against a rule that
	// has a corroborated numeric route beside literal text (day\x00q).
	dirBuf tokenBuffer
}

// read is the id reading of s, a file name or with dir a folder name,
// whose scan is p: each token becomes one id capture, unless the scan reads
// it whole as captures other than plain numbers and short codes, and a
// capture that spans tokens stays. A hidden name, a descriptor, a key=value
// folder and a name whose tokens all stay keep p.
func (r *tokenReader) read(s string, p part, dir bool) part {
	if !readable(s) {
		return p
	}
	if _, ok := partition(s); ok && dir {
		// A key=value folder names its field by its key, which stays.
		return p
	}
	clear(r.spans)
	clear(r.values)
	r.inToken = tokenBytes(r.inToken[:0], s)
	in := r.inToken
	spans := r.spans[:0]
	at := 0
	for k, c := range captures(p.shape) {
		at += len(c.literal)
		v := p.values[k]
		spans = append(spans, captureSpan{at, at + len(v), c.kind, v, slices.Contains(in[at:at+len(v)], false)})
		at += len(v)
	}
	r.spans = spans
	end := len(s)
	if !dir {
		end -= len(suffix(s))
	}

	b := r.shape[:0]
	values := r.values[:0]
	changed := false
	si := 0
	for i := 0; i < len(s); {
		if i >= end {
			// The extension, which the scan leaves literal.
			b = append(b, s[i:]...)
			break
		}
		if si < len(spans) && spans[si].at == i && spans[si].crosses {
			b = append(b, 0, spans[si].kind)
			values = append(values, spans[si].value)
			i = spans[si].end
			si++
			continue
		}
		if !in[i] {
			b = append(b, s[i])
			i++
			continue
		}
		// The token runs to the next byte outside one, or to a capture
		// that spans tokens.
		j := i
		for j < end && in[j] {
			j++
		}
		for x := si; x < len(spans) && spans[x].at < j; x++ {
			if spans[x].at >= i && spans[x].crosses {
				j = spans[x].at
				break
			}
		}
		first := si
		for si < len(spans) && spans[si].end <= j {
			si++
		}
		inner := spans[first:si]
		// A token that the scan reads whole as captures that are not plain
		// numbers or short codes keeps them.
		kept := len(inner) > 0
		covered := i
		for _, sp := range inner {
			kept = kept && sp.at == covered && sp.kind != kindHyphenCode && sp.kind != upperCode && sp.kind != prefixCode && !numberKind(sp.kind)
			covered = sp.end
		}
		if kept && covered == j {
			for _, sp := range inner {
				b = append(b, 0, sp.kind)
				values = append(values, sp.value)
			}
		} else {
			b = append(b, 0, idKind)
			values = append(values, s[i:j])
			changed = true
		}
		i = j
	}
	r.shape, r.values = b, values
	if !changed {
		return p
	}
	if string(b) != r.readShape {
		r.readShape = string(b)
	}
	return part{shape: r.readShape, values: values}
}

// readable reports whether the id reading reads name s, of a file or a
// folder: not a hidden one (.gitignore, .zattrs), nor a descriptor
// (README, LICENSE).
func readable(s string) bool {
	return !strings.HasPrefix(s, ".") && !isDesc(s)
}

// idMark is the mark of an id capture in a shape.
const idMark = mark + string(rune(idKind))

// hasIDCapture reports whether a rule's shape is in the id reading: it has
// an id capture.
func hasIDCapture(shape string) bool {
	return strings.Contains(shape, idMark)
}

// idCount counts the distinct values of one place of the id reading.
type idCount struct {
	seen map[string]bool
	// n is the distinct values, width the width of the first in
	// characters; withDigit, numbers and mixed are those that have a
	// digit, that are digits alone, and that are neither digits alone nor
	// a word and a counter.
	n, width, withDigit, numbers, mixed int
	// mixedWidths reports values of more than one width, wide a value
	// of more than one character.
	mixedWidths, wide bool
	// first is the first value, and same the places at which every value
	// of its width has its character (shortCode), one bit each, for a
	// width less than shortCodeWidth.
	first string
	same  uint8
}

// shortCodeWidth is the width in characters that a short code is
// narrower than.
const shortCodeWidth = 5

// add counts v where it is a value not yet counted, and reports its
// width in characters and whether it was not yet counted.
func (c *idCount) add(v string) (int, bool) {
	if c.seen[v] {
		return 0, false
	}
	if c.seen == nil {
		c.seen = map[string]bool{}
	}
	c.seen[v] = true
	return c.count(v), true
}

// count counts v, a value not yet counted, and returns its width.
func (c *idCount) count(v string) int {
	// The width of v in characters, which a token holds whole (tokenBytes),
	// whether it has a digit, and whether it has a letter, and one after a
	// digit: then it is neither digits alone nor a word and a counter (fig1).
	w := 0
	withDigit, letters, afterDigit := false, false, false
	for i := range len(v) {
		if utf8.RuneStart(v[i]) {
			w++
		}
		if digit(v[i]) {
			withDigit = true
			continue
		}
		letters = true
		afterDigit = afterDigit || withDigit
	}
	if c.n == 0 {
		c.width, c.first = w, v
		if w < shortCodeWidth {
			c.same = 1<<w - 1
		}
	}
	if w != c.width {
		c.same = 0
	}
	// The characters of v and of the first value, place by place.
	a, b := v, c.first
	for i := 0; c.same>>i != 0; i++ {
		x, n := utf8.DecodeRuneInString(a)
		y, m := utf8.DecodeRuneInString(b)
		if x != y {
			c.same &^= 1 << i
		}
		a, b = a[n:], b[m:]
	}
	c.n++
	c.mixedWidths = c.mixedWidths || w != c.width
	c.wide = c.wide || w > 1
	if withDigit {
		c.withDigit++
	}
	switch {
	case !letters:
		c.numbers++
	case afterDigit && !yearQuarter(v):
		c.mixed++
	}
	return w
}

// yearQuarter reports whether v is a year and a quarter glued together,
// 2023Q1 or 1Q2023: a date, no id.
func yearQuarter(v string) bool {
	if len(v) != 6 {
		return false
	}
	quarter := func(q, n byte) bool { return (q == 'Q' || q == 'q') && n >= '1' && n <= '4' }
	return validYear(v[:4]) && quarter(v[4], v[5]) || validYear(v[2:]) && quarter(v[1], v[0])
}

// shortCode reports whether the values are a short code rather than ids:
// narrower than shortCodeWidth, with a character that every value has at
// one place, as S in S1A to S9B.
func (c *idCount) shortCode() bool {
	return c.width < shortCodeWidth && c.same != 0
}

// shaped reports whether the values may be ids: tokenDistinct of them or
// more, of one width, at least half of them with a digit. The values of
// one width at a family's place are read so (idPlace); a group's must be
// ids.
func (c *idCount) shaped() bool {
	return c.n >= tokenDistinct && !c.mixedWidths && 2*c.withDigit >= c.n
}

// ids reports whether the values are ids: shaped, no short code, and at
// least two and a quarter of them neither digits alone, a word and a
// counter nor a year and a quarter, so that one stray name among numbers
// or words is no id.
func (c *idCount) ids() bool {
	return c.shaped() && !c.shortCode() && c.mixed >= 2 && 4*c.mixed >= c.n
}

// number reports whether the values are digits alone: a number, which
// varies as the scan's numbers do, where numberDistinct values or one of
// more than one digit appear (counter).
func (c *idCount) number() bool {
	return c.n > 0 && c.numbers == c.n
}

// counter reports whether the values are a number that is a field: one
// of them is wider than a digit, or numberDistinct of them appear.
func (c *idCount) counter() bool {
	return c.number() && (c.wide || c.n >= numberDistinct)
}

// project reads t, the id reading of a name or its scan, against shape,
// the shape of a rule: a capture of t that shape spells must be that text.
// It reports false where they disagree, and otherwise returns a part with
// the rule's route.
func (r *tokenReader) project(t part, shape string) (part, bool) {
	clear(r.projected)
	values := r.projected[:0]
	defer func() { r.projected = values }()
	// The result's shape is shape with the kinds of t's captures; kinds
	// is a copy of shape once one of them differs.
	var kinds []byte
	ti, ri, k := 0, 0, 0
	for ti < len(t.shape) {
		if t.shape[ti] != 0 {
			if ri >= len(shape) || shape[ri] != t.shape[ti] {
				return part{}, false
			}
			ti++
			ri++
			continue
		}
		kind, v := t.shape[ti+1], t.values[k]
		k++
		ti += 2
		switch {
		case ri+1 < len(shape) && shape[ri] == 0:
			if kind == idKind && shape[ri+1] == routeKind('n') && digits(v) {
				// A token of digits alone at a number place.
				kind = 'n'
			}
			if routeKind(kind) != shape[ri+1] {
				return part{}, false
			}
			if kind != shape[ri+1] {
				if kinds == nil {
					kinds = append(r.kinds[:0], shape...)
					r.kinds = kinds
				}
				kinds[ri+1] = kind
			}
			values = append(values, v)
			ri += 2
		case (kind == idKind || provisionalKind(kind)) && strings.HasPrefix(shape[ri:], v):
			ri += len(v)
		default:
			return part{}, false
		}
	}
	if ri != len(shape) {
		return part{}, false
	}
	if kinds != nil {
		if string(kinds) != r.projectedShape {
			r.projectedShape = string(kinds)
		}
		shape = r.projectedShape
	}
	return part{shape: shape, values: values}, true
}

// idWidthsFit reports whether each id capture of p, a part projected on a
// rule, has the width in characters that the rule's widths, comma
// separated, give it in order.
func idWidthsFit(p part, widths string) bool {
	for k, c := range captures(p.shape) {
		if c.kind != idKind {
			continue
		}
		var w string
		w, widths, _ = strings.Cut(widths, ",")
		if n, err := strconv.Atoi(w); err != nil || n != utf8.RuneCountInString(p.values[k]) {
			return false
		}
	}
	return true
}

// idWidths is the widths in characters of the values at places ids, in
// order, comma separated: an id rule's widths.
func idWidths(values []string, ids []int) string {
	var b strings.Builder
	for n, i := range ids {
		if n > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Itoa(utf8.RuneCountInString(values[i])))
	}
	return b.String()
}

// segment is a component of a key as rules read it: its text, its scan,
// whether it is a folder name, and its id reading, read once, when the
// first rule learned in that reading asks for it.
type segment struct {
	name    string
	scan    part
	dir     bool
	reading part
	read    bool

	// fit is a folder's part as rule fitRule takes it, or fitOK false
	// where it does not (tokenReader.folderPart).
	fit           part
	fitRule       rule
	fitted, fitOK bool
}

// fit reads seg for rule rl: the id reading projected on rl where rl has id
// captures, the scan projected on it where the scan has a provisional capture,
// and the scan otherwise. Every reading of a segment against a rule, in
// discovery and in a count, is made here. A folder's id reading owns its
// values; a file name's holds the reader's buffers.
func (r *tokenReader) fit(seg *segment, rl rule) (part, bool) {
	shape := rl.Shape
	if hasIDCapture(shape) {
		if !seg.read {
			seg.reading, seg.read = r.read(seg.name, seg.scan, seg.dir), true
			if seg.dir {
				seg.reading.values = slices.Clone(seg.reading.values)
			}
		}
		p, ok := r.project(seg.reading, shape)
		return p, ok && idWidthsFit(p, rl.IDWidths)
	}
	if !hasProvisional(seg.scan.shape) {
		return seg.scan, true
	}
	return r.project(seg.scan, shape)
}

// tokenDistinct is the number of distinct values an id place must take in
// a group before it is read as a field.
const tokenDistinct = 5

// branchKey groups the sample's names at one place of the walk: by the
// rule of their segment, and by the values of the captures pinned in it
// (mask, the captures by index; singles, their values).
type branchKey struct {
	rule    rule
	leaf    bool
	singles string
	mask    uint16
}

// leafEntry is a file name at one place of the walk with the cursor that
// reached it, its scan and the scan's route, and the key that groups it.
type leafEntry struct {
	name   string
	cursor cursor
	scan   part
	route  string
	key    branchKey
}

// idGroup is the names of one family that share a shape once the places
// that do not vary are spelled: their indexes among the leaves, the values
// of their captures, the token of the reading that each capture is, the
// indexes of the id places and of the number places among the captures,
// and the names of each key of the scan among them.
type idGroup struct {
	rule         rule
	members      []int
	values       [][]string
	tokens       []int
	ids, numbers []int
	keys         map[branchKey]int
}

// scanKey is the names of one key of the scan, and whether they would
// make a row by themselves: their scans' values vary, or their names do
// where the key's rule captures the whole name, as a hex shard's does.
type scanKey struct {
	n      int
	first  []string
	name   string
	varies bool
}

// idPlace counts the distinct values of one place of a family: all of them,
// which tell whether the place is a number, and those of each width, which
// tell whether a value of that width may be an id.
type idPlace struct {
	all    idCount
	widths map[int]*idCount
}

// add counts v where it is a value not yet counted.
func (p *idPlace) add(v string) {
	w, added := p.all.add(v)
	if !added {
		return
	}
	if p.widths == nil {
		p.widths = map[int]*idCount{}
	}
	c := p.widths[w]
	if c == nil {
		c = new(idCount)
		p.widths[w] = c
	}
	c.count(v)
}

// shaped reports whether the values of v's width may be ids.
func (p *idPlace) shaped(v string) bool {
	c := p.widths[utf8.RuneCountInString(v)]
	return c != nil && c.shaped()
}

// mayHoldIDs reports whether the place may hold ids: it is no number, and
// the values of some width may be ids.
func (p *idPlace) mayHoldIDs() bool {
	if p.all.number() {
		return false
	}
	for _, c := range p.widths {
		if c.shaped() {
			return true
		}
	}
	return false
}

// idFamilies takes leaves into groups of the id reading and sets their
// keys; with dir the leaves are folder names. A group is taken where every
// id place holds ids among its names, it joins two keys of the scan or
// more, no key that would make a row by itself holds half of it, and
// refused does not refuse its rule. pathFields is the captures of the
// folders above.
func idFamilies(leaves []leafEntry, pathFields int, dir bool, refused func(rule) bool) {
	if !mayHoldIDs(leaves) {
		return
	}
	readings, families := idReadings(leaves, dir)
	if !slices.ContainsFunc(families, func(f *idFamily) bool { return f != nil }) {
		return
	}
	groups := idGroups(leaves, readings, families)
	if len(groups) == 0 {
		return
	}
	scans := map[branchKey]*scanKey{}
	for _, l := range leaves {
		k := scans[l.key]
		if k == nil {
			k = &scanKey{first: l.scan.values, name: l.name}
			scans[l.key] = k
		}
		k.n++
		k.varies = k.varies || !slices.Equal(k.first, l.scan.values) || l.key.rule.Width != 0 && l.name != k.name
	}
	for _, g := range groups {
		g.leaveToScan(leaves, scans)
		if !g.taken(scans, pathFields) || refused(g.rule) {
			continue
		}
		key := branchKey{leaf: !dir, rule: g.rule}
		for _, j := range g.members {
			leaves[j].key = key
		}
	}
}

// mayHoldIDs reports whether discovery may take a group of leaves: they are
// tokenDistinct names or more, two of them readable with a digit before a
// letter, as an id place needs (idCount.ids). It reads the names alone, so
// that most folders are not read in the id reading.
func mayHoldIDs(leaves []leafEntry) bool {
	if len(leaves) < tokenDistinct {
		return false
	}
	n := 0
	for _, l := range leaves {
		if readable(l.name) && digitBeforeLetter(l.name) {
			n++
			if n == 2 {
				return true
			}
		}
	}
	return false
}

// digitBeforeLetter reports whether s holds an ASCII digit followed by an
// ASCII letter or by a byte of a character that is not ASCII, which may
// be a letter (tokenBytes).
func digitBeforeLetter(s string) bool {
	for i := 0; i+1 < len(s); i++ {
		if digit(s[i]) && (letter(s[i+1]) || s[i+1] >= utf8.RuneSelf) {
			return true
		}
	}
	return false
}

// idFamily is the places of the names of one route of the id reading,
// and whether one of them may hold ids (idPlace.mayHoldIDs).
type idFamily struct {
	places []idPlace
	ids    bool
}

// idReadings reads each leaf in the id reading, a folder name with dir,
// and counts the distinct values of the id places of each family. A leaf
// that the reading does not change, or reads into more than twice the
// captures a rule holds, has no reading (a zero part), and a leaf whose
// family has no place that may hold ids has no family.
func idReadings(leaves []leafEntry, dir bool) ([]part, []*idFamily) {
	readings := make([]part, len(leaves))
	of := make([]*idFamily, len(leaves))
	families := map[string]*idFamily{}
	var reader tokenReader
	// The family of the last shape read, which consecutive names share.
	var last string
	var f *idFamily
	for j, l := range leaves {
		t := reader.read(l.name, l.scan, dir)
		if t.shape == l.scan.shape || len(t.values) > 2*templateMaxFields {
			continue
		}
		t.values = slices.Clone(t.values)
		if f == nil || t.shape != last {
			route := routeShape(t.shape)
			last, f = t.shape, families[route]
			if f == nil {
				f = &idFamily{places: make([]idPlace, len(t.values))}
				families[route] = f
			}
		}
		readings[j], of[j] = t, f
		for i, c := range captures(t.shape) {
			if c.kind == idKind {
				f.places[i].add(t.values[i])
			}
		}
	}
	for _, f := range families {
		f.ids = slices.ContainsFunc(f.places, func(p idPlace) bool { return p.mayHoldIDs() })
	}
	for j, f := range of {
		if f != nil && !f.ids {
			of[j] = nil
		}
	}
	return readings, of
}

// idGroups groups the leaves that have a reading by their shape, with each
// place that does not vary in their family spelled. A place of digits alone
// is a field where it is a counter across the family and its group, and is
// spelled otherwise, which splits the group. It returns the groups in the
// order of their first leaf.
func idGroups(leaves []leafEntry, readings []part, families []*idFamily) []*idGroup {
	spelled := make([][]bool, len(readings))
	for {
		groups := groupReadings(leaves, readings, families, spelled)
		split := false
		for _, g := range groups {
			for _, n := range g.numbers {
				var c idCount
				for _, vals := range g.values {
					c.add(vals[n])
				}
				if c.counter() {
					continue
				}
				for _, j := range g.members {
					if spelled[j] == nil {
						spelled[j] = make([]bool, len(readings[j].values))
					}
					spelled[j][g.tokens[n]] = true
				}
				split = true
			}
		}
		if !split {
			return groups
		}
	}
}

// groupReadings groups the leaves that have a reading as idGroups says,
// spelling too the number places that spelled marks for each leaf.
func groupReadings(leaves []leafEntry, readings []part, families []*idFamily, spelled [][]bool) []*idGroup {
	byRule := map[rule]*idGroup{}
	var groups []*idGroup
	// The shape and places of each leaf are made in buffers, and kept
	// only by the first leaf of a group.
	var shape []byte
	var tokens, ids, numbers []int
	for j, t := range readings {
		if families[j] == nil {
			continue
		}
		shape, tokens, ids, numbers = shape[:0], tokens[:0], ids[:0], numbers[:0]
		var values []string
		tail := t.shape
		for i, c := range captures(t.shape) {
			v, kind := t.values[i], c.kind
			shape = append(shape, c.literal...)
			tail = c.rest
			if kind == idKind {
				place := &families[j].places[i]
				switch {
				case place.all.counter() && (spelled[j] == nil || !spelled[j][i]):
					kind = 'n'
					numbers = append(numbers, len(values))
				case place.all.number() || !place.shaped(v):
					shape = append(shape, v...)
					continue
				default:
					ids = append(ids, len(values))
				}
			}
			shape = append(shape, 0, routeKind(kind))
			values = append(values, v)
			tokens = append(tokens, i)
		}
		if len(ids) == 0 {
			continue
		}
		shape = append(shape, tail...)
		// Ids of other widths are other groups, of other rules.
		r := rule{Shape: string(shape), IDWidths: idWidths(values, ids)}
		g := byRule[r]
		if g == nil {
			g = &idGroup{rule: r, tokens: slices.Clone(tokens), ids: slices.Clone(ids), numbers: slices.Clone(numbers), keys: map[branchKey]int{}}
			byRule[r] = g
			groups = append(groups, g)
		}
		g.members = append(g.members, j)
		g.values = append(g.values, values)
		g.keys[leaves[j].key]++
	}
	return groups
}

// leaveToScan leaves out of the group the names of each key of the scan
// that it holds less than half of: they stay the scan's.
func (g *idGroup) leaveToScan(leaves []leafEntry, scans map[branchKey]*scanKey) {
	kept := 0
	for at, j := range g.members {
		k := leaves[j].key
		if 2*g.keys[k] >= scans[k].n {
			g.members[kept], g.values[kept] = j, g.values[at]
			kept++
		}
	}
	g.members, g.values = g.members[:kept], g.values[:kept]
	maps.DeleteFunc(g.keys, func(k branchKey, n int) bool { return 2*n < scans[k].n })
}

// taken reports whether discovery takes the group, once leaveToScan has
// left the scan its names (idFamilies).
func (g *idGroup) taken(scans map[branchKey]*scanKey, pathFields int) bool {
	if len(g.members) == 0 || pathFields+len(g.values[0]) > templateMaxFields || len(g.keys) < 2 {
		return false
	}
	for _, i := range g.ids {
		var c idCount
		for _, vals := range g.values {
			c.add(vals[i])
		}
		if !c.ids() {
			return false
		}
	}
	largest := 0
	for k, n := range g.keys {
		s := scans[k]
		// A category of folder names is a field of names, as a field of
		// ids is, wherever its parent: it never keeps a group apart.
		if s.n >= 2 && k.rule.Category == "" && (s.varies || pathFields > 0) {
			largest = max(largest, n)
		}
	}
	return 2*largest < len(g.members)
}

// Numeric and hex observations share a route. Field evidence retains their
// original scanner classes until the widening lattice is applied. A commit
// in a folder name ('g') keeps a route of its own, so that one commit beside
// a family of numbered folders does not turn their numbers into hex.
func routeKind(c byte) byte {
	switch c {
	case kindIsolatedDigit, oneDigit, kindCounter, kindYear, kindDateCompact, kindHexID:
		return kindNumberRoute
	case prefixCode, upperCode:
		return kindShortCode
	}
	return c
}

// Compare against the published shape without materializing one string per finalist.
func matchesRoute(shape, rule string) bool {
	if len(shape) != len(rule) {
		return false
	}
	for {
		i := strings.IndexByte(shape, 0)
		if i < 0 || i+1 == len(shape) {
			return shape == rule
		}
		if shape[:i+1] != rule[:i+1] || routeKind(shape[i+1]) != rule[i+1] {
			return false
		}
		shape, rule = shape[i+2:], rule[i+2:]
	}
}

func routeShape(s string) string {
	var b []byte
	for i := 0; i < len(s)-1; i++ {
		if s[i] != 0 {
			continue
		}
		i++
		if k := routeKind(s[i]); k != s[i] {
			if b == nil {
				b = []byte(s)
			}
			b[i] = k
		}
	}
	if b != nil {
		return string(b)
	}
	return s
}

// ISO log timestamps sort by instant; spelling breaks ties between offsets.
// Checking fixed delimiter positions rejects single-digit hours that Go's
// time.RFC3339Nano accepts at lengths >= 20 (e.g. "2024-01-01T1:00:00.5Z").
func timestampSpelling(s string) bool {
	return len(s) >= 20 && s[4] == '-' && s[7] == '-' && s[10] == 'T' && s[13] == ':' && s[16] == ':' ||
		(len(s) == 14 || len(s) == 16) && s[8] == 'T' ||
		len(s) == 15 && s[8] == '-'
}

func parsedTimestamp(s string) (time.Time, bool) {
	// Each layout begins with a year, which time.Parse reads as four
	// characters: a digit or a sign, then three digits. A string that does
	// not begin so is refused before parsing, whose error allocates; an id
	// compared as a value (lessValue) seldom does.
	if len(s) < 4 || !digit(s[0]) && s[0] != '+' && s[0] != '-' || !digits(s[1:4]) {
		return time.Time{}, false
	}
	layout := time.RFC3339Nano
	if len(s) == 14 {
		layout = "20060102T1504Z"
	}
	if len(s) == 15 {
		layout = "20060102-150405"
	}
	if len(s) == 16 {
		layout = "20060102T150405Z"
	}
	t, err := time.Parse(layout, s)
	return t, err == nil
}

type valueKind uint8

const (
	valueNumber valueKind = iota
	valueTimestamp
	valueText
)

func spelledTimestamp(s string) (time.Time, bool) {
	if !timestampSpelling(s) {
		return time.Time{}, false
	}
	return parsedTimestamp(s)
}

func classOf(s string) valueKind {
	if digits(s) {
		return valueNumber
	}
	if _, ok := spelledTimestamp(s); ok {
		return valueTimestamp
	}
	return valueText
}

// mixedValues reports whether first and last fall in different value classes,
// so a field spanning them must fall back to byte order across all its values.
func mixedValues(first, last string) bool {
	return classOf(first) != classOf(last)
}

// lessValue defines a strict total order on field values: numbers before
// timestamps, and timestamps before raw text, with byte order breaking ties.
func lessValue(a, b string) bool {
	an, bn := digits(a), digits(b)
	if an != bn {
		return an
	}
	if an {
		av, bv := strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
		if len(av) != len(bv) {
			return len(av) < len(bv)
		}
		if av != bv {
			return av < bv
		}
		return a < b
	}
	ta, ea := spelledTimestamp(a)
	tb, eb := spelledTimestamp(b)
	if ea != eb {
		return ea
	}
	if ea && !ta.Equal(tb) {
		return ta.Before(tb)
	}
	return a < b
}

// PyPI package paths can shard a digest into short hexadecimal folders.
func shortHex(s string) bool {
	if len(s) == 0 || len(s) > 4 {
		return false
	}
	for i := range len(s) {
		if !hex(s[i]) {
			return false
		}
	}
	return true
}

// letterThenDigits reports whether s is one or more ASCII letters followed
// by two or more ASCII digits, such as plate or grid coordinates (A01, B12,
// AB01). Such folder names carry an embedded counter and keep their scan
// unless sibling names prove the folder is a hex shard.
func letterThenDigits(s string) bool {
	i := 0
	for i < len(s) && letter(s[i]) {
		i++
	}
	return i > 0 && len(s)-i >= 2 && digits(s[i:])
}

// scannedShortHex reports whether a shortHex folder name keeps its numeric
// scan (digits or an embedded letter+digits counter) when its width is not
// a hex shard, rather than falling back to a literal folder name.
func scannedShortHex(s string) bool {
	return digits(s) || letterThenDigits(s)
}

// shortHexRoute reports whether a folder route shape can match a shortHex
// name, either all digits ("\x00q") or one to three hex letters followed by
// digits ("A\x00q", "ab\x00q", "abc\x00q"). Such rules carry HexMask so they
// stay disjoint from a sibling hex-shard width rule.
func shortHexRoute(shape string) bool {
	if shape == markNumberRoute {
		return true
	}
	prefix, ok := strings.CutSuffix(shape, markNumberRoute)
	if !ok || len(prefix) == 0 || len(prefix) > 3 {
		return false
	}
	for i := range len(prefix) {
		if !hex(prefix[i]) || digit(prefix[i]) {
			return false
		}
	}
	return true
}

func classify(s string) string {
	// Climate variable names and media titles can mix cases, digits and words.
	if len(s) > 0 && letter(s[0]) && strings.IndexFunc(s, func(r rune) bool {
		return r > 127 || !alnum(byte(r)) && r != ' ' && r != '_' && r != '(' && r != ')'
	}) < 0 {
		return "words"
	}
	// For other names preserve punctuation (for example module versions),
	// ignoring the spelling and case of each intervening word.
	var b strings.Builder
	word := false
	for i := range len(s) {
		c := s[i]
		if alnum(c) {
			if !word {
				b.WriteByte('w')
			}
			word = true
		} else {
			b.WriteByte('/')
			b.WriteByte(c)
			word = false
		}
	}
	return b.String()
}

// isFolderMarker reports whether a key/size pair is a 0-byte object-store
// folder marker ("a/").
func isFolderMarker(k string, n int64) bool {
	return n == 0 && len(k) > 0 && k[len(k)-1] == '/'
}

// eligible reports whether a key can be compared with patterns, and otherwise
// why not: "unnamed" and "literal" keys are no file name that a row can hold,
// and the others pass a limit, which a summary reports in Inference.Reasons.
func eligible(k string, n int64) (string, bool) {
	switch {
	case !utf8.ValidString(k) || k == "" || isFolderMarker(k, n):
		return "unnamed", false
	case len(k) > TemplateKeyBytes:
		return "key_length", false
	case strings.Count(k, "/") >= templateDepthLimit:
		return "depth_limit", false
	case strings.IndexByte(k, 0) >= 0 || strings.HasSuffix(k, "/"):
		return "literal", false
	}
	return "", true
}

func splitPath(k string) []part {
	var p []part
	for {
		s, tail, ok := strings.Cut(k, "/")
		if ok {
			p = append(p, folderSegment(s).scan)
		} else {
			p = append(p, scanSegment(s, false))
		}
		if !ok {
			return p
		}
		k = tail
	}
}
