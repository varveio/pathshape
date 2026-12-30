// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import (
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"math"
	"slices"
	"strconv"
	"strings"
)

// AlgorithmVersion names the exact-recount algorithm implemented by this
// release. Any change that can alter learned patterns or field details for the
// same input uses a new name.
const AlgorithmVersion = countVersion

// EstimateVersion names the sample-estimate algorithm implemented by this
// release ([Rules.Summarize] when the sample did not hold every eligible file).
const EstimateVersion = estimateVersion

// ReasonFolderOverlap is the cap reason reported in [Inference.Reasons] when
// an immediate folder overlaps with direct accounting under capped folders.
const ReasonFolderOverlap = folderOverlap

// ReasonFolderRulesDropped is the reason reported in [Inference.Reasons] when
// the count read a file, one that the sample did not hold, that both a
// repeated-folder rule and a file-name rule accept. No two rows of an answer
// may accept one file, so the answer then has rows of file names alone. Rules
// learned again from the current listing usually have both.
const ReasonFolderRulesDropped = "folder_rules_dropped"

// FromPaths returns a replayable [Scan] over unweighted slash-separated paths.
// Every path is reported with [UnknownLength].
func FromPaths(paths []string) Scan {
	return func(yield func(string, int64) error) error {
		for _, p := range paths {
			if err := yield(p, UnknownLength); err != nil {
				return err
			}
		}
		return nil
	}
}

// Entry is one weighted input path for [FromSlice]. Use [UnknownLength] (-1)
// when an entry's size is unknown.
type Entry struct {
	Path string
	Size int64
}

// FromSlice returns a replayable [Scan] over a slice of weighted [Entry] values.
func FromSlice(entries []Entry) Scan {
	return func(yield func(string, int64) error) error {
		for _, e := range entries {
			if err := yield(e.Path, e.Size); err != nil {
				return err
			}
		}
		return nil
	}
}

// FromSeq adapts a replayable Go iterator factory into a [Scan]. [Compute]
// calls seq once per pass. Each invocation must yield the same key and size
// pairs, including multiplicities. Passing a nil factory or a factory that
// returns a nil iterator causes the scan to return an error.
func FromSeq(seq func() iter.Seq2[string, int64]) Scan {
	return func(yield func(string, int64) error) error {
		if seq == nil {
			return errors.New("pathshape: FromSeq requires a non-nil iterator factory")
		}
		it := seq()
		if it == nil {
			return errors.New("pathshape: FromSeq factory returned a nil iterator")
		}
		for key, size := range it {
			if err := yield(key, size); err != nil {
				return err
			}
		}
		return nil
	}
}

// FromFS returns a replayable [Scan] that walks regular files in fsys using
// slash-separated paths relative to the root of fsys. Directories and
// non-regular entries (such as symbolic links) are skipped; regular files
// report their logical byte length. Passing a nil fs.FS returns a Scan that
// errors on call.
func FromFS(fsys fs.FS) Scan {
	return func(yield func(string, int64) error) error {
		if fsys == nil {
			return errors.New("pathshape: FromFS requires a non-nil fs.FS")
		}
		return fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !d.Type().IsRegular() {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			return yield(name, info.Size())
		})
	}
}

const (
	// templateFanoutK is the sibling count above which similar directory names may form a category.
	templateFanoutK = 16
	// templateDepthLimit bounds the number of path components used in inference.
	templateDepthLimit = 32
	// TemplateKeyBytes bounds the bytes in an eligible key.
	TemplateKeyBytes = 1024
	// templateMaxFields bounds captures per rule.
	templateMaxFields = 16
	// TemplateValueBytes bounds discovery extrema. The numeric recount retains full endpoints.
	TemplateValueBytes = 128
	// TemplateMaxRows limits the number of displayed groups of recounted rules.
	TemplateMaxRows = 15
	// frozenRouteLimit limits the rules admitted to exact recount.
	frozenRouteLimit = 50
	// templateExamples bounds the example names retained for a row.
	templateExamples = 3
	// looseSampleSize bounds example names retained outside selected rows
	// (half shallowest/descriptor-first, half largest).
	looseSampleSize = 32
	// descriptorCap bounds descriptor names retained for the sidebar.
	descriptorCap = 32
	// InferenceSampleK bounds the number of eligible names used for discovery.
	InferenceSampleK = 65536
	// stateByteBudget sets the allowance used to choose replay concurrency.
	stateByteBudget = 128 << 20
)

