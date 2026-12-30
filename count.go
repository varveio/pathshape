// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/maphash"
	"math"
	"math/big"
	"math/bits"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// countedFolders bounds the immediate folders a count on lanes keeps the
// files of each row under (laneState.matchedCap): the 4,096 first by
// name, about 1 MB a lane at most with 50 rows, whatever the folders of
// the scope. The 32 folders a summary names and the branches it hints at
// are among them unless the scope has more; then the summary says its
// folders are capped and hints at no branch it did not keep.
const countedFolders = 4096

// ScopeFigures are what a count on lanes takes from the figures of the
// same read rather than counting them again: the scope's files, those
// directly in it, any non-file space (Others), its immediate folders
// (Children), and whether hard-linked entries overlap across folders.
type ScopeFigures struct {
	Total, Direct  Measure
	Others         Measure
	Children       []ScopeFolder
	FoldersOverlap bool
}

// Count is the exact count of a path listing against Rules on any
// number of lanes (Rules.Count): each lane counts the files it is given,
// and Summary merges them into what Recount gives when one lane reads
// them all in key order, given the scope's figures. The rows are shared
// by the lanes and read only. Its memory is bounded by the rows and
// countedFolders, not by the files or folders of the scope.
type Count struct {
	rules            *Rules
	models, baseline []*model
	files            int64

	mu     sync.Mutex
	lanes  []*CountLane
	merged *CountLane
	done   bool
}

// CountLane counts one lane's files of a Count. It is not safe for
// concurrent use; each goroutine takes a lane of its own.
type CountLane struct {
	state *laneState
	count *Count
}

// UnknownCount may be passed to Rules.Count or Rules.Recount when the total
// number of files in a stream is not known ahead of time. Numeric range
// evidence remains bounded by rangeChunks rather than an upfront file bound.
const UnknownCount int64 = -1

// unboundedScopeNames is the scopeNames bound of a stream whose files are not
// counted ahead of time. It disables the upfront file-count span cutoff
// (spanLimit) while preserving rangeChunks as the memory ceiling.
const unboundedScopeNames uint64 = math.MaxUint64

func scopeBound(files int64) uint64 {
	if files == UnknownCount {
		return unboundedScopeNames
	}
	return uint64(max(files, 0))
}

// Count returns an empty count against the rules of a listing of at most
// files files under the scope, such as the files of the whole listing: the
// bound lets a numeric field give up the evidence of a continuous range as
// soon as two of its values are further apart than any range of that many
// files can be. A count with files >= 0 that reads more files fails, and
// values below UnknownCount fail. Passing UnknownCount removes the upfront
// file bound while keeping rangeChunks as the memory ceiling; the answer is the
// same.
func (r *Rules) Count(files int64) *Count {
	models, baseline := r.fresh()
	return &Count{rules: r, models: models, baseline: baseline, files: files}
}

// Recount counts a listing against the rules in one pass and returns its
// summary. The scan must yield keys in the rules' scope and may be called
// once or twice: when the rules have repeated folders, a second pass counts
// the rows of file names alone if a folder rule and a row of file names both
// match a file. The listing is assumed to have at most files files under the
// scope, as for Count; pass UnknownCount where no bound is known. Passing
// files < UnknownCount or exceeding a nonnegative bound fails. Rules learned here or loaded count alike.
func (r *Rules) Recount(ctx context.Context, scan Scan, files int64) (Summary, error) {
	if scan == nil {
		return Summary{}, errors.New("missing inventory scan")
	}
	if files < UnknownCount {
		return Summary{}, fmt.Errorf("invalid file bound %d", files)
	}
	var seen int64
	return r.recount(ctx, func(recount bool, emit func(string, int64, int64) error) (ScopeFigures, error) {
		var tally ScopeTally
		err := scan(func(key string, size int64) error {
			key, ok := strings.CutPrefix(key, r.prefix)
			if !ok {
				return fmt.Errorf("key %q is outside the scope %q", key, r.prefix)
			}
			seen++
			if files >= 0 && seen > files {
				return fmt.Errorf("a recount of at most %d files read %d", files, seen)
			}
			if recount {
				if err := tally.Add(key, size); err != nil {
					return err
				}
			}
			return emit(key, size, 0)
		})
		if err != nil || !recount {
			return ScopeFigures{}, err
		}
		return tally.Figures(), nil
	}, false, nil, scopeBound(files))
}

// Lane returns a lane of its own for one goroutine.
func (c *Count) Lane() *CountLane {
	l := c.newLane()
	c.mu.Lock()
	c.lanes = append(c.lanes, l)
	c.mu.Unlock()
	return l
}

func (c *Count) newLane() *CountLane {
	open := func(rows int) *laneState {
		state := c.rules.lane(rows, scopeBound(c.files))
		state.folders.limit = countedFolders
		return state
	}
	state := open(len(c.models))
	if c.baseline != nil {
		state.baseline, state.baselineModels = open(len(c.baseline)), c.baseline
	}
	return &CountLane{state: state, count: c}
}

// Add counts one file: its whole key, in the rules' scope, and its size or
// UnknownLength. The key may be borrowed: what the lane keeps of it is
// copied.
func (l *CountLane) Add(key string, size int64) error {
	rel, ok := strings.CutPrefix(key, l.count.rules.prefix)
	if !ok {
		return fmt.Errorf("key %q is outside the scope %q", key, l.count.rules.prefix)
	}
	m, err := fileMeasure(size, 0)
	if err != nil {
		return err
	}
	if err := l.state.record(context.Background(), rel, m, l.count.models); err != nil {
		return err
	}
	l.state.recorded++
	return nil
}

