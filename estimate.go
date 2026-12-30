// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
)

// Estimate says what a summary estimated from a sample rests on
// (Rules.Summarize). A row's share of the scope's files is its heavy files,
// counted, and its other eligible files, expanded from a uniform sample of
// them to their exact count. When all sizes are known and eligible files hold
// bytes, a row's byte share counts its heavy bytes 1:1 and expands its sampled
// non-heavy bytes to the exact remaining eligible bytes (ratio estimator);
// byte shares are nil when sizes are unknown, partial, zero, or when remaining
// non-heavy bytes exist but sampled non-heavy files are all zero-byte.
type Estimate struct {
	// Eligible counts the scope's files whose names, as fed, take part.
	Eligible int64 `json:"eligible_file_count"`

	// Heavy counts the largest of them, each counted in its row.
	Heavy int64 `json:"largest_file_count"`

	// Uniform counts the names sampled from the other eligible files.
	Uniform int64 `json:"uniform_sample_size"`

	// Covered is the estimated share of the scope's files in the rows
	// shown, at most 1.
	Covered float64 `json:"covered_file_share"`

	// CoveredBytes is the estimated share of the scope's bytes in the rows
	// shown, at most 1, and nil when total or eligible bytes are unknown,
	// partial, or zero.
	CoveredBytes *float64 `json:"covered_byte_share,omitempty"`
}

// Summarize summarizes the scope of r from s, the Sampler r was learned
// from and unchanged since, without reading a listing.
//
// Where s holds every file fed to it, the summary counts them against r:
// it is what Compute gives for the scope when its files are read in key
// order, and Inference.Estimate is nil.
//
// Otherwise the summary is an estimate of the rows of file names alone:
// Inference.Method is sample_estimate, Inference.Estimate says what it
// rests on and Version names the estimate. A sample cannot prove which
// files a repeated folder holds, so an estimate has no repeated-folder
// row. It sets Scope, Version, Inference, Total and Largest, which are
// counted; Distinct; Top, each row with its rule, template, group, real
// examples, its fields' position, name and type, Row.Share (its estimated
// share of the scope's files), and Row.ByteShare (its estimated share of
// the scope's bytes when all sizes are known and eligible files hold
// bytes, or nil otherwise); and Outside.Unnamed, counted as fed. Whether
// the rows describe the scope is not decided: Abstain is false and says
// nothing. A capture is a literal of the template only where the rule
// fixes it, and rows are grouped on what they show. Every other field is
// zero and is not a figure.
func (r *Rules) Summarize(ctx context.Context, s *Sampler) (Summary, error) {
	switch {
	case r.sampler == 0:
		return Summary{}, errors.New("the rules were not learned from a sample")
	case s.id != r.sampler || s.version != r.version:
		return Summary{}, errors.New("the sample is not the one the rules were learned from, as it was then")
	}
	if s.complete() {
		files, err := r.relative(slices.Concat(s.uniform, s.rest))
		if err != nil {
			return Summary{}, err
		}
		return r.recount(ctx, replay(files, true), false, nil, uint64(r.eligible))
	}
	return r.estimate(ctx, s)
}

// relative returns items with their keys relative to the rules' scope, in
// key order; a key outside the scope is an error.
func (r *Rules) relative(items []sampleItem) ([]sampleItem, error) {
	out := make([]sampleItem, len(items))
	for i, it := range items {
		key, ok := strings.CutPrefix(it.x.Key, r.prefix)
		if !ok {
			return nil, fmt.Errorf("sampled key %q is outside the scope %q", it.x.Key, r.prefix)
		}
		it.x.Key = key
		out[i] = it
	}
	slices.SortFunc(out, func(a, b sampleItem) int { return strings.Compare(a.x.Key, b.x.Key) })
	return out, nil
}

// replay is an in-memory scan of sampled files; tallied, it counts them
// in a ScopeTally on recount passes.
func replay(items []sampleItem, tallied bool) FilesystemScan {
	return func(recount bool, emit func(string, int64, int64) error) (ScopeFigures, error) {
		var tally ScopeTally
		collect := tallied && recount
		for _, it := range items {
			if collect {
				if err := tally.Add(it.x.Key, it.x.Size); err != nil {
					return ScopeFigures{}, err
				}
			}
			if err := emit(it.x.Key, it.x.Size, 0); err != nil {
				return ScopeFigures{}, err
			}
		}
		if !collect {
			return ScopeFigures{}, nil
		}
		return tally.Figures(), nil
	}
}

