// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import (
	"context"
	"errors"
	"hash/maphash"
	"sort"
	"strings"
	"unicode/utf8"
)

// NamedMeasure gives an immediate folder or descriptor an exact measure and an example location.
type NamedMeasure struct {
	Name    string  `json:"name"`
	Nearest string  `json:"nearest"`
	Kind    string  `json:"kind"`
	Measure Measure `json:"measure"`
}

const folderCap = 32

const folderOverlap = "folder_overlap"

type names map[string]*NamedMeasure

// Keep the lexicographically smallest names. Once evicted, a name cannot
// re-enter, so retained names have exact totals after parallel union.
func (v names) add(x NamedMeasure, limit int) bool {
	capped := false
	if prev, ok := v[x.Name]; ok {
		addM(&prev.Measure, x.Measure)
		if x.Nearest != "" && x.Nearest != prev.Nearest && (prev.Nearest == "" || byDepth(Example{Key: x.Nearest}, Example{Key: prev.Nearest}) < 0) {
			prev.Nearest = strings.Clone(x.Nearest)
		}
		return false
	}
	if len(v) == limit {
		capped = true
		last := ""
		for k := range v {
			if k > last {
				last = k
			}
		}
		if x.Name >= last {
			return true
		}
		delete(v, last)
	}
	x.Name = strings.Clone(x.Name)
	x.Nearest = strings.Clone(x.Nearest)
	v[x.Name] = &x
	return capped
}

func (v names) list(limit int, by rankOrder) []NamedMeasure {
	a := make([]NamedMeasure, 0, len(v))
	for _, x := range v {
		a = append(a, *x)
	}
	sort.Slice(a, func(i, j int) bool { return rankedBefore(a[i].Measure, a[j].Measure, a[i].Name, a[j].Name, by) })
	return a[:min(limit, len(a))]
}

// laneState is one pass's read.
type laneState struct {
	// folders holds, in the recount, the immediate folders that a route
	// matched a file in, and deep every folder of the folder deepest
	// (Rules.deepest), with deepAll the files of deepest itself.
	folders, deep folderRoutes
	deepest       string
	deepAll       folderRoute

	directory                        dirCache
	loose                            tally
	reasons                          map[string]bool
	descriptor                       Measure
	recorded, unnamed, folderMarkers int64
	// skipped counts the files whose names could not be compared with the
	// rows, other than the unnamed.
	skipped int64
	descs   names
	largest []largestEntry
	models  []tally

	// A recount with repeated-folder rows counts a second answer in the
	// same read: baseline, the rows of file names alone (baselineModels),
	// with its own rows, outside and folders, and nothing else of its own.
	// overlap reports a file that a repeated-folder row and a row of file
	// names beside it both accept.
	baseline       *laneState
	baselineModels []*model
	overlap        bool
}

func lane(rows int) *laneState {
	return &laneState{reasons: map[string]bool{}, descs: names{}, models: make([]tally, rows)}
}

// allRoutes is every measure by route that l keeps, which move with their
// routes.
func (l *laneState) allRoutes() []*routeMeasures {
	all := []*routeMeasures{&l.deepAll.matched}
	for _, folders := range []folderRoutes{l.folders, l.deep} {
		for _, f := range folders.of {
			all = append(all, &f.matched)
		}
	}
	return all
}

// folderRoute is the files that each route matched under one folder, and in
// laneState.deep and deepAll all files that were compared with the routes.
type folderRoute struct {
	files   Measure
	matched routeMeasures
}

// folderRoutes is the folders of one folder that have a name to show, by name.
// Limit, where above 0, bounds them to the lexicographically smallest names met
// (countedFolders); past it capped is set and the other folders keep nothing.
// Once left out a name never comes back, so those kept are whole.
type folderRoutes struct {
	of     map[string]*folderRoute
	limit  int
	capped bool

	// name is the last folder read, with its files in last; refused says
	// that it is one left out. Heap keeps the names as a max-heap once there
	// are limit of them, so that eviction is O(log limit).
	name    string
	last    *folderRoute
	refused bool
	heap    []string
}

// get is the files of the folder name, or nil where it has none to keep.
func (f *folderRoutes) get(name string) *folderRoute {
	if (f.last != nil || f.refused) && name == f.name {
		return f.last
	}
	if len(name) > TemplateKeyBytes || !utf8.ValidString(name) {
		return nil
	}
	folder := f.of[name]
	if folder == nil {
		if !f.admit(name) {
			f.name, f.last, f.refused = strings.Clone(name), nil, true
			return nil
		}
		folder = new(folderRoute)
		f.of[strings.Clone(name)] = folder
	}
	f.name, f.last, f.refused = strings.Clone(name), folder, false
	return folder
}