// Fold adds a lane that adds no more to the count's merged lanes, so that
// a reader keeps no more lanes open than it reads on at once; the lane is
// not used after. Lanes fold in any order.
func (c *Count) Fold(l *CountLane) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := slices.Index(c.lanes, l)
	if c.done || i < 0 {
		return errors.New("a lane of another count, or folded already")
	}
	c.lanes = slices.Delete(c.lanes, i, i+1)
	c.fold(l)
	return nil
}

// fold adds l to the merged lanes.
func (c *Count) fold(l *CountLane) {
	l.state.directory.flush(c.models, l.state.models)
	if l.state.baseline != nil {
		l.state.baseline.directory.flush(c.baseline, l.state.baseline.models)
	}
	if c.merged == nil {
		c.merged = l
		return
	}
	c.merged.state.merge(l.state)
}

// Summary merges the lanes and gives the scope's summary, as Recount gives
// it, with the scope's figures as the same read counted them. It is called
// once, when no lane adds any more.
func (c *Count) Summary(ctx context.Context, scope ScopeFigures) (Summary, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.done {
		return Summary{}, errors.New("a count is summarized once")
	}
	c.done = true
	if err := ctx.Err(); err != nil {
		return Summary{}, err
	}
	for _, l := range c.lanes {
		c.fold(l)
	}
	c.lanes = nil
	if c.merged == nil {
		c.merged = c.newLane()
	}
	state := c.merged.state
	if c.files < UnknownCount {
		return Summary{}, fmt.Errorf("invalid file bound %d", c.files)
	}
	if c.files >= 0 && state.recorded > c.files {
		return Summary{}, fmt.Errorf("a count of at most %d files read %d", c.files, state.recorded)
	}
	if state.recorded > 0 && scope.Total.Count == 0 {
		return Summary{}, fmt.Errorf("count recorded %d entries, but scope figures report 0 total files (pass ScopeTally.Figures())", state.recorded)
	}

	if scope.FoldersOverlap {
		state.reasons[folderOverlap] = true
		if state.baseline != nil {
			state.baseline.reasons[folderOverlap] = true
		}
	}
	frame := c.rules.frame(false)
	frame.EntriesRead = state.recorded
	frame.Total, frame.Direct, frame.Others = scope.Total, scope.Direct, scope.Others
	return c.rules.answer(frame, scope.Children, state, c.models, c.baseline)
}

// merge adds the count of another lane of the same read, whose directory
// was flushed, to l's.
func (l *laneState) merge(o *laneState) {
	l.folders.merge(&o.folders)
	l.deep.merge(&o.deep)
	l.deepAll.merge(&o.deepAll)
	l.loose.merge(&o.loose)
	for why := range o.reasons {
		l.reasons[why] = true
	}
	addM(&l.descriptor, o.descriptor)
	l.recorded += o.recorded
	l.unnamed += o.unnamed
	l.folderMarkers += o.folderMarkers
	l.skipped += o.skipped
	for _, x := range o.descs {
		l.descs.add(*x, descriptorCap)
	}
	for _, x := range o.largest {
		l.largest = topLargest(l.largest, x, 4)
	}
	for i := range l.models {
		l.models[i].merge(&o.models[i])
	}
	if l.baseline != nil {
		l.baseline.merge(o.baseline)
	}
	l.overlap = l.overlap || o.overlap
}

type directoryRow struct {
	leafShape string
	// leaf is the rule of the file name, whose shape is leafShape.
	leaf rule
	// ids reports a row learned in the id reading (hasIDCapture).
	ids bool
	// prefix and suffix are the literal text before the first capture of
	// leafShape and after its last, which a name must have to match.
	prefix, suffix string
	index, fields  int
	// free is how many captures the rule leaves free.
	free    int
	parts   []part
	matches int64
	// claim is the index of the row's path in the claims.
	claim int
}

type dirCache struct {
	scopeNames       uint64
	leaf             leafRun
	reader           tokenReader
	lastShape, route string
	// provisional is the provisional captures of lastShape.
	provisional int
	prefix      string
	ready       bool
	fields      int
	rows        []directoryRow
	// segs are the folders of prefix, read once for every rule, and
	// arena holds the parts of the rows that read them.
	segs  []segment
	arena []part

	// claims holds the rules' paths in claimOrder, so that a file two
	// rules match is counted by the first. folders gives each claim's
	// reading of the folders of a directory, which claims of the same
	// folder rules and fixed values share (dirCache.order), and reads
	// holds those of the directory prepared.
	claims  []claim
	folders []int
	reads   []folderRead
	// claimRows holds each claim's directory row as order makes it,
	// before a directory gives it its folders' parts.
	claimRows []directoryRow
}

// folderRead is how the claims of one reading of folders read those of a
// directory: the parts and their values, or ok false where they do not
// match.
type folderRead struct {
	done, ok bool
	parts    []part
	fields   int
}

