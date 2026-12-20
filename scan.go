// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import (
	"errors"
	"io/fs"
	"iter"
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

// FromSlice returns a replayable [Scan] over a slice of weighted [Example]
// entries.
func FromSlice(entries []Example) Scan {
	return func(yield func(string, int64) error) error {
		for _, e := range entries {
			if err := yield(e.Key, e.Size); err != nil {
				return err
			}
		}
		return nil
	}
}

// FromSeq adapts a replayable Go iterator factory into a [Scan]. Because
// [Compute] reads the input twice (discovery sample, then exact recount), seq
// is called once per pass and must yield the same entries in deterministic
// order. Passing a nil factory returns a Scan that errors on call.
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
