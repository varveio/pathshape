# Rules JSON format

`Rules` can be marshaled to JSON (`encoding/json`) after `Learn` and replayed later via `Rules.Recount` or `Rules.Count`. The current wire schema is `RulesFormat` **3** ([rules_json.go](../rules_json.go)).

## Top-level object

Example produced by `pathshape --emit-rules -` on `align/HG00096.cram` .. `align/HG00098.cram`:

```json
{
  "format": 3,
  "algorithm_version": "sample-frozen-15",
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
| `format` | `int` | Wire format version. Must equal `RulesFormat` (`3`). |
| `algorithm_version` | `string` | Engine algorithm identifier (currently `AlgorithmVersion`, `"sample-frozen-15"`). |
| `prefix` | `string` | Scope folder prefix (`""` for root, or ending in `"/"` for a subdirectory). |
| `rows` | `[]ruleJSON` | Frozen rules admitted to recount, at most `FrozenRouteLimit` (`50`). Each entry pairs a `rule` predicate with its `captures` names. |
| `baseline` | `*[]ruleJSON` | When `rows` includes repeated-folder rules, the leaf-only rules counted beside them; otherwise `null`. |
| `cap_reasons` | `[]string` | Cap reasons recorded during discovery for `rows`. |
| `baseline_cap_reasons` | `[]string` | Cap reasons recorded during discovery for `baseline`. |
| `distinct` | `int` | Distinct candidate count for `rows`. |
| `baseline_distinct` | `int` | Distinct candidate count for `baseline`. |
| `sample_size` | `int64` | Number of sampled paths used to learn the rules. |
| `eligible_file_count` | `int64` | Eligible file count observed in the scope sample. |

## Predicate fields

Each entry in `rows` (and `baseline`) contains a `rule` object with:

- `segments`: array of segment rules (`literals` and optional `captures`, `category`, `hex_width`, `excluded_hex_widths`, `id_widths`) where `len(literals) == len(captures)+1`.
- `alternative_segments` (optional): additional segment arrays folded into the same row.
- `fixed`: per-capture fixed spellings (`""` where a capture is not fixed to one literal).
- `folder` (optional): repeated-folder rule with `parent`, optional `key`, `names`, `inner` (`literal` or `own_name: true`), and `tails` (`literals` and `tokens`).

Format 3 represents all segment tokens, folder inner elements, and tails as structured JSON arrays with no embedded NUL (`\x00`) or SOH (`\x01`) delimiter sentinels, so rules store safely in strict JSON columns such as PostgreSQL `jsonb`.

## Validation on load

`Rules.UnmarshalJSON` treats JSON input as untrusted and validates every invariant before returning:

- Rejects any `format` other than `RulesFormat` (`3`) or any `algorithm_version` other than `AlgorithmVersion`.
- Rejects invalid `prefix` values (non-empty without a trailing `/`), more than `FrozenRouteLimit` routes, or any route exceeding `TemplateMaxFields` captures.
- Rejects unknown capture kinds, mismatched `literals`/`captures` lengths, inconsistent `id_widths`, malformed `folder` rules, or alternative paths whose template differs from the owning predicate.
- Rejects duplicate or ambiguous predicates that would violate deterministic `claimOrder`.

Callers storing `Rules` JSON in a cache should treat an unmarshal error on version mismatch as a signal to re-run `Learn` with the current version of Pathshape.