// order sets the claims of models in claimOrder and the reading of folders
// that each shares with the claims of the same folder rules and the same
// fixed values of their captures.
func (d *dirCache) order(models []*model) {
	predicates := make([]*Predicate, len(models))
	for i, m := range models {
		predicates[i] = m.row.Rule
	}
	d.claims = claimOrder(predicates)
	d.folders = make([]int, len(d.claims))
	reads := map[string]int{}
	for ci, c := range d.claims {
		last := max(len(c.path)-1, 0)
		n := 0
		for _, r := range c.path[:last] {
			n += strings.Count(r.Shape, mark)
		}
		key, _ := json.Marshal(struct {
			Path  []rule
			Fixed []string
		}{c.path[:last], c.fixed[:min(n, len(c.fixed))]})
		i, ok := reads[string(key)]
		if !ok {
			i = len(reads)
			reads[string(key)] = i
		}
		d.folders[ci] = i
	}
	d.reads = make([]folderRead, len(reads))
	d.claimRows = make([]directoryRow, len(d.claims))
	for ci, c := range d.claims {
		if len(c.path) == 0 {
			continue
		}
		leaf := c.path[len(c.path)-1]
		d.claimRows[ci] = directoryRow{index: c.index, claim: ci, free: c.free, leaf: leaf, leafShape: leaf.Shape, ids: hasIDCapture(leaf.Shape), prefix: literalPrefix(leaf.Shape), suffix: literalSuffix(leaf.Shape)}
	}
}

func (d *dirCache) prepare(prefix string, models []*model) {
	d.ready = true
	d.prefix = strings.Clone(prefix)
	clear(d.rows)
	d.rows = d.rows[:0]
	d.fields = 0
	var raw []string
	if prefix != "" {
		raw = strings.Split(d.prefix[:len(d.prefix)-1], "/")
	}
	clear(d.segs)
	d.segs = d.segs[:0]
	clear(d.arena)
	d.arena = d.arena[:0]
	for i, s := range raw {
		d.segs = append(d.segs, folderSegment(s))
		d.fields += len(d.segs[i].scan.values) - countProvisional(d.segs[i].scan.shape)
	}
	if d.claims == nil && len(models) > 0 {
		d.order(models)
	}
	clear(d.reads)
	for ci, c := range d.claims {
		if models[c.index].row.Rule.Folder != nil {
			continue
		}
		last := len(c.path) - 1
		read := &d.reads[d.folders[ci]]
		if !read.done {
			read.done = true
			at := len(d.arena)
			d.arena, read.ok = matchSegments(c.path[:last], models[c.index].row.Rule.Fixed, d.segs, &d.reader, d.arena)
			read.parts = d.arena[at:len(d.arena):len(d.arena)]
			for _, p := range read.parts {
				read.fields += len(p.values)
			}
		}
		if !read.ok {
			continue
		}
		row := d.claimRows[ci]
		row.fields, row.parts = read.fields, read.parts
		d.rows = append(d.rows, row)
	}
}

// lookup is the directory row of the first row of file names that
// accepts k, with the file name as the row reads it, or nil; over reports
// a name that no row accepts with more fields in its scan than a template
// holds. Each row reads the name with the captures of its own folders,
// which may be fewer than their scans hold.
func (d *dirCache) lookup(k string, models []*model, tallies []tally) (row *directoryRow, leaf part, over bool) {
	i := strings.LastIndexByte(k, '/') + 1
	if !d.ready || k[:i] != d.prefix {
		d.flush(models, tallies)
		d.prepare(k[:i], models)
	}
	leaf = d.leaf.scan(k[i:])
	if d.lastShape != leaf.shape {
		d.lastShape = strings.Clone(leaf.shape)
		d.route = routeShape(d.lastShape)
		d.provisional = countProvisional(d.lastShape)
	}
	provisional := d.provisional > 0
	base := segment{name: k[i:], scan: leaf}
	for i := range d.rows {
		r := &d.rows[i]
		rule := models[r.index].row.Rule
		if !r.ids && (!provisional || r.leafShape == d.route) {
			if rule.acceptsLeaf(r.leafShape, d.route, leaf.values, r.fields) {
				return r, leaf, false
			}
			continue
		}
		// A row learned in the id reading, or one that may spell a pinned
		// provisional capture of the scan, takes the name projected on it,
		// where the name has the row's literal ends.
		if !strings.HasPrefix(base.name, r.prefix) || !strings.HasSuffix(base.name, r.suffix) {
			continue
		}
		if p, ok := d.reader.fit(&base, r.leaf); ok && rule.acceptsLeaf(r.leafShape, r.leafShape, p.values, r.fields) {
			return r, p, false
		}
	}
	// A provisional capture, which a rule may spell, need take no place.
	return nil, leaf, d.fields+len(leaf.values)-d.provisional > templateMaxFields
}

// record counts a file in the row of file names that takes it, and returns the
// row, or -1.
func (d *dirCache) record(k string, x Example, m Measure, models []*model, tallies []tally, reasons map[string]bool) int {
	r, leaf, over := d.lookup(k, models, tallies)
	if over {
		reasons["field_limit"] = true
	}
	if r != nil {
		p := models[r.index].row.Rule
		t := &tallies[r.index]
		if t.stats == nil {
			t.stats = make([]fieldCounter, len(p.Fixed))
		}
		t.checkEquality(r.parts, leaf.values, p.Fixed)
		t.countFields([]part{leaf}, r.fields, p.Fixed, d.scopeNames, 1)
		if r.free > 1 {
			t.names.add(k)
		}
		r.observe(t, leaf, m)
		t.examples = example(t.examples, k)
		t.bag.addMatched(x)
		return r.index
	}
	return -1
}