// UnknownLength represents a file whose listing does not record its length.
const UnknownLength int64 = -1

// Scan replays one immutable listing in a single lane.
type Scan func(func(string, int64) error) error

// Measure counts files and sums the size that the summary decides by,
// where it is known: logical length on a plain listing and space on disk on
// an on-disk scan (Summary.OnDisk). Unsized counts the entries whose size is
// unknown, which add nothing to Size. On an on-disk scan Length and
// Unlengthed carry logical lengths in the same way, and no choice of the
// summary reads them; on a plain listing, whose Size is the length, they are
// 0. Entries, where not 0, counts the entries Size is of, folders among them.
type Measure struct {
	Unsized    int64 `json:"-"`
	bad        bool
	Count      int64 `json:"file_count"`
	Size       int64 `json:"size_bytes"`
	Length     int64 `json:"-"`
	Unlengthed int64 `json:"-"`
	Entries    int64 `json:"-"`
}

// Partial reports whether Size leaves out an entry of unknown size. The
// summary's choices, which compare sizes, treat such a Size as unknown.
func (m Measure) Partial() bool { return m.Unsized > 0 }

// Sizeless reports whether no entry counted has a known size, so that
// Size is no figure.
func (m Measure) Sizeless() bool { return m.Unsized > 0 && m.Unsized == max(m.Count, m.Entries) }

// filesHoldBytes reports whether the files of total hold bytes, or may, a
// size being unknown: total holds more than others, the own blocks of an
// on-disk scan's folders and other entries, which a plain listing lacks.
func filesHoldBytes(total, others Measure) bool {
	return total.Size > others.Size || total.Unsized > others.Unsized
}

// Evidence describes a capture in path order. Complete means that both extrema were retained. Statistics.Range reports integer continuity.
type Evidence struct {
	Statistics *FieldStatistics `json:"statistics,omitempty"`
	Codes      string           `json:"observed_codes,omitempty"`
	longDigest [32]byte
	Position   int     `json:"position"`
	Name       *string `json:"name"`
	Type       string  `json:"type"`
	Min        string  `json:"min"`
	Max        string  `json:"max"`
	Multiple   bool    `json:"multiple"`
	Complete   bool    `json:"complete"`

	// SameAsField is the one-based template marker with the same spelling on every matched path.
	SameAsField int `json:"same_as_field,omitempty"`
}

