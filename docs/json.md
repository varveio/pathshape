# Summary JSON consumer guide

`pathshape --json` (and `json.Marshal(summary)` in Go, or `pathshape.summarize(...)` in Python) encodes a `Summary` document. This guide explains how to read it reliably in scripts and downstream pipelines.

For the separate replayable rules format produced by `--emit-rules`, see [Rules JSON format](rules-format.md).

## Two modes: exact recount vs. sample estimate

Check `inference.method` (or whether `inference.estimate` is present) first:

- **`"sample_frozen_recount"` (`inference.estimate` omitted):** Default two-pass mode, `--rules` replay, or `--estimate` on a complete sample (`<= 65,536` eligible paths with no key over 4 KiB). Every row count, byte total, `outside`, and `covered` share is exact.
- **`"sample_estimate"` (`inference.estimate` present):** Single-pass `--estimate` (or `Rules.Summarize`) when the sample did not retain every entry. Exact recount fields (`covered`, `outside`, `abstain`, `immediate_folders`, `descriptor_totals`, and per-row `measure`) are omitted, and each row reports `estimated_file_share` (plus `estimated_byte_share` when all sizes are known and eligible files hold bytes).

## Exact recount shape (`sample_frozen_recount`)

```json
{
  "scope_mode": "subtree",
  "prefix": "warehouse/",
  "algorithm_version": "sample-frozen-23",
  "inference": {
    "sample_size": 4,
    "method": "sample_frozen_recount",
    "capped": false,
    "cap_reasons": []
  },
  "descriptive_totals": {
    "file_count": 4,
    "size_bytes": 650
  },
  "covered": {
    "file_share": 0.75,
    "size_share": 0.9230769230769231
  },
  "distinct": 1,
  "top": [
    {
      "rule": {
        "segments": [
          { "literals": ["Report (", ").pdf"], "captures": ["q"] }
        ],
        "fixed": [""]
      },
      "template": "Report ({1}).pdf",
      "measure": { "file_count": 3, "size_bytes": 600 },
      "group": 1,
      "fields": [
        {
          "position": 0,
          "name": null,
          "type": "COUNTER",
          "min": "1",
          "max": "3",
          "multiple": true,
          "complete": true,
          "statistics": {
            "fixed_width": 1,
            "distinct": 3,
            "integer_span": 3,
            "range_status": "complete",
            "missing_count": 0
          }
        }
      ],
      "examples": ["Report (1).pdf", "Report (2).pdf", "Report (3).pdf"]
    }
  ],
  "outside": {
    "measure": { "file_count": 1, "size_bytes": 50 },
    "unnamed_count": 0,
    "sample": [{ "key": "README.md", "size_bytes": 50 }]
  },
  "immediate_folders": [],
  "immediate_folders_capped": false,
  "descriptor_totals": { "file_count": 1, "size_bytes": 50 },
  "descriptor_files": [
    {
      "name": "README.md",
      "nearest": "README.md",
      "kind": "descriptor",
      "measure": { "file_count": 1, "size_bytes": 50 }
    }
  ],
  "largest_files": [
    { "key": "Report (3).pdf", "size_bytes": 300 }
  ],
  "abstain": false
}
```

### Field-by-field contract

- **`algorithm_version`:** The version of the rules and the recount that made this answer. Carry it with a stored summary: what an answer says of gaps and combinations has changed its meaning between versions, so a table, an explanation, and the JSON that a release writes of an answer of another version, or of none, leave both out and say so.
- **`claims_omitted` (omitted when `false`):** `true` where this JSON was written from a stored answer of another version, or of an unknown one, so that `combinations`, `possible_combinations`, `integer_span`, `range_status`, `missing_count`, and `missing_examples` were left out. Their absence then says nothing about the files.
- **Repeated names:** Every entry of a listing counts as a file, so a name that a listing holds twice (object versions, joined listings) adds 2 to `file_count` and its size twice. What an answer says about names counts each name once: `combinations`, `distinct`, the gaps, and whether folders share their files.
- **`descriptive_totals` (`Measure`):** Exact count and known byte sum of every entry in the scope.
  - `size_bytes` is `null` when no entry in the measure has a known size.
  - `unsized_files` appears (and is `> 0`) whenever at least one entry in the measure had an unknown size (`UnknownLength`, e.g., plain path listings). When `unsized_files > 0`, `size_bytes` sums only the entries with known sizes.