// observe counts in t a file that r takes, of measure m: the captures of
// its name, leaf, and where it is the row's first in its directory those
// of the row's folders, which a directory's files share. It reports
// whether it is the first.
func (r *directoryRow) observe(t *tally, leaf part, m Measure) bool {
	first := r.matches == 0
	if first {
		observeFields(t, r.parts, 0)
	}
	r.matches++
	observeFields(t, []part{leaf}, r.fields)
	addM(&t.m, m)
	return first
}

// flush counts each constant directory capture once with its matched path multiplicity.
func (d *dirCache) flush(models []*model, tallies []tally) {
	if tallies == nil {
		// A lookup alone counts nothing.
		return
	}
	for _, row := range d.rows {
		if row.matches > 0 {
			tallies[row.index].countFields(row.parts, 0, models[row.index].row.Rule.Fixed, d.scopeNames, row.matches)
		}
	}
}

// literalPrefix is the literal text of shape before its first capture.
func literalPrefix(shape string) string {
	if i := strings.IndexByte(shape, 0); i >= 0 {
		return shape[:i]
	}
	return shape
}

// literalSuffix is the literal text of shape after its last capture, or
// shape where it ends in a bare mark, which no rule's shape does.
func literalSuffix(shape string) string {
	if i := strings.LastIndexByte(shape, 0); i >= 0 && i+1 < len(shape) {
		return shape[i+2:]
	}
	return shape
}

func ptr(n int64) *int64 { return &n }

// MarshalJSON encodes unavailable measurements or omitted names as null where applicable.
func (m Measure) MarshalJSON() ([]byte, error) {
	x := struct {
		Count   int64  `json:"file_count"`
		Size    *int64 `json:"size_bytes"`
		Unsized int64  `json:"unsized_files,omitempty"`
	}{m.Count, nil, m.Unsized}
	if !m.Sizeless() {
		x.Size = ptr(m.Size)
	}
	return json.Marshal(x)
}

// MarshalJSON encodes unavailable measurements or omitted names as null where applicable.
func (s Shares) MarshalJSON() ([]byte, error) {
	var b *float64
	if !s.unknown {
		b = &s.Size
	}
	return json.Marshal(struct {
		Count float64  `json:"file_share"`
		Size  *float64 `json:"size_share"`
	}{s.Count, b})
}

// MarshalJSON encodes unavailable measurements or omitted names as null where applicable.
func (x Example) MarshalJSON() ([]byte, error) {
	var key *string
	if x.Key != "" {
		key = &x.Key
	}
	var n *int64
	if x.Size >= 0 {
		n = &x.Size
	}
	return json.Marshal(struct {
		Key     *string `json:"key"`
		Size    *int64  `json:"size_bytes"`
		Omitted bool    `json:"name_omitted,omitempty"`
	}{key, n, key == nil})
}

// example is the Example of the file of key that m counts.
func (m Measure) example(key string) Example {
	x := Example{Key: key, Size: m.Size, Length: m.Length}
	if m.Partial() {
		x.Size = -1
	}
	if m.Unlengthed > 0 {
		x.Length = -1
	}
	return x
}

func addM(a *Measure, b Measure) {
	if b.Size > math.MaxInt64-a.Size || b.Length > math.MaxInt64-a.Length || b.Count > math.MaxInt64-a.Count {
		a.bad = true
		return
	}
	a.Size += b.Size
	a.Length += b.Length
	a.Count += b.Count
	a.Unsized += b.Unsized
	a.Unlengthed += b.Unlengthed
	a.bad = a.bad || b.bad
}

// ErrSizeOverflow reports a sum of file sizes that exceeds math.MaxInt64.
var ErrSizeOverflow = errors.New("pathshape: sizes add up past the largest figure")

// ScopeFolder holds one immediate child folder's aggregate figures for a scope.
// Label is relative to the scope (with or without a trailing "/").
// NonFiles holds the space of non-file entries (such as filesystem directory
// blocks) included in Measure, if any. SoleObject reports that the folder
// consists solely of a single object whose key equals the folder key itself
// (such as an empty "a/" marker with no children under it).
type ScopeFolder struct {
	Label      string
	Measure    Measure
	NonFiles   Measure
	SoleObject bool
}

// ScopeTally accumulates per-scope totals, direct files, and immediate child
// folders for an object listing whose keys are relative to the scope. The zero
// value is ready to use on a single goroutine.
type ScopeTally struct {
	total    Measure
	direct   Measure
	children map[string]*scopeChild
	last     *scopeChild
}

type scopeChild struct {
	label   string
	measure Measure
	exact   bool
}

// Add counts one object relative to the scope, with size nonnegative or
// UnknownLength. It returns an error on negative sizes below UnknownLength or
// ErrSizeOverflow without mutating the tally.
func (t *ScopeTally) Add(key string, size int64) error {
	if size < UnknownLength {
		return errors.New("negative size")
	}
	if size > 0 && t.total.Size > math.MaxInt64-size {
		return ErrSizeOverflow
	}
	addScopeMeasure(&t.total, size)
	slash := strings.IndexByte(key, '/')
	if slash < 0 {
		addScopeMeasure(&t.direct, size)
		return nil
	}
	label := key[:slash+1]
	var child *scopeChild
	if t.last != nil && t.last.label == label {
		child = t.last
	} else {
		if t.children == nil {
			t.children = map[string]*scopeChild{}
		}
		if child = t.children[label]; child == nil {
			owned := strings.Clone(label)
			child = &scopeChild{label: owned}
			t.children[owned] = child
		}
		t.last = child
	}
	addScopeMeasure(&child.measure, size)
	if len(key) == len(label) {
		child.exact = true
	}
	return nil
}

