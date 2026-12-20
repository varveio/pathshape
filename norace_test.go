// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

//go:build !race

package pathshape

// raceEnabled reports a build with the race detector, whose timing tests skip.
const raceEnabled = false