- **`covered` (`Shares`):** Fractions in `[0, 1]` covered by the selected rows in `top`:
  - `file_share` is `sum(top[].measure.file_count) / descriptive_totals.file_count` (or `0` on an empty scope).
  - `size_share` is `null` whenever `descriptive_totals.unsized_files > 0` (partial sizes cannot yield an exact byte share).
- **`top` (`[]Row`):** Selected pattern rows in display order: group after group, the group with the most bytes first, or the most files where no size is known.
  - `template` writes each field as `{1}`, `{2}`, and so on. The names' own text around the fields is escaped, see [Escaped names](#escaped-names): `item-\{{1}\}.bin` stands for `item-{01}.bin`, `item-{02}.bin`, and so on.
  - `possible_combinations` is how many files the row would have if every combination of its fields' values existed, and `combinations` how many of them are there. 1,203 of 1,240 are no full grid. Compare these two, not `measure.file_count`, which counts a repeated name each time. `possible_combinations` with no `combinations` says that the row has more than 65,536, which were not counted: there are at most `measure.file_count`. Both are omitted for a row with fewer than two fields that vary independently, with a field of more than 256 values, and for repeated folders with files that are named after their own folder. The table prints them where at least half of the combinations are there or the pattern lists every value; the JSON always has them.
  - `group` is a 1-based display group ID. Sidecar/per-suffix rows that share a base stem (such as `.vcf.gz` and `.vcf.gz.tbi`) share the same `group` number, and `--select N` selects all rows with `group == N`.
  - `rule` uses sentinel-free `literals`/`captures` JSON (safe for PostgreSQL `jsonb`).
  - `measure` is exact and exclusive across rows for additive listings: `sum(top[].measure.file_count) + outside.measure.file_count == descriptive_totals.file_count`.
- **`top[].fields[].statistics`:** What the values of a field are.
  - `distinct` counts spellings. `distinct_numbers` appears where fewer whole numbers are behind them, as `1` and `01` are one.
  - `range_status` and `missing_count` appear only where the values form a sequence: `"complete"` (no gap) or `"incomplete"` (the numbers or dates fill at least four fifths of the range, with gaps). `missing_examples` names the first five gaps, which are all of them where `missing_count` is five or less. Dates are counted in calendar days, and a field of 8-digit numbers that are all calendar dates has the type `DATE_COMPACT` wherever it is in a name. `"unchecked"` says that the range was too large to check. All of them are omitted for values such as run IDs, versions, weekly dates, or working days, where a hole in the range is no missing file.
- **`outside` (`OutsideSummary`):** Every entry not owned by a row in `top`, including entries matched by omitted rows (beyond the 15-group limit) and ineligible keys.
  - `unnamed_count` counts ineligible keys whose names are never printed (empty keys, invalid UTF-8, and zero-byte trailing-slash object-store folder markers).
  - `folder_marker_count` (omitted when `0`) counts zero-byte trailing-slash folder markers (e.g., `"logs/"` with size `0`). These markers stay in `descriptive_totals` and `outside` for exact object accounting, and are excluded from the abstention denominator.
  - `skipped_count` (omitted when `0`) counts names that were compared with no pattern: longer than 1,024 bytes, 32 or more folders deep, holding a NUL byte, or ending in a slash with a size.
  - `sample` holds up to 32 representative outside entries (up to 16 shallowest/descriptor-first and up to 16 largest; `name_omitted: true` with `key: null` when a key was omitted for length or validity).