// Figures returns the ScopeFigures accumulated so far, with Children sorted by
// Label. A child folder that holds only an object at its own key ("a/" alone)
// counts both as a folder with SoleObject set and in Direct, matching bucket
// direct accounting.
func (t *ScopeTally) Figures() ScopeFigures {
	direct := t.direct
	var children []ScopeFolder
	if len(t.children) > 0 {
		children = make([]ScopeFolder, 0, len(t.children))
		for _, child := range t.children {
			sole := child.exact && child.measure.Count == 1
			if sole {
				direct.Count += child.measure.Count
				direct.Size += child.measure.Size
				direct.Unsized += child.measure.Unsized
			}
			children = append(children, ScopeFolder{
				Label:      child.label,
				Measure:    child.measure,
				SoleObject: sole,
			})
		}
		slices.SortFunc(children, func(a, b ScopeFolder) int {
			return strings.Compare(a.Label, b.Label)
		})
	}
	return ScopeFigures{
		Total:    t.total,
		Direct:   direct,
		Children: children,
	}
}

// Merge adds another ScopeTally's disjoint observations into t without mutating
// t if the combined size would overflow math.MaxInt64.
func (t *ScopeTally) Merge(other *ScopeTally) error {
	if other == nil {
		return nil
	}
	if other == t {
		return errors.New("pathshape: merge of a scope tally into itself")
	}
	if other.total.Size > 0 && t.total.Size > math.MaxInt64-other.total.Size {
		return ErrSizeOverflow
	}
	t.total.Count += other.total.Count
	t.total.Size += other.total.Size
	t.total.Unsized += other.total.Unsized
	t.direct.Count += other.direct.Count
	t.direct.Size += other.direct.Size
	t.direct.Unsized += other.direct.Unsized
	if len(other.children) == 0 {
		return nil
	}
	if t.children == nil {
		t.children = make(map[string]*scopeChild, len(other.children))
	}
	for label, oc := range other.children {
		c := t.children[label]
		if c == nil {
			owned := strings.Clone(label)
			c = &scopeChild{label: owned}
			t.children[owned] = c
		}
		c.measure.Count += oc.measure.Count
		c.measure.Size += oc.measure.Size
		c.measure.Unsized += oc.measure.Unsized
		c.exact = c.exact || oc.exact
	}
	return nil
}

func addScopeMeasure(dst *Measure, size int64) {
	dst.Count++
	if size == UnknownLength {
		dst.Unsized++
		return
	}
	dst.Size += size
}

const distinctCap = 256

// nameLimit bounds the different names that a row counts (nameSet): 65,536,
// as many as two fields of distinctCap values each have combinations.
const nameLimit = distinctCap * distinctCap

// nameSet counts the different names of a row, which are as many as the
// different combinations of its fields' values, however often a listing
// repeats a name. It holds their hashes: that any two of 65,536 names share
// one has a chance of about 1 in 10 billion. They take about 1 MB at most: a
// list that reaches twice nameLimit keeps each hash once (unique).
type nameSet struct {
	hashes []uint64
	// over is whether the row has more different names than are counted, and
	// none whether nothing is said of its combinations, so that they are not
	// counted.
	over, none bool
}

var nameSeed = maphash.MakeSeed()

func (s *nameSet) add(name string) {
	if s.over || s.none {
		return
	}
	s.hashes = append(s.hashes, maphash.String(nameSeed, name))
	if len(s.hashes) >= 2*nameLimit {
		s.count()
	}
}

// count is how many different names were added, or 0 where they are over the
// limit or not counted.
func (s *nameSet) count() int {
	s.hashes = unique(s.hashes)
	if len(s.hashes) > nameLimit {
		s.hashes, s.over = nil, true
	}
	return len(s.hashes)
}

// drop gives the count up.
func (s *nameSet) drop() { s.hashes, s.none = nil, true }

func (s *nameSet) merge(o *nameSet) {
	if o.none {
		s.drop()
	}
	if o.over {
		s.hashes, s.over = nil, true
	}
	if s.over || s.none {
		return
	}
	s.hashes = append(s.hashes, o.hashes...)
	if len(s.hashes) >= 2*nameLimit {
		s.count()
	}
}

// unique moves the first of each hash to the front of hashes and returns those.
func unique(hashes []uint64) []uint64 {
	if len(hashes) < 2 {
		return hashes
	}
	// A table at most half full, in which 0 is a free place.
	table := make([]uint64, 1<<bits.Len(uint(2*len(hashes)-1)))
	mask := uint64(len(table) - 1)
	kept := hashes[:0]
	for _, hash := range hashes {
		hash = max(hash, 1)
		at := hash & mask
		for table[at] != 0 && table[at] != hash {
			at = (at + 1) & mask
		}
		if table[at] == 0 {
			table[at] = hash
			kept = append(kept, hash)
		}
	}
	return kept
}