// Row pairs a frozen membership predicate with its exact recount and real
// examples. Where two learned rules match one file, the file is the row's
// whose path comes first in claimOrder.
type Row struct {
	Rule *Predicate `json:"rule,omitempty"`

	// Template is the row's path with each field as its number in braces,
	// {1} for the first. The names' own text around the fields is escaped,
	// so that no two names are written alike: \\, \{ and \} stand for a
	// backslash and a brace, \u{HEX} for a character that is not safe to
	// print, by its code point, and \x{HEX} for a byte that is not UTF-8.
	// To read the fields, skip each backslash with all that it escapes.
	Template string  `json:"template"`
	Measure  Measure `json:"measure"`

	// Group is the one-based number of the row's selected rowGroups group,
	// ordered by each group's first shown row and assigned by group selection
	// before rows past the limit are dropped.
	Group int `json:"group"`

	Fields   []Evidence `json:"fields"`
	Examples []string   `json:"examples"`

	// Combinations is how many different combinations of its fields' values
	// the row's files have, and PossibleCombinations how many there would be
	// if every value of each field came with every value of the others: the
	// product of their distinct values, fields that repeat another left out.
	// The row is a full product where the two are equal. Combinations counts
	// a name that the listing repeats once, so it can be less than
	// Measure.Count. It is 0 where the row has more than 65,536 of them,
	// which are not counted: there are at most Measure.Count. Both are 0 for
	// a row with fewer than two varying fields, where a field has more than
	// 256 values, and for a repeated folder with files that are named after
	// it, which no other folder can have.
	Combinations         int64 `json:"combinations,omitempty"`
	PossibleCombinations int64 `json:"possible_combinations,omitempty"`

	// Share is an estimate's share of the scope's files in the row
	// (Rules.Summarize), and nil where Measure counts them.
	Share *float64 `json:"estimated_file_share,omitempty"`

	// ByteShare is an estimate's share of the scope's bytes in the row
	// (Rules.Summarize), and nil where Measure counts them or where total or
	// eligible bytes are unknown, partial, or zero.
	ByteShare *float64 `json:"estimated_byte_share,omitempty"`

	// instance is, for a repeated-folder row, the files of its largest
	// member folder, and 0 for a row of file names (repeats).
	instance int64

	// estimated is an estimate's files in the row, unrounded.
	estimated float64

	// estimatedBytes is an estimate's bytes in the row, unrounded.
	estimatedBytes float64
}

// Display renders the observed field ranges and small code sets for a table
// row. The names' own text is escaped as in Template.
func (r Row) Display() string { return rangeDisplay(r) }

// Example identifies an observed inventory entry, its size as Measure.Size
// is and its length as Measure.Length is; a size or a length that is
// unknown is -1.
type Example struct {
	omitted [32]byte
	Key     string `json:"key"`
	Size    int64  `json:"size_bytes"`
	Length  int64  `json:"-"`
}

// OutsideSummary accounts for entries outside the selected rows, including ineligible names.
type OutsideSummary struct {
	Measure       Measure `json:"measure"`
	Unnamed       int64   `json:"unnamed_count"`
	FolderMarkers int64   `json:"folder_marker_count,omitempty"`

	// Skipped counts the files, beside the Unnamed ones, whose names were
	// not compared with any pattern: longer than TemplateKeyBytes, more than
	// 31 folders deep, with a NUL byte, or ending in a slash with a size.
	Skipped int64     `json:"skipped_count,omitempty"`
	Sample  []Example `json:"sample"`
}

// Inference records discovery sample size and the limits reached during a
// scan. Method is sample_frozen_recount where every file was counted
// against the rules learned, and sample_estimate where the figures of the
// rows were estimated from the sample (Rules.Summarize).
type Inference struct {
	SampleSize *int64   `json:"sample_size,omitempty"`
	Method     string   `json:"method"`
	Capped     bool     `json:"capped"`
	Reasons    []string `json:"cap_reasons"`

	// Estimate is what an estimate rests on, and nil where every file was
	// counted.
	Estimate *Estimate `json:"estimate,omitempty"`
}

// Shares reports the fraction of files and logical bytes covered by selected rows.
type Shares struct {
	unknown bool
	Count   float64 `json:"file_share"`
	Size    float64 `json:"size_share"`
}

