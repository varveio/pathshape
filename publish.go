// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"
)

// immediateFolders sets the folders of the scope's children that
// have a name to show, the first folderCap names, and returns those that a
// route matched a file in, each with the files of each route under it, and of all
// folders the branches, which hold a twentieth of the scope's bytes or more,
// wherever their names sort.
func (r *Summary) immediateFolders(children []ScopeFolder, state *laneState, reasons map[string]bool) (matched, branches map[string]*branchTally) {
	folders := names{}
	matched, branches = map[string]*branchTally{}, map[string]*branchTally{}
	var soleObject bool
	for _, child := range children {
		name := strings.TrimSuffix(child.Label, "/")
		if len(name) > TemplateKeyBytes || !utf8.ValidString(name) {
			continue
		}
		soleObject = soleObject || child.SoleObject
		m := child.Measure
		r.FoldersCapped = folders.add(NamedMeasure{Name: name, Nearest: name, Kind: "folder", Measure: m}, folderCap) || r.FoldersCapped
		branch := &branchTally{total: m, nonFiles: child.NonFiles.Size}
		routes := state.folders.of[name]
		if routes != nil {
			branch.matched = routes.matched
			matched[name] = branch
		}
		// A folder whose routes a capped count left out is no branch to
		// name: nothing says what its rows hold.
		if branch.notable(r.Total.Size) && (routes != nil || !state.folders.capped) {
			branches[name] = branch
		}
	}
	r.Folders = folders.list(folderCap, rankByCountThenBytes)
	r.FoldersCapped = r.FoldersCapped || state.folders.capped

	// Direct counts the object of a folder that holds only the object at
	// its own key. Where folders are capped, a remainder that subtracts
	// direct and the folders shown would count it twice.
	if r.FoldersCapped && soleObject {
		reasons[folderOverlap] = true
	}
	return matched, branches
}

func publishRows(r *Summary, state *laneState, folders, branches map[string]*branchTally, models []*model, reasons map[string]bool) error {
	order := rankRows(models, r.Total)
	var indexes, dropped []int
	seen := map[string]bool{}
	for _, i := range order {
		title := models[i].row.Template
		if seen[title] {
			reasons["ambiguous_title"] = true
			dropped = append(dropped, i)
		} else {
			seen[title] = true
			indexes = append(indexes, i)
		}
	}
	if len(dropped) > 0 {
		// Rank the rows left again: one left out before the last slots
		// by files moves their boundary with the slots by share. The
		// rows are published in that order, those left out last.
		kept := make([]*model, len(indexes))
		for j, i := range indexes {
			kept[j] = models[i]
		}
		previous := indexes
		indexes = make([]int, len(previous))
		for j, k := range rankRows(kept, r.Total) {
			indexes[j] = previous[k]
		}
		order = slices.Concat(indexes, dropped)
	}
	candidates := make([]Row, len(indexes))
	for j, i := range indexes {
		candidates[j] = models[i].row
	}
	groups := rowGroups(candidates)
	if len(groups) > TemplateMaxRows {
		reasons["model_limit"] = true
	}
	groupOf := make([]int, len(models))
	for i := range groupOf {
		groupOf[i] = -1
	}
	selected := selectGroups(groups, candidates, indexes, branches, r.Total)
	measures := make(map[int]Measure, len(selected))
	for _, group := range selected {
		for _, j := range group {
			measures[group[0]] = plus(measures[group[0]], candidates[j].Measure)
		}
	}
	slices.SortFunc(selected, func(a, b []int) int {
		return cmp.Or(largestFirst(r.Total)(measures[a[0]], measures[b[0]]), cmp.Compare(a[0], b[0]))
	})
	for g, group := range selected {
		for _, j := range group {
			groupOf[indexes[j]] = g
		}
	}

	candidate := make([]bool, len(models))
	for _, i := range indexes {
		candidate[i] = true
	}

	var covered Measure
	var shown []int
	for _, i := range order {
		m := models[i]
		if m.row.Measure.bad {
			return errors.New("row measure overflow")
		}
		if groupOf[i] < 0 {
			r.hidden = append(r.hidden, m.row.Rule)
			addM(&state.loose.m, m.group.m)
			state.loose.bag.merge(m.group.bag)
			if candidate[i] {
				r.Omitted = append(r.Omitted, m.row)
			}
			continue
		}
		shown = append(shown, i)
		addM(&covered, m.row.Measure)
	}
	// The groups in the order they are printed, and the rows of each as ranked.
	slices.SortStableFunc(shown, func(a, b int) int { return cmp.Compare(groupOf[a], groupOf[b]) })
	for _, i := range shown {
		row := models[i].row
		row.Group = groupOf[i] + 1
		r.Top = append(r.Top, row)
	}
	if state.loose.m.bad {
		return errors.New("outside measure overflow")
	}
	finishSummary(r, state, covered, reasons)
	displayed := shown
	if r.Abstain {
		displayed = nil
		if i := r.StandaloneFamily(); i >= 0 {
			displayed = shown[i : i+1]
		}
	}
	r.UncoveredBranches = branchHints(r.Total, branches, displayed, r.OnDisk)
	r.NextPrefix = nextPrefix(r, state, folders, shown, models)
	if r.Abstain {
		r.FolderLayouts = map[string]bool{}
		for _, f := range r.Folders {
			var saved int64
			if routes := state.folders.of[f.Name]; routes != nil {
				for _, i := range shown {
					saved += repeatsWithin(models[i].row, routes.matched.of(i))
				}
			}
			r.FolderLayouts[f.Name] = saved > 0 && saved >= f.Measure.Count/2+f.Measure.Count%2
		}
	}
	return nil
}