// strata splits s's sample into its heavy files and the uniform sample's
// other names, each with keys relative to the rules' scope and in key
// order, and gives the files each name of the second stands for.
func (r *Rules) strata(s *Sampler) (heavy, all []sampleItem, others int, expansion float64, err error) {
	heavyKeys := map[string]bool{}
	for _, it := range s.heavy {
		heavyKeys[it.x.Key] = true
	}
	var rest []sampleItem
	for _, it := range s.uniform {
		if !heavyKeys[it.x.Key] {
			rest = append(rest, it)
		}
	}
	if heavy, err = r.relative(s.heavy); err != nil {
		return nil, nil, 0, 0, err
	}
	if all, err = r.relative(slices.Concat(s.heavy, rest)); err != nil {
		return nil, nil, 0, 0, err
	}
	if len(rest) > 0 {
		expansion = float64(s.eligible.Count-int64(len(s.heavy))) / float64(len(rest))
	}
	return heavy, all, len(rest), expansion, nil
}

// Coverage estimates, from a sample s of the rules' scope that s does not
// hold whole, the share of the scope's files that the rows hold, repeated
// folders included, as an estimate's shares are made, with the names
// sampled from the files that are not heavy. Rules learned from another
// sample, such as those an earlier build stored, are measured on the same
// basis as those learned from s, so that the two compare.
func (r *Rules) Coverage(ctx context.Context, s *Sampler) (share float64, uniform int, err error) {
	heavy, all, others, expansion, err := r.strata(s)
	if err != nil {
		return 0, 0, err
	}
	models, _ := r.fresh()
	state, _, err := r.count(ctx, replay(all, false), false, models, nil, nil, uint64(s.files.Count))
	if err != nil {
		return 0, 0, err
	}
	heavyState, _, err := r.count(ctx, replay(heavy, false), false, models, nil, nil, uint64(s.files.Count))
	if err != nil {
		return 0, 0, err
	}
	var files float64
	for i := range state.models {
		h := heavyState.models[i].m.Count
		files += float64(h) + float64(state.models[i].m.Count-h)*expansion
	}
	if s.files.Count == 0 {
		return 0, others, nil
	}
	return min(files/float64(s.files.Count), 1), others, nil
}

