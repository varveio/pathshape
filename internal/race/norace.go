// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

//go:build !race

// Package race reports whether the race detector is enabled in the current build.
package race

// Enabled is false when built without -race.
const Enabled = false
