# Architecture

pathshape separates **pattern discovery** (heuristics over a bounded sample) from **accounting** (exact, deterministic recount against frozen predicates in the default two-pass mode). A heuristic can influence which patterns are proposed, never how many files or known bytes a selected pattern owns.

## Two-pass execution model

```text
Listing (directory walk, file, stdin, or parallel shards)
  │
  ├─ Pass 1: Sample up to k eligible paths (default InferenceSampleK = 65,536),
  │          reserving up to min(32, k/2) slots for the largest files
  │          → Learn frozen Rules (at most 50 rows)
  │
  └─ Pass 2: Replay every path against frozen Rules in deterministic ownership order
             → Each entry contributes to at most one selected row
             → Rank top TemplateMaxRows (15) groups; count everything else in Outside
```

## Four-layer engine

| Layer | Responsibility | Key files |
| --- | --- | --- |
| 1. Lexical tokenizer | Splits one path segment into literal runs and fixed or provisional captures without inspecting siblings. | [tokens.go](../tokens.go) |
| 2. Sibling corroboration and discovery | Evaluates sampled siblings together to decide which provisional captures genuinely vary and to find repeated folder subtrees. Uncorroborated captures stay literal. | [discover.go](../discover.go), [token_reading.go](../token_reading.go), [folders.go](../folders.go), [learn.go](../learn.go) |
| 3. Exact recount and aggregation | Applies frozen `Rules` over single or sharded streams, maintaining exact counts, known bytes, bounded field evidence, and scope totals. | [rules.go](../rules.go), [count.go](../count.go), [scanner.go](../scanner.go), [estimate.go](../estimate.go) |
| 4. Presentation and wire encoding | Groups compatible suffix rows, formats human-readable templates, escapes untrusted terminal text, and encodes versioned JSON rules. | [output.go](../output.go), [render.go](../render.go), [rules_json.go](../rules_json.go) |

### Layer 1: Lexical tokenizer