// estimate summarizes a scope that s holds a sample of. The heavy files
// are a stratum counted whole, and the uniform sample's other names a
// uniform sample of the remaining eligible files: each name there stands
// for the stratum's files divided by the names sampled from it.
func (r *Rules) estimate(ctx context.Context, s *Sampler) (Summary, error) {
	heavy, all, others, expansion, err := r.strata(s)
	if err != nil {
		return Summary{}, err
	}

	// Both counts read the same rows, which counting leaves as they are.
	models, reasons, distinct := r.leaves()
	state, _, err := r.count(ctx, replay(all, false), false, models, nil, nil, uint64(r.eligible))
	if err != nil {
		return Summary{}, err
	}
	heavyState, _, err := r.count(ctx, replay(heavy, false), false, models, nil, nil, uint64(r.eligible))
	if err != nil {
		return Summary{}, err
	}
	for why := range s.reasons {
		state.reasons[why] = true
	}
	estimateBytes := !s.files.Sizeless() && !s.files.Partial() && s.files.Size > 0 && s.eligible.Size > 0
	var byteExpansion float64
	if estimateBytes {
		var heavyTotalBytes, allTotalBytes int64
		for _, it := range heavy {
			heavyTotalBytes += it.x.Size
		}
		for _, it := range all {
			allTotalBytes += it.x.Size
		}
		sampledRestTotalBytes := allTotalBytes - heavyTotalBytes
		remBytes := s.eligible.Size - heavyTotalBytes
		if remBytes > 0 {
			if sampledRestTotalBytes <= 0 {
				estimateBytes = false
			} else {
				byteExpansion = float64(remBytes) / float64(sampledRestTotalBytes)
			}
		}
	}
	var sumRankBytes float64
	var estTotal int64
	var estOverflow bool
	for i := range state.models {
		t := &state.models[i]
		if t.m.Count == 0 {
			continue
		}
		// A row holds at least the files sampled in it. When sizes are
		// complete and eligible files hold bytes, compute stratified ratio
		// byte estimates (heavy bytes counted 1:1 plus sampled non-heavy bytes
		// scaled to exact remaining eligible bytes) and carry them temporarily
		// in t.m so finish() ranks rows and groups by both files and bytes;
		// Row.Measure is cleared before returning the estimate Summary.
		h := heavyState.models[i].m.Count
		t.files = min(float64(h)+float64(t.m.Count-h)*expansion, float64(s.eligible.Count))
		n := max(int64(math.Round(t.files)), t.m.Count)
		if estimateBytes {
			hb := heavyState.models[i].m.Size
			rb := t.m.Size - hb
			t.bytes = min(max(float64(hb)+float64(rb)*byteExpansion, float64(hb)), float64(s.eligible.Size))
			sumRankBytes += t.bytes
			var estBytes int64
			if t.bytes >= float64(s.eligible.Size) {
				estBytes = s.eligible.Size
			} else {
				estBytes = min(max(int64(math.Round(t.bytes)), hb), s.eligible.Size)
			}
			if estBytes > math.MaxInt64-estTotal {
				estOverflow = true
			} else {
				estTotal += estBytes
			}
			t.m = Measure{Count: n, Size: estBytes}
		} else {
			t.m = Measure{Count: n, Unsized: n}
		}
		// Dates in folder names are read as numbers until a tally of their
		// values says otherwise.
		for j := range t.stats {
			if t.stats[j].dates(t.fields[j]) {
				t.fields[j].Type = "DATE_COMPACT"
			}
		}
		t.members, t.stats, t.equal, t.names = nil, nil, nil, nameSet{}
		// A sample cannot show that a capture the rule leaves free is the
		// same in every file, nor its values.
		fixed := models[i].row.Rule.Fixed
		for j, f := range t.fields {
			if j >= len(fixed) || fixed[j] == "" {
				t.fields[j] = Evidence{Type: f.Type, Name: f.Name, Multiple: true}
			}
		}
	}
	if estimateBytes && estOverflow && sumRankBytes > 0 {
		scale := (float64(s.eligible.Size) / sumRankBytes) * 0.999999
		if scale < 1 {
			for i := range state.models {
				t := &state.models[i]
				if t.m.Count > 0 {
					t.m.Size = int64(math.Floor(float64(t.m.Size) * scale))
				}
			}
		}
	}

	frame := r.frame(false)
	frame.Version = estimateVersion
	frame.Inference.Method = "sample_estimate"
	frame.Total = s.files
	summary, err := finish(frame, nil, state, models, reasons, distinct)
	if err != nil {
		return Summary{}, err
	}

	share := func(files float64) float64 {
		if summary.Total.Count == 0 {
			return 0
		}
		return min(files/float64(summary.Total.Count), 1)
	}
	byteShare := func(bytes float64) float64 {
		if summary.Total.Size == 0 {
			return 0
		}
		return min(min(bytes, float64(s.eligible.Size))/float64(summary.Total.Size), 1)
	}
	var covered, coveredBytes float64
	for _, rows := range [][]Row{summary.Top, summary.Omitted} {
		for i := range rows {
			row := &rows[i]
			row.Share = new(share(row.estimated))
			if estimateBytes {
				row.ByteShare = new(byteShare(row.estimatedBytes))
			}
			row.Measure, row.instance = Measure{}, 0
		}
	}
	for _, row := range summary.Top {
		covered += row.estimated
		if estimateBytes {
			coveredBytes += min(row.estimatedBytes, float64(s.eligible.Size))
		}
	}
	est := &Estimate{
		Eligible: s.eligible.Count,
		Heavy:    int64(len(s.heavy)),
		Uniform:  int64(others),
		Covered:  share(covered),
	}
	if estimateBytes {
		est.CoveredBytes = new(byteShare(coveredBytes))
	}
	summary.Inference.Estimate = est
	if summary.Largest, err = r.largest(s); err != nil {
		return Summary{}, err
	}
	summary.EntriesRead = 0
	summary.Covered, summary.Matched = Shares{}, Measure{}
	summary.Outside = OutsideSummary{Unnamed: s.unnamed, FolderMarkers: s.folderMarkers}
	summary.Folders, summary.FoldersCapped, summary.FolderLayouts, summary.UncoveredBranches = nil, false, nil, nil
	summary.Descriptors, summary.DescriptorFiles = Measure{}, nil
	summary.SharedIdentities = false
	summary.Abstain = false
	return summary, nil
}