// rangeChunks bounds the evidence a field keeps of which numbers it has:
// a bit for each number, in chunks of 4,096 consecutive numbers, each
// about 550 bytes. 1,024 chunks check a range of up to 4,194,304 numbers
// in about 560 KB, however many files are counted. A count holds a field
// for each numeric part of each of its rows, at most 50 rows of 16 parts,
// so one count's fields hold at most about 450 MB, and a field reaches its
// bound only with numbers in 1,024 chunks, from at least 1,024 files. A
// field whose numbers fill more chunks gives the evidence up
// (fieldCounter.unchecked): its range is not checked for missing numbers.
const (
	rangeChunks    = 1024
	rangeChunkSize = 4096
)

// gapNames is the most missing values an answer names (MissingExamples).
const gapNames = 5

// fillsDensely reports whether numbers different numbers (or dates) fill at
// least four fifths of a range of span. A gap is claimed only of such a
// sequence, which takes four values at least: 1, 2, 4 and 5 lack 3. Numbers
// that step by two or more fill at most four sevenths of their range from four
// numbers on, and dates on working days alone five sevenths of three weeks or
// more, so neither reads as a sequence with holes, and neither do IDs or a few
// chosen chromosomes. Two weeks of working days do fill it (onlyWeekends).
func fillsDensely(numbers int64, span *big.Int) bool {
	left := new(big.Int).Mul(span, big.NewInt(4))
	return left.Cmp(new(big.Int).Mul(big.NewInt(numbers), big.NewInt(5))) <= 0
}

// spanLimit is the distance between two numbers of a field from which on no
// range of names files can be dense (fillsDensely); one chunk's worth more is
// kept.
func spanLimit(names uint64) uint64 {
	limit := names + names/4
	if limit < names || limit > math.MaxUint64-rangeChunkSize {
		return math.MaxUint64
	}
	return limit + rangeChunkSize
}

// ValueFrequency counts matched path names carrying a field value.
type ValueFrequency struct {
	Value string `json:"value"`
	Paths int64  `json:"paths"`
}

// FieldStatistics describes observations across all names matching the row.
//
// Range and Missing speak of gaps, and only where the values form a sequence.
// Range is complete where every whole number (or calendar date) from the
// smallest to the largest value was seen; incomplete where the ones seen fill
// at least four fifths of that range, and Missing counts the others; unchecked
// where the range is too long to check; and empty, with Missing nil, where no
// claim is made: the values are too sparse to be a sequence, are dates that
// lack weekends alone, or are neither numbers nor dates.
type FieldStatistics struct {
	Width     int              `json:"fixed_width,omitempty"`
	Overlong  bool             `json:"overlong,omitempty"` // a value longer than TemplateValueBytes; an answer then gives no endpoints
	Timestamp bool             `json:"calendar_timestamp,omitempty"`
	Distinct  int              `json:"distinct,omitempty"`
	MoreThan  int              `json:"distinct_more_than,omitempty"`
	Top       []ValueFrequency `json:"top,omitempty"`

	// DistinctNumbers is how many different numbers the Distinct spellings
	// stand for, set only where it is fewer: 1 and 01 are two spellings of
	// one number.
	DistinctNumbers int `json:"distinct_numbers,omitempty"`

	// IntegerSpan is how many whole numbers, or days for a field of dates,
	// the range holds, seen or not.
	IntegerSpan json.Number `json:"integer_span,omitempty"`
	Range       string      `json:"range_status,omitempty"`

	// Missing is how many whole numbers or dates of the range no name has:
	// 0 for a complete range, and nil where Range makes no such claim.
	Missing *int64 `json:"missing_count,omitempty"`

	// MissingExamples names the first five of them, in order: all of them
	// only where Missing is no more than five.
	MissingExamples []string `json:"missing_examples,omitempty"`
}

// fieldCounter counts one field's values. Its chunks hold the numbers
// seen until a wide gap or the chunk limit makes it give them up.
type fieldCounter struct {
	// Consecutive names commonly repeat a directory capture or timestamp.
	// Own the spelling here so the cache cannot pin an inventory reader block.
	last             [16]byte
	lastLength       int
	lastCount        *int64
	invalidTimestamp bool
	// undated is whether a value is no compact date.
	undated           bool
	counts            map[string]*int64
	chunks            bitChunks
	capped, unchecked bool
	anchor            uint64
	observations      int64

	// days holds the calendar dates seen, each by its days since 1970. The
	// dates of validYear fill at most 28 chunks, so days needs no limit.
	days bitChunks

	minWidth, maxWidth int

	// A field may mix numbers with text, even after its counts are lost.
	// For fixed-width counters the ordinary extrema already give byte order.
	byteMin, byteMax []byte
}

// bitChunks is a set of numbers: a bit for each, in chunks of rangeChunkSize.
type bitChunks map[uint64]*[64]uint64

// set adds the numbers of mask in word word of chunk chunk.
func (b *bitChunks) set(chunk uint64, word int, mask uint64) {
	c := (*b)[chunk]
	if c == nil {
		if *b == nil {
			*b = bitChunks{}
		}
		c = new([64]uint64)
		(*b)[chunk] = c
	}
	c[word] |= mask
}

func (b *bitChunks) add(n uint64) { b.set(n/rangeChunkSize, int(n/64%64), 1<<(n%64)) }

// len is how many numbers the set holds.
func (b bitChunks) len() int64 {
	var n int64
	for _, c := range b {
		for _, m := range c {
			n += int64(bits.OnesCount64(m))
		}
	}
	return n
}

// has reports whether n was added.
func (b bitChunks) has(n uint64) bool {
	c := b[n/rangeChunkSize]
	return c != nil && c[n/64%64]&(1<<(n%64)) != 0
}

