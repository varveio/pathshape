// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import "strings"

type folderClaim struct {
	index int
	rule  *FolderRule
}

// Matcher classifies paths into the exact row (0-based index into Summary.Top)
// or displayed pattern group (1-based Row.Group) that owns them under the
// Summary's claim order, omitted rules, and repeated-folder priority.
//
// Build one with [Summary.Matcher]. A Matcher is immutable and safe for
// concurrent use.
type Matcher struct {
	predicates []*Predicate
	folders    []folderClaim
	claims     []claim
	topLen     int
	groups     []int
	groupCount int
}

// Matcher compiles the ownership rules of s into a reusable classifier that
// reproduces the exact row and group assignment of s.Top and s.Outside,
// including claim priority, omitted rules, and repeated-folder fallback.
func (s Summary) Matcher() *Matcher {
	predicates := make([]*Predicate, 0, len(s.Top)+len(s.hidden))
	for _, row := range s.Top {
		predicates = append(predicates, clonePredicate(row.Rule))
	}
	for _, h := range s.hidden {
		predicates = append(predicates, clonePredicate(h))
	}

	var folders []folderClaim
	leafPreds := make([]*Predicate, len(predicates))
	for i, p := range predicates {
		if p == nil {
			continue
		}
		if p.Folder != nil {
			// Warm FolderRule internal lookup tables before concurrent calls.
			_, _, _ = p.Folder.match("")
			folders = append(folders, folderClaim{index: i, rule: p.Folder})
			continue
		}
		leafPreds[i] = p
	}

	// Build leaf claims while preserving indices into predicates.
	var leafClaims []claim
	if len(leafPreds) > 0 {
		var dense []*Predicate
		var denseIndex []int
		for i, p := range leafPreds {
			if p != nil {
				dense = append(dense, p)
				denseIndex = append(denseIndex, i)
			}
		}
		leafClaims = claimOrder(dense)
		for i := range leafClaims {
			leafClaims[i].index = denseIndex[leafClaims[i].index]
		}
	}

	groups := make([]int, len(s.Top))
	groupCount := 0
	if len(s.Top) > 0 && s.Top[0].Group == 0 {
		for g, idxs := range rowGroups(s.Top) {
			num := g + 1
			for _, idx := range idxs {
				groups[idx] = num
			}
			groupCount = num
		}
	} else {
		for i, row := range s.Top {
			groups[i] = row.Group
			if row.Group > groupCount {
				groupCount = row.Group
			}
		}
	}

	return &Matcher{
		predicates: predicates,
		folders:    folders,
		claims:     leafClaims,
		topLen:     len(s.Top),
		groups:     groups,
		groupCount: groupCount,
	}
}

// Groups returns the number of displayed pattern groups in the Summary (1..Groups).
func (m *Matcher) Groups() int {
	if m == nil {
		return 0
	}
	return m.groupCount
}

// MatchRow returns the 0-based index into Summary.Top that owns (key, size),
// or -1 if the entry falls in Summary.Outside (including ineligible keys and
// keys claimed by omitted rules). Key must be scope-relative (with any
// Rules.Prefix already stripped).
func (m *Matcher) MatchRow(key string, size int64) int {
	if m == nil {
		return -1
	}
	if _, ok := eligible(key, size); !ok {
		return -1
	}
	for _, f := range m.folders {
		if _, _, ok := f.rule.match(key); ok {
			if f.index >= m.topLen {
				return -1
			}
			return f.index
		}
	}
	if len(m.claims) == 0 {
		return -1
	}
	ps := splitPath(key)
	raw := strings.Split(key, "/")
	for _, c := range m.claims {
		if m.predicates[c.index].matchPath(c.path, ps, raw) {
			if c.index >= m.topLen {
				return -1
			}
			return c.index
		}
	}
	return -1
}

// MatchGroup returns the 1-based displayed group number (Row.Group, matching
// the order shown by WriteTable) that owns (key, size), or 0 if the entry
// falls in Summary.Outside. Key must be scope-relative.
func (m *Matcher) MatchGroup(key string, size int64) int {
	row := m.MatchRow(key, size)
	if row < 0 {
		return 0
	}
	return m.groups[row]
}
