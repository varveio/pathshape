// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import (
	"cmp"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/varveio/pathshape/internal/termtext"
)

var capReasonDescriptions = map[string]string{
	"sample_limit":         "input exceeded the discovery sample cap (65,536 eligible names); discovery ran on a deterministic bottom-k sample plus largest files",
	"model_limit":          "discovered candidate families exceeded the retained rule cap; lower-ranked families were omitted",
	"folder_sibling_limit": "more than 512 unclustered heavy sibling folders under one parent; pairwise folder clustering stayed bounded at 512 candidates",
	"folder_work_limit":    "repeated-folder search hit its deterministic work budget",
	"ambiguous_title":      "multiple candidate families produced the same display title; only the highest-ranked family per title was kept",
	"folder_rules_dropped": "a file matched both a repeated-folder rule and a file-name rule, so repeated folders were left out",
	"folder_overlap":       "entries overlapped across multiple folders (hard-link or mount boundary accounting)",
}

// WriteExplain writes a human-readable diagnostic report explaining how
// pathshape summarized, capped, selected, or abstained on s. It inspects the
// returned Summary without imposing overhead on normal discovery or counting.
func WriteExplain(w io.Writer, s Summary, label string) error {
	note := s.omittedClaims()
	s = s.vetted()
	var b strings.Builder

	fmt.Fprintf(&b, "Explain: %s\n", terminal(label))
	fmt.Fprintf(&b, "  Algorithm: %s\n", cmp.Or(terminal(s.Version), "unknown"))
	if note != "" {
		fmt.Fprintf(&b, "  %s\n", note)
	}
	method := s.Inference.Method
	if method == "" {
		method = "unknown"
	}
	sampleSize := int64(0)
	if s.Inference.SampleSize != nil {
		sampleSize = *s.Inference.SampleSize
	}
	fmt.Fprintf(&b, "  Inference: method=%s, sample=%s, total_files=%s", method, count(sampleSize), count(s.Total.Count))
	if !s.Total.Sizeless() {
		fmt.Fprintf(&b, ", total_size=%s", sizeText(s.Total.Size))
		if s.Total.Unsized > 0 {
			fmt.Fprintf(&b, " (%s unsized)", count(s.Total.Unsized))
		}
	} else if s.Total.Count > 0 {
		b.WriteString(", total_size=unknown")
	}
	b.WriteByte('\n')

	if len(s.Inference.Reasons) == 0 {
		b.WriteString("  Caps: none (capped=false)\n")
	} else {
		fmt.Fprintf(&b, "  Caps: capped=%v (%s)\n", s.Inference.Capped, strings.Join(s.Inference.Reasons, ", "))
		for _, reason := range s.Inference.Reasons {
			if desc, ok := capReasonDescriptions[reason]; ok {
				fmt.Fprintf(&b, "    - %s: %s\n", reason, desc)
			} else {
				fmt.Fprintf(&b, "    - %s\n", reason)
			}
		}
	}

	b.WriteString("  Decision: ")
	switch {
	case s.Inference.Estimate != nil:
		est := s.Inference.Estimate
		if est.CoveredBytes != nil {
			fmt.Fprintf(&b, "estimated from incomplete sample (eligible=%s, heavy=%s, uniform=%s, est_file_coverage=%s, est_byte_coverage=%s)\n",
				count(est.Eligible), count(est.Heavy), count(est.Uniform), formatEstimateShare(est.Covered), formatEstimateShare(*est.CoveredBytes))
		} else {
			fmt.Fprintf(&b, "estimated from incomplete sample (eligible=%s, heavy=%s, uniform=%s, est_file_coverage=%s)\n",
				count(est.Eligible), count(est.Heavy), count(est.Uniform), formatEstimateShare(est.Covered))
		}
	case s.Total.Count == 0:
		b.WriteString("empty scope (0 files)\n")
	case s.Abstain:
		filePct := share(s.Matched.Count, s.Total.Count)
		markerNote := ""
		if s.Outside.FolderMarkers > 0 {
			markerNote = fmt.Sprintf(", excluding %s zero-byte folder markers", count(s.Outside.FolderMarkers))
		}
		if !s.Total.Sizeless() && s.Total.Size > 0 {
			bytePct := byteShare(s.Matched, s.Total)
			fmt.Fprintf(&b, "abstained (matched %s of files [need >=50%%%s] and %s of bytes [need >=25%%]; showing folders by default)\n", filePct, markerNote, bytePct)
		} else {
			fmt.Fprintf(&b, "abstained (matched %s of files [need >=50%%%s]; showing folders by default)\n", filePct, markerNote)
		}
	default:
		filePct := share(s.Matched.Count, s.Total.Count)
		markerNote := ""
		if s.Outside.FolderMarkers > 0 {
			markerNote = fmt.Sprintf(" (excluding %s zero-byte folder markers from abstention)", count(s.Outside.FolderMarkers))
		}
		if !s.Total.Sizeless() && s.Total.Size > 0 {
			fmt.Fprintf(&b, "summarized (%d groups cover %s of files and %s of bytes)%s\n",
				len(tableGroups(s.Top)), filePct, byteShare(s.Matched, s.Total), markerNote)
		} else {
			fmt.Fprintf(&b, "summarized (%d groups cover %s of files)%s\n", len(tableGroups(s.Top)), filePct, markerNote)
		}
	}

	groups := tableGroups(s.Top)
	if len(groups) == 0 {
		b.WriteString("  Selected groups: none\n")
	} else {
		fmt.Fprintf(&b, "  Selected groups (%d):\n", len(groups))
		for gi, g := range groups {
			if s.Inference.Estimate != nil {
				var gShare, gByteShare float64
				hasBytes := false
				for _, row := range g.rows {
					if row.Share != nil {
						gShare += *row.Share
					}
					if row.ByteShare != nil {
						gByteShare += *row.ByteShare
						hasBytes = true
					}
				}
				if hasBytes {
					fmt.Fprintf(&b, "    %d. %s  [%s files, %s bytes est]\n", gi+1, g.title, formatEstimateShare(min(gShare, 1)), formatEstimateShare(min(gByteShare, 1)))
				} else {
					fmt.Fprintf(&b, "    %d. %s  [%s est]\n", gi+1, g.title, formatEstimateShare(min(gShare, 1)))
				}
			} else {
				sz := "unknown"
				if !g.measure.Sizeless() {
					sz = sizeText(g.measure.Size)
				}
				fmt.Fprintf(&b, "    %d. %s  [%s · %s · %s of files]\n",
					gi+1, g.title, files(g.measure.Count), sz, share(g.measure.Count, s.Total.Count))
			}
			for _, row := range g.rows {
				writeExplainRule(&b, row)
			}
		}
	}

	if len(s.Omitted) > 0 {
		fmt.Fprintf(&b, "  Omitted patterns (%d discovered beyond top-%d display limit):\n", len(s.Omitted), TemplateMaxRows)
		for _, row := range s.Omitted {
			if s.Inference.Estimate != nil && row.Share != nil {
				if row.ByteShare != nil {
					fmt.Fprintf(&b, "    - %s  [%s files, %s bytes est]\n", printedPattern(row.Display()), formatEstimateShare(*row.Share), formatEstimateShare(*row.ByteShare))
				} else {
					fmt.Fprintf(&b, "    - %s  [%s est]\n", printedPattern(row.Display()), formatEstimateShare(*row.Share))
				}
			} else {
				fmt.Fprintf(&b, "    - %s  [%s]\n", printedPattern(row.Display()), files(row.Measure.Count))
			}
		}
	}

	if s.Inference.Estimate == nil && s.Total.Count > 0 {
		outSz := "unknown"
		if !s.Outside.Measure.Sizeless() {
			outSz = sizeText(s.Outside.Measure.Size)
		}
		fmt.Fprintf(&b, "  Outside: %s · %s", files(s.Outside.Measure.Count), outSz)
		if s.Outside.Unnamed > 0 {
			fmt.Fprintf(&b, " (%s empty/invalid/folder-marker)", count(s.Outside.Unnamed))
		}
		if s.Outside.Skipped > 0 {
			fmt.Fprintf(&b, " (%s not compared: over the length or depth limit, or not a file name)", count(s.Outside.Skipped))
		}
		b.WriteByte('\n')
		if len(s.UncoveredBranches) > 0 {
			b.WriteString("  Top uncovered branches:\n")
			for _, br := range s.UncoveredBranches[:min(5, len(s.UncoveredBranches))] {
				fmt.Fprintf(&b, "    - %s/  [%s · %s outside]\n", termtext.Path(br.Name), files(br.Total.Count), sizeText(br.UnexplainedBytes))
			}
		}
	}

	_, err := io.WriteString(w, b.String())
	return err
}

