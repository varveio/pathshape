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
  "algorithm_version": "sample-frozen-19",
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

- **`descriptive_totals` (`Measure`):** Exact count and known byte sum of every entry in the scope.
  - `size_bytes` is `null` when no entry in the measure has a known size.
  - `unsized_files` appears (and is `> 0`) whenever at least one entry in the measure had an unknown size (`UnknownLength`, e.g., plain path listings). When `unsized_files > 0`, `size_bytes` sums only the entries with known sizes.
- **`covered` (`Shares`):** Fractions in `[0, 1]` covered by the selected rows in `top`:
  - `file_share` is `sum(top[].measure.file_count) / descriptive_totals.file_count` (or `0` on an empty scope).
  - `size_share` is `null` whenever `descriptive_totals.unsized_files > 0` (partial sizes cannot yield an exact byte share).
- **`top` (`[]Row`):** Selected pattern rows in display order.
  - `group` is a 1-based display group ID. Sidecar/per-suffix rows that share a base stem (such as `.vcf.gz` and `.vcf.gz.tbi`) share the same `group` number, and `--select N` selects all rows with `group == N`.
  - `rule` uses sentinel-free `literals`/`captures` JSON (safe for PostgreSQL `jsonb`).
  - `measure` is exact and exclusive across rows for additive listings: `sum(top[].measure.file_count) + outside.measure.file_count == descriptive_totals.file_count`.
- **`outside` (`OutsideSummary`):** Every entry not owned by a row in `top`, including entries matched by omitted rows (beyond the 15-group limit) and ineligible keys.
  - `unnamed_count` counts ineligible keys whose names are never printed (empty keys, invalid UTF-8, and zero-byte trailing-slash object-store folder markers).
  - `folder_marker_count` (omitted when `0`) counts zero-byte trailing-slash folder markers (e.g., `"logs/"` with size `0`). These markers stay in `descriptive_totals` and `outside` for exact object accounting, and are excluded from the abstention denominator.
  - `sample` holds up to 32 representative outside entries (up to 16 shallowest/descriptor-first and up to 16 largest; `name_omitted: true` with `key: null` when a key was omitted for length or validity).
- **`abstain` (`bool`):** `true` when the selected rows repeat fewer than half of the non-marker files or cover less than a quarter of known bytes. Even when `abstain` is `true`, `top` still contains any rows found (the default table prints up to three of the largest, `--patterns` and `--all` more). Check `abstain` before presenting `top` as a summary of the scope.
- **`inference.capped` and `inference.cap_reasons`:** Sorted list of any bounds or fallbacks reached (`sample_limit`, `model_limit`, `field_limit`, `key_length`, `depth_limit`, `folder_sibling_limit`, `folder_work_limit`, `ambiguous_title`, `folder_rules_dropped`, `folder_overlap`). Consumers should accept unknown reason strings.
- **`shared_file_identities` (`bool`, omitted when `false`):** Present on POSIX `ComputeFilesystem` summaries when a hard-linked inode appears in more than one row (or in both a row and `outside`), meaning row counts are not strictly additive against deduplicated scope totals. See [FilesystemScan and hard-link accounting](library.md#filesystemscan-and-hard-link-accounting).

## Sample estimate shape (`sample_estimate`)

When `inference.method == "sample_estimate"`, the JSON contains only the fields valid from an incomplete sample:

```json
{
  "scope_mode": "subtree",
  "algorithm_version": "sample-estimate-13",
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