// largest returns the Sampler's largest files with keys relative to the
// scope, as a summary shows them: a key that is empty there, or longer
// than an eligible one, without its name. Among files of one size the
// estimate may show others than a count would where some have no name
// (a Sampler bounds omitted order keys at storedKeyBytes+1 full-key bytes
// before stripping r.prefix, whereas a count bounds relative keys).
func (r *Rules) largest(s *Sampler) ([]Example, error) {
	out := make([]largestEntry, 0, len(s.largest))
	for _, x := range s.largest {
		if x.example.Key != "" {
			key, ok := strings.CutPrefix(x.example.Key, r.prefix)
			if !ok {
				return nil, fmt.Errorf("sampled key %q is outside the scope %q", x.example.Key, r.prefix)
			}
			x.example.Key = key
			if key == "" || len(key) > TemplateKeyBytes {
				x.example.Key, x.orderKey, x.example.omitted = "", omitOrderKey(key), digest(key)
			}
		} else if r.prefix != "" {
			key, ok := strings.CutPrefix(x.orderKey, r.prefix)
			if !ok {
				// Only a key truncated inside r.prefix itself (at the full
				// omitOrderKey bound) can be in scope without carrying r.prefix.
				if len(x.orderKey) < storedKeyBytes+1 || !strings.HasPrefix(r.prefix, x.orderKey) {
					return nil, fmt.Errorf("sampled key is outside the scope %q", r.prefix)
				}
				key = ""
			}
			x.orderKey = key
		}
		out = append(out, x)
	}
	slices.SortFunc(out, byLargestSize)
	return largestExamples(out), nil
}

// MarshalJSON encodes a summary. An estimate (Inference.Estimate) gives
// only what it sets, so that no zero stands for a figure. A summary of another
// version says claims_omitted in place of its gaps and combinations
// (ClaimsOmitted).
func (s Summary) MarshalJSON() ([]byte, error) {
	type summary Summary
	if s.Inference.Estimate == nil {
		return json.Marshal(struct {
			summary
			ClaimsOmitted bool `json:"claims_omitted,omitempty"`
		}{summary(s.vetted()), s.ClaimsOmitted()})
	}
	type field struct {
		Position int     `json:"position"`
		Name     *string `json:"name"`
		Type     string  `json:"type"`
	}
	type row struct {
		Rule      *Predicate `json:"rule,omitempty"`
		Template  string     `json:"template"`
		Share     *float64   `json:"estimated_file_share"`
		ByteShare *float64   `json:"estimated_byte_share,omitempty"`
		Group     int        `json:"group"`
		Fields    []field    `json:"fields"`
		Examples  []string   `json:"examples"`
	}
	rows := make([]row, len(s.Top))
	for i, r := range s.Top {
		rows[i] = row{Rule: r.Rule, Template: r.Template, Share: r.Share, ByteShare: r.ByteShare, Group: r.Group, Fields: make([]field, len(r.Fields)), Examples: r.Examples}
		for j, f := range r.Fields {
			rows[i].Fields[j] = field{f.Position, f.Name, f.Type}
		}
	}
	return json.Marshal(struct {
		Scope     string    `json:"scope_mode"`
		Prefix    string    `json:"prefix,omitempty"`
		Version   string    `json:"algorithm_version"`
		Inference Inference `json:"inference"`
		Total     Measure   `json:"descriptive_totals"`
		Distinct  int       `json:"distinct"`
		Top       []row     `json:"top"`
		Largest   []Example `json:"largest_files"`
	}{s.Scope, s.Prefix, s.Version, s.Inference, s.Total, s.Distinct, rows, s.Largest})
}

type tally struct {
	stats []fieldCounter
	equal []capturePair

	m        Measure
	fields   []Evidence
	examples []string
	bag      bags

	// members counts a repeated-folder row's files by member folder.
	members map[string]int64

	// names counts the different names of the row, for renderRow.
	names nameSet

	// files and bytes are an estimate's files and bytes in the row, unrounded;
	// m holds the rounded figures during finish (Rules.Summarize).
	files float64
	bytes float64
}

type capturePair struct {
	first, second int
}