// admit makes room for a new name, or reports that the name is past those kept.
func (f *folderRoutes) admit(name string) bool {
	if f.limit == 0 || len(f.of) < f.limit {
		return true
	}
	f.capped = true
	if f.heap == nil {
		h := make([]string, 0, len(f.of))
		for k := range f.of {
			h = append(h, k)
		}
		for i := len(h)/2 - 1; i >= 0; i-- {
			maxHeapSiftDown(h, i)
		}
		f.heap = h
	}
	if name >= f.heap[0] {
		return false
	}
	evicted := f.heap[0]
	delete(f.of, evicted)
	if f.name == evicted {
		f.name, f.last = "", nil
	}
	f.heap[0] = strings.Clone(name)
	maxHeapSiftDown(f.heap, 0)
	return true
}

func (f *folderRoutes) merge(o *folderRoutes) {
	for name, folder := range o.of {
		into := f.of[name]
		if into == nil {
			if f.admit(name) {
				f.of[name] = folder
			}
			continue
		}
		into.merge(folder)
	}
	f.capped = f.capped || o.capped
}

func (f *folderRoute) merge(o *folderRoute) {
	addM(&f.files, o.files)
	for _, r := range o.matched {
		f.matched.add(r.route, r.m)
	}
}

func maxHeapSiftDown(h []string, i int) {
	n := len(h)
	for {
		left := 2*i + 1
		if left >= n {
			return
		}
		best := left
		if right := left + 1; right < n && h[right] > h[left] {
			best = right
		}
		if h[i] >= h[best] {
			return
		}
		h[i], h[best] = h[best], h[i]
		i = best
	}
}

func (l *laneState) record(ctx context.Context, k string, m Measure, models []*model) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	x := m.example(k)
	why, ok := eligible(k, x.Size)
	child, _, hasChild := strings.Cut(k, "/")

	l.sidebars(why, x, m)
	l.count(k, why, ok, x, m, models, child, hasChild)
	if l.baseline != nil {
		l.baseline.count(k, why, ok, x, m, l.baselineModels, child, hasChild)
	}
	return nil
}

// count counts a file of the recount in the row of models that accepts
// it, a repeated-folder row before a row of file names, or outside the
// rows.
func (l *laneState) count(k, why string, ok bool, x Example, m Measure, models []*model, child string, hasChild bool) {
	if !ok && why == "unnamed" {
		l.unnamed++
		if isFolderMarker(k, x.Size) {
			l.folderMarkers++
		}
		addM(&l.loose.m, m)
		return
	}
	route := -1
	if ok {
		if route = l.recordFolder(k, x, m, models); route < 0 {
			route = l.directory.record(k, x, m, models, l.models, l.reasons)
		}
	}
	// The files a route matched under a folder are kept from its first
	// match there, so a folder that no row matches in keeps nothing.
	if route >= 0 && hasChild {
		if folder := l.folders.get(child); folder != nil {
			folder.matched.add(route, m)
		}
	}
	if l.deepest != "" && strings.HasPrefix(k, l.deepest) {
		l.countDeep(k[len(l.deepest):], route, m)
	}
	if route >= 0 {
		return
	}
	if !ok {
		l.skipped++
		if why != "literal" {
			l.reasons[why] = true
		}
	}
	addM(&l.loose.m, m)
	if len(k) <= TemplateKeyBytes {
		l.loose.bag.add(x)
	}
}

// countDeep counts a file of the folder deepest, by its path there, that route
// matched, or none where it is negative.
func (l *laneState) countDeep(path string, route int, m Measure) {
	add := func(folder *folderRoute) {
		addM(&folder.files, m)
		if route >= 0 {
			folder.matched.add(route, m)
		}
	}
	add(&l.deepAll)
	if name, _, ok := strings.Cut(path, "/"); ok {
		if folder := l.deep.get(name); folder != nil {
			add(folder)
		}
	}
}

// recordFolder counts a file in the repeated-folder row that accepts it, and
// returns the row, or -1; no two of them accept one file. Where a row of file
// names beside them accepts it too, two rows of the answer would accept one
// file: overlap says so, and the answer is the baseline (Rules.answer).
func (l *laneState) recordFolder(k string, x Example, m Measure, models []*model) int {
	i, member, tail := folderOwner(models, k)
	if i < 0 {
		return -1
	}
	if r, _, _ := l.directory.lookup(k, models, l.models); r != nil {
		l.overlap = true
	}
	l.models[i].addFolder(models[i].row.Rule.Folder, k, member, tail, x, m, l.directory.scopeNames)
	return i
}

func (l *laneState) sidebars(why string, x Example, m Measure) {
	k := x.Key
	omit := len(k) > TemplateKeyBytes || why == "unnamed"
	l.largest = observeLargestCandidate(l.largest, x, omit)

	if why != "unnamed" {
		nearest := k
		if omit {
			nearest = ""
		}
		if isDesc(k) {
			addM(&l.descriptor, m)
			base := k[strings.LastIndexByte(k, '/')+1:]
			if len(base) <= TemplateKeyBytes {
				if nearest == "" {
					base = strings.Clone(base)
				}
				l.descs.add(NamedMeasure{Name: base, Nearest: nearest, Kind: "descriptor", Measure: m}, descriptorCap)
			}
		}
	}
}