// Summary describes one selected subtree and records whether its repeating
// layouts qualify for display. An estimate (Inference.Estimate) sets only
// some of its fields, as Rules.Summarize says.
type Summary struct {
	// EntriesRead counts distinct listing entries read across both passes.
	EntriesRead       int64           `json:"-"`
	UncoveredBranches []BranchHint    `json:"uncovered_branches,omitempty"`
	SharedIdentities  bool            `json:"shared_file_identities,omitempty"`
	Matched           Measure         `json:"-"` // scalar union for exact table percentages
	FolderLayouts     map[string]bool `json:"folder_layouts_confirmed,omitempty"`
	FoldersCapped     bool            `json:"immediate_folders_capped"`
	sampleBytes       int
	Folders           []NamedMeasure `json:"immediate_folders"`
	Scope             string         `json:"scope_mode"`
	Prefix            string         `json:"prefix,omitempty"`
	// Version is the version of the rules by which the summary was counted
	// (AlgorithmVersion) or estimated (EstimateVersion). What an answer says
	// of gaps and combinations means something else in another version, so
	// every writer of a summary, its JSON included, leaves both out unless
	// Version is this release's, and says so (ClaimsOmitted). A summary that
	// is rebuilt from a stored one must carry it: RestoreSummary asks for it.
	Version   string    `json:"algorithm_version"`
	Inference Inference `json:"inference"`
	Total     Measure   `json:"descriptive_totals"`
	Direct    Measure   `json:"-"`
	Covered   Shares    `json:"covered"`
	Distinct  int       `json:"distinct"`

	// Top is the rows shown, group by group, in the order a table prints
	// them: the group that holds the most bytes first, or the most files
	// where no size is known, and then the most files.
	Top             []Row          `json:"top"`
	Outside         OutsideSummary `json:"outside"`
	Descriptors     Measure        `json:"descriptor_totals"`
	DescriptorFiles []NamedMeasure `json:"descriptor_files"`
	Largest         []Example      `json:"largest_files"`

	// NextPrefix is the folder to look at next, whose own answer would show
	// patterns that this one does not, or empty. It is a path in the scope,
	// of one folder or more, and ends in a slash, so the scope's prefix with
	// NextPrefix after it is the prefix to learn: "/" is the folder with an
	// empty name that a listing of absolute paths begins with.
	NextPrefix string `json:"next_prefix,omitempty"`

	Abstain bool `json:"abstain"`

	// Others is the blocks of a Filesystem's folders and other entries in
	// Total. Total, Direct, folders and branches are the usage tally's.
	Others Measure `json:"-"`

	// OnDisk reports a Filesystem's summary, whose sizes are space on disk.
	OnDisk bool `json:"-"`

	// Omitted holds the recounted rows that the limit of TemplateMaxRows
	// groups left out, in rank order. Their files are counted in Outside.
	Omitted []Row `json:"-"`

	// hidden holds the rules of the recounted rows that are not shown,
	// Omitted's among them. A file that one of them claims counts outside
	// even where a shown row's rule matches it too (claimOrder).
	hidden []*Predicate
}

// RestoreSummary is s, which its caller rebuilt from an answer that it stored or
// received, as an answer of the version that made it: the algorithm_version of
// the JSON. It fails where version is empty, with which every table of s would
// leave out what it says of gaps and combinations (Summary.Version).
func RestoreSummary(version string, s Summary) (Summary, error) {
	if version == "" {
		return Summary{}, errors.New("a summary with no algorithm version")
	}
	s.Version = version
	return s, nil
}

// ClaimsOmitted reports whether tables, explanations and JSON of s leave out
// what its rows say of gaps and combinations, since Version is empty or another
// release's. An estimate says nothing of either.
func (s Summary) ClaimsOmitted() bool {
	return len(s.Top) > 0 && s.Inference.Estimate == nil && s.Version != countVersion
}

// vetted is s as it is written: without the gaps and combinations of its rows
// where another version worked them out (ClaimsOmitted). Every writer of a
// summary begins with it.
func (s Summary) vetted() Summary {
	if !s.ClaimsOmitted() {
		return s
	}
	strip := func(rows []Row) []Row {
		rows = slices.Clone(rows)
		for i := range rows {
			rows[i].Combinations, rows[i].PossibleCombinations = 0, 0
			rows[i].Fields = slices.Clone(rows[i].Fields)
			for j := range rows[i].Fields {
				f := &rows[i].Fields[j]
				if f.Statistics == nil {
					continue
				}
				st := *f.Statistics
				st.IntegerSpan, st.Range, st.Missing, st.MissingExamples = "", "", nil, nil
				f.Statistics = &st
			}
		}
		return rows
	}
	s.Top, s.Omitted = strip(s.Top), strip(s.Omitted)
	return s
}

