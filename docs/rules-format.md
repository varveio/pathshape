# Rules JSON format

`Rules` can be marshaled to JSON (`encoding/json`) after `Learn` and replayed later via `Rules.Recount` or `Rules.Count`. The current wire schema is `RulesFormat` **5** ([rules_json.go](../rules_json.go)).

## Top-level object

Example produced by `pathshape --emit-rules -` on `align/HG00096.cram` .. `align/HG00098.cram`:

```json
{
  "format": 5,
  "algorithm_version": "sample-frozen-24",
  "prefix": "",
  "rows": [
    {
      "rule": {
        "segments": [
          {
            "literals": [
              "align"
            ]
          },
          {
            "literals": [
              "HG",
              ".cram"
            ],
            "captures": [
              "q"
            ]
          }
        ],
        "fixed": [
          ""
        ]
      },
      "captures": [
        null
      ]
    }
  ],
  "baseline": null,
  "cap_reasons": [],
  "baseline_cap_reasons": [],
  "distinct": 1,
  "baseline_distinct": 1,
  "sample_size": 3,
  "eligible_file_count": 3
}
```

## Top-level fields

| Field | Type | Description |
| --- | --- | --- |
| `format` | `int` | Wire format version. Must equal `RulesFormat` (`5`). |
| `algorithm_version` | `string` | Engine algorithm identifier (currently `AlgorithmVersion`, `"sample-frozen-24"`). |
| `prefix` | `string` | Scope folder prefix (`""` for root, or ending in `"/"` for a subdirectory). |
| `deepest_folder` | `string` | Optional. The folder of the scope, ending in `"/"`, that holds nearly all of what the patterns left out of the sample. A count tallies its folders to say where to look next (`next_prefix`). |
| `rows` | `[]ruleJSON` | Frozen rules admitted to recount (at most 50). Each entry pairs a `rule` predicate with its `captures` names. |
| `baseline` | `*[]ruleJSON` | Leaf-only rules counted beside `rows`. Required when repeated-folder and ordinary leaf rows coexist, optional (may be `null`) for folder-only rules, and rejected when no repeated-folder rows exist. |
| `cap_reasons` | `[]string` | Cap reasons recorded during discovery for `rows`. |
| `baseline_cap_reasons` | `[]string` | Cap reasons recorded during discovery for `baseline`. |
| `distinct` | `int` | Distinct candidate count for `rows`. |
| `baseline_distinct` | `int` | Distinct candidate count for `baseline`. |
| `sample_size` | `int64` | Number of sampled paths used to learn the rules. |
| `eligible_file_count` | `int64` | Eligible file count observed in the scope sample. |

## Predicate fields

Each entry in `rows` (and `baseline`) contains a `rule` object with:

- `segments`: array of segment rules (`literals` and optional `captures`, `category`, `hex_width`, `excluded_hex_widths`, `id_widths`) where `len(literals) == len(captures)+1`.
  A `category` of `any` matches any non-hidden folder name that is not a whole number, date, UUID, hex/commit ID, `key=value` pair, excluded short-hex shard or letter+digits counter, or descriptor.
- `alternative_segments` (optional): additional segment arrays folded into the same row.
- `fixed`: per-capture fixed spellings (`""` where a capture is not fixed to one literal).
- `folder` (optional): repeated-folder rule with `parent`, optional `key`, `inner` (`literal` or `own_name: true`), `tails` (`literals` and `tokens`), and either:
  - `open: true` with optional `exclude` (matches any sibling under `parent` matching `key` and not in `exclude` whose relative path shape is in `tails`), or
  - `open: false` (omitted) with non-empty `names` (closed sibling allowlist fallback when colliding non-member siblings exceed 512).

The format represents all segment tokens, folder inner elements, and tails as structured JSON arrays with no embedded NUL (`\x00`) or SOH (`\x01`) delimiter sentinels, so rules store safely in strict JSON columns such as PostgreSQL `jsonb`.

## Validation on load

`Rules.UnmarshalJSON` treats JSON input as untrusted and validates every invariant before returning:

- Rejects any `format` other than `RulesFormat` (`5`) or any `algorithm_version` other than `AlgorithmVersion`.
- Rejects invalid `prefix` and `deepest_folder` values (non-empty without a trailing `/`), more than 50 rows in `rows` or in `baseline`, more than 50 alternatives on one row, or any row exceeding 16 captures.
- Rejects unknown capture kinds, mismatched `literals`/`captures` lengths, inconsistent `id_widths`, malformed `folder` rules (including mixing `open: true` with non-empty `names`, mixing `open: false` with non-empty `exclude`, or exceeding 512 `exclude` entries), or alternative paths whose template differs from the owning predicate.
- Rejects repeated-folder rows appearing after leaf rows, repeated-folder rows inside `baseline`, or mismatched `baseline` presence (required when folder and leaf rows coexist, disallowed without folder rows).

Callers storing `Rules` JSON in a cache should treat an unmarshal error on version mismatch as a signal to re-run `Learn` with the current version of pathshape.