// Stopped is a Compute that its context ended before the summary was made.
// Entries is the number of distinct entries it had read by then; Err is the
// context's error.
type Stopped struct {
	Entries int64
	Err     error
}

func (s *Stopped) Error() string {
	return s.Err.Error()
}

func (s *Stopped) Unwrap() error {
	return s.Err
}

// FilesystemScan replays a Filesystem's listing in a single lane: each file's
// key, its space on disk and its length. When recount is true, it also returns
// the scope's aggregate figures (totals, immediate folders, and hard-link
// overlap) keyed relative to the scope.
type FilesystemScan func(recount bool, emit func(key string, allocated, length int64) error) (ScopeFigures, error)

// ComputeFilesystem is Compute for a Filesystem's listing, whose sizes are
// space on disk: every figure, and every choice that compares sizes, is of
// the allocated bytes, and each Measure carries the lengths beside them.
// Scan must replay the same triples on each invocation, each size
// nonnegative or UnknownLength.
func ComputeFilesystem(ctx context.Context, scan FilesystemScan) (Summary, error) {
	if scan == nil {
		return Summary{}, errors.New("missing inventory scan")
	}
	return compute(ctx, scan, true)
}

// Compute learns recurring layouts and recounts their coverage in a pinned inventory.
// Scan must replay the same key and size pairs on each invocation, each size
// nonnegative or UnknownLength, and propagate callback errors. When ctx ends
// first and the scan returns its error, the error is a *Stopped.
func Compute(ctx context.Context, scan Scan) (Summary, error) {
	if scan == nil {
		return Summary{}, errors.New("missing inventory scan")
	}
	return compute(ctx, func(recount bool, emit func(string, int64, int64) error) (ScopeFigures, error) {
		var tally ScopeTally
		err := scan(func(key string, size int64) error {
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
	}, false)
}

// compute decides by the first size of each file and carries the second,
// which a plain listing scan gives as 0. onDisk marks an on-disk scan, whose
// first size is the space on disk (Summary.OnDisk). It samples every file
// in one pass, learns the scope's rules from the sample and recounts every
// file in a second pass, whose scope figures measure the scope, its folders
// and branches.
func compute(ctx context.Context, scan FilesystemScan, onDisk bool) (Summary, error) {
	if err := ctx.Err(); err != nil {
		return Summary{}, err
	}
	first := newFingerprint()
	sample := NewSampler(InferenceSampleK)
	_, err := scan(false, func(key string, size, length int64) error {
		m, err := fileMeasure(size, length)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		first.add(key, m)
		return sample.add(key, m)
	})
	if err := stopped(ctx, err, first.entries); err != nil {
		return Summary{}, err
	}
	rules, err := learn(ctx, sample, "")
	if err != nil {
		return Summary{}, err
	}
	return rules.recount(ctx, scan, onDisk, &first, uint64(rules.eligible))
}

// fileMeasure is the Measure of one file of a scan, its size and length
// each nonnegative or UnknownLength.
func fileMeasure(size, length int64) (Measure, error) {
	if size < UnknownLength || length < UnknownLength {
		return Measure{}, errors.New("negative size")
	}
	m := Measure{Count: 1, Size: max(size, 0), Length: max(length, 0)}
	if size == UnknownLength {
		m.Unsized = 1
	}
	if length == UnknownLength {
		m.Unlengthed = 1
	}
	return m, nil
}

// stopped is the error of a pass that read entries and ended with err:
// a *Stopped where the context's own end stopped it, and a scan error of
// its own, such as an unreadable inventory, with its identity.
func stopped(ctx context.Context, err error, entries int64) error {
	if ctxErr := ctx.Err(); ctxErr != nil && errors.Is(err, ctxErr) {
		return &Stopped{Entries: entries, Err: ctxErr}
	}
	return err
}

// fingerprint identifies the entries of one pass in any order, so that a
// recount can tell that its scan replayed the entries the first pass read.
type fingerprint struct {
	seeds   [2]maphash.Seed
	sum     [2]uint64
	entries int64
}

func newFingerprint() fingerprint {
	return fingerprint{seeds: [2]maphash.Seed{maphash.MakeSeed(), maphash.MakeSeed()}}
}

func (f *fingerprint) add(key string, m Measure) {
	x := m.example(key)
	record := struct {
		Key          string
		Size, Length int64
	}{key, x.Size, x.Length}
	for i, seed := range f.seeds {
		f.sum[i] += maphash.Comparable(seed, record)
	}
	f.entries++
}

// frozen returns models for a recount beside the baseline's: each a copy
// with its own predicate, so that what one answer makes of a row after
// the recount leaves the other's as it was.
func frozen(models []*model) []*model {
	for _, m := range models {
		if m.folder != nil {
			m.row.Rule = m.predicate()
		}
	}
	return cloneModels(models)
}