Each segment (directory name or file stem) is scanned independently into fixed and provisional lexical captures ([tokens.go](../tokens.go)). Space, `_`, `-`, `.`, `=`, `@`, `+`, `~`, `,`, `#`, `{`, `}` and `\` separate the tokens of a name. A recognized capture may still be pinned to a literal value later if only one spelling appears in the sample:

- **Fixed captures:** ISO dates (`YYYY-MM-DD`) and compact dates (`YYYYMMDD`) with years in 1900–2199, compact timestamps (which can include pre-1900 years), UUIDs, multi-digit ASCII numbers, multi-digit (or year/compact-date) space-preceded parenthesized or square-bracketed ASCII decimal counters in filenames, digits ending a short stem (up to five Unicode letters with no uppercase letters, such as `v1`, `chr1`, `café1`), `key=value` Hive-style partitions, and hexadecimal IDs of at least 8 characters containing a digit (with separate rules for commit hashes and corroborated IDs).
- **Provisional captures:**
  - `prefixCode` — 2–4 uppercase ASCII letters directly before 4+ digits, up to 16 characters total (for example `HG00096`, `ERR3239276`). Checked before `{hex}` so hex-alphabet prefixes like `CA0103040` or `AE000041196` do not split a family.
  - `upperCode` — a delimited 3-letter uppercase ASCII token within a multi-token filename (for example `CEU`, `YRI`, `CUR`, `PRO`); hyphenated short tokens can take a separate short-code path.
  - Single-digit captures — an isolated single digit (`'i'`, including a single bracketed digit) or an embedded single-digit run (`oneDigit`) inside a qualifying word token; both require sibling corroboration to vary.

Tokenizer boundaries for bracketed counters and Unicode stems:

| Input family | Behavior |
| --- | --- |
| `Report (1).pdf` through `Report (40).pdf` | Space-preceded parenthesized ASCII decimal counter in a filename |
| `doc [1].txt` through `doc [12].txt` | Space-preceded square-bracket ASCII decimal counter in a filename |
| `run(001).txt`, `doc (1].txt`, `doc (1)a.txt` | Attached, mismatched, or non-delimited brackets remain literal |
| `Glass Orchard (2022)/` | Directory titles remain literal under the bracket rule |
| `фото001.jpg`, `写真01.png`, `café1.pdf` | Unicode letter stems before ASCII decimal counters |

Bracketed counters require a preceding ASCII space, a matching closing delimiter, and either the end of the stem or another recognized delimiter. Inside brackets, compact dates (`YYYYMMDD`) and years (`1900–2199`) take precedence over ordinary multi-digit counters, and numeric capture extraction operates on ASCII digits (`0–9`).

### Layer 2: Sibling corroboration and discovery

Provisional captures never open on a single file. Layer 2 inspects sampled siblings together using representative admission gates ([discover.go](../discover.go), [token_reading.go](../token_reading.go)):

- **`prefixEvidence`:** Opens a `prefixCode` slot by breadth (at least 3 distinct prefixes with at least 2 distinct counters each) or by depth (at least 2 distinct prefixes with at least 4 distinct counters each), merging families like `{HG,NA}{00096..21144}` while keeping unrelated pairs like `DOCS0001`/`TODO0001` separate.
- **`codeEvidence`:** Opens a 3-letter `upperCode` slot across anchored siblings when at least 6 distinct codes appear, or at least 3 distinct codes with at least 2 repeated codes. The hyphenated `codeEvidence` route also requires at least 80% uppercase dominance (`upperFiles >= 4*otherFiles`). Under one parent with an anchor capture, `siblingCodes` opens a two-code pair when each code has at least 4 files (`pairEvidenceMin = 4`).
- **`digitEvidence`:** A wider number at the same position can open a one-digit slot. So can one in a sibling folder for a short name that could be hexadecimal (`d1` beside `d10`), unless the other names of its length, or all the names with the wider numbers, are hex shards. Without a wider number, this test needs 3 distinct digits. For numeric directories, 3 of those directories must share a relative shape (up to `formLimit = 4,096` forms).
- **`idFamilies`:** Detects opaque fixed-width identifiers (such as Crockford Base32 or mixed alphanumeric IDs) across at least 5 uniform-width values with sufficient digit-bearing and mixed-character evidence, recording `id_widths` in the rule so mixed widths stay separate while protecting dominant existing families.
- **`joinAlike`:** Gives one rule to folders that hold the same relative shapes under names spelled apart, such as the training runs `llama-7b-lr3e-4`, `qwen-ft-v2`, and `baseline`. It needs at least 3 folders, 80% of them alike, and a shared core of 2 shapes, or of 1 that varies in two places. It leaves dates, numbers, IDs, and `key=value` names, and names whose spelling already groups them (2 or more folders per spelling on average, or one spelling for more than half).
- **`withFolders`:** Detects repeated folder subtrees with similar internal layouts and admits up to `folderModelLimit` (`12`) folder models.

Discovery runs up to `claimRounds` (`3`) rediscovery rounds backed by `claimSample`, followed by a settling loop that backs off any ID group owning too few distinct IDs ([learn.go](../learn.go)).

### Layer 3: Exact recount and aggregation

Once frozen, `Rules` are immutable and safe for concurrent readers:

- **Deterministic ownership:** Repeated-folder rules are checked first (`folderOwner`/`recordFolder`), followed by leaf rules in `claimOrder` (fewer free captures, more pinned captures, fewer ID captures, then canonical encoded path, fixed-value, and predicate order in [rules.go](../rules.go)). Each entry contributes to at most one selected row.
- **Parallel sharding:** `CountLane` accumulates per-row counts, bounded field statistics, descriptor files, and largest files locally per worker, while `ScopeTally` tracks scope totals, direct files, and immediate folder totals. `Count.Fold` and `ScopeTally.Merge` combine worker shards in any order.
- **Abstention:** If the top rows do not meet the coverage thresholds, `Summary.Abstain` is set to `true` and `UncoveredBranches` can suggest folders for drill-down.

### Layer 4: Presentation and wire encoding

- **Suffix grouping:** `tableGroups` in [output.go](../output.go) folds up to 4 compatible nonsingleton rows with distinct displays that share a stem pattern and differ only by extension (for example `.cram` and `.cram.crai`, or `.grib2` and `.grib2.idx`) into a single `per suffix:` block with per-extension counts and sizes.
- **Hostile-name escaping:** `termtext.Name` writes file names so that no two are alike: a backslash before `\`, `{`, and `}`, `\u{HEX}` for control codes and bidirectional overrides, `\x{HEX}` for bytes that are not UTF-8. `printedPath` and `printedPattern` in [render.go](../render.go) add component-edge spaces (`\u{20}`). [render.go](../render.go) also estimates terminal display widths per rune via `golang.org/x/text/width`.

## Algorithmic properties

### Deterministic, mergeable sampling

Pass 1 retains up to *k* eligible paths—where *k* is configurable in `[1, 65,536]` and defaults to `InferenceSampleK` (`65,536`)—using a **bottom-*k* sketch** keyed by the first 128 bits of SHA-256 of each raw path key ([sample.go](../sample.go), tied by key, size, and length). The uniform pool is maintained as a max-heap with the worst retained priority at the root.

Uniform sampling alone can miss rare, byte-heavy layouts (such as a small set of multi-gigabyte checkpoints beside millions of tiny metadata files). To reduce that risk, `Sampler` maintains a separate sorted slice of the largest `min(32, k/2)` eligible files (`heavySlots = 32`), ordered by descending size, ascending second 64 bits of the retained hash, and then uniform order.

When the eligible population exceeds *k* (`len(items) < eligible.Count`), `Sampler.training` takes the retained heavy files first, removes duplicates from the uniform sample, fills the remaining slots up to *k* from the uniform sample, and sorts the training sample by key. The training sample never exceeds *k* names.

For disjoint shards of an inventory with unique keys, let `B_k(S)` retain the lowest-ranked *k* elements of `S`:

```text
B_k(A ∪ B) = B_k(B_k(A) ∪ B_k(B))
```

The same selection identity holds for the heavy-file ordering. Merging samplers with `Sampler.Merge` (at the smaller of the two limits) produces the same selection as sampling their union, independent of arrival order or shard boundaries, as long as every worker spells each key identically.

### Exact recount and field evidence

Pass 2 counts every entry against the frozen rules and derives field evidence from the entries each row owns:

- **Observed capture equality (`checkEquality` in [estimate.go](../estimate.go)):** On a rule's first owned entry, pathshape records every pair of free captures (within or across segments) holding identical spellings. Any subsequent owned entry where a pair disagrees removes that pair. Merging nonempty lanes intersects surviving pairs. A displayed `{=A}` back-reference means the two captures had identical spellings on every entry that row owned. The display adds no constraint to the frozen rule. A folder rule can independently require a member's own name in its relative path.
- **Exact conservation ([scanner.go](../scanner.go)):** In a successful exact recount of an additive inventory, `Matched.Count + Outside.Measure.Count == Total.Count` and `Matched.Size + Outside.Measure.Size == Total.Size` for known file bytes. `Outside` counts everything outside the selected display rows, including entries matched by rows omitted past `TemplateMaxRows`. For POSIX filesystems where caller-supplied totals reflect hard-linked files sharing an inode across rows, `SharedIdentities` flags the non-additive overlap.
- **Recount fast paths ([count.go](../count.go), [discover.go](../discover.go)):** `dirCache` reuses directory matches while consecutive entries share a directory prefix (sorted inputs maximize locality without affecting correctness). `leafRun` reuses a filename's tokenization when only a qualifying final fixed-width decimal capture (`width >= 5`, `width != 8`, preceded by a delimiter, excluding calendar-sensitive spellings) changes between entries.
- **Parallel recount ([count.go](../count.go), [scanner.go](../scanner.go), [output.go](../output.go)):** Workers can merge disjoint tallies in any order. Each frozen rule retains exact file counts and known byte totals. `UnknownCount` gives the same answer as a bounded count.

  `CountLane` tracks routes for the 4,096 lexicographically smallest matched immediate folders (`countedFolders`). Single-lane `Rules.Recount` tracks all of them. Both also track the files and routes of up to as many folders inside `Rules.deepest`: the folder, found on the sample, that holds more than 19 twentieths of what the first 15 rows leave out. `nextPrefix` in [publish.go](../publish.go) offers one of those folders only where the count confirms that share, and else an immediate folder. Missing routes can suppress branch hints and prevent a branch exchange, changing `Top`, `Matched`, and `Outside`.

#### Integer range evidence and `range_status`

Each field tracks exact distinct spellings up to `distinctCap` (`256`), retaining up to 5 top values while uncapped ([count.go](../count.go)). For fields with complete evidence and type `COUNTER`, `YEAR`, `DATE_COMPACT`, or `DATE_ISO`, pathshape computes `integer_span = max - min + 1` in arbitrary precision (in calendar days for the two date types) and tracks observed integers in a sparse bitmap of up to `rangeChunks` (`1,024`) chunks × `rangeChunkSize` (`4,096`) bits. If the circular numeric distance from the first observed value reaches `scopeNames + 4,096` or more than 1,024 distinct chunks are needed, pathshape drops the bitmap: values that far apart are too sparse for a claim.

A gap is claimed only in a **dense sequence**: numbers (or dates) that fill at least four fifths of their range, which takes four of them at least (`1,2,4,5` lacks `3`). Numbers that step by two or more fill at most four sevenths of a range from four numbers on, and working days alone fill less than four fifths from three weeks on, so neither reads as a sequence with holes. Neither do run IDs or a few chosen chromosomes. Two working weeks do fill 10 of 12 days, so dates that lack every Saturday and Sunday of their range and no other day make no claim either (`onlyWeekends`).

| Condition | `range_status` | `missing_count` |
| --- | --- | --- |
| Unsupported field type, unusable endpoints, or a 14-digit calendar timestamp | Omitted | Omitted |
| Matched observations fill less than four fifths of `integer_span` | Omitted | Omitted |
| Enough observations, bitmap abandoned | `"unchecked"` | Omitted |
| Bitmap covers every integer in `integer_span` | `"complete"` | `0` |
| Integers fill at least four fifths of `integer_span`, with gaps | `"incomplete"` | Exact; `missing_examples` names the first five |
| Any other gaps | Omitted | Omitted |

`01` and `1` count as distinct spellings but the same integer; `distinct_numbers` reports the integers where they are fewer. `20260131` and `20260201` are consecutive dates (`integer_span = 2`). Inside a longer folder name (`dir-20260131`) the scanner reads a compact date as a number, so the recount gives a `COUNTER` field whose values are all calendar dates the type `DATE_COMPACT`.

#### Combinations and repeated names

A row counts its different names by 64-bit hashes (`nameSet` in [count.go](../count.go)), so that a listing that repeats a name does not fill a hole of the grid. `combinations` is that number, and `possible_combinations` the product of the fields' distinct values. A row gives the count up when a field passes 256 values, and says nothing of combinations then. With more than 65,536 names it gives only `possible_combinations`, and the table says `at most 99,999 of 100,000 possible combinations`, by the number of files, or `100,000 possible combinations, too many to check` where there are as many files.

### Finding repeated folders with missing or optional files

Many directories repeat entire nested subtrees under arbitrary sibling names—for example, bioinformatics QC outputs rendered as `{A=name · 11 values}/bamQC/{=A}/{52 paths}` ([folders.go](../folders.go)). pathshape discovers these without requiring identical leaf sets:

1. **Candidate selection and own-name masking:** Under each parent, pathshape considers siblings with at least 2 sampled files, keeping up to `folderSiblingLimit` (`512`) ranked by sampled file count then name. Inside each sibling's relative descendant paths, occurrences of the sibling's own name with no adjacent ASCII alphanumeric characters are replaced with an internal sentinel (`ownName`) so self-referential filenames collapse across sibling names. (Relative paths that already contain `\x01` produce no tail shape.)
2. **Signature bucketing (`sigKey`, `clusters`):** Siblings with identical sampled file counts and identical relative shape-count maps share one signature bucket, avoiding redundant pairwise comparisons across identical trees. Near-identical siblings still undergo pairwise cluster extension.
3. **Anti-chaining core intersection:** Each cluster maintains a shared *core* of relative shapes present in every member that covers at least half (and at least 2) of each member's sampled files, with at least 2 final core shapes. Adding a sibling shrinks and rechecks the core against all existing members so bridge-chaining cannot connect disjoint folders through an intermediate folder:

   | Folder | Relative shapes | Shared with B | Shared by A, B, and C |
   | --- | --- | --- | --- |
   | A | `a`, `b`, `c`, `d` | `a`, `b` (50%) | *(none)* |
   | B | `a`, `b`, `e`, `f` | — | *(none)* |
   | C | `e`, `f`, `g`, `h` | `e`, `f` (50%) | *(none)* |

   Single-linkage clustering would chain A–B–C through B; the shared-core requirement rejects `{A, B, C}`.
4. **Leaf competition and admission:** Reject a cluster if the top 4 leaf groups by files explain at least half its shared files or, with complete positive byte totals, the top 4 by bytes explain at least half its shared bytes. Large groups keep their files. A smaller group with files elsewhere can be displaced if it has more files inside the cluster than outside.

   Each member's core must cover at least half its claimable files and at least 2 files. The model must retain more than 4 tail shapes. Its repeat count must exceed the sum of the largest 15 repeat counts among replaced groups (or all of them if fewer).

   At least half of the members' different files must be **shared** (`sharedNames`): another member has the same relative path once each member's own name is masked in it, wherever it is (`alpha/alpha.bam` and `beta/beta.bam`, `alpha/T1_alpha.nii` and `beta/T1_beta.nii`). Files with names of like shapes only (`alpha/report-1000.pdf` and `beta/report-1100.pdf`, `alpha/alpha-1000.pdf` and `beta/beta-1100.pdf`) are not shared. The bar is a part of the files, so it does not depend on how many shapes or members there are. In a sample that holds the part *r* of the names, a path that all *n* members have is seen twice with the chance `1 - (1 - r)^(n - 1)`, and the count of shared paths is divided by it.

   Folder candidates compete with leaf rows for the top 15 positions by count, then bytes. At most 12 folder models (`folderModelLimit`) with distinct titles survive.
5. **Pre-charged work budget:** Selected comparison stages (reading, seeding, extension, weighing, and fitting) charge `folderWorkLimit` (`2²²` = 4,194,304 work units) *before* executing, making the stopping point independent of Go map iteration order. Earlier subtrees can exhaust the shared budget before later subtrees are examined.
6. **Leaf-only baseline fallback** (`folder_rules_dropped`)**:** Discovery retries once within the shared work budget after excluding folder rules that overlap leaf rules in the sample. When a leaf-only `baseline` exists, recount evaluates it alongside the folder-inclusive rules. A runtime collision where both a folder rule and a retained leaf rule accept the same entry (`laneState.overlap`) selects the baseline. If the folder-inclusive answer abstains, pathshape selects the baseline only when it produces a non-abstaining answer. (This collision fallback is distinct from `folder_overlap`, which marks overlapping or capped scope-level folder figures.)

### Ranking by files and bytes

File counts and byte totals often diverge sharply in object stores and build trees. pathshape weighs both across selection:

- **Discovery shortlist ([discover.go](../discover.go)):** When the leaf shortlist reaches `frozenRouteLimit` (`50`) distinct titles, pathshape keeps the top `38` count-then-bytes titles and fills the remaining slots from the byte-ranked list, skipping duplicate titles (before folder admission and leaf trimming).
- **Display ranking ([output.go](../output.go)):** When more than `TemplateMaxRows` (`15`) groups exist, the first `12` (`countFirst = TemplateMaxRows - 3`) rank by file count then bytes, and the remaining tail ranks by `file_share + byte_share` (`preferShare`) when the scope has positive counts, positive bytes, and no unknown sizes (otherwise falling back to count-then-bytes).
- **Branch exchange (`selectGroups` in [output.go](../output.go), [discover.go](../discover.go)):** When scope bytes are complete and positive, if an immediate child folder holding at least `5%` of scope bytes (`branchSlots = 20`) has zero byte coverage in the top 15 groups, a lower-ranked group covering that folder can replace the cheapest redundant kept group (by repeated-file share plus byte share)—provided the incoming group holds **strictly more total bytes**, total repeated files stay at or above `50%`, and no other `>= 5%` branch loses its sole byte coverage.

### Coverage-based abstention

pathshape defines repeated files as `matched_files - 1` for a leaf row and `matched_files - largest_member_files` for a repeated-folder row ([folders.go](../folders.go)). `abstains` in [publish.go](../publish.go) sets `Summary.Abstain = true` on a scope with zero non-marker files, or whenever:

- repeated files are below `ceil((Total.Count - Outside.FolderMarkers) / 2)` (`50%` of non-marker entries), or
- files carry bytes (`filesHoldBytes`, with neither scope nor covered total sizeless) and covered bytes are below `ceil(Total.Size / 4)` (`25%`).

Zero-byte trailing-slash object-store folder markers (such as `"logs/"` with size `0`) are excluded from the abstention file denominator so placeholder keys created by cloud consoles do not trigger false abstention. They remain in `Total`, `Outside.Measure`, `Outside.Unnamed`, and `Outside.FolderMarkers`, preserving exact `Total == Matched + Outside` accounting.

Both thresholds are required together: a scope whose patterns hold most bytes across a small minority of files (such as `testdata/inputs/release.tsv` at 72% bytes / 24% files) intentionally abstains so the default view shows the folder breakdown and largest files under at most three of the largest patterns, which leave most of the tree unexplained. Similarly, heterogeneous build directories (`*/node_modules/`, `*/target/`) are not rolled up via hardcoded directory-name lists; they fold only when their contents actually repeat structurally.

`UncoveredBranches` can report up to 5 immediate folders with unexplained file bytes reaching 5% of scope bytes, ranked by unexplained bytes ([discover.go](../discover.go)). Object listings with any unknown size get no hints. On a filesystem, each reported branch must have complete sizes. When the summary abstains, only a standalone family, if present, counts as displayed for this calculation.

The default table can switch to folders even when `Summary.Abstain` is false if the groups that fit its display policy cover too few non-marker files or bytes ([output.go](../output.go)).

## Complexity and memory bounds

Let `N` be total input entries, `K` the configured sample limit (`<= 65,536`), `H` the heavy-list capacity (`<= 32`), `C` the number of distinct immediate child folders, `S` candidate siblings per parent (`<= 512`), `T` distinct relative shapes per sibling, and `R` candidate rule paths (including alternatives and optional baseline).

| Operation | Cost or bound |
| --- | --- |
| Sampling | Worst-case `O(N(log K + H))` selection work, plus key hashing and input parsing |
| Training sample ordering | `O(K log K)` comparisons |
| Folder signature canonicalization | `O(S · T log T)` comparisons under bounded path lengths |
| General folder clustering | Data-dependent comparisons, bounded for charged stages by `folderWorkLimit` |
| Recount | Up to `O(N · R)` rule-path checks, plus path parsing and field updates |
| Scope aggregation | `O(C)` child records and `O(C log C)` final child sorting |

| Bound | Value | Purpose |
| --- | --- | --- |
| Sample size (`InferenceSampleK`) | `65,536` | Default maximum training sample size (including up to `min(32, k/2)` largest files in `heavySlots`). |
| Path depth limit (`templateDepthLimit`) | `32` | Maximum path components inspected during inference. |
| Key length limit (`TemplateKeyBytes`) | `1,024` | Maximum byte length of an eligible path key. |
| Fields per rule (`templateMaxFields`) | `16` | Maximum capture fields per rule. |
| Frozen routes (`frozenRouteLimit`) | `50` | Maximum frozen rows admitted to Pass 2 recount (a row may carry alternative paths, and an optional baseline carries its own row set). |
| Displayed pattern groups (`TemplateMaxRows`) | `15` | Maximum displayed pattern groups in `Summary.Top` (overflow moves to `Outside`). |
| Row examples (`templateExamples`) | `3` | Maximum example paths kept per row. |
| Outside examples (`looseSampleSize`) | `32` | Maximum example paths kept in `Outside.Sample` (up to 16 shallowest/descriptor-first and up to 16 largest). |
| Descriptor sidebar cap (`descriptorCap`) | `32` | Maximum descriptor names retained during counting (at most 8 published in `DescriptorFiles`). |
| Folder sibling cap (`folderSiblingLimit`) | `512` | Maximum candidate sibling folders examined per parent during folder discovery. |
| Folder model cap (`folderModelLimit`) | `12` | Maximum repeated-folder rules admitted to recount. |
| Folder work budget (`folderWorkLimit`) | `4,194,304` (`2²²`) | Deterministic pre-charged comparison budget for folder clustering. |
| Numeric range bitmap | `1,024` chunks × `4,096` bits | Tracks exact integer continuity up to 1,024 allocated chunks (~560 KB max per numeric field per active tally; up to ~450 MB worst case for 50 rows × 16 numeric fields in one count). |
| Different names per row (`nameLimit`) | `65,536` | Names hashed for `combinations` (~1 MB max per row per active tally, and ~2 MB more for a moment while it drops repeats; none once a field passes 256 values). |

## Known limits

- **Ineligible keys:** Empty keys, invalid UTF-8, folder markers, trailing slashes, keys containing NUL, keys longer than `TemplateKeyBytes` (1,024 bytes), and keys with 32 or more `/` separators are excluded from pattern discovery and counted in `Outside` (still included in `Total`). `Outside.Skipped` counts those of them that have a name to print, and the report says how many there are. These limits apply to scope-relative keys during exact recount. Sampling initially checks keys as supplied, and training rechecks scope-relative eligibility when the sample is complete.
- **Unseen layouts:** Discovery samples up to *k* paths. A layout absent from the sample receives no dedicated rule; its entries still participate in recount and may match a broader rule or contribute to `Outside`.
- **Repeated-folder core under sampling or missing files:** Repeated-folder clustering currently requires a cluster's core relative shapes to appear in every sampled member folder. Past the 65,536-path sample limit (where path-hash sampling drops different files from different folders), or when even a small fraction of files is randomly missing across many folders, the strict intersection shrinks and repeated-folder detection falls back to per-file leaf rows.
- **Open repeated-folder matching:** Repeated-folder rules generalize past 512 sibling folders using open sibling matching (`open: true` with explicit `exclude` for colliding non-members seen at discovery time) and fall back to a closed `names` allowlist when colliding non-member siblings exceed 512—or on an incomplete sample (`sample_limit`) whenever any colliding non-member appears in the sample ([folders.go](../folders.go)). Pairwise clustering still caps seed candidates at 512 per parent and reports `folder_sibling_limit` when unclustered heavy overflow siblings remain.
- **Scope-folder and parallel memory:** Discovery, per-row field evidence, and retained examples have fixed caps, but `ScopeTally` stores one record per distinct immediate folder (`O(C)`), single-lane recount tracks matched immediate folders uncapped, and parallel recount allocates separate row tallies per active worker (plus a leaf-only baseline when present).
- **Metadata only:** pathshape inspects path names and optional sizes only; it leaves the contents of the listed files untouched.

### What a summary can and cannot detect

Field statistics are **marginal per-field summaries**, not full Cartesian expansions of multi-dimensional grids. Consider a checkpoint layout with 271 irregular steps × 64 ranks (`0..63`) × 16 shards (`0..15`), totaling 277,504 files:

- **Remove `rank 37` everywhere:** The `rank` field reports `range_status: "incomplete"` and `missing_count: 1` within `0..63`.
- **Remove one file:** The `rank` and `shard` ranges remain `"complete"`. If you expect one file per combination, the row's `measure.file_count` (`277,503`) cannot fill a whole number of `64 × 16` grids. With 256 steps or fewer, the row also reports how many of the possible combinations are there, up to 65,536 of them. The summary cannot identify which one is missing.
- **Remove one irregular interior step:** `measure.file_count` drops by `1,024`, and the step field makes no claim about gaps, since irregular steps are no dense sequence. Without an external step schedule, the summary cannot tell whether that step was expected. Removing an endpoint step shrinks the observed range without creating an internal gap.

For comparisons with log parsers, string profilers, and disk-usage tools, see [Prior art and related work](prior-art.md).