// nextPrefix is the folder to look at next, by its path in the scope with a
// slash at the end, or empty where none would show more: the folder with the
// most bytes, or the most files where a size is unknown, that the patterns a
// report prints leave out, among those where at least half of the files left out
// have names that repeat. These are in patterns that the answer found and the
// report does not print; in any other folder a report would print the same
// patterns again, or none. A report prints every row of Top, and the first
// fallbackGroups groups where the answer abstains. Where it does not, a folder
// with less than a twentieth of the scope left out is not worth a look.
//
// The folders are the immediate ones, unless nearly all that is left out is in
// one folder further down (Rules.deepest): then they are that one's folders, and
// else it is that folder itself.
func nextPrefix(r *Summary, state *laneState, folders map[string]*branchTally, shown []int, models []*model) string {
	printed := map[int]bool{}
	var said Measure
	left := r.Outside.Measure
	for j, i := range shown {
		if m := models[i].row.Measure; !r.Abstain || r.Top[j].Group <= fallbackGroups {
			printed[i] = true
			addM(&said, m)
		} else {
			addM(&left, m)
		}
	}
	weigh := weight(r.Total)

	// more is how much of a folder's files the report leaves out, or 0 where
	// a report of the folder would show no more.
	more := func(files Measure, matched routeMeasures) int64 {
		var repeated int64
		var here Measure
		for _, x := range matched {
			if printed[x.route] {
				addM(&here, x.m)
			} else {
				repeated += repeatsWithin(models[x.route].row, x.m)
			}
		}
		out := Measure{Count: files.Count - here.Count, Size: files.Size - here.Size}
		again := nearlyAll(files.Count, r.Total.Count) && nearlyAll(here.Count, said.Count)
		if repeated == 0 || !atLeast(repeated, out.Count, 2) || again || !r.Abstain && !atLeast(weigh(out), weigh(r.Total), branchSlots) {
			return 0
		}
		return weigh(out)
	}
	best, most := "", int64(0)
	offer := func(prefix string, amount int64) {
		if amount > most || amount == most && amount > 0 && prefix < best {
			best, most = prefix, amount
		}
	}

	all := state.deepAll
	out := all.files
	for _, x := range all.matched {
		if printed[x.route] {
			out.Count -= x.m.Count
			out.Size -= x.m.Size
		}
	}
	if weigh(out) > 0 && nearlyAll(weigh(out), weigh(left)) {
		for name, folder := range state.deep.of {
			offer(state.deepest+name+"/", more(folder.files, folder.matched))
		}
		if best == "" {
			offer(state.deepest, more(all.files, all.matched))
		}
		return best
	}
	for name, b := range folders {
		offer(name+"/", more(Measure{Count: b.total.Count, Size: b.total.Size - b.nonFiles}, b.matched))
	}
	return best
}