- **`abstain` (`bool`):** `true` when the selected rows repeat fewer than half of the non-marker files or cover less than a quarter of known bytes. Even when `abstain` is `true`, `top` still contains any rows found (the default table prints up to three of the largest, `--full` all of them). Check `abstain` before presenting `top` as a summary of the scope.
- **`next_prefix` (omitted when empty):** The folder to look at next: of the folders whose own answer would show patterns that this one's table does not, the one with the most bytes left out (or files, where a size is unknown). It is a path in the scope with a slash at its end, so that the scope's prefix and `next_prefix` together are the prefix of the next look: `"runs/"`, `"big/alpha/"` where nearly all that is left out is under `big/`, or `"/"` for the folder with the empty name that a listing of absolute paths begins with. It is omitted where no folder has any.
- **`inference.capped` and `inference.cap_reasons`:** Sorted list of any bounds or fallbacks reached (`sample_limit`, `model_limit`, `field_limit`, `key_length`, `depth_limit`, `folder_sibling_limit`, `folder_work_limit`, `ambiguous_title`, `folder_rules_dropped`, `folder_overlap`). Consumers should accept unknown reason strings.
- **`shared_file_identities` (`bool`, omitted when `false`):** Present on POSIX `ComputeFilesystem` summaries when a hard-linked inode appears in more than one row (or in both a row and `outside`), meaning row counts are not strictly additive against deduplicated scope totals. See [FilesystemScan and hard-link accounting](library.md#filesystemscan-and-hard-link-accounting).

### Escaped names

`template` in the JSON, and `Row.Display()` and every name in a table, write file names in one scheme, in which no two names are the same:

| Written | Stands for |
| --- | --- |
| `\\`, `\{`, `\}` | A backslash or a brace of the name itself |
| `\u{HEX}` | A character that is not safe to print, such as a control or bidirectional one, by its code point |
| `\x{HEX}` | A byte that is not UTF-8 |
| `{…}` with no backslash before it | A field: `{1}` in `template`, its values in a table |

A program that reads fields out of a template must first skip each `\` with what follows it: one character, or `u{HEX}` or `x{HEX}` as a whole. In Go, `\\(?:[ux]\{[0-9A-F]+\}|.)|\{([0-9]+)\}` matches the escapes and the fields, and only a field has a group. A table also writes a space at an end of a path component as `\u{20}`. `examples`, `key`, `min`, `max`, and all other values in the JSON are the names' own text, not escaped.

## Sample estimate shape (`sample_estimate`)

When `inference.method == "sample_estimate"`, the JSON contains only the fields valid from an incomplete sample:

```json
{
  "scope_mode": "subtree",
  "algorithm_version": "sample-estimate-17",
  "inference": {
    "sample_size": 65536,
    "method": "sample_estimate",
    "capped": true,
    "cap_reasons": ["sample_limit"],
    "estimate": {
      "eligible_file_count": 200000,
      "largest_file_count": 32,
      "uniform_sample_size": 65504,
      "covered_file_share": 0.9985,
      "covered_byte_share": 0.9992
    }
  },
  "descriptive_totals": { "file_count": 200000, "size_bytes": 204800000 },
  "distinct": 1,
  "top": [
    {
      "rule": { "...": "..." },
      "template": "runs/part-{1}.parquet",
      "estimated_file_share": 0.9985,
      "estimated_byte_share": 0.9992,
      "group": 1,
      "fields": [{ "position": 0, "name": null, "type": "COUNTER" }],
      "examples": ["runs/part-000001.parquet"]
    }
  ],
  "largest_files": [{ "key": "runs/part-000001.parquet", "size_bytes": 1024 }]
}
```

- Use `inference.estimate.covered_file_share` and `top[].estimated_file_share` (and `covered_byte_share` / `top[].estimated_byte_share` when present) rather than expecting `covered`, `outside`, or `top[].measure`.
- `covered_byte_share` and `estimated_byte_share` are omitted whenever sizes are unknown or partially unknown (`descriptive_totals.unsized_files > 0`), total bytes are zero, eligible files hold zero bytes, or remaining non-heavy eligible bytes exist while all sampled non-heavy files are zero-byte.
- `descriptive_totals` is still exact across all entries fed to the `Sampler`.