// gaps returns the offsets from first of the first limit numbers of a range of
// span numbers that the set does not hold. Numbers wrap at 2^64.
func (b bitChunks) gaps(first uint64, span int64, limit int) []int64 {
	var offsets []int64
	for i := int64(0); i < span && len(offsets) < limit; {
		n := first + uint64(i)
		var word uint64
		if c := b[n/rangeChunkSize]; c != nil {
			word = c[n/64%64]
		}
		if n%64 == 0 && word == math.MaxUint64 {
			i += 64
			continue
		}
		if word&(1<<(n%64)) == 0 {
			offsets = append(offsets, i)
		}
		i++
	}
	return offsets
}

// dateLayout is the time layout of v, a date that validDate accepts.
func dateLayout(v string) string {
	if len(v) == 8 {
		return "20060102"
	}
	return time.DateOnly
}

// dayNumber is the days from 1970-01-01 to v, a date that validDate accepts.
func dayNumber(v string) int64 {
	t, err := time.Parse(dateLayout(v), v)
	if err != nil {
		return 0
	}
	return t.Unix() / 86400
}

func (s *fieldCounter) count(v string, n int64) {
	if s.capped {
		return
	}
	if c, ok := s.counts[v]; ok {
		*c += n
		return
	}
	if len(s.counts) == distinctCap {
		s.capped = true
		s.counts = nil
		return
	}
	if s.counts == nil {
		s.counts = make(map[string]*int64)
	}
	s.counts[strings.Clone(v)] = new(n)
}

// mark sets the bits of mask in word word of chunk chunk, each the bit of
// a number seen.
func (s *fieldCounter) mark(chunk uint64, word int, mask uint64) {
	if s.unchecked {
		return
	}
	if s.chunks[chunk] == nil && len(s.chunks) == rangeChunks {
		s.unchecked = true
		s.chunks = nil
		return
	}
	s.chunks.set(chunk, word, mask)
}

// parseUint64Residue returns v mod 2^64 for a nonempty ASCII decimal integer.
// Only residues are needed: a span reaching 2^64 exceeds every possible path count.
func parseUint64Residue(v string) (uint64, bool) {
	if len(v) == 0 {
		return 0, false
	}
	var n uint64
	for i := range len(v) {
		c := v[i]
		if !digit(c) {
			return 0, false
		}
		n = n*10 + uint64(c-'0')
	}
	return n, true
}

func (s *fieldCounter) add(v string, numeric bool, scopeNames uint64, count int64) {
	// An empty value has width 0, so the first value is known by the
	// observations and not by the width.
	first := s.observations == 0
	s.observations += count
	if s.lastLength > 0 && len(v) == s.lastLength && v == string(s.last[:s.lastLength]) {
		if s.lastCount != nil {
			*s.lastCount += count
		}
		return
	}
	if first || len(v) < s.minWidth {
		s.minWidth = len(v)
	}
	s.maxWidth = max(s.maxWidth, len(v))
	_, seen := s.counts[v]
	s.count(v, count)
	s.lastLength = 0
	if len(v) <= len(s.last) {
		s.lastLength = copy(s.last[:], v)
		s.lastCount = s.counts[v]
	}
	if !seen && len(v) == 14 && numeric && !s.invalidTimestamp {
		_, err := time.Parse("20060102150405", v)
		s.invalidTimestamp = err != nil
	}
	if !seen {
		if validDate(v) {
			s.days.add(uint64(dayNumber(v)))
		} else {
			s.undated = true
		}
	}
	if !numeric || seen || s.unchecked {
		return
	}
	n, ok := parseUint64Residue(v)
	if !ok {
		return
	}
	if s.chunks == nil {
		s.anchor = n
	}
	// Two numbers this far apart prove the range sparse, so its gaps are not
	// counted. Circular distance is a lower bound on the distance between
	// the integers.
	if min(n-s.anchor, s.anchor-n) >= spanLimit(scopeNames) {
		s.unchecked = true
		s.chunks = nil
		return
	}
	s.mark(n/rangeChunkSize, int(n/64%64), 1<<(n%64))
}

func (s *fieldCounter) merge(b fieldCounter) {
	s.invalidTimestamp = s.invalidTimestamp || b.invalidTimestamp
	s.undated = s.undated || b.undated
	if b.observations > 0 && (s.observations == 0 || b.minWidth < s.minWidth) {
		s.minWidth = b.minWidth
	}
	s.observations += b.observations
	s.maxWidth = max(s.maxWidth, b.maxWidth)
	if b.capped {
		s.capped = true
		s.counts = nil
	}
	for v, n := range b.counts {
		s.count(v, *n)
	}
	// Preserve invariants if a caller adds to s after merging (current callers
	// fold lanes only after all adds complete).
	if s.capped {
		s.lastCount = nil
	}
	for k, c := range b.days {
		for i, m := range c {
			if m != 0 {
				s.days.set(k, i, m)
			}
		}
	}
	if s.unchecked || b.unchecked {
		s.unchecked = true
		s.chunks = nil
		return
	}
	if s.chunks == nil && b.chunks != nil {
		s.anchor = b.anchor
	}
	for k, c := range b.chunks {
		for i, m := range c {
			if m != 0 {
				s.mark(k, i, m)
			}
		}
	}
}