// weight is how the files of a scope of measure total are weighed: by their
// bytes, or by their number where the size of one is unknown.
func weight(total Measure) func(Measure) int64 {
	if knownBytes(total) && !total.Partial() {
		return func(m Measure) int64 { return m.Size }
	}
	return func(m Measure) int64 { return m.Count }
}

// nearlyAll reports whether part is more than 19 twentieths of whole, or all.
func nearlyAll(part, whole int64) bool {
	return part >= whole || !atLeast(whole-part, whole, branchSlots)
}

// repeatsWithin is what the files of row under one immediate folder, of measure
// m, repeat there.
func repeatsWithin(row Row, m Measure) int64 {
	switch {
	case row.instance == 0:
		return max(0, m.Count-1)
	case row.Rule.Folder.Parent != "":
		// A repeated folder below the scope is in one folder of it.
		return max(0, m.Count-row.instance)
	}
	return 0
}

// abstains reports whether rows that cover covered and repeat repeated
// (repeats) leave the scope unsummed: they repeat fewer than half of its
// non-marker files, or cover less than a quarter of its known bytes. Zero-byte
// trailing-slash folder markers (folderMarkers) stay in Total and Outside but
// do not inflate the abstention denominator. Where its files hold no bytes
// (filesHoldBytes), the files alone decide.
func abstains(total, others, covered Measure, repeated, folderMarkers int64) bool {
	effective := max(0, total.Count-folderMarkers)
	return effective == 0 || repeated < effective/2+effective%2 ||
		filesHoldBytes(total, others) && !total.Sizeless() && !covered.Sizeless() && covered.Size < total.Size/4+min(total.Size%4, 1)
}

func finishSummary(r *Summary, state *laneState, covered Measure, reasons map[string]bool) {
	r.Matched = covered
	r.Outside = OutsideSummary{
		Measure:       state.loose.m,
		Unnamed:       state.unnamed,
		Skipped:       state.skipped,
		FolderMarkers: state.folderMarkers,
		Sample:        state.loose.bag.list(),
	}

	// Each name has one owner. Filesystem identities can have names in
	// several rows or in both a row and the remainder.
	unassigned := r.Total.Count - r.Outside.Measure.Count
	for _, row := range r.Top {
		if row.Measure.Count > unassigned {
			r.SharedIdentities = true
			break
		}
		unassigned -= row.Measure.Count
	}

	r.Descriptors = state.descriptor
	r.DescriptorFiles = state.descs.list(8, rankByName)
	r.Largest = largestExamples(state.largest)
	if r.Total.Count > 0 {
		r.Covered.Count = float64(covered.Count) / float64(r.Total.Count)
	}
	if r.Total.Size > 0 {
		r.Covered.Size = float64(covered.Size) / float64(r.Total.Size)
	}
	r.Covered.unknown = r.Total.Partial()
	var repeated int64
	for _, row := range r.Top {
		repeated += repeats(row)
	}
	r.Abstain = abstains(r.Total, r.Others, covered, repeated, state.folderMarkers)
	r.Inference.Reasons = []string{}
	for why := range reasons {
		r.Inference.Reasons = append(r.Inference.Reasons, why)
	}
	slices.Sort(r.Inference.Reasons)
	r.Inference.Capped = len(reasons) > 0
}