// omittedClaims says that a report leaves out the gaps and combinations, and
// why, or nothing where it does not.
func (s Summary) omittedClaims() string {
	switch {
	case !s.ClaimsOmitted():
		return ""
	case s.Version == "":
		return "Gaps and combinations are left out: this answer's version is unknown."
	}
	return fmt.Sprintf("Gaps and combinations are left out: this answer was made by %s version of the pattern finder (%s, this one is %s).", relativeAge(s.Version), terminal(s.Version), countVersion)
}

// relativeAge is "an older" where version is a count of a release before this
// one, and else "another".
func relativeAge(version string) string {
	number := func(version string) int {
		digits, ok := strings.CutPrefix(version, "sample-frozen-")
		n, err := strconv.Atoi(digits)
		if !ok || err != nil {
			return math.MaxInt
		}
		return n
	}
	if number(version) < number(countVersion) {
		return "an older"
	}
	return "another"
}

// StandaloneFamily returns the displayed family index on an abstaining
// summary, or -1 when no separate family is displayed.
func (s *Summary) StandaloneFamily() int {
	// For additive inventories the published totals remain exact after a
	// JSON round trip. Shared filesystem identities require the measured union.
	matched := s.Total.Size - s.Outside.Measure.Size - s.Others.Size
	if s.SharedIdentities {
		matched = s.Matched.Size
	}
	if !s.Abstain || !s.OnDisk && s.Total.Partial() || s.Total.Size == 0 || matched < s.Total.Size/2+s.Total.Size%2 {
		return -1
	}
	best := -1
	var size int64
	for i, r := range s.Top {
		if r.Measure.Count > 1 && !r.Measure.Partial() && r.Measure.Size > size {
			best, size = i, r.Measure.Size
		}
	}
	return best
}

func topN[T any](a []T, x T, n int, cmp func(T, T) int, asExample func(T) Example, clone func(T) T) []T {
	if len(a) == n && cmp(x, a[n-1]) > 0 {
		return a
	}
	xe := asExample(x)
	for i, old := range a {
		oe := asExample(old)
		if oe.Key != xe.Key || oe.omitted != xe.omitted {
			continue
		}
		if oe.Size > xe.Size || oe.Size == xe.Size && oe.Length >= xe.Length {
			return a
		}
		a = slices.Delete(a, i, i+1)
		break
	}
	i, found := slices.BinarySearchFunc(a, x, cmp)
	if found || i >= n {
		return a
	}
	if len(a) < n {
		var zero T
		a = append(a, zero)
	}
	copy(a[i+1:], a[i:])
	a[i] = clone(x)
	return a
}

func topEx(a []Example, x Example, n int, cmp func(Example, Example) int) []Example {
	return topN(a, x, n, cmp,
		func(e Example) Example { return e },
		func(e Example) Example { e.Key = strings.Clone(e.Key); return e },
	)
}

// largestEntry pairs a largest-file candidate with its bounded path prefix when
// its name is omitted, so equal-size ties follow path order until publication.
// Two omitted keys sharing the first storedKeyBytes+1 (4,097) bytes fall back
// to digest order.
type largestEntry struct {
	example  Example
	orderKey string
}

func largestPath(x largestEntry) string {
	if x.example.Key != "" {
		return x.example.Key
	}
	return x.orderKey
}

// omitOrderKey retains at most storedKeyBytes+1 bytes of an omitted path. The
// extra byte keeps any truncated key strictly longer than any named prefix
// (at most storedKeyBytes bytes), so a named prefix still sorts before it.
func omitOrderKey(k string) string {
	if len(k) > storedKeyBytes+1 {
		return k[:storedKeyBytes+1]
	}
	return k
}

func byLargestSize(a, b largestEntry) int {
	if a.example.Size > b.example.Size {
		return -1
	}
	if a.example.Size < b.example.Size {
		return 1
	}
	if c := strings.Compare(largestPath(a), largestPath(b)); c != 0 {
		return c
	}
	if a.example.Key == "" && b.example.Key == "" {
		return slices.Compare(a.example.omitted[:], b.example.omitted[:])
	}
	return strings.Compare(a.example.Key, b.example.Key)
}