// Only an equal pair on the first path can survive a complete recount.
func (t *tally) checkEquality(dirs []part, leaf []string, fixed []string) {
	if len(fixed) < 2 || t.m.Count > 0 && len(t.equal) == 0 {
		return
	}

	var values [templateMaxFields]string
	n := 0
	for _, dir := range dirs {
		n += copy(values[n:], dir.values)
	}
	copy(values[n:], leaf)

	if t.m.Count == 0 {
		for j, guard := range fixed {
			if guard != "" {
				continue
			}
			for i := range j {
				if fixed[i] == "" && values[i] == values[j] {
					t.equal = append(t.equal, capturePair{i, j})
				}
			}
		}
		return
	}

	t.equal = slices.DeleteFunc(t.equal, func(p capturePair) bool { return values[p.first] != values[p.second] })
}

func join(a, b Evidence) Evidence {
	if a.Type == "" {
		return b
	}
	if a.Type == "SHORT_CODE" && a.Codes != b.Codes {
		a.Codes = joinCodes(a.Codes, b.Codes)
	}
	a.Type = widen(a.Type, b.Type)
	if a.Type != "SHORT_CODE" {
		a.Codes = ""
	}
	a.Multiple = a.Multiple || b.Multiple || a.Complete != b.Complete || a.Min != b.Min || a.Max != b.Max || a.longDigest != b.longDigest
	a.Complete = a.Complete && b.Complete
	if !a.Complete {
		a.Min = ""
		a.Max = ""
		if slices.Compare(b.longDigest[:], a.longDigest[:]) < 0 {
			a.longDigest = b.longDigest
		}
		return a
	}
	if lessValue(b.Min, a.Min) {
		a.Min = b.Min
	}
	if lessValue(a.Max, b.Max) {
		a.Max = b.Max
	}
	return a
}

// includeBytes keeps the byte order alongside number and instant order.
// The fixed-width decimal fast path leaves both nil: seed them from the
// ordinary endpoints as soon as any other spelling joins the field.
func (s *fieldCounter) includeBytes(prev Evidence, lo, hi string) {
	if s.byteMin == nil {
		s.byteMin, s.byteMax = []byte(prev.Min), []byte(prev.Max)
	}
	if lo < string(s.byteMin) {
		s.byteMin = append(s.byteMin[:0], lo...)
	}
	if hi > string(s.byteMax) {
		s.byteMax = append(s.byteMax[:0], hi...)
	}
}

func (t *tally) merge(b *tally) {
	// A lane that counted none has no evidence to hold the others to.
	if b.m.Count == 0 && !b.m.bad {
		return
	}
	if t.m.Count == 0 {
		t.equal = b.equal
	} else {
		t.equal = slices.DeleteFunc(t.equal, func(pair capturePair) bool { return !slices.Contains(b.equal, pair) })
	}

	if t.stats == nil {
		t.stats = b.stats
	} else {
		for i, s := range b.stats {
			t.stats[i].merge(s)
			if t.stats[i].maxWidth > TemplateValueBytes {
				continue
			}
			if s.byteMin != nil {
				t.stats[i].includeBytes(t.fields[i], string(s.byteMin), string(s.byteMax))
			} else {
				t.stats[i].includeBytes(t.fields[i], b.fields[i].Min, b.fields[i].Max)
			}
		}
	}

	t.names.merge(&b.names)
	addM(&t.m, b.m)
	t.files += b.files
	t.bytes += b.bytes
	for member, n := range b.members {
		if t.members == nil {
			t.members = map[string]int64{}
		}
		t.members[member] += n
	}
	for _, s := range b.examples {
		t.examples = example(t.examples, s)
	}
	t.bag.merge(b.bag)
	if t.fields == nil {
		t.fields = slices.Clone(b.fields)
	} else {
		for i, f := range b.fields {
			t.fields[i] = join(t.fields[i], f)
		}
	}
}

var types = [256]string{
	kindHyphenCode:     "SHORT_CODE",
	kindIsolatedDigit:  "COUNTER",
	oneDigit:           "COUNTER",
	kindShortCode:      "SHORT_CODE",
	prefixCode:         "SHORT_CODE",
	upperCode:          "SHORT_CODE",
	kindISOTimestamp:   "ISO_TIMESTAMP",
	kindLocalTimestamp: "LOCAL_TIMESTAMP",
	kindCounter:        "COUNTER",
	kindHexShard:       "HEX_SHARD",
	kindHexID:          "HEX_ID",
	kindCommitHex:      "HEX_ID",
	kindUUID:           "UUID",
	kindYear:           "YEAR",
	kindDateISO:        "DATE_ISO",
	kindDateCompact:    "DATE_COMPACT",
	kindPartition:      "VAR",
	kindCategory:       "CATEGORICAL",
	kindFolderMember:   "VAR",
	kindRelativePath:   "RELATIVE_PATH",
	idKind:             "VAR",
}