// dates reports whether a field that the scanner reads as a number holds
// calendar dates alone. The scanner reads YYYYMMDD in a folder's name as any
// other number, unless it is the whole name.
func (s fieldCounter) dates(f Evidence) bool {
	return f.Type == "COUNTER" && f.Complete && s.observations > 0 && !s.undated && s.minWidth == 8 && s.maxWidth == 8
}

func (s fieldCounter) summary(f Evidence) *FieldStatistics {
	// A zero-padded counter can be longer than both of its endpoints.
	r := &FieldStatistics{Overlong: s.maxWidth > TemplateValueBytes}
	if s.minWidth == s.maxWidth {
		r.Width = s.minWidth
		r.Timestamp = r.Width == 14 && !s.invalidTimestamp && f.Type == "COUNTER"
	}
	if s.capped {
		r.MoreThan = distinctCap
	} else {
		r.Distinct = len(s.counts)
		for v, n := range s.counts {
			r.Top = append(r.Top, ValueFrequency{v, *n})
		}
		sort.Slice(r.Top, func(i, j int) bool {
			a, b := r.Top[i], r.Top[j]
			if a.Paths != b.Paths {
				return a.Paths > b.Paths
			}
			return a.Value < b.Value
		})
		r.Top = r.Top[:min(5, len(r.Top))]
	}
	if f.Complete {
		s.checkRange(r, f)
	}
	return r
}

// integerField reports whether a field of type typ holds whole numbers.
func integerField(typ string) bool { return typ == "COUNTER" || typ == "YEAR" }

// dateField reports whether a field of type typ holds calendar dates.
func dateField(typ string) bool { return typ == "DATE_COMPACT" || typ == "DATE_ISO" }

// checkRange sets what r says of the range of f, whose endpoints are complete:
// its span, the numbers behind its spellings, and its gaps where the values are
// dense enough to be a sequence. What it says does not depend on how the files
// were split over lanes: a lane gives up its chunks only for a range that is
// sparse by its span alone, or for one that fills more chunks than any count
// keeps.
func (s fieldCounter) checkRange(r *FieldStatistics, f Evidence) {
	var first, span *big.Int
	seen, checked := s.chunks, !s.unchecked
	name := func(offset int64) string {
		return fmt.Sprintf("%0*d", s.minWidth, new(big.Int).Add(first, big.NewInt(offset)))
	}
	switch {
	case dateField(f.Type) && validDate(f.Min) && validDate(f.Max):
		lo := dayNumber(f.Min)
		first, span = big.NewInt(lo), big.NewInt(dayNumber(f.Max)-lo+1)
		seen, checked = s.days, true
		name = func(offset int64) string {
			return time.Unix((lo+offset)*86400, 0).UTC().Format(dateLayout(f.Min))
		}
	case integerField(f.Type):
		lo, ok := new(big.Int).SetString(f.Min, 10)
		hi, valid := new(big.Int).SetString(f.Max, 10)
		if !ok || !valid {
			return
		}
		first, span = lo, new(big.Int).Add(new(big.Int).Sub(hi, lo), big.NewInt(1))
		if !s.capped {
			numbers := make(map[string]bool, len(s.counts))
			for v := range s.counts {
				numbers[strings.TrimLeft(v, "0")] = true
			}
			if len(numbers) < r.Distinct {
				r.DistinctNumbers = len(numbers)
			}
		}
	default:
		return
	}
	r.IntegerSpan = json.Number(span.String())
	// The seconds of a compact timestamp are no sequence of whole numbers.
	// Fewer files than a dense range has numbers prove it sparse.
	if r.Timestamp || !fillsDensely(s.observations, span) {
		return
	}
	if !checked {
		r.Range = "unchecked"
		return
	}
	numbers := seen.len()
	missing := span.Int64() - numbers
	switch {
	case missing == 0:
		r.Range = "complete"
	case fillsDensely(numbers, span):
		residue := new(big.Int).And(first, new(big.Int).SetUint64(math.MaxUint64)).Uint64()
		if dateField(f.Type) && onlyWeekends(first.Int64(), span.Int64(), seen) {
			return
		}
		r.Range = "incomplete"
		for _, offset := range seen.gaps(residue, span.Int64(), gapNames) {
			r.MissingExamples = append(r.MissingExamples, name(offset))
		}
	default:
		return
	}
	r.Missing = &missing
}

// onlyWeekends reports whether the days seen of the span days from first on, by
// their numbers (dayNumber), are the working days among them: each Saturday and
// Sunday is a gap, and there is no other. Files of working days lack nothing.
func onlyWeekends(first, span int64, seen bitChunks) bool {
	for day := first; day < first+span; day++ {
		weekday := time.Unix(day*86400, 0).UTC().Weekday()
		if working := weekday != time.Saturday && weekday != time.Sunday; working != seen.has(uint64(day)) {
			return false
		}
	}
	return true
}

func (t *tally) countFields(parts []part, idx int, fixed []string, scopeNames uint64, count int64) {
	for _, p := range parts {
		shape := p.shape
		for _, v := range p.values {
			i := strings.IndexByte(shape, 0)
			if fixed[idx] == "" {
				kind := shape[i+1]
				numeric := kind == kindIsolatedDigit || kind == oneDigit || kind == kindCounter || kind == kindYear || kind == kindDateCompact || (kind == kindPartition && len(v) <= TemplateValueBytes && digits(v))
				t.stats[idx].add(v, numeric, scopeNames, count)
				if t.stats[idx].capped {
					t.names.drop()
				}
			}
			idx++
			shape = shape[i+2:]
		}
	}
}