func topLargest(a []largestEntry, x largestEntry, n int) []largestEntry {
	return topN(a, x, n, byLargestSize,
		func(e largestEntry) Example { return e.example },
		func(e largestEntry) largestEntry {
			e.example.Key = strings.Clone(e.example.Key)
			e.orderKey = strings.Clone(e.orderKey)
			return e
		},
	)
}

// observeLargestCandidate updates the 4-entry largest-file slice while
// skipping SHA-256 hashing for candidates that cannot beat the 4th entry by
// size or path order.
func observeLargestCandidate(a []largestEntry, x Example, omit bool) []largestEntry {
	if len(a) == 4 {
		last := a[3]
		if x.Size < last.example.Size {
			return a
		}
		if x.Size == last.example.Size {
			path := x.Key
			if omit {
				path = omitOrderKey(x.Key)
			}
			if path > largestPath(last) {
				return a
			}
		}
	}
	cand := largestEntry{example: x}
	if omit {
		cand.example.Key = ""
		cand.orderKey = omitOrderKey(x.Key)
		cand.example.omitted = digest(x.Key)
	}
	return topLargest(a, cand, 4)
}

func largestExamples(a []largestEntry) []Example {
	out := make([]Example, len(a))
	for i, x := range a {
		out[i] = x.example
	}
	return out
}

func bySize(a, b Example) int {
	if a.Size > b.Size {
		return -1
	}
	if a.Size < b.Size {
		return 1
	}
	// Kept for defensive safety if unnamed entries ever reach bySize directly.
	if a.Key == "" && b.Key == "" {
		return slices.Compare(a.omitted[:], b.omitted[:])
	}
	return strings.Compare(a.Key, b.Key)
}

func isDesc(s string) bool {
	i := strings.LastIndexByte(s, '/')
	name, _, _ := strings.Cut(s[i+1:], ".")
	return descriptor(name)
}

func byDepth(a, b Example) int {
	if isDesc(a.Key) != isDesc(b.Key) {
		if isDesc(a.Key) {
			return -1
		}
		return 1
	}
	if d := strings.Count(a.Key, "/") - strings.Count(b.Key, "/"); d != 0 {
		return d
	}
	return strings.Compare(a.Key, b.Key)
}

type bags struct{ big, shallow []Example }

func (b *bags) add(x Example) {
	b.big = topEx(b.big, x, looseSampleSize/2, bySize)
	b.shallow = topEx(b.shallow, x, looseSampleSize/2, byDepth)
}

// Matched paths all have the predicate's depth. A non-descriptor after
// the lexical cutoff cannot displace a descriptor or an earlier peer.
func (b *bags) addMatched(x Example) {
	b.big = topEx(b.big, x, looseSampleSize/2, bySize)
	if len(b.shallow) == looseSampleSize/2 && x.Key > b.shallow[len(b.shallow)-1].Key && !isDesc(x.Key) {
		return
	}
	b.shallow = topEx(b.shallow, x, looseSampleSize/2, byDepth)
}

func (b *bags) merge(c bags) {
	for _, x := range c.big {
		b.add(x)
	}
	for _, x := range c.shallow {
		b.add(x)
	}
}

func (b bags) list() []Example {
	out := append([]Example{}, b.shallow...)
	for _, x := range b.big {
		if !slices.ContainsFunc(out, func(y Example) bool { return y.Key == x.Key }) {
			out = append(out, x)
		}
	}
	return out
}

func example(a []string, s string) []string {
	i, found := slices.BinarySearch(a, s)
	if found || i >= templateExamples {
		return a
	}
	if len(a) < templateExamples {
		a = append(a, "")
	}
	copy(a[i+1:], a[i:])
	a[i] = strings.Clone(s)
	return a
}