// idValueType is the type of a value of an id capture, as the scan would
// type it whole: a hex id where it is one (hexID), a word where it has no
// digit, and a name otherwise. A field of ids takes the type its values
// share (widen), so that ids that are all hex show as hex ids do.
func idValueType(v string) string {
	switch {
	case hexID(v):
		return "HEX_ID"
	case !strings.ContainsAny(v, "0123456789"):
		return "CATEGORICAL"
	}
	return "VAR"
}

// partitionValueType types a Hive key=value partition's value: an ISO date
// (YYYY-MM-DD), compact date (YYYYMMDD), or decimal integer counter when every
// observed value matches that format, widening back to VAR on any mixed value.
func partitionValueType(v string) string {
	if validDate(v) {
		if len(v) == 10 {
			return "DATE_ISO"
		}
		return "DATE_COMPACT"
	}
	if len(v) <= TemplateValueBytes && digits(v) {
		return "COUNTER"
	}
	return "VAR"
}

func observeFields(t *tally, parts []part, idx int) {
	for _, p := range parts {
		shape := p.shape
		for _, v := range p.values {
			i := strings.IndexByte(shape, 0)
			typ := types[shape[i+1]]
			switch shape[i+1] {
			case idKind:
				typ = idValueType(v)
			case kindPartition:
				typ = partitionValueType(v)
			}
			if idx < len(t.fields) && shape[i+1] == kindCounter && (t.stats == nil || t.stats[idx].byteMin == nil) {
				f := &t.fields[idx]
				if f.Complete && typ == f.Type && len(v) == len(f.Min) && len(v) == len(f.Max) {
					f.Multiple = f.Multiple || v != f.Min
					if v < f.Min {
						f.Min = strings.Clone(v)
					}
					if v > f.Max {
						f.Max = strings.Clone(v)
					}
					idx++
					shape = shape[i+2:]
					continue
				}
			}
			f := constant(v, typ)
			if t.stats != nil && typ == "COUNTER" && !f.Complete {
				f = Evidence{Type: typ, Complete: true, Min: v, Max: v}
			}
			if shape[i+1] == kindPartition {
				n := strings.TrimSuffix(shape[:i], "=")
				f.Name = &n
			}
			if idx == len(t.fields) {
				if f.Complete {
					f.Min = strings.Clone(v)
					f.Max = f.Min
				}
				t.fields = append(t.fields, f)
			} else {
				prev := t.fields[idx]
				next := join(prev, f)
				if t.stats != nil && next.Complete && len(v) <= TemplateValueBytes {
					t.stats[idx].includeBytes(prev, v, v)
				}
				if next.Min != prev.Min {
					next.Min = strings.Clone(next.Min)
				}
				if next.Max != prev.Max {
					next.Max = strings.Clone(next.Max)
				}
				t.fields[idx] = next
			}
			idx++
			shape = shape[i+2:]
		}
	}
}

// A blank list after overflow stays blank on every later merge.
func joinCodes(a, b string) string {
	if a == "" || b == "" {
		return ""
	}
	v := strings.Split(a+","+b, ",")
	slices.Sort(v)
	v = slices.Compact(v)
	if len(v) > 4 {
		return ""
	}
	return strings.Join(v, ",")
}

func constant(v, typ string) Evidence {
	if typ == "DATE_ISO" && strings.Contains(v, "T") {
		typ = "TIMESTAMP_TEXT"
	}
	if typ == "SHORT_CODE" {
		return Evidence{Type: typ, Min: v, Max: v, Complete: true, Codes: strings.Clone(v)}
	}
	if len(v) > TemplateValueBytes {
		return Evidence{Type: typ, longDigest: sha256.Sum256([]byte(v))}
	}
	return Evidence{Type: typ, Min: v, Max: v, Complete: true}
}

func widen(a, b string) string {
	if a == b {
		return a
	}
	numeric := func(t string) bool { return t == "COUNTER" || t == "YEAR" || t == "DATE_COMPACT" || t == "HEX_ID" }
	if numeric(a) && numeric(b) {
		if a == "HEX_ID" || b == "HEX_ID" {
			return "HEX_ID"
		}
		return "COUNTER"
	}
	return "VAR"
}
