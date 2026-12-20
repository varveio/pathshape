# Architecture

pathshape separates **pattern discovery** (heuristics over a bounded sample) from **accounting** (exact, deterministic recount against frozen predicates). A heuristic can influence which patterns are proposed, never how many files or bytes a pattern holds.

## Two-pass execution model

```text
Listing (directory walk, file, stdin, or parallel shards)
  │
  ├─ Pass 1: Sample up to InferenceSampleK (65,536) eligible paths
  │          + up to 32 largest files (heavySlots)
  │          → Learn frozen Rules (at most FrozenRouteLimit = 50 routes)
  │
  └─ Pass 2: Replay every path against frozen Rules in deterministic claimOrder
             → Each file matches at most one row
             → Rank top TemplateMaxRows (15) groups; count everything else in Outside
```

## Four-layer engine

| Layer | Responsibility | Key files |
| --- | --- | --- |
| 1. Lexical tokenizer | Splits one path segment into literal runs and fixed or provisional captures without inspecting siblings. | [tokens.go](../tokens.go), [vocabulary.go](../vocabulary.go) |
| 2. Sibling corroboration and discovery | Evaluates all sampled siblings together to decide which provisional captures genuinely vary and to find repeated folder subtrees. Uncorroborated captures stay literal. | [discover.go](../discover.go), [token_reading.go](../token_reading.go), [folders.go](../folders.go), [learn.go](../learn.go) |
| 3. Exact recount and aggregation | Applies frozen `Rules` in `claimOrder` over single or sharded streams, maintaining exact counts, bytes, bounded field bitmaps, and folder totals. | [rules.go](../rules.go), [recount.go](../recount.go), [count.go](../count.go), [fields.go](../fields.go), [scope_tally.go](../scope_tally.go) |
| 4. Presentation and wire encoding | Groups sidecar suffixes, formats human-readable templates, escapes untrusted terminal text, and encodes versioned JSON `Rules`. | [output.go](../output.go), [render.go](../render.go), [table.go](../table.go), [rules_json.go](../rules_json.go) |

### Layer 1: Lexical tokenizer

Each segment (directory name or file stem) is scanned independently into fixed captures and provisional captures:

- **Fixed captures:** ISO dates (`YYYY-MM-DD`, compact `YYYYMMDD`), timestamps (including pre-1900 historical archives), UUIDs, multi-digit numbers, digits ending a short stem (`v1`, `chr1`), paired numbers (`1_1.bin`), `key=value` Hive-style partitions, and hexadecimal IDs containing at least one digit.
- **Provisional captures:**
  - `prefixCode` — 2–4 uppercase letters directly before 4+ digits (for example `HG00096`, `ERR3239276`). Checked before `{hex}` so hex-alphabet prefixes like `CA0103040` or `AE000041196` do not split a family.
  - `upperCode` — 3 uppercase ASCII letters (for example `CEU`, `YRI`, `CUR`, `PRO`).
  - `oneDigit` — an isolated single digit.

### Layer 2: Sibling corroboration and discovery

Provisional captures never open on a single file. Layer 2 inspects all sampled siblings together:

- **`prefixEvidence`:** Opens a `prefixCode` slot by breadth (at least 3 distinct prefixes with at least 2 distinct counters each) or by depth (at least 2 distinct prefixes with at least 4 distinct counters each). This merges families like `{HG,NA}{00096..21144}` and `{ERR,SRR}{…}` while keeping unrelated pairs like `DOCS0001`/`TODO0001` separate.
- **`codeEvidence`:** Opens a 3-letter `upperCode` slot across siblings when at least 6 distinct codes appear, or at least 3 distinct codes with at least 2 repeated codes; on hyphenated `'e'` tokens it also requires at least 80% uppercase dominance (`upperFiles >= 4*otherFiles`), measured across all files regardless of arrival order. Under a single parent with an anchor capture, `siblingCodes` opens a two-code pair when each code has at least 4 files (`pairEvidenceMin = 4`).
- **`digitEvidence`:** Opens a single-digit slot when a sibling has a wider number at the same position (`1/` beside `10/`) or when at least 3 single-digit siblings share a relative shape.
- **`idFamilies`:** Detects opaque fixed-width identifiers (such as Crockford Base32 or mixed alphanumeric IDs) across 5+ values of uniform width where at least half contain a digit, recording `id_widths` in the rule so mixed widths stay separate.
- **`withFolders`:** Detects repeated folder subtrees with similar internal layouts and admits them ahead of leaf rules in `claimOrder`.

Discovery counts the sample against candidate rules in `claimOrder` (`claimSample`) and backs off any ID group whose resulting rows own too few distinct IDs (bounded by `claimRounds`).

### Layer 3: Exact recount and aggregation

Once frozen, `Rules` are immutable and thread-safe:

- **Deterministic ownership:** Every path is matched in `claimOrder` (repeated-folder rules first, then leaf rules by specificity and canonical key). Each path increments at most one row.
- **Parallel sharding:** `CountLane` accumulates row counts, bounded field statistics, descriptor files, and largest files locally per worker, while `ScopeTally` tracks scope totals, direct files, and immediate folder totals. `Count.Fold` and `ScopeTally.Merge` combine shards commutatively and associatively.
- **Abstention:** If the top rows do not explain enough of the scope to summarize cleanly, `Summary.Abstain` is set to `true` and the renderer guides the caller toward immediate folders (`UncoveredBranches`).

### Layer 4: Presentation and wire encoding

- **Sidecar grouping:** `TableGroups` folds sibling rows that share the same stem pattern and differ only by extension (for example `.cram` and `.cram.crai`, or `.grib2` and `.grib2.idx`) into a single `per suffix:` block with per-extension counts and sizes.
- **Hostile-name escaping:** `table.go` escapes ANSI escapes, C0/C1 control codes, bidirectional overrides, and leading or trailing component spaces (`\u{20}`) while computing exact terminal widths via `golang.org/x/text/width`.

## Memory bounds and limits

| Constant | Value | Purpose |
| --- | --- | --- |
| `InferenceSampleK` | `65,536` | Maximum sampled paths used for discovery (+ up to 32 largest files in `heavySlots`). |
| `TemplateDepthLimit` | `32` | Maximum path components inspected during inference. |
| `TemplateKeyBytes` | `1,024` | Maximum byte length of an eligible path key. |
| `TemplateMaxFields` | `16` | Maximum capture fields per rule. |
| `FrozenRouteLimit` | `50` | Maximum frozen rules admitted to Pass 2 recount. |
| `TemplateMaxRows` | `15` | Maximum displayed pattern groups in `Summary.Top` (overflow moves to `Outside`). |
| `TemplateExamples` | `3` | Maximum example paths kept per row. |
| `LooseSampleSize` | `8` | Maximum example paths kept in `Outside.Sample`. |
| `DescriptorCap` | `32` | Maximum descriptor filenames tracked. |
| Numeric range bitmap | `1,024` chunks × `4,096` bits | Tracks exact integer continuity and `missing_count` up to 4,194,304 values (~560 KB per numeric field max); falls back to `unchecked` beyond the bound. |

## Known limits

- Discovery samples up to `InferenceSampleK` paths; a tiny minority layout present only outside the sample will be accounted for in `Outside`, not as a separate row.
- Keys longer than `TemplateKeyBytes` (1,024 bytes) or deeper than `TemplateDepthLimit` (32 components) are excluded from pattern discovery and counted in `Outside` (still included in `Total`).
- pathshape inspects path names and sizes only; it never reads file contents or hashes files.