func writeExplainRule(b *strings.Builder, row Row) {
	if row.Rule == nil {
		return
	}
	switch {
	case row.Rule.Folder != nil:
		f := row.Rule.Folder
		mode := fmt.Sprintf("closed allowlist (%d members)", len(f.Names))
		if f.Open {
			mode = fmt.Sprintf("open sibling matching (%d excluded)", len(f.Exclude))
		}
		fmt.Fprintf(b, "       rule: repeated-folder (%s, %d tails", mode, len(f.Tails))
		if f.Key != "" {
			fmt.Fprintf(b, ", key=%s", termtext.Name(f.Key))
		}
		b.WriteString(")\n")
	default:
		alts := len(row.Rule.Alternatives)
		if alts > 0 {
			fmt.Fprintf(b, "       rule: leaf (%d segments, %d alternative paths)\n", len(row.Rule.Segments), alts)
		} else {
			fmt.Fprintf(b, "       rule: leaf (%d segments)\n", len(row.Rule.Segments))
		}
	}
	if words := combinationWords(row, "", ""); words != "" {
		fmt.Fprintf(b, "       combinations: %s\n", words)
	}
	for i, f := range row.Fields {
		var parts []string
		parts = append(parts, f.Type)
		if f.Name != nil && *f.Name != "" {
			parts = append(parts, "key="+termtext.Name(*f.Name))
		}
		if f.SameAsField > 0 {
			parts = append(parts, fmt.Sprintf("same_as=#%d", f.SameAsField))
		}
		if f.Statistics != nil {
			st := f.Statistics
			switch {
			case st.MoreThan > 0:
				parts = append(parts, fmt.Sprintf(">%d distinct", st.MoreThan))
			case st.Distinct > 0:
				parts = append(parts, fmt.Sprintf("%d distinct", st.Distinct))
			}
			if st.DistinctNumbers > 0 {
				parts = append(parts, fmt.Sprintf("%d numbers", st.DistinctNumbers))
			}
			if st.Range != "" {
				if st.Missing != nil && *st.Missing > 0 {
					parts = append(parts, fmt.Sprintf("range=%s (%d missing)", st.Range, *st.Missing))
				} else {
					parts = append(parts, "range="+st.Range)
				}
			}
		}
		if f.Complete && f.Min != "" {
			if f.Min == f.Max {
				parts = append(parts, "val="+termtext.Name(f.Min))
			} else {
				parts = append(parts, fmt.Sprintf("span=%s..%s", termtext.Name(f.Min), termtext.Name(f.Max)))
			}
		}
		fmt.Fprintf(b, "       field #%d: %s\n", i+1, strings.Join(parts, ", "))
	}
	if slices.ContainsFunc(row.Rule.Fixed, func(v string) bool { return v != "" }) {
		var pinned []string
		for i, v := range row.Rule.Fixed {
			if v != "" {
				pinned = append(pinned, fmt.Sprintf("#%d=%s", i+1, termtext.Name(v)))
			}
		}
		fmt.Fprintf(b, "       pinned literals: %s\n", strings.Join(pinned, ", "))
	}
}
